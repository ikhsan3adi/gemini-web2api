package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/config"
	"github.com/ikhsan3adi/gemini-web2api/internal/models"
	"github.com/ikhsan3adi/gemini-web2api/internal/server"
)

var Version = "dev"

func resolveVersion() string {
	if Version != "" && Version != "dev" {
		return Version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return Version
}

func main() {
	currentVersion := resolveVersion()

	portFlag := flag.Int("port", 0, "Server port")
	configFlag := flag.String("config", "", "Config file path")
	cookieFlag := flag.String("cookie-file", "", "Cookie file path")
	proxyFlag := flag.String("proxy", "", "HTTP proxy URL")
	impersonateFlag := flag.String("impersonate", "", "TLS impersonation profile")
	versionFlag := flag.Bool("version", false, "Show version")
	backgroundFlag := flag.Bool("background", false, "Run detached in the background (alias: -d)")
	shortBackgroundFlag := flag.Bool("d", false, "Run detached in the background")
	foregroundFlag := flag.Bool("foreground", false, "Internal: mark the process as the detached child")
	stopFlag := flag.Bool("stop", false, "Stop the background process recorded in the pid file")
	statusFlag := flag.Bool("status", false, "Report whether the background process is running")
	pidFileFlag := flag.String("pid-file", "", "Pid file path (default ~/.config/gemini-web2api/gemini-web2api.pid)")
	logFileFlag := flag.String("log-file", "", "Background log file path (default ~/.config/gemini-web2api/gemini-web2api.log)")
	flag.Parse()

	if *versionFlag {
		fmt.Printf("gemini-web2api %s\n", currentVersion)
		os.Exit(0)
	}

	stateDir := defaultStateDir()
	pidFile := *pidFileFlag
	if pidFile == "" {
		pidFile = filepath.Join(stateDir, "gemini-web2api.pid")
	}
	logFile := *logFileFlag
	if logFile == "" {
		logFile = filepath.Join(stateDir, "gemini-web2api.log")
	}

	if *stopFlag {
		if err := stopProcess(pidFile); err != nil {
			log.Fatalf("%v", err)
		}
		fmt.Printf("Stopped background process (pid file %s)\n", pidFile)
		return
	}
	if *statusFlag {
		if pid, ok := probePidFile(pidFile); ok {
			fmt.Printf("Running (pid %d, pid file %s)\n", pid, pidFile)
			return
		}
		fmt.Println("Not running")
		os.Exit(1)
	}

	background := *backgroundFlag || *shortBackgroundFlag
	if background && !*foregroundFlag {
		if pid, ok := probePidFile(pidFile); ok {
			log.Fatalf("Already running in the background (pid %d, pid file %s)", pid, pidFile)
		}
		pid, err := daemonize(pidFile, logFile)
		if err != nil {
			log.Fatalf("Failed to start in background: %v", err)
		}
		fmt.Printf("Started in background (pid %d)\n  Log: %s\n  Pid: %s\n  Stop: gemini-web2api --stop\n", pid, logFile, pidFile)
		return
	}

	configPath := *configFlag
	if configPath == "" {
		configPath = os.Getenv("GEMINI_WEB2API_CONFIG")
	}
	if configPath == "" {
		configPath = config.Find()
	}

	cfg, err := config.Load(configPath)
	if err != nil && configPath != "" {
		log.Printf("Warning: failed to load config from %s: %v", configPath, err)
	}

	if *portFlag != 0 {
		cfg.Port = *portFlag
	}
	if *cookieFlag != "" {
		cfg.CookieFile = *cookieFlag
	}
	if cfg.CookieFile == "" {
		cfg.CookieFile = config.FindCookie()
	}
	if *proxyFlag != "" {
		cfg.Proxy = *proxyFlag
	}
	if *impersonateFlag != "" {
		cfg.Impersonate = *impersonateFlag
	}

	app := server.New(cfg, currentVersion)

	// Blocking BL refresh at startup - never fail boot on error.
	if newBL, changed, blErr := app.Gem.UpdateBLIfNeeded(); blErr != nil {
		log.Printf("BL auto-update failed (non-fatal): %v", blErr)
	} else if changed {
		log.Printf("BL auto-updated: %s -> %s", cfg.GeminiBL, newBL)
	}

	app.Gem.EnsureModelsDiscovered()
	if d := app.Gem.DiscoveredModels(); len(d) > 0 {
		log.Printf("Discovered %d account models via otAQ7b", len(d))
	}

	modelKeys := make([]string, 0, len(models.MODELS))
	for k := range models.MODELS {
		modelKeys = append(modelKeys, k)
	}

	cookieStatus := "none (anonymous)"
	if cfg.CookieFile != "" {
		cookieStatus = fmt.Sprintf("yes (%s)", cfg.CookieFile)
	}

	proxyStatus := cfg.Proxy
	if proxyStatus == "" {
		proxyStatus = "system env"
	}

	impersonateStatus := cfg.Impersonate
	if impersonateStatus == "" {
		impersonateStatus = "none (stdlib)"
	}

	temporaryStatus := "no"
	if cfg.TemporaryChats {
		temporaryStatus = "yes"
	}

	fmt.Printf("gemini-web2api %s\n", currentVersion)
	fmt.Printf("  Listening:   http://%s:%d\n", cfg.Host, cfg.Port)
	fmt.Printf("  Base URL:    http://localhost:%d/v1\n", cfg.Port)
	fmt.Printf("  Models:      %s\n", strings.Join(modelKeys, ", "))
	fmt.Printf("  Cookie:      %s\n", cookieStatus)
	fmt.Printf("  Proxy:       %s\n", proxyStatus)
	fmt.Printf("  Impersonate: %s\n", impersonateStatus)
	fmt.Printf("  Temporary:   %s\n", temporaryStatus)
	fmt.Println()

	srv := &http.Server{
		Handler:           app.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      0,
	}

	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		log.Fatalf("Server failed: %v", err)
	}

	// The pid file is published only after the port is bound, so a parent
	// waiting for --background readiness never sees a half-started child.
	if *foregroundFlag {
		handle, lockErr := lockPidFile(pidFile)
		if lockErr != nil {
			_ = ln.Close()
			log.Fatalf("Failed to record pid file: %v", lockErr)
		}
		defer handle.release()
	}

	stopCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ln)
	}()

	select {
	case <-stopCtx.Done():
		log.Println("Shutting down server gracefully...")
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Server failed: %v", err)
		}
		return
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("Server forced shutdown: %v", err)
	}

	log.Println("Stopped.")
}

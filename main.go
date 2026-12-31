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
	"github.com/ikhsan3adi/gemini-web2api/internal/server"
	"github.com/ikhsan3adi/gemini-web2api/internal/update"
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
	if len(os.Args) > 1 && (os.Args[1] == "accounts" || os.Args[1] == "account") {
		if err := runAccountsCLI(os.Args[2:]); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			os.Exit(1)
		}
		return
	}

	currentVersion := resolveVersion()

	portFlag := flag.Int("port", 0, "Server port")
	configFlag := flag.String("config", "", "Config file path")
	cookieFlag := flag.String("cookie-file", "", "Cookie file path")
	accountsFlag := flag.String("accounts-file", "", "Accounts store JSON file path")
	strategyFlag := flag.String("account-strategy", "", "Multi-account selection strategy (round_robin, least_used, failover, most_headroom)")
	adminFlag := flag.Bool("admin", false, "Enable /admin web UI and account management API")
	adminTokenFlag := flag.String("admin-token", "", "Admin token for /admin/api/* (enables admin UI)")
	proxyFlag := flag.String("proxy", "", "HTTP proxy URL")
	impersonateFlag := flag.String("impersonate", "", "TLS impersonation profile")
	updateFlag := flag.Bool("update", false, "Install the latest release over this binary and exit")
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
	if *accountsFlag != "" {
		cfg.AccountsFile = *accountsFlag
	}
	if *strategyFlag != "" {
		cfg.AccountStrategy = *strategyFlag
	}
	if *adminFlag {
		cfg.AdminEnabled = true
	}
	if *adminTokenFlag != "" {
		cfg.AdminToken = *adminTokenFlag
		cfg.AdminEnabled = true
	}
	if cfg.AccountsFile == "" {
		cfg.AccountsFile = config.FindAccounts()
	}
	hasExistingAccountsFile := false
	if cfg.AccountsFile != "" {
		if _, statErr := os.Stat(cfg.AccountsFile); statErr == nil {
			hasExistingAccountsFile = true
		}
	}
	if cfg.CookieFile == "" && !hasExistingAccountsFile && len(cfg.Accounts) == 0 {
		cfg.CookieFile = config.FindCookie()
	}
	if cfg.AccountsFile == "" && (cfg.AdminEnabled || cfg.AdminToken != "") {
		cfg.AccountsFile = defaultAccountsStorePath(configPath, stateDir)
	}
	if *proxyFlag != "" {
		cfg.Proxy = *proxyFlag
	}
	if *impersonateFlag != "" {
		cfg.Impersonate = *impersonateFlag
	}

	if *updateFlag {
		if err := updateNow(cfg.UpdateRepo, currentVersion); err != nil {
			log.Fatalf("Update failed: %v", err)
		}
		return
	}

	app := server.New(cfg, currentVersion)

	// Blocking BL refresh & model discovery at startup - never fail boot on error.
	app.Pool.Warmup()
	if d := app.Pool.DiscoveredModels(); len(d) > 0 {
		log.Printf("Discovered %d account models via otAQ7b", len(d))
	}

	listed := app.ListedModels()
	modelKeys := make([]string, 0, len(listed))
	for _, m := range listed {
		modelKeys = append(modelKeys, m.Name)
	}

	cookieStatus := "none (anonymous)"
	poolViews := app.Pool.List()
	if len(poolViews) > 0 {
		enabled := 0
		for _, v := range poolViews {
			if v.Enabled {
				enabled++
			}
		}
		cookieStatus = fmt.Sprintf("%d account(s) (%d enabled, strategy=%s)", len(poolViews), enabled, cfg.AccountStrategy)
	} else if cfg.CookieFile != "" {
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
	if cfg.AdminEnabled || cfg.AdminToken != "" {
		authMode := "loopback only"
		if cfg.AdminToken != "" {
			authMode = "token protected"
		}
		fmt.Printf("  Admin UI:    http://localhost:%d/admin (%s)\n", cfg.Port, authMode)
	}
	fmt.Printf("  Models:      %s\n", strings.Join(modelKeys, ", "))
	fmt.Printf("  Accounts:    %s\n", cookieStatus)
	fmt.Printf("  Proxy:       %s\n", proxyStatus)
	fmt.Printf("  Impersonate: %s\n", impersonateStatus)
	fmt.Printf("  Temporary:   %s\n", temporaryStatus)
	fmt.Println()

	var busy inFlight
	srv := &http.Server{
		Handler:           busy.wrap(app.Handler()),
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
	var pid *pidFileHandle
	if *foregroundFlag {
		handle, lockErr := lockPidFile(pidFile)
		if lockErr != nil {
			_ = ln.Close()
			log.Fatalf("Failed to record pid file: %v", lockErr)
		}
		pid = handle
		defer pid.release()
	}

	stopCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go app.Pool.WatchUsage(stopCtx)

	var updater *update.Updater
	restart := make(chan struct{})
	if cfg.AutoUpdate {
		if updater, err = update.New(cfg.UpdateRepo, currentVersion); err != nil {
			log.Printf("Auto-update is off: %v", err)
		} else {
			go watchUpdates(stopCtx, updater, &busy, func() { close(restart) })
		}
	}

	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve(ln)
	}()

	restarting, grace := false, 10*time.Second
	select {
	case <-restart:
		// A request may have slipped in since the server was idle; an update can wait for its answer.
		restarting, grace = true, 15*time.Minute
		log.Println("Restarting into the new version...")
	case <-stopCtx.Done():
		log.Println("Shutting down server gracefully...")
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("Server failed: %v", err)
		}
		return
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("Server forced shutdown: %v", err)
	}

	if restarting {
		// The new process takes the pid file and the port over.
		pid.release()
		if err := restartUpdated(updater, ln.Addr().String()); err != nil {
			log.Fatalf("Restart failed: %v", err)
		}
		return
	}

	log.Println("Stopped.")
}

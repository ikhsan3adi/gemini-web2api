package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// defaultStateDir is where the pid file and daemon log live when the caller
// does not ask for something else. It follows the user config home so a
// background instance sits next to the config it was started with.
func defaultStateDir() string {
	if dir := os.Getenv("GEMINI_WEB2API_STATE_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "."
	}
	return filepath.Join(home, ".config", "gemini-web2api")
}

func writePidFile(pidFile string, pid int) error {
	if err := os.MkdirAll(filepath.Dir(pidFile), 0o755); err != nil {
		return fmt.Errorf("create pid dir: %w", err)
	}
	return os.WriteFile(pidFile, []byte(strconv.Itoa(pid)+"\n"), 0o644)
}

func readPidFile(pidFile string) (int, error) {
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, err
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		return 0, fmt.Errorf("invalid pid file %s: %w", pidFile, err)
	}
	return pid, nil
}

func removePidFile(pidFile string) {
	_ = os.Remove(pidFile)
}

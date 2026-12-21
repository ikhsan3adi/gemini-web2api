package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// pidFileHandle is an exclusively locked pid file. The lock is what makes the
// recorded pid trustworthy: only this process can hold it, so a pid that has
// been reused by an unrelated program can never be mistaken for the server.
type pidFileHandle struct {
	path string
	file *os.File
}

// release removes the pid file while the lock is still held, then drops the
// lock. Removing before unlocking keeps a new instance from acquiring the lock
// and then having its fresh file deleted.
func (h *pidFileHandle) release() {
	if h == nil {
		return
	}
	if h.file == nil {
		return
	}
	_ = os.Remove(h.path)
	_ = h.file.Close()
	h.file = nil
}

// defaultStateDir is where the pid file and daemon log live when the caller
// does not ask for something else.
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

func parsePid(raw []byte) (int, error) {
	text := strings.TrimSpace(string(raw))
	pid, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("invalid pid %q: %w", text, err)
	}
	if pid <= 0 {
		return 0, fmt.Errorf("invalid pid %q", text)
	}
	return pid, nil
}

func readPidFile(pidFile string) (int, error) {
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		return 0, err
	}
	return parsePid(raw)
}

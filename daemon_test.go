package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPidFileRoundTrip(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "nested", "gw.pid")

	if _, err := readPidFile(pidFile); !os.IsNotExist(err) {
		t.Fatalf("readPidFile on missing file = %v, want not-exist", err)
	}

	if err := writePidFile(pidFile, 4242); err != nil {
		t.Fatalf("writePidFile: %v", err)
	}
	pid, err := readPidFile(pidFile)
	if err != nil {
		t.Fatalf("readPidFile: %v", err)
	}
	if pid != 4242 {
		t.Errorf("readPidFile = %d, want 4242", pid)
	}

	removePidFile(pidFile)
	if _, err := readPidFile(pidFile); !os.IsNotExist(err) {
		t.Errorf("readPidFile after remove = %v, want not-exist", err)
	}
}

func TestDefaultStateDir(t *testing.T) {
	t.Setenv("GEMINI_WEB2API_STATE_DIR", "/tmp/custom-state")
	if got := defaultStateDir(); got != "/tmp/custom-state" {
		t.Errorf("defaultStateDir = %q, want /tmp/custom-state", got)
	}

	t.Setenv("GEMINI_WEB2API_STATE_DIR", "")
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		t.Skip("no home directory")
	}
	want := filepath.Join(home, ".config", "gemini-web2api")
	if got := defaultStateDir(); got != want {
		t.Errorf("defaultStateDir = %q, want %q", got, want)
	}
}

func TestProcessStatusWithoutPidFile(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "missing.pid")
	if pid, ok := processStatus(pidFile); ok || pid != 0 {
		t.Errorf("processStatus = (%d, %t), want (0, false)", pid, ok)
	}
}

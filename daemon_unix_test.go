//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLockPidFilePublishesOwnPid(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "nested", "gw.pid")

	handle, err := lockPidFile(pidFile)
	if err != nil {
		t.Fatalf("lockPidFile: %v", err)
	}
	defer handle.release()

	pid, held := probePidFile(pidFile)
	if !held {
		t.Fatal("probePidFile reports not held right after locking")
	}
	if pid != os.Getpid() {
		t.Errorf("probePidFile pid = %d, want %d", pid, os.Getpid())
	}
}

func TestLockPidFileRejectsSecondHolder(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "gw.pid")

	handle, err := lockPidFile(pidFile)
	if err != nil {
		t.Fatalf("lockPidFile: %v", err)
	}
	defer handle.release()

	if _, err := lockPidFile(pidFile); err == nil {
		t.Fatal("second lockPidFile succeeded, want an error")
	}
}

func TestProbePidFileIgnoresStaleFile(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "gw.pid")
	if err := os.WriteFile(pidFile, []byte("999999\n"), 0o644); err != nil {
		t.Fatalf("write stale pid file: %v", err)
	}

	if _, held := probePidFile(pidFile); held {
		t.Error("probePidFile reports an unlocked file as held")
	}
}

func TestReleaseRemovesPidFileAndUnlocks(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "gw.pid")

	handle, err := lockPidFile(pidFile)
	if err != nil {
		t.Fatalf("lockPidFile: %v", err)
	}
	handle.release()

	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Errorf("pid file still exists after release: %v", err)
	}
	// A new instance must be able to take over the path afterwards.
	next, err := lockPidFile(pidFile)
	if err != nil {
		t.Fatalf("lockPidFile after release: %v", err)
	}
	next.release()
}

func TestStopProcessWithoutPidFile(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "missing.pid")
	if err := stopProcess(pidFile); err == nil {
		t.Error("stopProcess without a pid file succeeded, want an error")
	}
}

func TestStopProcessRemovesStalePidFile(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "gw.pid")
	if err := os.WriteFile(pidFile, []byte("999999\n"), 0o644); err != nil {
		t.Fatalf("write stale pid file: %v", err)
	}

	if err := stopProcess(pidFile); err == nil {
		t.Fatal("stopProcess on a stale pid file succeeded, want an error")
	}
	if _, err := os.Stat(pidFile); !os.IsNotExist(err) {
		t.Errorf("stale pid file was not removed: %v", err)
	}
}

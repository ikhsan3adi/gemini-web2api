//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// daemonize re-executes this binary in a new session with stdio detached and
// returns the child's pid. The child gets --foreground appended so it skips
// this path and runs the server normally.
func daemonize(pidFile, logPath string) (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}

	args := make([]string, 0, len(os.Args))
	args = append(args, os.Args[1:]...)
	args = append(args, "--foreground")

	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return 0, fmt.Errorf("create log dir: %w", err)
	}

	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, fmt.Errorf("open log file: %w", err)
	}
	// The child inherits its own copy of the descriptor; the parent can close
	// right after Start, so do that explicitly instead of leaking it.
	closeLog := true
	defer func() {
		if closeLog {
			_ = logFile.Close()
		}
	}()

	cmd := exec.Command(exe, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// Closing stdin keeps the child from holding the caller's terminal open.
	cmd.Stdin = nil

	if err := cmd.Start(); err != nil {
		return 0, err
	}
	_ = logFile.Close()
	closeLog = false
	pid := cmd.Process.Pid

	if err := writePidFile(pidFile, pid); err != nil {
		_ = cmd.Process.Kill()
		return 0, err
	}
	// The child outlives this process, so it must not be waited on.
	_ = cmd.Process.Release()

	// Give the child a moment to fail fast on a bad config or a busy port.
	time.Sleep(300 * time.Millisecond)
	if !processAlive(pid) {
		removePidFile(pidFile)
		return 0, errors.New("background process exited immediately; check the log file")
	}
	return pid, nil
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func stopProcess(pidFile string) error {
	pid, err := readPidFile(pidFile)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("no pid file at %s; nothing to stop", pidFile)
		}
		return err
	}
	if !processAlive(pid) {
		removePidFile(pidFile)
		return fmt.Errorf("process %d is not running; removed stale pid file", pid)
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return fmt.Errorf("signal %d: %w", pid, err)
	}
	for i := 0; i < 100; i++ {
		if !processAlive(pid) {
			removePidFile(pidFile)
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("process %d did not exit after SIGTERM", pid)
}

func processStatus(pidFile string) (int, bool) {
	pid, err := readPidFile(pidFile)
	if err != nil {
		return 0, false
	}
	return pid, processAlive(pid)
}

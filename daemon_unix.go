//go:build !windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// daemonStartTimeout bounds how long the parent waits for the child to bind
// its port and publish the pid file.
const daemonStartTimeout = 20 * time.Second

// daemonize re-executes this binary in a new session with stdio detached and
// returns the child's pid once the child has bound its port and written its pid
// file. The child gets --foreground appended so it skips this path.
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

	cmd := exec.Command(exe, args...)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// Closing stdin keeps the child from holding the caller's terminal open.
	cmd.Stdin = nil

	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		return 0, err
	}
	// The child holds its own copy of the descriptor now.
	_ = logFile.Close()
	pid := cmd.Process.Pid

	// Wait reaps the child while this process is still alive, so an early exit
	// is detected immediately instead of looking alive as an unreaped zombie.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	pid, err = waitForReady(pidFile, pid, done)
	if err != nil {
		_ = cmd.Process.Kill()
		return 0, err
	}
	return pid, nil
}

// waitForReady blocks until the child publishes the pid file for its own pid,
// and reports the child's error if it exits first.
func waitForReady(pidFile string, pid int, done <-chan error) (int, error) {
	deadline := time.Now().Add(daemonStartTimeout)
	for {
		if recorded, held := probePidFile(pidFile); held && recorded == pid {
			return pid, nil
		}
		select {
		case err := <-done:
			if err == nil {
				return 0, errors.New("background process exited before it bound its port; check the log file")
			}
			return 0, fmt.Errorf("background process exited during startup: %w; check the log file", err)
		default:
		}
		if time.Now().After(deadline) {
			return 0, fmt.Errorf("background process did not become ready within %s; check the log file", daemonStartTimeout)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// lockPidFile creates the pid file, takes an exclusive lock on it, and writes
// this process's pid. Holding the lock is what marks the file as live, so a
// stale file left by a crash can never be confused with a running server.
func lockPidFile(pidFile string) (*pidFileHandle, error) {
	if err := os.MkdirAll(filepath.Dir(pidFile), 0o755); err != nil {
		return nil, fmt.Errorf("create pid dir: %w", err)
	}
	f, err := os.OpenFile(pidFile, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open pid file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("pid file %s is locked by another process: %w", pidFile, err)
	}
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("truncate pid file: %w", err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("seek pid file: %w", err)
	}
	if _, err := f.WriteString(strconv.Itoa(os.Getpid()) + "\n"); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("write pid file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("sync pid file: %w", err)
	}
	return &pidFileHandle{path: pidFile, file: f}, nil
}

// probePidFile reports whether the pid file currently holds a live lock, along
// with the pid recorded in it. A file without a lock is stale.
func probePidFile(pidFile string) (int, bool) {
	f, err := os.OpenFile(pidFile, os.O_RDWR, 0)
	if err != nil {
		return 0, false
	}
	defer func() { _ = f.Close() }()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		pid, readErr := readPidFile(pidFile)
		if readErr != nil {
			return 0, true
		}
		return pid, true
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return 0, false
}

func stopProcess(pidFile string) error {
	pid, held := probePidFile(pidFile)
	if !held {
		if _, err := os.Stat(pidFile); err == nil {
			removeStalePidFile(pidFile)
			return fmt.Errorf("no running process recorded in %s; removed stale pid file", pidFile)
		}
		return fmt.Errorf("no pid file at %s; nothing to stop", pidFile)
	}
	if pid <= 0 {
		return fmt.Errorf("pid file %s is locked but its pid cannot be read", pidFile)
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			removeStalePidFile(pidFile)
			return fmt.Errorf("process %d is not running; removed stale pid file", pid)
		}
		return fmt.Errorf("signal %d: %w", pid, err)
	}

	deadline := time.Now().Add(daemonStartTimeout)
	for time.Now().Before(deadline) {
		if pidFileReleased(pidFile) {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("process %d did not exit within %s", pid, daemonStartTimeout)
}

// pidFileReleased reports whether the server has dropped its pid file lock.
// The file is only removed when it still refers to the file we opened.
func pidFileReleased(pidFile string) bool {
	f, err := os.OpenFile(pidFile, os.O_RDWR, 0)
	if err != nil {
		return os.IsNotExist(err)
	}
	defer func() { _ = f.Close() }()

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return false
	}
	opened, statErr := f.Stat()
	current, curErr := os.Stat(pidFile)
	if statErr == nil && curErr == nil && os.SameFile(opened, current) {
		_ = os.Remove(pidFile)
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return true
}

func removeStalePidFile(pidFile string) {
	_ = os.Remove(pidFile)
}

//go:build windows

package main

import "errors"

var errDaemonUnsupported = errors.New("--background, --stop and --status are not supported on Windows; run the binary with a service manager or as a scheduled task")

func daemonize(_, _ string) (int, error) { return 0, errDaemonUnsupported }

func stopProcess(string) error { return errDaemonUnsupported }

func probePidFile(string) (int, bool) { return 0, false }

func lockPidFile(string) (*pidFileHandle, error) { return nil, errDaemonUnsupported }

func pidFileReleased(string) bool { return true }

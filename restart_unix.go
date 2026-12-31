//go:build !windows

package main

import (
	"os"
	"syscall"

	"github.com/ikhsan3adi/gemini-web2api/internal/update"
)

// restartUpdated turns this process into the new binary, so a service manager keeps seeing the same pid.
func restartUpdated(up *update.Updater, _ string) error {
	return syscall.Exec(up.Exe, os.Args, os.Environ())
}

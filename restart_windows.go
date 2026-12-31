//go:build windows

package main

import (
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/update"
)

// The new server refreshes every account before it listens.
const startTimeout = 3 * time.Minute

// restartUpdated starts the new binary and leaves once it listens on addr. If it does not, the previous binary
// is put back and started instead.
func restartUpdated(up *update.Updater, addr string) error {
	err := startListening(up.Exe, addr)
	if err == nil {
		return nil
	}
	log.Printf("The new version did not start, going back to %s: %v", up.Current, err)
	if backErr := up.Rollback(); backErr != nil {
		return errors.Join(err, backErr)
	}
	return errors.Join(err, up.Shun(), startListening(up.Exe, addr))
}

func startListening(exe, addr string) error {
	cmd := exec.Command(exe, os.Args[1:]...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		return err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	deadline := time.After(startTimeout)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-exited:
			return fmt.Errorf("exited while starting: %w", errors.Join(err, errors.New(cmd.ProcessState.String())))
		case <-deadline:
			_ = cmd.Process.Kill()
			<-exited
			return errors.New("did not listen in time")
		case <-ticker.C:
			if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
				_ = conn.Close()
				return nil
			}
		}
	}
}

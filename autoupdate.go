package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/update"
)

const (
	updateEvery = 6 * time.Hour
	idlePoll    = time.Second
)

// inFlight counts the requests being answered, so an update never cuts one off.
type inFlight struct{ n atomic.Int64 }

func (f *inFlight) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.n.Add(1)
		defer f.n.Add(-1)
		next.ServeHTTP(w, r)
	})
}

// idle returns once no request is being answered.
func (f *inFlight) idle(ctx context.Context) error {
	ticker := time.NewTicker(idlePoll)
	defer ticker.Stop()
	for f.n.Load() > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
	return ctx.Err()
}

// installNewest installs the latest release if there is a newer one and returns its version.
func installNewest(ctx context.Context, up *update.Updater) (string, error) {
	rel, err := up.Check(ctx)
	if err != nil || rel == nil {
		return "", err
	}
	if err := up.Install(ctx, rel); err != nil {
		return "", fmt.Errorf("installing %s: %w", rel.Version, err)
	}
	return rel.Version, nil
}

// watchUpdates installs a newer release when there is one, waits for a quiet moment and then calls restart once.
func watchUpdates(ctx context.Context, up *update.Updater, busy *inFlight, restart func()) {
	for {
		version, err := installNewest(ctx, up)
		switch {
		case errors.Is(err, update.ErrUnversioned):
			log.Printf("Auto-update is off: %v", err)
			return
		case err != nil:
			log.Printf("Auto-update failed (trying again in %s): %v", updateEvery, err)
		case version != "":
			log.Printf("Updated %s to %s; restarting when no request is running", up.Current, version)
			if busy.idle(ctx) == nil {
				restart()
			}
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(updateEvery):
		}
	}
}

// updateNow is the -update flag: it installs the latest release without starting the server.
func updateNow(repo, current string) error {
	up, err := update.New(repo, current)
	if err != nil {
		return err
	}
	up.Forgive()
	version, err := installNewest(context.Background(), up)
	if err != nil {
		return err
	}
	if version == "" {
		fmt.Fprintf(os.Stdout, "gemini-web2api %s is the latest release\n", current)
		return nil
	}
	fmt.Fprintf(os.Stdout, "Updated gemini-web2api %s to %s; restart the server to use it\n", current, version)
	return nil
}

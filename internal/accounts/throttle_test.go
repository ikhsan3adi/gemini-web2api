package accounts

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/config"
	"github.com/ikhsan3adi/gemini-web2api/internal/gemini"
)

func TestAnAnswerSentBeforeTheThrottleDoesNotEndTheRest(t *testing.T) {
	cfg := config.Default()
	cfg.AccountCooldownSec = 1
	pool, err := NewPool(cfg, filepath.Join(t.TempDir(), "accounts.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	pool.now = func() time.Time { return now }
	acc, err := pool.Add(AccountInput{Label: "a", Cookie: "SAPISID=a"})
	if err != nil {
		t.Fatal(err)
	}

	pool.MarkFailure(acc.ID, &gemini.UpstreamError{Kind: "bard", Msg: "BardErrorInfo [1095]"})
	pool.MarkSuccess(acc.ID)
	pool.MarkFailure(acc.ID, &gemini.UpstreamError{Kind: "http", Status: http.StatusTooManyRequests})
	var throttled *ThrottledError
	if _, _, err := pool.Select("", nil); !errors.As(err, &throttled) || throttled.RetryAfter != throttleRest {
		t.Errorf("a resting account was offered: %v", err)
	}
	now = now.Add(throttleRest)
	if _, release, err := pool.Select("", nil); err != nil {
		t.Errorf("not offered after its rest: %v", err)
	} else {
		release()
	}
}

func TestAnAccountWithoutAllowanceIsLeftAloneUntilItsLimitStartsAnew(t *testing.T) {
	cfg := config.Default()
	pool, err := NewPool(cfg, filepath.Join(t.TempDir(), "accounts.json"), nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	pool.now = func() time.Time { return now }
	spent, err := pool.Add(AccountInput{Label: "spent", Cookie: "SAPISID=a"})
	if err != nil {
		t.Fatal(err)
	}
	pool.getByID(spent.ID).stats.usage = gemini.Usage{
		FiveHour: gemini.UsageWindow{Used: 1, ResetsAt: now.Add(time.Hour)},
		Weekly:   gemini.UsageWindow{Used: 0.5, ResetsAt: now.Add(24 * time.Hour)},
	}

	var throttled *ThrottledError
	began := time.Now()
	_, _, err = pool.Acquire(context.Background(), spent.ID, nil, pool.ThrottleDeadline())
	if !errors.As(err, &throttled) || throttled.RetryAfter != time.Hour {
		t.Errorf("a spent account was offered: %v", err)
	}
	if time.Since(began) > time.Second {
		t.Error("waited although nothing can be back in time")
	}

	free, err := pool.Add(AccountInput{Label: "free", Cookie: "SAPISID=b"})
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		acc, release, err := pool.Select(spent.ID, nil)
		if err != nil || acc.Record.ID != free.ID {
			t.Fatalf("the account with room was passed over: %v", err)
		}
		release()
	}

	now = now.Add(time.Hour)
	if acc, release, err := pool.Select(spent.ID, nil); err != nil || acc.Record.ID != spent.ID {
		t.Errorf("not offered after its limit started anew: %v", err)
	} else {
		release()
	}
}

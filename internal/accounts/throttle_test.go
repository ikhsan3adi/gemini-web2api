package accounts

import (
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

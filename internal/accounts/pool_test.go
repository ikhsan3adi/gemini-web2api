package accounts

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/config"
	"github.com/ikhsan3adi/gemini-web2api/internal/gemini"
)

func boolPtr(v bool) *bool    { return &v }
func strPtr(v string) *string { return &v }

func TestPoolStrategiesAndCooldownFailover(t *testing.T) {
	tmp := t.TempDir()
	storePath := filepath.Join(tmp, "accounts.json")

	cfg := config.Default()
	cfg.AccountStrategy = StrategyRoundRobin
	cfg.AccountCooldownSec = 60

	pool, err := NewPool(cfg, storePath, nil)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}

	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	pool.now = func() time.Time { return now }

	a1, err := pool.Add(AccountInput{
		Label:  "acct-1",
		Cookie: `[{"domain":".google.com","name":"SAPISID","value":"sap_secret_1"},{"domain":".google.com","name":"__Secure-1PSID","value":"psid_secret_1"}]`,
	})
	if err != nil {
		t.Fatalf("Add acct-1: %v", err)
	}
	a2, err := pool.Add(AccountInput{
		Label:  "acct-2",
		Cookie: "SAPISID=sap_secret_2; __Secure-1PSID=psid_secret_2",
	})
	if err != nil {
		t.Fatalf("Add acct-2: %v", err)
	}

	if !a1.HasSAPISID || !a1.Has1PSID || a1.CookieCount != 2 {
		t.Errorf("unexpected cookie metadata on acct-1: %+v", a1)
	}
	if strings.Contains(a1.CookiePreview, "sap_secret_1") || strings.Contains(a1.CookiePreview, "psid_secret_1") {
		t.Errorf("cookie preview leaked secret value: %q", a1.CookiePreview)
	}

	// Round-robin alternates between acct-1 and acct-2.
	s1, rel1, err := pool.Select("", nil)
	if err != nil {
		t.Fatalf("Select 1: %v", err)
	}
	rel1()
	s2, rel2, err := pool.Select("", nil)
	if err != nil {
		t.Fatalf("Select 2: %v", err)
	}
	rel2()
	if s1.Record.ID == s2.Record.ID {
		t.Errorf("round-robin returned same account twice: %s", s1.Record.ID)
	}

	// Rate-limiting acct-1 puts it in cooldown; Select skips it and picks acct-2.
	pool.MarkFailure(a1.ID, &gemini.UpstreamError{Status: http.StatusTooManyRequests, Kind: "http", Msg: "429"})
	s3, rel3, err := pool.Select("", nil)
	if err != nil {
		t.Fatalf("Select 3: %v", err)
	}
	rel3()
	if s3.Record.ID != a2.ID {
		t.Errorf("expected acct-2 while acct-1 is in cooldown, got %s", s3.Record.Label)
	}

	// If both are in cooldown, Select falls back to earliest expiring cooldown.
	now = now.Add(10 * time.Second)
	pool.MarkFailure(a2.ID, &gemini.UpstreamError{Status: http.StatusTooManyRequests, Kind: "http", Msg: "429"})
	s4, rel4, err := pool.Select("", nil)
	if err != nil {
		t.Fatalf("Select 4: %v", err)
	}
	rel4()
	if s4.Record.ID != a1.ID {
		t.Errorf("expected earliest-expiring cooldown acct-1, got %s", s4.Record.Label)
	}

	// Advancing past cooldown makes acct-1 healthy again.
	now = now.Add(120 * time.Second)
	if err := pool.SetStrategy(StrategyFailover); err != nil {
		t.Fatalf("SetStrategy failover: %v", err)
	}
	s5, rel5, err := pool.Select("", nil)
	if err != nil {
		t.Fatalf("Select 5: %v", err)
	}
	rel5()
	if s5.Record.ID != a1.ID {
		t.Errorf("failover strategy should pick first ready account acct-1, got %s", s5.Record.Label)
	}

	// Least-used picks account with fewer in-flight requests.
	if err := pool.SetStrategy(StrategyLeastUsed); err != nil {
		t.Fatalf("SetStrategy least_used: %v", err)
	}
	first, relFirst, err := pool.Select(a1.ID, nil)
	if err != nil {
		t.Fatalf("Select pinned a1: %v", err)
	}
	if first.Record.ID != a1.ID {
		t.Fatalf("expected pinned a1, got %s", first.Record.ID)
	}
	second, relSecond, err := pool.Select("", nil)
	if err != nil {
		t.Fatalf("Select least_used while a1 in flight: %v", err)
	}
	if second.Record.ID != a2.ID {
		t.Errorf("least_used should prefer idle acct-2 over in-flight acct-1, got %s", second.Record.Label)
	}
	relFirst()
	relSecond()
}

func TestPoolStorePersistenceAndSync(t *testing.T) {
	tmp := t.TempDir()
	storePath := filepath.Join(tmp, "sub", "accounts.json")

	cfg := config.Default()
	pool, err := NewPool(cfg, storePath, nil)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}

	v1, created, err := pool.SyncCookie(SyncInput{
		Label:       "primary",
		Cookie:      "SAPISID=sap1; __Secure-1PSID=psid1",
		AuthUserAlt: json.RawMessage(`0`),
		Proxy:       strPtr("http://127.0.0.1:8080"),
	})
	if err != nil || !created {
		t.Fatalf("SyncCookie create: created=%v err=%v", created, err)
	}
	if v1.AuthUser != "0" || v1.Proxy != "http://127.0.0.1:8080" {
		t.Errorf("unexpected synced view: %+v", v1)
	}

	// Second sync updates existing account by label instead of duplicating.
	v2, created, err := pool.SyncCookie(SyncInput{
		Label:  "PRIMARY",
		Cookie: "SAPISID=sap2; __Secure-1PSID=psid2; SID=sid2",
		Proxy:  strPtr(""),
	})
	if err != nil || created {
		t.Fatalf("SyncCookie update: created=%v err=%v", created, err)
	}
	if v2.ID != v1.ID || v2.CookieCount != 3 || v2.Proxy != "" {
		t.Errorf("unexpected updated view: %+v", v2)
	}
	// The synced cookie names no auth user, so the stored index stays as it was.
	if v2.AuthUser != v1.AuthUser {
		t.Errorf("auth_user changed on sync without one: %q -> %q", v1.AuthUser, v2.AuthUser)
	}

	// A cookie that names another Google account carries its own index.
	rotated, _, err := pool.SyncCookie(SyncInput{
		Label:  "primary",
		Cookie: `{"cookie":"SAPISID=sap3; __Secure-1PSID=psid3; SID=sid3","auth_user":"2"}`,
	})
	if err != nil {
		t.Fatalf("SyncCookie rotate: %v", err)
	}
	if rotated.AuthUser != "2" {
		t.Errorf("auth_user after cookie rotation = %q, want 2", rotated.AuthUser)
	}

	if err := pool.SetStrategy(StrategyLeastUsed); err != nil {
		t.Fatalf("SetStrategy: %v", err)
	}

	// Reload from disk and verify accounts + strategy persisted.
	reloaded, err := NewPool(cfg, storePath, nil)
	if err != nil {
		t.Fatalf("reload NewPool: %v", err)
	}
	status := reloaded.PoolStatus("test", false)
	if status.Strategy != StrategyLeastUsed || status.Counts.Total != 1 {
		t.Errorf("unexpected reloaded pool status: %+v", status)
	}

	// Update metadata only (empty cookie keeps existing cookie).
	updated, err := reloaded.Update(v1.ID, AccountPatch{
		Note:    strPtr("Pro account"),
		Enabled: boolPtr(false),
	})
	if err != nil {
		t.Fatalf("Update metadata: %v", err)
	}
	if updated.Enabled || updated.Note != "Pro account" || updated.CookieCount != 3 {
		t.Errorf("unexpected metadata update: %+v", updated)
	}

	// With all configured accounts disabled, Select returns ErrNoEnabledAccounts.
	if _, _, err := reloaded.Select("", nil); !errors.Is(err, ErrNoEnabledAccounts) {
		t.Errorf("expected ErrNoEnabledAccounts, got %v", err)
	}
}

func TestPoolImportDirectoryAndReadOnlyConfig(t *testing.T) {
	tmp := t.TempDir()
	cookieDir := filepath.Join(tmp, "cookies")
	if err := os.MkdirAll(cookieDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	_ = os.WriteFile(filepath.Join(cookieDir, "alpha.json"), []byte(`[{"domain":".google.com","name":"SAPISID","value":"a1"}]`), 0o600)
	_ = os.WriteFile(filepath.Join(cookieDir, "beta.json"), []byte(`{"cookie":"SAPISID=b1","auth_user":"2"}`), 0o600)
	_ = os.WriteFile(filepath.Join(cookieDir, "broken.json"), []byte(`[{bad json`), 0o600)

	cfg := config.Default()
	cfg.Accounts = []config.AccountConfig{
		{ID: "cfg_static", Label: "static-one", Cookie: "SAPISID=static1"},
	}
	pool, err := NewPool(cfg, filepath.Join(tmp, "accounts.json"), nil)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}

	added, skipped, err := pool.ImportPath(cookieDir, "")
	if err != nil {
		t.Fatalf("ImportPath: %v", err)
	}
	if len(added) != 2 || len(skipped) != 1 {
		t.Fatalf("expected 2 added and 1 skipped, got added=%d skipped=%v", len(added), skipped)
	}

	if err := pool.Delete("cfg_static"); !errors.Is(err, ErrReadOnly) {
		t.Errorf("expected ErrReadOnly deleting config account, got %v", err)
	}
}

func TestPoolConcurrentSelectRace(t *testing.T) {
	tmp := t.TempDir()
	pool, err := NewPool(config.Default(), filepath.Join(tmp, "accounts.json"), nil)
	if err != nil {
		t.Fatalf("NewPool: %v", err)
	}
	for i := 0; i < 3; i++ {
		_, err := pool.Add(AccountInput{
			Label:  "worker-" + string(rune('a'+i)),
			Cookie: "SAPISID=sap" + string(rune('1'+i)),
		})
		if err != nil {
			t.Fatalf("Add: %v", err)
		}
	}

	var wg sync.WaitGroup
	views := pool.List()
	targetID := views[0].ID

	// Writer goroutine continuously updates account metadata/proxy/cookies while readers select and list.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			note := "rev-" + string(rune('a'+(i%26)))
			cookie := "SAPISID=sap_rot_" + string(rune('a'+(i%26)))
			_, _ = pool.Update(targetID, AccountPatch{
				Note:   &note,
				Cookie: &cookie,
			})
		}
	}()

	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				acc, rel, err := pool.Select("", nil)
				if err != nil {
					t.Errorf("Select error: %v", err)
					return
				}
				_ = acc.Record.Label
				_ = acc.Client.CurrentBL()
				if i%7 == 0 {
					pool.MarkFailure(acc.Record.ID, &gemini.UpstreamError{Status: 500, Kind: "http", Msg: "500"})
				} else {
					pool.MarkSuccess(acc.Record.ID)
				}
				rel()
				_ = pool.List()
				_ = pool.DiscoveredModels()
			}
		}(g)
	}
	wg.Wait()
}

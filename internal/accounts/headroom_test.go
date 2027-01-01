package accounts

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/config"
	"github.com/ikhsan3adi/gemini-web2api/internal/gemini"
)

type reading struct{ fiveHour, weekly float64 }

func headroomPool(t *testing.T, now *time.Time, readings map[string]reading) (*Pool, map[string]string, map[string]int) {
	t.Helper()
	cfg := config.Default()
	cfg.AccountStrategy = StrategyMostHeadroom
	pool, err := NewPool(cfg, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	pool.now = func() time.Time { return *now }
	ids := make(map[string]string)
	for _, label := range []string{"a", "b", "c"} {
		client, tokens, err := buildRuntime(cfg, AccountRecord{Cookie: "SAPISID=x; __Secure-1PSID=" + label}, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids[label] = "acc_" + label
		pool.accounts = append(pool.accounts, &Account{
			Record: AccountRecord{ID: ids[label], Label: label, Enabled: true},
			Client: client, Tokens: tokens, stats: &accountStats{},
		})
	}
	fetches := make(chan string, 64)
	pool.fetchUsage = func(_ context.Context, acc *Account) (gemini.Usage, error) {
		fetches <- acc.Record.Label
		r, ok := readings[acc.Record.Label]
		if !ok {
			return gemini.Usage{}, errors.New("signed out")
		}
		return gemini.Usage{
			FiveHour: gemini.UsageWindow{Used: r.fiveHour, ResetsAt: now.Add(time.Hour)},
			Weekly:   gemini.UsageWindow{Used: r.weekly, ResetsAt: now.Add(72 * time.Hour)},
		}, nil
	}
	count := make(map[string]int)
	t.Cleanup(func() { close(fetches) })
	drain := func() {
		for len(fetches) > 0 {
			count[<-fetches]++
		}
	}
	pool.RefreshUsage(t.Context())
	drain()
	return pool, ids, count
}

func pick(t *testing.T, p *Pool, preferred string) string {
	t.Helper()
	acc, release, err := p.Select(preferred, nil)
	if err != nil {
		t.Fatal(err)
	}
	release()
	return acc.Record.Label
}

func TestHeadroomPicksTheAccountFurthestFromEitherLimit(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	pool, _, _ := headroomPool(t, &now, map[string]reading{"a": {0.05, 0.90}, "b": {0.60, 0.10}, "c": {0.30, 0.30}})
	if got := pick(t, pool, ""); got != "c" {
		t.Errorf("picked %s, want c: a is near its weekly limit and b near its five-hour one", got)
	}

	// Once the five-hour window has rolled over only the weekly limit counts.
	now = now.Add(2 * time.Hour)
	if got := pick(t, pool, ""); got != "b" {
		t.Errorf("after the reset picked %s, want b", got)
	}
}

func TestHeadroomSpreadsRequestsBetweenReadings(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	pool, _, _ := headroomPool(t, &now, map[string]reading{"a": {0.20, 0}, "b": {0.20, 0}, "c": {0.20, 0}})
	got := make(map[string]int)
	for range 9 {
		got[pick(t, pool, "")]++
	}
	if got["a"] != 3 || got["b"] != 3 || got["c"] != 3 {
		t.Errorf("nine requests spread as %v, want three each", got)
	}
}

func TestHeadroomSpreadsParallelWork(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	pool, ids, _ := headroomPool(t, &now, map[string]reading{"a": {0.01, 0}, "b": {0.05, 0}, "c": {1, 0}})
	got := make(map[string]int)
	for range 4 {
		acc, release, err := pool.Select("", nil)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		got[acc.Record.Label]++
	}
	if got["a"] != 2 || got["b"] != 2 {
		t.Errorf("four requests at once went to %v, want two each on a and b and none on the spent c", got)
	}
	if got := pick(t, pool, ids["b"]); got != "b" {
		t.Errorf("running requests alone moved a conversation to %s", got)
	}
}

func TestHeadroomMovesAConversationOnlyForAClearGain(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	pool, ids, _ := headroomPool(t, &now, map[string]reading{"a": {0.25, 0}, "b": {0.20, 0}, "c": {0.80, 0}})
	if got := pick(t, pool, ids["a"]); got != "a" {
		t.Errorf("conversation moved to %s for a small gain", got)
	}
	if got := pick(t, pool, ids["c"]); got != "b" {
		t.Errorf("conversation on the nearly spent account went to %s, want b", got)
	}
}

func TestHeadroomWithoutReadings(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	pool, _, _ := headroomPool(t, &now, map[string]reading{"b": {0.50, 0}})
	if got := pick(t, pool, ""); got != "b" {
		t.Errorf("picked %s, want the only account whose limits are known", got)
	}

	pool, ids, _ := headroomPool(t, &now, nil)
	got := make(map[string]int)
	for range 3 {
		got[pick(t, pool, "")]++
		now = now.Add(time.Second)
	}
	if len(got) != 3 {
		t.Errorf("no readings: requests went to %v, want every account once", got)
	}
	if got := pick(t, pool, ids["c"]); got != "c" {
		t.Errorf("no readings: conversation moved to %s", got)
	}
}

func TestRefreshUsageReadsOnlyWhatChanged(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	readings := map[string]reading{"a": {0.10, 0}, "b": {0.20, 0}, "c": {0.30, 0}}
	pool, _, first := headroomPool(t, &now, readings)
	if first["a"] != 1 || first["b"] != 1 || first["c"] != 1 {
		t.Fatalf("first pass read %v", first)
	}
	var read []string
	pool.fetchUsage = func(_ context.Context, acc *Account) (gemini.Usage, error) {
		read = append(read, acc.Record.Label)
		return gemini.Usage{FiveHour: gemini.UsageWindow{Used: 0.40}}, nil
	}
	now = now.Add(usageCheckEvery)
	pool.RefreshUsage(t.Context())
	if len(read) != 0 {
		t.Errorf("idle accounts were read again: %v", read)
	}
	pick(t, pool, "")
	pool.RefreshUsage(t.Context())
	if len(read) != 1 || read[0] != "a" {
		t.Errorf("read %v, want only the account that served a request", read)
	}
	if got := pick(t, pool, ""); got != "b" {
		t.Errorf("picked %s after a's new reading, want b", got)
	}
}

func TestAConversationStaysAwayFromAnAccountOnTrial(t *testing.T) {
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	pool, ids, _ := headroomPool(t, &now, map[string]reading{"a": {0.50, 0}, "b": {0.05, 0}})
	pool.MarkFailure(ids["b"], &gemini.UpstreamError{Kind: "bard", Msg: "BardErrorInfo [1095]"})
	now = now.Add(throttleRest)
	if got := pick(t, pool, ids["a"]); got != "a" {
		t.Errorf("a conversation moved to %s, which was throttled and has not answered since", got)
	}
	if got := pick(t, pool, ""); got != "b" {
		t.Errorf("a new conversation went to %s, so nothing finds out that b answers again", got)
	}
	for range throttleAnswers {
		pool.MarkSuccess(ids["b"])
	}
	if got := pick(t, pool, ids["a"]); got != "b" {
		t.Errorf("a conversation stayed with %s though b answers again and has more room", got)
	}
}

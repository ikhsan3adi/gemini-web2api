package accounts

import (
	"context"
	"sync"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/gemini"
)

const (
	usageCheckEvery = 2 * time.Minute
	usageIdleMaxAge = 30 * time.Minute

	// Requests started since the last reading are not in it yet, so each counts as this share of a limit.
	pendingRequestLoad = 0.01

	// Work running in parallel is spread over the accounts unless one of them has this much more room per request.
	inFlightLoad = 0.10

	// Moving a conversation resends its whole history, so it moves only for a clear gain.
	conversationMoveGap = 0.10
)

// load is how close the account is to the nearer of its two limits; 1 means one of them is reached.
// known is false until the usage page has been read once.
func (acc *Account) load(now time.Time) (load float64, known bool) {
	st := acc.stats
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.usageAt.IsZero() {
		return 0, false
	}
	for _, w := range []gemini.UsageWindow{st.usage.FiveHour, st.usage.Weekly} {
		if w.ResetsAt.IsZero() || now.Before(w.ResetsAt) {
			load = max(load, w.Used)
		}
	}
	return load + pendingRequestLoad*float64(max(0, st.requests-st.usageRequests)), true
}

// pickMostHeadroom prefers accounts whose usage is known and falls back to the least used one when none is.
// spread also counts the requests each account is running.
func pickMostHeadroom(candidates []*Account, now time.Time, spread bool) *Account {
	var best *Account
	var bestLoad float64
	for _, c := range candidates {
		load, known := c.load(now)
		if !known {
			continue
		}
		if spread {
			c.stats.mu.Lock()
			load += inFlightLoad * float64(c.stats.inFlight)
			c.stats.mu.Unlock()
		}
		if best == nil || load < bestLoad {
			best, bestLoad = c, load
		}
	}
	if best == nil {
		return pickLeastUsed(candidates)
	}
	return best
}

// shouldMove reports whether a conversation should leave its account for one with clearly more room. An account
// that was throttled and has not answered enough since gets none: it may reject the request, and the whole history
// would be sent for nothing.
func shouldMove(current, best *Account, now time.Time) bool {
	best.stats.mu.Lock()
	onTrial := best.stats.throttled > 0
	best.stats.mu.Unlock()
	if onTrial {
		return false
	}
	currentLoad, known := current.load(now)
	if !known {
		return false
	}
	bestLoad, known := best.load(now)
	return known && currentLoad-bestLoad >= conversationMoveGap
}

// RefreshUsage reads the limits of accounts used since their last reading and of those not read for a while.
func (p *Pool) RefreshUsage(ctx context.Context) {
	p.mu.RLock()
	strategy := p.strategy
	list := make([]*Account, len(p.accounts))
	copy(list, p.accounts)
	p.mu.RUnlock()
	if strategy != StrategyMostHeadroom {
		return
	}

	now := p.now()
	var wg sync.WaitGroup
	for _, acc := range list {
		if !acc.Record.Enabled {
			continue
		}
		st := acc.stats
		st.mu.Lock()
		due := st.usageTriedAt.IsZero() || st.requests != st.usageTriedRequests || now.Sub(st.usageTriedAt) >= usageIdleMaxAge ||
			now.Before(acc.spentUntil())
		counted := st.requests - int64(st.inFlight)
		if due {
			st.usageTriedAt, st.usageTriedRequests = now, st.requests
		}
		st.mu.Unlock()
		if !due {
			continue
		}
		wg.Go(func() {
			usage, err := p.fetchUsage(ctx, acc)
			if err != nil {
				p.logf("[%s] usage check failed (keeping the last reading): %v", acc.Record.Label, err)
				return
			}
			st.mu.Lock()
			st.usage, st.usageAt, st.usageRequests = usage, now, counted
			st.mu.Unlock()
		})
	}
	wg.Wait()
}

// WatchUsage keeps the readings fresh until ctx is done.
func (p *Pool) WatchUsage(ctx context.Context) {
	ticker := time.NewTicker(usageCheckEvery)
	defer ticker.Stop()
	for {
		p.RefreshUsage(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

package accounts

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/gemini"
)

// Google throttles a heavily used account as a whole: once its allowance is spent, every model is rejected with
// 1095 (RESOURCE_EXHAUSTED) until a little of it is back. That took three to four minutes per request on accounts
// near their limits, however often they were asked, so asking twice a minute finds it soon enough.
const throttleRest = 30 * time.Second

// One answer usually spends all that came back, so it takes a second one to send requests side by side again.
const throttleAnswers = 2

// ThrottledError means every usable account is resting. RetryAfter is when the first of them may be asked again.
type ThrottledError struct{ RetryAfter time.Duration }

func (e *ThrottledError) Error() string {
	return fmt.Sprintf("every account is throttled by Gemini; retry in %d seconds", e.RetryAfterSec())
}

func (e *ThrottledError) RetryAfterSec() int {
	return max(1, int(math.Ceil(e.RetryAfter.Seconds())))
}

// IsThrottled reports whether a request failed only because upstream throttles the accounts.
func IsThrottled(err error) bool {
	var resting *ThrottledError
	if errors.As(err, &resting) {
		return true
	}
	var ue *gemini.UpstreamError
	return errors.As(err, &ue) && ue.Kind == "bard" && strings.Contains(ue.Msg, "BardErrorInfo [1095]")
}

// spentUntil is when the last used up limit of the account starts anew. Until then every request is rejected, so
// asking would only take the time of those who wait. Call it with the stats locked.
func (acc *Account) spentUntil() time.Time {
	var until time.Time
	for _, w := range []gemini.UsageWindow{acc.stats.usage.FiveHour, acc.stats.usage.Weekly} {
		if w.Used >= 1 && w.ResetsAt.After(until) {
			until = w.ResetsAt
		}
	}
	return until
}

// restLeft is how long a throttled account is not asked, or 0. While one request finds out whether it answers,
// the others keep waiting.
func (acc *Account) restLeft(now time.Time) time.Duration {
	acc.stats.mu.Lock()
	defer acc.stats.mu.Unlock()
	if spent := acc.spentUntil(); now.Before(spent) {
		return spent.Sub(now)
	}
	switch {
	case acc.stats.throttled == 0:
		return 0
	case acc.stats.inFlight > 0:
		return throttleRest
	default:
		return max(0, acc.stats.cooldownUntil.Sub(now))
	}
}

// changed is closed when an account may have become usable: it finished a request, was added or was changed.
func (p *Pool) changed() <-chan struct{} {
	p.changeMu.Lock()
	defer p.changeMu.Unlock()
	if p.change == nil {
		p.change = make(chan struct{})
	}
	return p.change
}

func (p *Pool) announce() {
	p.changeMu.Lock()
	defer p.changeMu.Unlock()
	if p.change != nil {
		close(p.change)
		p.change = nil
	}
}

// ThrottleDeadline is until when a request arriving now waits for a throttled account.
func (p *Pool) ThrottleDeadline() time.Time {
	return p.now().Add(time.Duration(p.cfg.ThrottleWaitSec) * time.Second)
}

// Acquire is Select that waits, up to the deadline, while every account it may use is throttled. Where none of them
// can be back in time it returns at once, so the client can turn to another provider.
func (p *Pool) Acquire(ctx context.Context, preferredID string, exclude map[string]bool, deadline time.Time) (*Account, func(), error) {
	for {
		changed := p.changed()
		acc, release, err := p.Select(preferredID, exclude)
		var throttled *ThrottledError
		left := deadline.Sub(p.now())
		if !errors.As(err, &throttled) || left <= 0 || throttled.RetryAfter > time.Duration(p.cfg.ThrottleWaitSec)*time.Second {
			return acc, release, err
		}
		timer := time.NewTimer(min(throttled.RetryAfter, left))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, func() {}, ctx.Err()
		case <-changed:
			timer.Stop()
		case <-timer.C:
		}
	}
}

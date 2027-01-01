package server

import (
	"context"
	"net/http"
	"sync"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/models"
)

// A reply that may hold tool calls is buffered whole, which can take minutes. Clients give up on a stream that
// stays silent that long, so it is opened and kept moving while an account works on the reply.
const keepAliveEvery = 10 * time.Second

type keepAliveKey struct{}

// keepAlive calls beat from its own goroutine. It stays silent until an account has worked on the request for one
// interval: before that the request can still be refused with a proper status.
type keepAlive struct {
	mu      sync.Mutex
	working bool
	since   time.Time
	opened  bool
	done    chan struct{}
	ended   chan struct{}
}

func startKeepAlive(every time.Duration, open func() bool, beat func()) *keepAlive {
	k := &keepAlive{done: make(chan struct{}), ended: make(chan struct{})}
	go func() {
		defer close(k.ended)
		tick := time.NewTicker(every / 10)
		defer tick.Stop()
		for {
			select {
			case <-k.done:
				return
			case now := <-tick.C:
				k.mu.Lock()
				due := (k.working || k.opened) && now.Sub(k.since) >= every
				if due {
					k.since = now
				}
				opened := k.opened
				k.opened = opened || due
				k.mu.Unlock()
				if !due {
					continue
				}
				if !opened && !open() {
					return
				}
				beat()
			}
		}
	}()
	return k
}

func (k *keepAlive) setWorking(working bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if working && !k.opened {
		k.since = time.Now()
	}
	k.working = working
}

// stop ends the beats, waits for the last one and reports whether the stream is open.
func (k *keepAlive) stop() bool {
	close(k.done)
	<-k.ended
	return k.opened
}

// accountWorks tells the keep-alive of the request, if it has one, that an account works on it or stopped.
func accountWorks(ctx context.Context, working bool) {
	if k, ok := ctx.Value(keepAliveKey{}).(*keepAlive); ok {
		k.setWorking(working)
	}
}

// headerStore takes the headers set during a generation, as the stream may be written to at the same time.
type headerStore struct {
	http.ResponseWriter
	header http.Header
}

func (h *headerStore) Header() http.Header { return h.header }

// generateKeepingAlive is generateWithSession for a streaming client. opened reports that the stream was opened
// with open, after which errors can only be told inside it.
func (a *App) generateKeepingAlive(
	w http.ResponseWriter,
	r *http.Request,
	resolved models.Resolved,
	chatReq models.OpenAIChatRequest,
	open func() bool,
	beat func(),
) (text string, plan *SessionPlan, opened bool, err error) {
	every := a.keepAliveEvery
	if every <= 0 {
		every = keepAliveEvery
	}
	k := startKeepAlive(every, open, beat)
	headers := &headerStore{ResponseWriter: w, header: http.Header{}}
	text, plan, err = a.generateWithSession(headers, r.WithContext(context.WithValue(r.Context(), keepAliveKey{}, k)), resolved, chatReq)
	opened = k.stop()
	if !opened {
		for name, values := range headers.header {
			w.Header()[name] = values
		}
	}
	return text, plan, opened, err
}

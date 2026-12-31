package server

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/accounts"
	"github.com/ikhsan3adi/gemini-web2api/internal/config"
)

// throttledGoogle answers an account once per refill, as Google does with a heavily used one.
type throttledGoogle struct {
	sessionMockRequester
	refill   time.Duration
	mu       sync.Mutex
	answered time.Time
	rejected []time.Time
}

func (g *throttledGoogle) Do(req *http.Request) (*http.Response, error) {
	if !strings.Contains(req.URL.Path, "StreamGenerate") {
		return g.sessionMockRequester.Do(req)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.answered.IsZero() && time.Since(g.answered) < g.refill {
		g.rejected = append(g.rejected, time.Now())
		reject := sessionMockRequester{rejectCode: 1095}
		return reject.Do(req)
	}
	g.answered = time.Now()
	return g.sessionMockRequester.Do(req)
}

// spared fails when a rejected account was asked again right away.
func (g *throttledGoogle) spared(t *testing.T) {
	t.Helper()
	for i := 1; i < len(g.rejected); i++ {
		if gap := g.rejected[i].Sub(g.rejected[i-1]); gap < 30*time.Second {
			t.Errorf("asked again %v after a rejection", gap)
		}
	}
}
func throttledApp(t *testing.T, waitSec int, refills ...time.Duration) (*App, []*throttledGoogle) {
	t.Helper()
	cfg := config.Default()
	cfg.RetryAttempts = 1
	cfg.ThrottleWaitSec = waitSec
	cfg.AccountsFile = filepath.Join(t.TempDir(), "accounts.json")
	cfg.APIKeys = []string{"sk"}
	app := New(cfg, "test")
	var googles []*throttledGoogle
	for i, refill := range refills {
		view, err := app.Pool.Add(accounts.AccountInput{Label: strconv.Itoa(i), Cookie: "SAPISID=" + strconv.Itoa(i)})
		if err != nil {
			t.Fatal(err)
		}
		acc, _ := app.Pool.FindByIDOrLabel(view.ID)
		g := &throttledGoogle{refill: refill}
		acc.Client.HTTP = g
		googles = append(googles, g)
	}
	return app, googles
}

func ask(app *App, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

const askOnce = `{"model":"gemini-4-neon","messages":[{"role":"user","content":"Hello"}]}`

func TestRequestsWaitForAThrottledAccountInsteadOfFailing(t *testing.T) {
	for name, call := range map[string][2]string{
		"chat":          {"/v1/chat/completions", askOnce},
		"chat stream":   {"/v1/chat/completions", strings.Replace(askOnce, `{`, `{"stream":true,`, 1)},
		"google":        {"/v1beta/models/gemini-4-neon:generateContent", `{"contents":[{"role":"user","parts":[{"text":"Hello"}]}]}`},
		"google stream": {"/v1beta/models/gemini-4-neon:streamGenerateContent", `{"contents":[{"role":"user","parts":[{"text":"Hello"}]}]}`},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				app, googles := throttledApp(t, 300, 200*time.Second, 200*time.Second)
				for i := range 8 {
					if rec := ask(app, call[0], call[1]); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Reply #") {
						t.Fatalf("request %d: %d %s", i+1, rec.Code, rec.Body.String())
					}
				}
				for _, g := range googles {
					g.spared(t)
				}
			})
		})
	}
}

func TestConcurrentRequestsTakeTurnsOnAThrottledAccount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app, googles := throttledApp(t, 1200, 200*time.Second)
		ask(app, "/v1/chat/completions", askOnce)
		ask(app, "/v1/chat/completions", askOnce)
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Go(func() {
				// One conversation is answered in order anyway, so these are different ones.
				if rec := ask(app, "/v1/chat/completions", strings.Replace(askOnce, "Hello", "Hello "+strconv.Itoa(i), 1)); rec.Code != http.StatusOK {
					t.Errorf("%d %s", rec.Code, rec.Body.String())
				}
			})
		}
		wg.Wait()
		googles[0].spared(t)
	})
}

func TestAWaitingRequestUsesAnAccountEnabledMeanwhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app, _ := throttledApp(t, 300, time.Hour)
		off, on := false, true
		view, err := app.Pool.Add(accounts.AccountInput{Label: "spare", Cookie: "SAPISID=spare", Enabled: &off})
		if err != nil {
			t.Fatal(err)
		}
		acc, _ := app.Pool.FindByIDOrLabel(view.ID)
		acc.Client.HTTP = &sessionMockRequester{}
		ask(app, "/v1/chat/completions", askOnce)
		start := time.Now()
		time.AfterFunc(5*time.Second, func() {
			if _, err := app.Pool.Update(view.ID, accounts.AccountPatch{Enabled: &on}); err != nil {
				t.Error(err)
			}
		})
		rec := ask(app, "/v1/chat/completions", askOnce)
		if took := time.Since(start); rec.Code != http.StatusOK || took != 5*time.Second {
			t.Errorf("answered %d after %v: %s", rec.Code, took, rec.Body.String())
		}
	})
}

func TestAThrottleBeyondTheWaitIsAnsweredWith429(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		app, googles := throttledApp(t, 0, time.Hour)
		ask(app, "/v1/chat/completions", askOnce)
		for _, path := range []string{"/v1/chat/completions", "/v1/messages"} {
			rec := ask(app, path, strings.Replace(askOnce, `{`, `{"max_tokens":10,`, 1))
			seconds, err := strconv.Atoi(rec.Header().Get("Retry-After"))
			if rec.Code != http.StatusTooManyRequests || err != nil || seconds < 1 {
				t.Errorf("%s: %d, Retry-After %q: %s", path, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
		}
		googles[0].spared(t)
	})
}

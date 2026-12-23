package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ikhsan3adi/gemini-web2api/internal/accounts"
	"github.com/ikhsan3adi/gemini-web2api/internal/config"
)

func TestAdminDisabledByDefault(t *testing.T) {
	cfg := config.Default()
	app := New(cfg, "test")
	handler := app.Handler()

	for _, path := range []string{"/admin", "/admin/api/pool", "/admin/api/accounts"} {
		req := httptest.NewRequest("GET", path, nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Errorf("GET %s expected 404 when admin disabled, got %d", path, rec.Code)
		}
	}
}

func TestAdminLoopbackOnlyWithoutToken(t *testing.T) {
	cfg := config.Default()
	cfg.AdminEnabled = true
	cfg.AccountsFile = filepath.Join(t.TempDir(), "accounts.json")
	app := New(cfg, "test")
	handler := app.Handler()

	// Loopback allowed
	reqLocal := httptest.NewRequest("GET", "/admin/api/pool", nil)
	reqLocal.RemoteAddr = "127.0.0.1:54321"
	recLocal := httptest.NewRecorder()
	handler.ServeHTTP(recLocal, reqLocal)
	if recLocal.Code != http.StatusOK {
		t.Fatalf("loopback expected 200, got %d: %s", recLocal.Code, recLocal.Body.String())
	}

	// Non-loopback rejected with 403
	reqRemote := httptest.NewRequest("GET", "/admin/api/pool", nil)
	reqRemote.RemoteAddr = "203.0.113.10:54321"
	recRemote := httptest.NewRecorder()
	handler.ServeHTTP(recRemote, reqRemote)
	if recRemote.Code != http.StatusForbidden {
		t.Fatalf("non-loopback expected 403, got %d", recRemote.Code)
	}

	reqPageRemote := httptest.NewRequest("GET", "/admin", nil)
	reqPageRemote.RemoteAddr = "203.0.113.10:54321"
	recPageRemote := httptest.NewRecorder()
	handler.ServeHTTP(recPageRemote, reqPageRemote)
	if recPageRemote.Code != http.StatusForbidden {
		t.Fatalf("non-loopback /admin expected 403, got %d", recPageRemote.Code)
	}

	// Wildcard CORS must NOT be emitted for /admin/api/* preflight.
	reqOpt := httptest.NewRequest("OPTIONS", "/admin/api/accounts", nil)
	reqOpt.RemoteAddr = "127.0.0.1:54321"
	reqOpt.Header.Set("Origin", "https://evil.example")
	recOpt := httptest.NewRecorder()
	handler.ServeHTTP(recOpt, reqOpt)
	if got := recOpt.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("admin preflight must not emit Access-Control-Allow-Origin, got %q", got)
	}

	// Cross-origin request from loopback browser is blocked in loopback-only mode.
	reqCross := httptest.NewRequest("POST", "/admin/api/accounts", strings.NewReader(`{"label":"x","cookie":"SAPISID=1"}`))
	reqCross.RemoteAddr = "127.0.0.1:54321"
	reqCross.Host = "127.0.0.1:8081"
	reqCross.Header.Set("Origin", "https://evil.example")
	recCross := httptest.NewRecorder()
	handler.ServeHTTP(recCross, reqCross)
	if recCross.Code != http.StatusForbidden {
		t.Fatalf("cross-origin loopback POST expected 403, got %d: %s", recCross.Code, recCross.Body.String())
	}

	// Same-origin request from loopback browser succeeds.
	reqSame := httptest.NewRequest("POST", "/admin/api/accounts", strings.NewReader(`{"label":"same-orig","cookie":"SAPISID=1"}`))
	reqSame.RemoteAddr = "127.0.0.1:54321"
	reqSame.Host = "127.0.0.1:8081"
	reqSame.Header.Set("Origin", "http://127.0.0.1:8081")
	reqSame.Header.Set("Sec-Fetch-Site", "same-origin")
	recSame := httptest.NewRecorder()
	handler.ServeHTTP(recSame, reqSame)
	if recSame.Code != http.StatusCreated {
		t.Fatalf("same-origin loopback POST expected 201, got %d: %s", recSame.Code, recSame.Body.String())
	}
}

func TestAdminTokenAuthAndCRUD(t *testing.T) {
	cfg := config.Default()
	cfg.AdminToken = "super-admin-secret"
	cfg.AccountsFile = filepath.Join(t.TempDir(), "accounts.json")
	app := New(cfg, "1.6.0-test")
	handler := app.Handler()

	// /admin HTML shell is served without exposing secrets
	reqPage := httptest.NewRequest("GET", "/admin", nil)
	reqPage.RemoteAddr = "203.0.113.10:54321"
	recPage := httptest.NewRecorder()
	handler.ServeHTTP(recPage, reqPage)
	if recPage.Code != http.StatusOK || !strings.Contains(recPage.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("GET /admin failed: %d ct=%s", recPage.Code, recPage.Header().Get("Content-Type"))
	}
	if strings.Contains(recPage.Body.String(), "super-admin-secret") {
		t.Fatal("/admin leaked admin token")
	}

	// API rejects missing or wrong token
	reqNoAuth := httptest.NewRequest("GET", "/admin/api/pool", nil)
	recNoAuth := httptest.NewRecorder()
	handler.ServeHTTP(recNoAuth, reqNoAuth)
	if recNoAuth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", recNoAuth.Code)
	}

	// Create account with X-Admin-Token
	secretCookieVal := "VERY_SECRET_SAPISID_VALUE_999"
	createBody := `{"label":"work-pro","cookie":"SAPISID=` + secretCookieVal + `; __Secure-1PSID=PSID_VAL","auth_user":"1","note":"main"}`
	reqCreate := httptest.NewRequest("POST", "/admin/api/accounts", strings.NewReader(createBody))
	reqCreate.Header.Set("X-Admin-Token", "super-admin-secret")
	recCreate := httptest.NewRecorder()
	handler.ServeHTTP(recCreate, reqCreate)
	if recCreate.Code != http.StatusCreated {
		t.Fatalf("POST /admin/api/accounts expected 201, got %d: %s", recCreate.Code, recCreate.Body.String())
	}

	var createResp struct {
		Account accounts.AccountView `json:"account"`
	}
	if err := json.Unmarshal(recCreate.Body.Bytes(), &createResp); err != nil {
		t.Fatalf("unmarshal create: %v", err)
	}
	accID := createResp.Account.ID
	if accID == "" || createResp.Account.Label != "work-pro" || !createResp.Account.HasSAPISID {
		t.Fatalf("unexpected created account: %+v", createResp.Account)
	}

	// List accounts with Bearer token and verify raw cookie never appears in response
	reqList := httptest.NewRequest("GET", "/admin/api/accounts", nil)
	reqList.Header.Set("Authorization", "Bearer super-admin-secret")
	recList := httptest.NewRecorder()
	handler.ServeHTTP(recList, reqList)
	if recList.Code != http.StatusOK {
		t.Fatalf("GET /admin/api/accounts expected 200, got %d", recList.Code)
	}
	if strings.Contains(recList.Body.String(), secretCookieVal) {
		t.Fatal("GET /admin/api/accounts leaked raw cookie value")
	}

	// Sync cookie updates existing label
	reqSync := httptest.NewRequest("POST", "/admin/api/cookies/sync", strings.NewReader(`{"label":"work-pro","cookie":"SAPISID=NEW_SAP; __Secure-1PSID=NEW_PSID","authuser":0}`))
	reqSync.Header.Set("Authorization", "Bearer super-admin-secret")
	recSync := httptest.NewRecorder()
	handler.ServeHTTP(recSync, reqSync)
	if recSync.Code != http.StatusOK {
		t.Fatalf("POST /admin/api/cookies/sync expected 200, got %d: %s", recSync.Code, recSync.Body.String())
	}

	// Switch strategy
	reqStrat := httptest.NewRequest("PUT", "/admin/api/pool", strings.NewReader(`{"strategy":"failover"}`))
	reqStrat.Header.Set("Authorization", "Bearer super-admin-secret")
	recStrat := httptest.NewRecorder()
	handler.ServeHTTP(recStrat, reqStrat)
	if recStrat.Code != http.StatusOK || !strings.Contains(recStrat.Body.String(), `"strategy":"failover"`) {
		t.Fatalf("PUT /admin/api/pool failed: %d %s", recStrat.Code, recStrat.Body.String())
	}

	// Delete account
	reqDel := httptest.NewRequest("DELETE", "/admin/api/accounts/"+accID, nil)
	reqDel.Header.Set("Authorization", "Bearer super-admin-secret")
	recDel := httptest.NewRecorder()
	handler.ServeHTTP(recDel, reqDel)
	if recDel.Code != http.StatusOK {
		t.Fatalf("DELETE expected 200, got %d: %s", recDel.Code, recDel.Body.String())
	}
}

func TestMultiAccountFailoverAndSessionAffinity(t *testing.T) {
	cfg := config.Default()
	cfg.RetryAttempts = 1
	cfg.AccountStrategy = accounts.StrategyFailover
	cfg.AccountsFile = filepath.Join(t.TempDir(), "accounts.json")
	cfg.APIKeys = []string{"sk-multi"}

	app := New(cfg, "test")
	v1, err := app.Pool.Add(accounts.AccountInput{Label: "acct-a", Cookie: "SAPISID=sapA"})
	if err != nil {
		t.Fatalf("Add acct-a: %v", err)
	}
	v2, err := app.Pool.Add(accounts.AccountInput{Label: "acct-b", Cookie: "SAPISID=sapB"})
	if err != nil {
		t.Fatalf("Add acct-b: %v", err)
	}

	accA, _ := app.Pool.FindByIDOrLabel(v1.ID)
	accB, _ := app.Pool.FindByIDOrLabel(v2.ID)

	mockA := &sessionMockRequester{nextCIDPrefix: "c_acctA"}
	mockB := &sessionMockRequester{nextCIDPrefix: "c_acctB"}
	accA.Client.HTTP = mockA
	accB.Client.HTTP = mockB

	handler := app.Handler()

	// 1. Account A gets 429 -> request automatically fails over to Account B and succeeds.
	mockA.failNextWith = http.StatusTooManyRequests
	req1 := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{
		"model":"gemini-3.8-flash",
		"messages":[{"role":"user","content":"Hello multi"}]
	}`))
	req1.Header.Set("Authorization", "Bearer sk-multi")
	req1.Header.Set("X-Session-Id", "sess-failover-1")
	rec1 := httptest.NewRecorder()
	handler.ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("Turn 1 expected 200 after failover, got %d: %s", rec1.Code, rec1.Body.String())
	}
	cid1 := rec1.Header().Get("X-Gemini-Session-Id")
	if !strings.HasPrefix(cid1, "c_acctB") {
		t.Fatalf("expected Account B session CID, got %q", cid1)
	}
	if len(mockA.calls) != 1 || len(mockB.calls) != 1 {
		t.Fatalf("expected 1 call on A (429) and 1 on B (ok), got A=%d B=%d", len(mockA.calls), len(mockB.calls))
	}

	// 2. Reset Account A cooldown. Turn 2 of the same session should STILL stick to Account B (session affinity) even though strategy is failover!
	if _, err := app.Pool.Reset(v1.ID); err != nil {
		t.Fatalf("Reset acct-a: %v", err)
	}
	req2 := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{
		"model":"gemini-3.8-flash",
		"messages":[{"role":"user","content":"Follow up on B"}]
	}`))
	req2.Header.Set("Authorization", "Bearer sk-multi")
	req2.Header.Set("X-Session-Id", "sess-failover-1")
	rec2 := httptest.NewRecorder()
	handler.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("Turn 2 expected 200, got %d: %s", rec2.Code, rec2.Body.String())
	}
	if len(mockB.calls) != 2 || mockB.calls[1].cid != cid1 {
		t.Fatalf("expected Turn 2 to continue on Account B with cid=%q, got B calls=%+v", cid1, mockB.calls)
	}

	// 3. Disable Account B -> Turn 3 automatically rolls over to Account A with fresh empty CID!
	disabled := false
	if _, err := app.Pool.Update(v2.ID, accounts.AccountPatch{Enabled: &disabled}); err != nil {
		t.Fatalf("Disable acct-b: %v", err)
	}
	req3 := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{
		"model":"gemini-3.8-flash",
		"messages":[{"role":"user","content":"Continue after B disabled"}]
	}`))
	req3.Header.Set("Authorization", "Bearer sk-multi")
	req3.Header.Set("X-Session-Id", "sess-failover-1")
	rec3 := httptest.NewRecorder()
	handler.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK {
		t.Fatalf("Turn 3 expected 200 after rollover to A, got %d: %s", rec3.Code, rec3.Body.String())
	}
	if rec3.Header().Get("X-Gemini-Session-Rollover") != "true" {
		t.Errorf("expected X-Gemini-Session-Rollover=true when account switched")
	}
	if len(mockA.calls) != 2 || mockA.calls[1].cid != "" {
		t.Errorf("expected Account A rollover call with empty CID, got %+v", mockA.calls)
	}
}

func TestRejectedRequestGoesToEveryOtherAccount(t *testing.T) {
	for _, stream := range []string{"false", "true"} {
		t.Run("stream="+stream, func(t *testing.T) {
			cfg := config.Default()
			cfg.RetryAttempts = 1
			cfg.AccountStrategy = accounts.StrategyFailover
			cfg.AccountsFile = filepath.Join(t.TempDir(), "accounts.json")
			cfg.APIKeys = []string{"sk-multi"}
			app := New(cfg, "test")

			var mocks []*sessionMockRequester
			for _, label := range []string{"a", "b", "c", "d", "e"} {
				view, err := app.Pool.Add(accounts.AccountInput{Label: label, Cookie: "SAPISID=" + label})
				if err != nil {
					t.Fatal(err)
				}
				mock := &sessionMockRequester{rejectCode: 1095}
				acc, _ := app.Pool.FindByIDOrLabel(view.ID)
				acc.Client.HTTP = mock
				mocks = append(mocks, mock)
			}
			mocks[4].rejectCode = 0

			for turn := 1; turn <= 2; turn++ {
				req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(
					`{"model":"gemini-4-neon","stream":`+stream+`,"messages":[{"role":"user","content":"Hello"}]}`))
				req.Header.Set("Authorization", "Bearer sk-multi")
				rec := httptest.NewRecorder()
				app.Handler().ServeHTTP(rec, req)
				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Reply #") {
					t.Fatalf("turn %d: expected the fifth account's answer, got %d: %s", turn, rec.Code, rec.Body.String())
				}
			}
			for i, mock := range mocks[:4] {
				if len(mock.calls) != 1 {
					t.Errorf("rejecting account %d was called %d times; it should rest after the first rejection", i+1, len(mock.calls))
				}
			}
		})
	}
}

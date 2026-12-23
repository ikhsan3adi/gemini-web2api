package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/ikhsan3adi/gemini-web2api/internal/accounts"
	"github.com/ikhsan3adi/gemini-web2api/internal/server/adminui"
)

func (a *App) registerAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /admin", a.withAdminPageGuard(a.handleAdminPage))
	mux.HandleFunc("GET /admin/", a.withAdminPageGuard(a.handleAdminPage))

	mux.HandleFunc("GET /admin/api/pool", a.withAdminAPIAuth(a.handleAdminPoolGet))
	mux.HandleFunc("PUT /admin/api/pool", a.withAdminAPIAuth(a.handleAdminPoolPut))

	mux.HandleFunc("GET /admin/api/accounts", a.withAdminAPIAuth(a.handleAdminAccountsList))
	mux.HandleFunc("POST /admin/api/accounts", a.withAdminAPIAuth(a.handleAdminAccountsCreate))
	mux.HandleFunc("PUT /admin/api/accounts/{id}", a.withAdminAPIAuth(a.handleAdminAccountsUpdate))
	mux.HandleFunc("PATCH /admin/api/accounts/{id}", a.withAdminAPIAuth(a.handleAdminAccountsUpdate))
	mux.HandleFunc("DELETE /admin/api/accounts/{id}", a.withAdminAPIAuth(a.handleAdminAccountsDelete))
	mux.HandleFunc("POST /admin/api/accounts/{id}/test", a.withAdminAPIAuth(a.handleAdminAccountsTest))
	mux.HandleFunc("POST /admin/api/accounts/{id}/reset", a.withAdminAPIAuth(a.handleAdminAccountsReset))
	mux.HandleFunc("POST /admin/api/cookies/sync", a.withAdminAPIAuth(a.handleAdminCookiesSync))
}

func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func authorizeAdminToken(r *http.Request, token string) bool {
	if token == "" {
		return false
	}
	if auth := r.Header.Get("Authorization"); strings.HasPrefix(auth, "Bearer ") {
		got := auth[7:]
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) == 1 {
			return true
		}
	}
	if hdr := r.Header.Get("X-Admin-Token"); hdr != "" {
		if subtle.ConstantTimeCompare([]byte(hdr), []byte(token)) == 1 {
			return true
		}
	}
	return false
}

func (a *App) withAdminPageGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.Cfg.AdminToken == "" && !isLoopbackRemote(r.RemoteAddr) {
			writeJSON(w, http.StatusForbidden, map[string]any{
				"error": map[string]any{
					"message": "admin requires admin_token for non-loopback access",
				},
			})
			return
		}
		next(w, r)
	}
}

func isSameOriginRequest(r *http.Request) bool {
	if site := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); site != "" {
		if site != "same-origin" && site != "none" {
			return false
		}
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

func (a *App) withAdminAPIAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.Cfg.AdminToken != "" {
			if !authorizeAdminToken(r, a.Cfg.AdminToken) {
				writeJSON(w, http.StatusUnauthorized, map[string]any{
					"error": map[string]any{
						"message": "invalid admin token",
					},
				})
				return
			}
		} else {
			if !isLoopbackRemote(r.RemoteAddr) {
				writeJSON(w, http.StatusForbidden, map[string]any{
					"error": map[string]any{
						"message": "admin requires admin_token for non-loopback access",
					},
				})
				return
			}
			if !isSameOriginRequest(r) {
				writeJSON(w, http.StatusForbidden, map[string]any{
					"error": map[string]any{
						"message": "cross-origin admin request blocked; configure admin_token",
					},
				})
				return
			}
		}

		if a.Pool == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": map[string]any{
					"message": "account pool is not initialized",
				},
			})
			return
		}
		next(w, r)
	}
}

func (a *App) handleAdminPage(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/admin" && r.URL.Path != "/admin/" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"message": "not found"}})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(adminui.IndexHTML)
}

func writeAdminPoolError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, accounts.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, accounts.ErrReadOnly), errors.Is(err, accounts.ErrDuplicate):
		status = http.StatusConflict
	}
	writeJSON(w, status, map[string]any{
		"error": map[string]any{
			"message": err.Error(),
		},
	})
}

func decodeAdminBody(r *http.Request, dst any) error {
	raw, err := io.ReadAll(r.Body)
	if err != nil || len(raw) == 0 {
		return errors.New("invalid JSON")
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return errors.New("invalid JSON")
	}
	return nil
}

func (a *App) handleAdminPoolGet(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.Pool.PoolStatus(a.Version, a.Cfg.AdminToken != ""))
}

func (a *App) handleAdminPoolPut(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Strategy string `json:"strategy"`
	}
	if err := decodeAdminBody(r, &body); err != nil {
		writeAdminPoolError(w, err)
		return
	}
	if err := a.Pool.SetStrategy(body.Strategy); err != nil {
		writeAdminPoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, a.Pool.PoolStatus(a.Version, a.Cfg.AdminToken != ""))
}

func (a *App) handleAdminAccountsList(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"accounts": a.Pool.List(),
	})
}

func (a *App) handleAdminAccountsCreate(w http.ResponseWriter, r *http.Request) {
	var in accounts.AccountInput
	if err := decodeAdminBody(r, &in); err != nil {
		writeAdminPoolError(w, err)
		return
	}
	view, err := a.Pool.Add(in)
	if err != nil {
		writeAdminPoolError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"account": view,
	})
}

func (a *App) handleAdminAccountsUpdate(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var patch accounts.AccountPatch
	if err := decodeAdminBody(r, &patch); err != nil {
		writeAdminPoolError(w, err)
		return
	}
	view, err := a.Pool.Update(id, patch)
	if err != nil {
		writeAdminPoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account": view,
	})
}

func (a *App) handleAdminAccountsDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := a.Pool.Delete(id); err != nil {
		writeAdminPoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      id,
	})
}

func (a *App) handleAdminAccountsTest(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	res, err := a.Pool.TestContext(r.Context(), id)
	if err != nil {
		writeAdminPoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *App) handleAdminAccountsReset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	view, err := a.Pool.Reset(id)
	if err != nil {
		writeAdminPoolError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"account": view,
	})
}

func (a *App) handleAdminCookiesSync(w http.ResponseWriter, r *http.Request) {
	var in accounts.SyncInput
	if err := decodeAdminBody(r, &in); err != nil {
		writeAdminPoolError(w, err)
		return
	}
	view, created, err := a.Pool.SyncCookie(in)
	if err != nil {
		writeAdminPoolError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, map[string]any{
		"created": created,
		"account": view,
	})
}

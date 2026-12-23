package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ikhsan3adi/gemini-web2api/internal/accounts"
	"github.com/ikhsan3adi/gemini-web2api/internal/config"
)

// uploadMock answers the attachment fetch, the resumable upload and the generate call.
type uploadMock struct {
	sessionMockRequester
	remote      func(req *http.Request) (*http.Response, error)
	startStatus int
	uploadTypes []string
}

func mockResponse(status int, contentType, body string) *http.Response {
	h := make(http.Header)
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader(body))}
}

func (m *uploadMock) Do(req *http.Request) (*http.Response, error) {
	switch {
	case req.URL.Host == "files.example":
		return m.remote(req)
	case req.URL.Host == "content-push.googleapis.com" && req.Header.Get("X-Goog-Upload-Command") == "start":
		if m.startStatus != 0 {
			return mockResponse(m.startStatus, "", ""), nil
		}
		m.uploadTypes = append(m.uploadTypes, req.Header.Get("X-Goog-Upload-Header-Content-Type"))
		resp := mockResponse(http.StatusOK, "", "")
		resp.Header.Set("X-Goog-Upload-URL", "https://content-push.googleapis.com/upload/session")
		return resp, nil
	case req.URL.Host == "content-push.googleapis.com":
		return mockResponse(http.StatusOK, "", "/contrib_service/ref"), nil
	}
	return m.sessionMockRequester.Do(req)
}

func newUploadApp(t *testing.T) (*App, *uploadMock) {
	t.Helper()
	app, _ := newSessionTestApp(t, nil)
	acc, release, err := app.Pool.Select("", nil)
	if err != nil {
		t.Fatal(err)
	}
	mock := &uploadMock{}
	acc.Client.HTTP = mock
	acc.Tokens = nil // the token cache would reach the real Gemini page
	release()
	return app, mock
}

func postJSON(app *App, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-test")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)
	return rec
}

func chatBody(part string) string {
	return `{"model":"gemini-4-neon","messages":[{"role":"user","content":[{"type":"text","text":"Listen"},` + part + `]}]}`
}

func responsesBody(part string) string {
	return `{"model":"gemini-4-neon","input":[{"role":"user","content":[{"type":"input_text","text":"Listen"},` + part + `]}]}`
}

func googleBody(part string) string {
	return `{"contents":[{"role":"user","parts":[{"text":"Listen"},` + part + `]}]}`
}

const (
	chatPath   = "/v1/chat/completions"
	googlePath = "/v1beta/models/gemini-4-neon:generateContent"
	pngDataURL = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUg=="
)

func TestBrokenAttachmentIsRefused(t *testing.T) {
	tests := []struct{ name, path, body, part string }{
		{"audio base64", chatPath, chatBody(`{"type":"input_audio","input_audio":{"data":"!!!","format":"mp3"}}`), "input_audio"},
		{"audio format", chatPath, chatBody(`{"type":"input_audio","input_audio":{"data":"aGVsbG8=","format":"xyz"}}`), "input_audio"},
		{"image data URL", chatPath, chatBody(`{"type":"image_url","image_url":{"url":"data:image/png;base64,!!!"}}`), "image_url"},
		{"image URL scheme", chatPath, chatBody(`{"type":"image_url","image_url":{"url":"file:///etc/passwd"}}`), "image_url"},
		{"file id", chatPath, chatBody(`{"type":"file","file":{"file_id":"file-1"}}`), "file"},
		{"responses file", "/v1/responses", responsesBody(`{"type":"input_file","file_data":"!!!"}`), "input_file"},
		{"messages document", "/v1/messages", `{"model":"gemini-4-neon","max_tokens":16,"messages":[{"role":"user","content":[{"type":"text","text":"Read"},{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERg=="}}]}]}`, "document"},
		{"google inlineData", googlePath, googleBody(`{"inlineData":{"mimeType":"audio/mpeg","data":"!!!"}}`), "inlineData"},
		{"google fileData", googlePath, googleBody(`{"fileData":{"mimeType":"audio/mpeg","fileUri":"gs://b/a.mp3"}}`), "fileData"},
		{"google inline_data", googlePath, googleBody(`{"inline_data":{"mime_type":"audio/mpeg","data":"SUQz"}}`), "inline_data"},
		{"relative file_url", "/v1/responses", responsesBody(`{"type":"input_file","file_url":"/files/clip"}`), "input_file"},
		{"google text beside broken data", googlePath, googleBody(`{"text":"and","inlineData":{"mimeType":"audio/mpeg","data":"!!!"}}`), "inlineData"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, mock := newUploadApp(t)
			rec := postJSON(app, tt.path, tt.body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "("+tt.part+")") {
				t.Fatalf("want 400 naming (%s), got %d: %s", tt.part, rec.Code, rec.Body.String())
			}
			if len(mock.calls) != 0 {
				t.Errorf("the text went on without its attachment: %d generate calls", len(mock.calls))
			}
		})
	}
}

func TestRemoteAttachment(t *testing.T) {
	const fileURL = `{"type":"input_file","file_url":"https://files.example/clip.webm"}`
	tests := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantTypes  []string
	}{
		{"content type wins", http.StatusOK, "webm-bytes", http.StatusOK, []string{"audio/webm"}},
		{"not found", http.StatusNotFound, "<html>no</html>", http.StatusBadRequest, nil},
		{"too large", http.StatusOK, strings.Repeat("x", 32<<20+1), http.StatusBadRequest, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, mock := newUploadApp(t)
			mock.remote = func(*http.Request) (*http.Response, error) {
				return mockResponse(tt.status, "audio/webm", tt.body), nil
			}
			rec := postJSON(app, "/v1/responses", responsesBody(fileURL))
			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if !slices.Equal(mock.uploadTypes, tt.wantTypes) {
				t.Errorf("uploaded types = %v, want %v", mock.uploadTypes, tt.wantTypes)
			}
		})
	}
}

func assertAudioUpload(t *testing.T, mock *uploadMock, rec *httptest.ResponseRecorder, mimeType string) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	if !slices.Equal(mock.uploadTypes, []string{mimeType}) {
		t.Errorf("uploaded types = %v, want [%s]", mock.uploadTypes, mimeType)
	}
	if len(mock.calls) != 1 || !strings.Contains(mock.calls[0].prompt, "[Audio attached]") {
		t.Errorf("prompt does not say audio: %+v", mock.calls)
	}
}

func TestRemoteAudioIsNamedAudio(t *testing.T) {
	const download = "https://files.example/download"
	tests := []struct{ name, part, served, body, want string }{
		{"URL name", `{"type":"input_file","file_url":"https://files.example/clip.webm?sig=a.b"}`, "application/octet-stream", "bytes", "audio/webm"},
		{"file name", `{"type":"input_file","file_url":"` + download + `","filename":"clip.ogg"}`, "application/octet-stream", "bytes", "audio/ogg"},
		{"webm bytes", `{"type":"input_file","file_url":"` + download + `"}`, "application/octet-stream", "\x1a\x45\xdf\xa3 opus in webm", "audio/webm"},
		{"mp4 bytes", `{"type":"input_file","file_url":"` + download + `"}`, "", "\x00\x00\x00\x20ftypisom\x00\x00\x02\x00", "audio/mp4"},
		{"served type", `{"type":"input_file","file_url":"` + download + `"}`, "Audio/WebM", "bytes", "audio/webm"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, mock := newUploadApp(t)
			fetches := 0
			mock.remote = func(*http.Request) (*http.Response, error) {
				fetches++
				return mockResponse(http.StatusOK, tt.served, tt.body), nil
			}
			assertAudioUpload(t, mock, postJSON(app, "/v1/responses", responsesBody(tt.part)), tt.want)
			if fetches != 1 {
				t.Errorf("fetches = %d, want 1", fetches)
			}
		})
	}
}

func TestMIMETypeCaseIsIgnored(t *testing.T) {
	tests := []struct{ name, path, body, want string }{
		{"input_audio", chatPath, chatBody(`{"type":"input_audio","input_audio":{"data":"aGVsbG8=","format":"webm","mime_type":"Audio/WebM"}}`), "audio/webm"},
		{"data URL", chatPath, chatBody(`{"type":"image_url","image_url":{"url":"data:Audio/MPEG;base64,SUQz"}}`), "audio/mpeg"},
		{"google", googlePath, googleBody(`{"inlineData":{"mimeType":"AUDIO/MPEG","data":"SUQz"}}`), "audio/mpeg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, mock := newUploadApp(t)
			assertAudioUpload(t, mock, postJSON(app, tt.path, tt.body), tt.want)
		})
	}
}

func TestRebuiltSessionRefusesExpiredAttachment(t *testing.T) {
	app, mock := newUploadApp(t)
	status := http.StatusOK
	mock.remote = func(*http.Request) (*http.Response, error) {
		return mockResponse(status, "audio/wav", "wav"), nil
	}
	turn := func(messages string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", chatPath, strings.NewReader(`{"model":"gemini-4-neon","messages":[`+messages+`]}`))
		req.Header.Set("Authorization", "Bearer sk-test")
		req.Header.Set("X-Session-Id", "rebuild")
		rec := httptest.NewRecorder()
		app.Handler().ServeHTTP(rec, req)
		return rec
	}
	const first = `{"role":"user","content":[{"type":"text","text":"Listen"},{"type":"file","file":{"file_url":"https://files.example/a.wav"}}]}`
	if rec := turn(first); rec.Code != http.StatusOK {
		t.Fatalf("turn 1 = %d: %s", rec.Code, rec.Body.String())
	}

	status = http.StatusNotFound
	mock.failNextWith = http.StatusBadRequest // the old session is gone, so it is rebuilt from the history
	rec := turn(first + `,{"role":"assistant","content":"Reply #1"},{"role":"user","content":"Again"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "bad attachment") {
		t.Fatalf("turn 2 answered without the attachment: %d %s", rec.Code, rec.Body.String())
	}
}

func TestAttachmentFetchErrorHidesQuery(t *testing.T) {
	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	app, mock := newUploadApp(t)
	app.Logf = func(format string, args ...any) { fmt.Fprintf(&logs, format+"\n", args...) }
	mock.remote = func(req *http.Request) (*http.Response, error) {
		return nil, &url.Error{Op: "Get", URL: req.URL.String(), Err: context.DeadlineExceeded}
	}
	rec := postJSON(app, chatPath, chatBody(`{"type":"image_url","image_url":{"url":"https://files.example/a.png?X-Goog-Signature=topsecret"}}`))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", rec.Code)
	}
	for where, text := range map[string]string{"response": rec.Body.String(), "log": logs.String()} {
		if strings.Contains(text, "topsecret") {
			t.Errorf("query string reached the %s: %s", where, text)
		}
	}
}

func TestUnavailableUploadGoesToNextAccount(t *testing.T) {
	requests := map[string]struct{ path, body string }{
		"chat":   {chatPath, chatBody(`{"type":"image_url","image_url":{"url":"` + pngDataURL + `"}}`)},
		"google": {googlePath, googleBody(`{"inlineData":{"mimeType":"audio/mpeg","data":"SUQz"}}`)},
	}
	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			cfg := config.Default()
			cfg.RetryAttempts = 1
			cfg.AccountStrategy = accounts.StrategyFailover
			cfg.AccountsFile = filepath.Join(t.TempDir(), "accounts.json")
			cfg.APIKeys = []string{"sk-test"}
			app := New(cfg, "test")

			mocks := []*uploadMock{{startStatus: http.StatusServiceUnavailable}, {}}
			for i, label := range []string{"a", "b"} {
				view, err := app.Pool.Add(accounts.AccountInput{Label: label, Cookie: "SAPISID=" + label})
				if err != nil {
					t.Fatal(err)
				}
				acc, _ := app.Pool.FindByIDOrLabel(view.ID)
				acc.Client.HTTP = mocks[i]
				acc.Tokens = nil
			}

			rec := postJSON(app, request.path, request.body)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Reply #") {
				t.Fatalf("want the second account's answer, got %d: %s", rec.Code, rec.Body.String())
			}
			if len(mocks[1].uploadTypes) != 1 {
				t.Errorf("second account uploads = %d, want 1", len(mocks[1].uploadTypes))
			}
		})
	}
}

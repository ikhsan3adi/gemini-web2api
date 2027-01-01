package server

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type slowRequester struct {
	next  *sequenceGeminiRequester
	delay time.Duration
	err   error
}

func (s *slowRequester) Do(req *http.Request) (*http.Response, error) {
	time.Sleep(s.delay)
	if s.err != nil {
		return nil, s.err
	}
	return s.next.Do(req)
}

func streamToolCall(t *testing.T, path, body string, delay time.Duration, err error) (int, string) {
	t.Helper()
	app, stub := newSequenceApp(t, "```tool_call\n{\"name\":\"read_file\",\"arguments\":{\"path\":\"main.go\"}}\n```")
	app.Gem.HTTP = &slowRequester{next: stub, delay: delay, err: err}
	app.keepAliveEvery = 50 * time.Millisecond
	srv := httptest.NewServer(app.Handler())
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(strings.Replace(body, "{", `{"stream": true,`, 1)))
	req.Header.Set("Authorization", "Bearer sk-test")
	res, doErr := http.DefaultClient.Do(req)
	if doErr != nil {
		t.Fatal(doErr)
	}
	defer res.Body.Close()
	got, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(got)
}

func TestABufferedToolReplyKeepsItsStreamMoving(t *testing.T) {
	_, quick := streamToolCall(t, "/v1/chat/completions", toolCallBody, 0, nil)
	status, slow := streamToolCall(t, "/v1/chat/completions", toolCallBody, 400*time.Millisecond, nil)
	if status != http.StatusOK || strings.Count(slow, `"role":"assistant"`) != 1 || !strings.Contains(slow, "main.go") || !strings.HasSuffix(strings.TrimSpace(slow), "[DONE]") {
		t.Fatalf("status %d, stream %s", status, slow)
	}
	if beats := len(decodeChatChunks(t, slow)) - len(decodeChatChunks(t, quick)); beats < 3 {
		t.Errorf("the stream moved %d times while it waited", beats)
	}
}

func TestOtherStreamsMoveWhileTheyWait(t *testing.T) {
	for path, want := range map[string][2]string{
		"/v1/messages":  {"event: ping", "event: message_start"},
		"/v1/responses": {"event: response.in_progress", "event: response.created"},
	} {
		body := `{"model": "gemini-4-hydrogen", "max_tokens": 100, "tools": [{"name": "read_file", "input_schema": {"type": "object"}}], "messages": [{"role": "user", "content": "Read main.go"}]}`
		if path == "/v1/responses" {
			body = strings.Replace(toolCallBody, `"messages": [{"role": "user", "content": "Read main.go"}]`, `"input": "Read main.go"`, 1)
		}
		status, got := streamToolCall(t, path, body, 400*time.Millisecond, nil)
		if status != http.StatusOK || strings.Count(got, want[0]) < 3 || strings.Count(got, want[1]) != 1 || !strings.Contains(got, "main.go") {
			t.Errorf("%s: status %d, stream %s", path, status, got)
		}
	}
}

func TestAFailureIsToldInTheOpenStreamOrByTheStatus(t *testing.T) {
	failure := errors.New("connection reset")
	if status, got := streamToolCall(t, "/v1/chat/completions", toolCallBody, 0, failure); status != http.StatusBadGateway {
		t.Errorf("an early failure answered %d: %s", status, got)
	}
	status, got := streamToolCall(t, "/v1/chat/completions", toolCallBody, 400*time.Millisecond, failure)
	if status != http.StatusOK || !strings.Contains(got, `"error":{`) || strings.Contains(got, "[DONE]") {
		t.Errorf("a late failure: status %d, stream %s", status, got)
	}
}

package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/ikhsan3adi/gemini-web2api/internal/config"
	"github.com/ikhsan3adi/gemini-web2api/internal/gemini"
	"github.com/ikhsan3adi/gemini-web2api/internal/models"
)

type sequenceGeminiRequester struct {
	mu      sync.Mutex
	replies []string
	calls   int
	bodies  []string
}

func (s *sequenceGeminiRequester) Do(req *http.Request) (*http.Response, error) {
	bodyBytes, _ := io.ReadAll(req.Body)

	s.mu.Lock()
	idx := s.calls
	s.calls++
	s.bodies = append(s.bodies, string(bodyBytes))
	s.mu.Unlock()

	reply := s.replies[len(s.replies)-1]
	if idx < len(s.replies) {
		reply = s.replies[idx]
	}

	innerJSON, _ := json.Marshal([]any{
		nil, nil, nil, nil,
		[]any{
			[]any{"rc_123", []any{reply}},
		},
		nil, nil, nil, nil, nil,
		"padding_to_exceed_50_chars_for_parser_threshold_check",
	})
	outerJSON, _ := json.Marshal([]any{
		[]any{"wrb.fr", nil, string(innerJSON), nil, nil, nil, "generic"},
	})
	body := ")]}'\n\n" + string(outerJSON) + strings.Repeat(" ", 200) + "\n"
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}, nil
}

func (s *sequenceGeminiRequester) CallCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func (s *sequenceGeminiRequester) Bodies() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.bodies))
	copy(out, s.bodies)
	return out
}

func newSequenceApp(t *testing.T, replies ...string) (*App, *sequenceGeminiRequester) {
	t.Helper()
	cfg := config.Default()
	cfg.APIKeys = []string{"sk-test"}
	cfg.RetryAttempts = 1
	app := New(cfg, "test")
	stub := &sequenceGeminiRequester{replies: replies}
	app.Gem.HTTP = stub
	return app, stub
}

const toolCallBody = `{
	"model": "gemini-4-hydrogen",
	"tools": [{
		"type": "function",
		"function": {
			"name": "read_file",
			"description": "Read a file",
			"parameters": {"type": "object", "properties": {"path": {"type": "string"}}}
		}
	}],
	"messages": [{"role": "user", "content": "Read main.go"}]
}`

type streamChunk struct {
	Choices []struct {
		Delta        map[string]any `json:"delta"`
		FinishReason *string        `json:"finish_reason"`
	} `json:"choices"`
}

func decodeChatChunks(t *testing.T, body string) []streamChunk {
	t.Helper()
	var chunks []streamChunk
	for _, block := range strings.Split(body, "\n\n") {
		line := strings.TrimSpace(block)
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		payload := strings.TrimPrefix(line, "data: ")
		if payload == "[DONE]" {
			continue
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			t.Fatalf("bad chunk %q: %v", payload, err)
		}
		chunks = append(chunks, chunk)
	}
	return chunks
}

func TestChatStreamToolCallsShape(t *testing.T) {
	reply := "Checking now.\n```tool_call\n{\"name\": \"read_file\", \"arguments\": {\"path\": \"main.go\"}}\n```"
	app, _ := newSequenceApp(t, reply)

	body := strings.Replace(toolCallBody, `"messages"`, `"stream": true, "messages"`, 1)
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	chunks := decodeChatChunks(t, rec.Body.String())
	if len(chunks) != 4 {
		t.Fatalf("expected 4 chunks (role, text, call, finish), got %d: %s", len(chunks), rec.Body.String())
	}

	if role, _ := chunks[0].Choices[0].Delta["role"].(string); role != "assistant" {
		t.Errorf("first chunk role = %v, want assistant", chunks[0].Choices[0].Delta["role"])
	}
	if content, _ := chunks[1].Choices[0].Delta["content"].(string); content != "Checking now." {
		t.Errorf("text chunk = %q, want %q", content, "Checking now.")
	}
	if chunks[0].Choices[0].FinishReason != nil || chunks[1].Choices[0].FinishReason != nil {
		t.Error("intermediate chunks must have null finish_reason")
	}

	calls, _ := chunks[2].Choices[0].Delta["tool_calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("expected 1 tool call delta, got %v", chunks[2].Choices[0].Delta["tool_calls"])
	}
	call := calls[0].(map[string]any)
	if idx, ok := call["index"].(float64); !ok || idx != 0 {
		t.Errorf("tool call index = %v, want 0", call["index"])
	}
	if call["type"] != "function" {
		t.Errorf("tool call type = %v", call["type"])
	}
	fn := call["function"].(map[string]any)
	if fn["name"] != "read_file" || fn["arguments"] != `{"path":"main.go"}` {
		t.Errorf("unexpected function payload: %v", fn)
	}
	if chunks[2].Choices[0].FinishReason != nil {
		t.Error("tool call chunk must have null finish_reason")
	}

	if chunks[3].Choices[0].FinishReason == nil || *chunks[3].Choices[0].FinishReason != "tool_calls" {
		t.Errorf("final finish_reason = %v, want tool_calls", chunks[3].Choices[0].FinishReason)
	}
	if !strings.Contains(rec.Body.String(), "data: [DONE]") {
		t.Error("missing [DONE] sentinel")
	}
}

func TestChatToolRetryOnRefusal(t *testing.T) {
	refusal := "I cannot execute tools because the tool call limit has been reached."
	toolReply := "```tool_call\n{\"name\": \"read_file\", \"arguments\": {\"path\": \"main.go\"}}\n```"
	app, stub := newSequenceApp(t, refusal, toolReply)

	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(toolCallBody))
	req.Header.Set("Authorization", "Bearer sk-test")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if stub.CallCount() != 2 {
		t.Errorf("expected 2 upstream calls, got %d", stub.CallCount())
	}

	var resp struct {
		Choices []struct {
			Message      models.OpenAIMessage `json:"message"`
			FinishReason string               `json:"finish_reason"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(resp.Choices) != 1 || len(resp.Choices[0].Message.ToolCalls) != 1 {
		t.Fatalf("expected one tool call after retry, got %+v", resp.Choices)
	}
	if resp.Choices[0].Message.ToolCalls[0].Index != nil {
		t.Error("non-stream tool_calls must not include index")
	}
	if resp.Choices[0].FinishReason != "tool_calls" {
		t.Errorf("finish_reason = %q, want tool_calls", resp.Choices[0].FinishReason)
	}
}

func TestChatToolNoRetryOnPlainAnswer(t *testing.T) {
	app, stub := newSequenceApp(t, "The answer is 42.")
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(toolCallBody))
	req.Header.Set("Authorization", "Bearer sk-test")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if stub.CallCount() != 1 {
		t.Errorf("expected 1 upstream call, got %d", stub.CallCount())
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
}

func TestChatToolRetryOnRequiredToolChoice(t *testing.T) {
	toolReply := "```tool_call\n{\"name\": \"read_file\", \"arguments\": {\"path\": \"main.go\"}}\n```"
	app, stub := newSequenceApp(t, "Sure, here is a summary.", toolReply)

	body := strings.Replace(toolCallBody, `"tools"`, `"tool_choice": "required", "tools"`, 1)
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-test")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if stub.CallCount() != 2 {
		t.Errorf("expected 2 upstream calls, got %d", stub.CallCount())
	}
	if !strings.Contains(rec.Body.String(), `"tool_calls"`) {
		t.Errorf("expected tool_calls in response: %s", rec.Body.String())
	}
}

func TestAnthropicStreamToolUse(t *testing.T) {
	toolReply := "```tool_call\n{\"name\": \"read_file\", \"arguments\": {\"path\": \"main.go\"}}\n```"
	app, _ := newSequenceApp(t, toolReply)

	body := `{
		"model": "claude-sonnet-4-20250514",
		"max_tokens": 1024,
		"stream": true,
		"tools": [{"name": "read_file", "description": "Read a file", "input_schema": {"type": "object"}}],
		"messages": [{"role": "user", "content": "Read main.go"}]
	}`
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body))
	req.Header.Set("x-api-key", "sk-test")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	out := rec.Body.String()
	for _, want := range []string{
		"event: message_start",
		`"type":"tool_use"`,
		`"type":"input_json_delta"`,
		`"stop_reason":"tool_use"`,
		"event: message_stop",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in stream:\n%s", want, out)
		}
	}
}

func TestChatToolRetryOnNamedToolMismatch(t *testing.T) {
	wrongReply := "```tool_call\n{\"name\": \"other_tool\", \"arguments\": {}}\n```"
	rightReply := "```tool_call\n{\"name\": \"read_file\", \"arguments\": {\"path\": \"main.go\"}}\n```"
	app, stub := newSequenceApp(t, wrongReply, rightReply)

	body := strings.Replace(toolCallBody, `"tools"`, `"tool_choice": {"type": "function", "function": {"name": "read_file"}}, "tools"`, 1)
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-test")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if stub.CallCount() != 2 {
		t.Errorf("expected 2 upstream calls, got %d", stub.CallCount())
	}
	if !strings.Contains(rec.Body.String(), `"name":"read_file"`) {
		t.Errorf("expected required tool call in response: %s", rec.Body.String())
	}
}

func decodeFReqInner(t *testing.T, body string) string {
	t.Helper()
	values, err := url.ParseQuery(body)
	if err != nil {
		t.Fatalf("parse form body: %v", err)
	}
	raw := values.Get("f.req")
	if raw == "" {
		t.Fatal("missing f.req in request body")
	}
	var outer []any
	if err := json.Unmarshal([]byte(raw), &outer); err != nil {
		t.Fatalf("decode f.req: %v", err)
	}
	if len(outer) < 2 {
		t.Fatalf("unexpected f.req shape: %v", outer)
	}
	inner, _ := outer[1].(string)
	return inner
}

func TestChatToolRetryContinuesSession(t *testing.T) {
	refusal := "I cannot execute tools because the tool call limit has been reached."
	toolReply := "```tool_call\n{\"name\": \"read_file\", \"arguments\": {\"path\": \"main.go\"}}\n```"
	app, stub := newSequenceApp(t, refusal, toolReply)

	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(toolCallBody))
	req.Header.Set("Authorization", "Bearer sk-test")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if stub.CallCount() != 2 {
		t.Fatalf("expected 2 upstream calls, got %d", stub.CallCount())
	}
	bodies := stub.Bodies()
	if len(bodies) != 2 {
		t.Fatalf("expected 2 captured bodies, got %d", len(bodies))
	}
	retryInner := decodeFReqInner(t, bodies[1])
	if !strings.Contains(retryInner, "[Correction requested by the client]") {
		t.Error("retry prompt missing corrective note")
	}
	if strings.Contains(retryInner, "Read main.go") {
		t.Error("retry should continue the session instead of resending the full prompt")
	}
	if !strings.Contains(retryInner, "rc_123") {
		t.Error("retry prompt missing session metadata from the first generation")
	}
}

func TestCorrectiveRetryInputs(t *testing.T) {
	refs := []string{"files/ref-1"}
	prompt, gotRefs, meta := correctiveRetryInputs("full prompt", refs, "\n\nNOTE", gemini.SessionMeta{RCID: "rc_1"})
	if prompt != "\n\nNOTE" {
		t.Errorf("continuation prompt = %q, want note only", prompt)
	}
	if gotRefs != nil {
		t.Errorf("continuation refs = %v, want nil", gotRefs)
	}
	if meta.RCID != "rc_1" {
		t.Errorf("continuation meta = %+v, want RCID rc_1", meta)
	}

	prompt, gotRefs, meta = correctiveRetryInputs("full prompt", refs, "\n\nNOTE", gemini.SessionMeta{})
	if prompt != "full prompt\n\nNOTE" {
		t.Errorf("stateless prompt = %q, want full prompt plus note", prompt)
	}
	if len(gotRefs) != 1 || gotRefs[0] != "files/ref-1" {
		t.Errorf("stateless refs = %v, want original refs", gotRefs)
	}
	if !meta.IsZero() {
		t.Errorf("stateless meta = %+v, want zero", meta)
	}
}

func TestResponsesTopLevelFunctionCallHistory(t *testing.T) {
	app, stub := newSequenceApp(t, "done")

	body := `{
		"model": "gemini-4-hydrogen",
		"input": [
			{"role": "user", "content": "Read a.go"},
			{"type": "function_call", "call_id": "call_a", "name": "read_file", "arguments": "{\"path\": \"a.go\"}"},
			{"type": "function_call_output", "call_id": "call_a", "name": "read_file", "output": "package a"}
		]
	}`
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer sk-test")
	rec := httptest.NewRecorder()
	app.Handler().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	bodies := stub.Bodies()
	if len(bodies) != 1 {
		t.Fatalf("expected 1 upstream request, got %d", len(bodies))
	}
	inner := decodeFReqInner(t, bodies[0])
	if !strings.Contains(inner, "tool_call") || !strings.Contains(inner, "read_file") {
		t.Errorf("prompt missing prior tool call: %s", inner)
	}
	if !strings.Contains(inner, "read_file call_a") {
		t.Errorf("prompt missing tool result association: %s", inner)
	}
}

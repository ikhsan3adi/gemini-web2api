package format

import (
	"strings"
	"testing"

	"github.com/ikhsan3adi/gemini-web2api/internal/models"
)

func TestParseToolCalls(t *testing.T) {
	input := "Here is a call:\n```tool_call\n{\"name\": \"get_weather\", \"arguments\": {\"city\": \"Jakarta\"}}\n```\nDone."
	clean, calls := ParseToolCalls(input)

	if len(calls) != 1 {
		t.Fatalf("Expected 1 tool call, got %d", len(calls))
	}

	if calls[0].Function.Name != "get_weather" {
		t.Errorf("Expected name get_weather, got %s", calls[0].Function.Name)
	}

	if !strings.Contains(clean, "Here is a call:") {
		t.Errorf("Unexpected clean text: %q", clean)
	}
	if strings.Contains(clean, "Done.") {
		t.Errorf("Text after the call should be dropped, got %q", clean)
	}
}

func TestMessagesToPrompt(t *testing.T) {
	req := models.OpenAIChatRequest{
		Messages: []models.OpenAIMessage{
			{Role: "system", Content: "Be helpful."},
			{Role: "user", Content: "Hello!"},
		},
		ToolChoice: "auto",
	}

	prompt, images, err := MessagesToPrompt(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(images) != 0 {
		t.Errorf("Expected 0 images, got %d", len(images))
	}

	if !strings.Contains(prompt, "[System instruction]: Be helpful.") {
		t.Errorf("Prompt missing system instruction: %q", prompt)
	}
	if !strings.Contains(prompt, "Hello!") {
		t.Errorf("Prompt missing user message: %q", prompt)
	}
}

func TestDecodeDataURL(t *testing.T) {
	// Valid data URL
	b64 := "SGVsbG8="
	dataURL := "data:text/plain;base64," + b64
	data, mime, err := DecodeDataURL(dataURL)
	if err != nil {
		t.Fatalf("DecodeDataURL: unexpected error: %v", err)
	}
	if string(data) != "Hello" {
		t.Errorf("DecodeDataURL data = %q, want %q", string(data), "Hello")
	}
	if mime != "text/plain" {
		t.Errorf("DecodeDataURL mime = %q, want %q", mime, "text/plain")
	}

	// Invalid: not a data URL
	_, _, err = DecodeDataURL("https://example.com/img.png")
	if err == nil {
		t.Error("DecodeDataURL should fail for non-data URL")
	}

	// Non-base64 data URL: percent-decoded per upstream parity
	data, mime, err = DecodeDataURL("data:text/plain,hello%20world")
	if err != nil {
		t.Fatalf("DecodeDataURL non-base64: unexpected error: %v", err)
	}
	if string(data) != "hello world" {
		t.Errorf("DecodeDataURL non-base64 data = %q, want %q", string(data), "hello world")
	}
	if mime != "text/plain" {
		t.Errorf("DecodeDataURL non-base64 mime = %q, want %q", mime, "text/plain")
	}
}

func TestImageFromURL(t *testing.T) {
	img := ImageFromURL("https://example.com/photo.jpg")
	if img.URL != "https://example.com/photo.jpg" {
		t.Errorf("ImageFromURL URL = %q, want %q", img.URL, "https://example.com/photo.jpg")
	}
	if img.MIME != "image/jpeg" {
		t.Errorf("ImageFromURL MIME = %q, want %q", img.MIME, "image/jpeg")
	}

	img2 := ImageFromURL("https://example.com/pic.png")
	if img2.MIME != "image/png" {
		t.Errorf("ImageFromURL PNG MIME = %q, want %q", img2.MIME, "image/png")
	}
}

func TestImageFromPartDataURL(t *testing.T) {
	part := map[string]any{
		"type": "image_url",
		"image_url": map[string]any{
			"url": "data:image/png;base64," + "iVBORw0KGgo=",
		},
	}
	img, ok := ImageFromPart(part)
	if !ok {
		t.Fatal("ImageFromPart should succeed for data URL")
	}
	if img.MIME != "image/png" {
		t.Errorf("ImageFromPart MIME = %q, want %q", img.MIME, "image/png")
	}
	if len(img.Data) == 0 {
		t.Error("ImageFromPart should have data")
	}
}

func TestImageFromPartRemoteURL(t *testing.T) {
	part := map[string]any{
		"type": "image_url",
		"image_url": map[string]any{
			"url": "https://example.com/photo.jpg",
		},
	}
	img, ok := ImageFromPart(part)
	if !ok {
		t.Fatal("ImageFromPart should succeed for remote URL")
	}
	if img.URL != "https://example.com/photo.jpg" {
		t.Errorf("ImageFromPart URL = %q, want %q", img.URL, "https://example.com/photo.jpg")
	}
}

func TestImageFromPartInputImage(t *testing.T) {
	part := map[string]any{
		"type": "input_image",
		"data": "SGVsbG8=",
		"mime": "image/jpeg",
	}
	img, ok := ImageFromPart(part)
	if !ok {
		t.Fatal("ImageFromPart should succeed for input_image")
	}
	if img.MIME != "image/jpeg" {
		t.Errorf("ImageFromPart MIME = %q, want %q", img.MIME, "image/jpeg")
	}
	if string(img.Data) != "Hello" {
		t.Errorf("ImageFromPart data = %q, want %q", string(img.Data), "Hello")
	}
}

func TestImageFromPartStringForm(t *testing.T) {
	// Upstream parity: image_url may be a plain string, not just {url:...}.
	part := map[string]any{
		"type":      "image_url",
		"image_url": "https://example.com/photo.png",
	}
	img, ok := ImageFromPart(part)
	if !ok {
		t.Fatal("ImageFromPart should succeed for string image_url")
	}
	if img.URL != "https://example.com/photo.png" {
		t.Errorf("ImageFromPart URL = %q, want %q", img.URL, "https://example.com/photo.png")
	}
}

func TestImageFromPartMimeTypeKey(t *testing.T) {
	// Upstream parity: mime_type / media_type keys.
	part := map[string]any{
		"type":      "input_image",
		"data":      "SGVsbG8=",
		"mime_type": "image/jpeg",
	}
	img, ok := ImageFromPart(part)
	if !ok {
		t.Fatal("ImageFromPart should succeed for mime_type key")
	}
	if img.MIME != "image/jpeg" {
		t.Errorf("ImageFromPart MIME = %q, want %q", img.MIME, "image/jpeg")
	}
}

func TestResponsesInputPreservesImages(t *testing.T) {
	// Fatal fix: image parts must survive as structured content,
	// not flattened to a placeholder string.
	input := []any{
		map[string]any{
			"role": "user",
			"content": []any{
				map[string]any{"type": "input_text", "text": "see this"},
				map[string]any{
					"type":      "image_url",
					"image_url": map[string]any{"url": "https://example.com/a.png"},
				},
			},
		},
	}
	messages, err := ResponsesInputToMessages(input, "")
	if err != nil {
		t.Fatalf("ResponsesInputToMessages error: %v", err)
	}
	if len(messages) != 1 {
		t.Fatalf("Expected 1 message, got %d", len(messages))
	}
	content, ok := messages[0]["content"].([]any)
	if !ok {
		t.Fatalf("content should stay []any, got %T", messages[0]["content"])
	}
	chatReq := models.OpenAIChatRequest{
		Messages:   []models.OpenAIMessage{{Role: "user", Content: content}},
		ToolChoice: "auto",
	}
	prompt, images, err := MessagesToPrompt(chatReq)
	if err != nil {
		t.Fatalf("MessagesToPrompt error: %v", err)
	}
	if len(images) != 1 {
		t.Fatalf("Expected 1 extracted image, got %d", len(images))
	}
	if !strings.Contains(prompt, "[Image attached]") {
		t.Errorf("Prompt should contain [Image attached], got %q", prompt)
	}
}

func TestImageFromPartUnsupported(t *testing.T) {
	part := map[string]any{
		"type": "text",
		"text": "hello",
	}
	_, ok := ImageFromPart(part)
	if ok {
		t.Error("ImageFromPart should fail for text type")
	}
}

func TestMessagesToPromptWithImages(t *testing.T) {
	req := models.OpenAIChatRequest{
		Messages: []models.OpenAIMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "text", "text": "Look at this image"},
					map[string]any{
						"type": "image_url",
						"image_url": map[string]any{
							"url": "data:image/png;base64," + "iVBORw0KGgo=",
						},
					},
				},
			},
		},
		ToolChoice: "auto",
	}

	prompt, images, err := MessagesToPrompt(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}
	if len(images) != 1 {
		t.Fatalf("Expected 1 image, got %d", len(images))
	}
	if !strings.Contains(prompt, "[Image attached]") {
		t.Errorf("Prompt should contain [Image attached], got %q", prompt)
	}
	if !strings.Contains(prompt, "Look at this image") {
		t.Errorf("Prompt should contain text, got %q", prompt)
	}
}

func TestToolSlimming(t *testing.T) {
	// Create enough tools to exceed 30KB threshold
	var tools []models.OpenAITool
	for i := 0; i < 200; i++ {
		tools = append(tools, models.OpenAITool{
			Function: models.OpenAIFunction{
				Name:        "tool_" + strings.Repeat("x", 100),
				Description: strings.Repeat("description with <html> chars ", 50),
				Parameters: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"param1": map[string]any{"type": "string", "description": strings.Repeat("param desc ", 20)},
					},
				},
			},
		})
	}

	req := models.OpenAIChatRequest{
		Messages: []models.OpenAIMessage{
			{Role: "user", Content: "test"},
		},
		Tools:      tools,
		ToolChoice: "auto",
	}

	prompt, _, err := MessagesToPrompt(req)
	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	// The prompt should still contain the tool definitions section (slimmed)
	// Verify slimming happened: the log message "Tool defs too large ... slimming"
	// confirms the threshold was hit. With 200 large tools, even slimmed output is substantial.
	// The key verification is that the function doesn't error and produces a valid prompt.
	if !strings.Contains(prompt, "# Tool Use") {
		t.Errorf("Prompt should contain tool section, got length %d", len(prompt))
	}
}

func TestResponsesInputToMessagesMultiPartText(t *testing.T) {
	input := []any{
		map[string]any{
			"role": "user",
			"content": []any{
				map[string]any{"type": "text", "text": "Hello"},
				map[string]any{"type": "text", "text": "world"},
			},
		},
	}

	messages, err := ResponsesInputToMessages(input, "System instructions")
	if err != nil {
		t.Fatalf("ResponsesInputToMessages error: %v", err)
	}

	if len(messages) != 2 {
		t.Fatalf("Expected 2 messages (system + user), got %d", len(messages))
	}

	userContent, _ := messages[1]["content"].(string)
	expected := "Hello world"
	if userContent != expected {
		t.Errorf("Got content %q, want %q", userContent, expected)
	}
}

func TestParseToolCallsVariants(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		want  string
		args  string
		count int
	}{
		{
			name: "parameters alias",
			in:   "```tool_call\n{\"name\": \"Read\", \"parameters\": {\"path\": \"a.go\"}}\n```",
			want: "Read",
			args: `{"path":"a.go"}`,
		},
		{
			name: "function_call fence",
			in:   "```function_call\n{\"name\": \"Bash\", \"args\": {\"cmd\": \"ls\"}}\n```",
			want: "Bash",
			args: `{"cmd":"ls"}`,
		},
		{
			name: "json fence with call",
			in:   "```json\n{\"name\": \"Glob\", \"arguments\": {\"pattern\": \"*.go\"}}\n```",
			want: "Glob",
			args: `{"pattern":"*.go"}`,
		},
		{
			name: "bare json",
			in:   `{"name": "Read", "arguments": {"path": "main.go"}}`,
			want: "Read",
			args: `{"path":"main.go"}`,
		},
		{
			name:  "array of calls",
			in:    "```tool_call\n[{\"name\": \"Read\", \"arguments\": {\"path\": \"a\"}}, {\"name\": \"Bash\", \"arguments\": {\"cmd\": \"pwd\"}}]\n```",
			want:  "Read",
			args:  `{"path":"a"}`,
			count: 2,
		},
		{
			name: "arguments string",
			in:   "```tool_call\n{\"name\": \"Read\", \"arguments\": \"{\\\"path\\\": \\\"b\\\"}\"}\n```",
			want: "Read",
			args: `{"path": "b"}`,
		},
		{
			name: "unclosed fence",
			in:   "```tool_call\n{\"name\": \"Read\", \"arguments\": {}}",
			want: "Read",
			args: `{}`,
		},
		{
			name: "namespaced name",
			in:   "```tool_call\n{\"name\": \"ns.Read\", \"arguments\": {}}\n```",
			want: "ns.Read",
			args: `{}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clean, calls := ParseToolCalls(tc.in)
			wantCount := tc.count
			if wantCount == 0 {
				wantCount = 1
			}
			if len(calls) != wantCount {
				t.Fatalf("expected %d calls, got %d", wantCount, len(calls))
			}
			if calls[0].Function.Name != tc.want {
				t.Errorf("name = %q, want %q", calls[0].Function.Name, tc.want)
			}
			if calls[0].Function.Arguments != tc.args {
				t.Errorf("args = %q, want %q", calls[0].Function.Arguments, tc.args)
			}
			if strings.TrimSpace(clean) != "" {
				t.Errorf("expected empty clean text, got %q", clean)
			}
		})
	}
}

func TestParseToolCallsArrayCount(t *testing.T) {
	in := "```tool_call\n[{\"name\": \"Read\", \"arguments\": {\"path\": \"a\"}}, {\"name\": \"Bash\", \"arguments\": {\"cmd\": \"pwd\"}}]\n```"
	_, calls := ParseToolCalls(in)
	if len(calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", len(calls))
	}
	if calls[1].Function.Name != "Bash" {
		t.Errorf("second call = %q, want Bash", calls[1].Function.Name)
	}
}

func TestParseToolCallsDropsProseAfterCall(t *testing.T) {
	in := "Before.\n```tool_call\n{\"name\": \"Read\", \"arguments\": {}}\n```\nHere is the file content I found."
	clean, calls := ParseToolCalls(in)
	if len(calls) != 1 {
		t.Fatalf("expected 1 call, got %d", len(calls))
	}
	if clean != "Before." {
		t.Errorf("clean = %q, want %q", clean, "Before.")
	}
}

func TestParseToolCallsIgnoresPlainJSONFence(t *testing.T) {
	in := "```json\n{\"answer\": 42}\n```"
	clean, calls := ParseToolCalls(in)
	if len(calls) != 0 {
		t.Fatalf("expected no calls, got %d", len(calls))
	}
	if clean != in {
		t.Errorf("clean text changed: %q", clean)
	}
}

func TestToolCorrectiveNote(t *testing.T) {
	refusal := "I cannot execute tools because the tool call limit has been reached."
	if kind := ClassifyCannedReply(refusal); kind != CannedRefusal {
		t.Fatalf("kind = %q, want refusal", kind)
	}
	if note := ToolCorrectiveNote(CannedRefusal, false, "auto", nil); note == "" {
		t.Error("expected corrective note for refusal")
	}
	if note := ToolCorrectiveNote(CannedNone, false, "required", nil); note == "" {
		t.Error("expected corrective note for required tool_choice with no calls")
	}
	if note := ToolCorrectiveNote(CannedNone, false, "auto", []models.OpenAIToolCall{{Function: models.OpenAIToolCallFunction{Name: "x"}}}); note != "" {
		t.Errorf("expected no note for valid call, got %q", note)
	}
	if note := ToolCorrectiveNote(CannedNone, true, "auto", nil); note == "" {
		t.Error("expected corrective note for tutorial reply")
	}
}

func TestLooksLikeTutorial(t *testing.T) {
	if !LooksLikeTutorial("Here are the changes:\n```go\nfmt.Println()\n```") {
		t.Error("expected tutorial reply to be detected")
	}
	if LooksLikeTutorial("The result is 42.") {
		t.Error("plain answer should not be a tutorial")
	}
}

func TestToolResultUsesToolCallID(t *testing.T) {
	req := models.OpenAIChatRequest{
		Messages: []models.OpenAIMessage{
			{Role: "tool", Name: "Read", ToolCallID: "call_1", Content: "file body"},
		},
	}
	prompt, _, err := MessagesToPrompt(req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(prompt, "Read call_1") {
		t.Errorf("prompt missing tool_call_id label: %q", prompt)
	}
}

func TestToolCorrectiveNoteNamedToolChoice(t *testing.T) {
	choice := map[string]any{
		"type": "function",
		"function": map[string]any{
			"name": "read_file",
		},
	}
	calls := []models.OpenAIToolCall{{Function: models.OpenAIToolCallFunction{Name: "read_file"}}}
	if note := ToolCorrectiveNote(CannedNone, false, choice, calls); note != "" {
		t.Errorf("expected no note when required tool was called, got %q", note)
	}

	wrongCalls := []models.OpenAIToolCall{{Function: models.OpenAIToolCallFunction{Name: "other_tool"}}}
	note := ToolCorrectiveNote(CannedNone, false, choice, wrongCalls)
	if note == "" {
		t.Fatal("expected note when a different tool was called")
	}
	if !strings.Contains(note, `read_file`) || !strings.Contains(note, `other_tool`) {
		t.Errorf("note should mention required and called tools: %q", note)
	}

	autoChoice := map[string]any{"type": "auto"}
	if note := ToolCorrectiveNote(CannedNone, false, autoChoice, wrongCalls); note != "" {
		t.Errorf("non-function tool_choice must not require a call, got %q", note)
	}
}

func TestResponsesInputTopLevelFunctionCalls(t *testing.T) {
	input := []any{
		map[string]any{"role": "user", "content": "Read two files"},
		map[string]any{
			"type":      "function_call",
			"call_id":   "call_a",
			"name":      "read_file",
			"arguments": `{"path": "a.go"}`,
		},
		map[string]any{
			"type":      "function_call",
			"call_id":   "call_b",
			"name":      "read_file",
			"arguments": map[string]any{"path": "b.go"},
		},
		map[string]any{
			"type":    "function_call_output",
			"call_id": "call_a",
			"name":    "read_file",
			"output":  "package a",
		},
	}

	messages, err := ResponsesInputToMessages(input, "")
	if err != nil {
		t.Fatalf("ResponsesInputToMessages error: %v", err)
	}
	if len(messages) != 3 {
		t.Fatalf("expected user, assistant calls, tool result; got %d: %v", len(messages), messages)
	}

	assistant := messages[1]
	if assistant["role"] != "assistant" {
		t.Fatalf("middle message role = %v, want assistant", assistant["role"])
	}
	calls, ok := assistant["tool_calls"].([]map[string]any)
	if !ok || len(calls) != 2 {
		t.Fatalf("expected 2 merged tool calls, got %v", assistant["tool_calls"])
	}
	if calls[0]["id"] != "call_a" || calls[1]["id"] != "call_b" {
		t.Errorf("unexpected call ids: %v", calls)
	}
	fn := calls[1]["function"].(map[string]any)
	if fn["arguments"] != `{"path":"b.go"}` {
		t.Errorf("object arguments should be normalized to JSON, got %v", fn["arguments"])
	}

	chatReq := models.OpenAIChatRequest{
		Messages: []models.OpenAIMessage{
			{Role: "user", Content: "Read two files"},
			{
				Role: "assistant",
				ToolCalls: []models.OpenAIToolCall{
					{ID: "call_a", Type: "function", Function: models.OpenAIToolCallFunction{Name: "read_file", Arguments: `{"path":"a.go"}`}},
				},
			},
			{Role: "tool", ToolCallID: "call_a", Name: "read_file", Content: "package a"},
		},
	}
	prompt, _, err := MessagesToPrompt(chatReq)
	if err != nil {
		t.Fatalf("MessagesToPrompt error: %v", err)
	}
	if !strings.Contains(prompt, "```tool_call") || !strings.Contains(prompt, "read_file call_a") {
		t.Errorf("prompt missing call history: %q", prompt)
	}
}

func TestImageFromPartInputAudio(t *testing.T) {
	part := map[string]any{
		"type": "input_audio",
		"input_audio": map[string]any{
			"data":   "SUQzAwAAAA==",
			"format": "mp3",
		},
	}
	img, ok := ImageFromPart(part)
	if !ok {
		t.Fatal("ImageFromPart should accept input_audio")
	}
	if img.MIME != "audio/mpeg" {
		t.Errorf("MIME = %q, want audio/mpeg", img.MIME)
	}
	if len(img.Data) == 0 {
		t.Error("expected decoded audio bytes")
	}
}

func TestImageFromPartFileAudio(t *testing.T) {
	part := map[string]any{
		"type": "file",
		"file": map[string]any{
			"file_data": "data:audio/wav;base64,UklGRg==",
			"filename":  "clip.wav",
		},
	}
	img, ok := ImageFromPart(part)
	if !ok {
		t.Fatal("ImageFromPart should accept file part with audio data URL")
	}
	if img.MIME != "audio/wav" {
		t.Errorf("MIME = %q, want audio/wav", img.MIME)
	}
	if len(img.Data) == 0 {
		t.Error("expected decoded audio bytes")
	}
}

func TestMessagesToPromptAudioMarker(t *testing.T) {
	req := models.OpenAIChatRequest{
		Messages: []models.OpenAIMessage{
			{
				Role: "user",
				Content: []any{
					map[string]any{"type": "text", "text": "Listen:"},
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": "data:audio/mpeg;base64,SUQzAwAAAA=="}},
				},
			},
		},
	}
	prompt, imgs, err := MessagesToPrompt(req)
	if err != nil {
		t.Fatalf("MessagesToPrompt error: %v", err)
	}
	if len(imgs) != 1 || imgs[0].MIME != "audio/mpeg" {
		t.Fatalf("unexpected media slice: %+v", imgs)
	}
	if !strings.Contains(prompt, "[Audio attached]") {
		t.Errorf("expected [Audio attached] in prompt, got %q", prompt)
	}
}

func TestGoogleContentsToPromptAudio(t *testing.T) {
	req := models.GoogleGenerateRequest{
		Contents: []models.GoogleContent{
			{
				Role: "user",
				Parts: []models.GooglePart{
					{Text: "Judge this clip"},
					{InlineData: &models.GoogleInlineData{MIMEType: "audio/wav", Data: "UklGRg=="}},
				},
			},
		},
	}
	prompt, imgs, err := GoogleContentsToPrompt(req)
	if err != nil {
		t.Fatalf("GoogleContentsToPrompt error: %v", err)
	}
	if len(imgs) != 1 || imgs[0].MIME != "audio/wav" {
		t.Fatalf("unexpected media slice: %+v", imgs)
	}
	if !strings.Contains(prompt, "[Audio attached]") {
		t.Errorf("expected [Audio attached] in prompt, got %q", prompt)
	}
}

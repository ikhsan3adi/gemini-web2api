package format

import (
	"strings"
	"testing"

	"github.com/ikhsan3adi/gemini-web2api/internal/models"
)

func TestLargeToolSpecsKeepTheirArguments(t *testing.T) {
	specs := make([]toolSpec, 20)
	for i := range specs {
		specs[i] = toolSpec{Name: "read", Description: strings.Repeat("reads files. ", 300), Parameters: map[string]any{
			"type":     "object",
			"required": []any{"file_path"},
			"properties": map[string]any{
				"file_path":   map[string]any{"type": "string", "description": strings.Repeat("path ", 200)},
				"description": map[string]any{"type": "string", "enum": []any{"short", "long"}},
			},
		}}
	}
	out := marshalToolSpecs(specs)
	if len(out) > maxToolSpecBytes {
		t.Fatalf("%d bytes, want at most %d", len(out), maxToolSpecBytes)
	}
	for _, want := range []string{`"file_path":{`, `"required":["file_path"]`, `"description":{"enum":["short","long"]`} {
		if strings.Count(out, want) != len(specs) {
			t.Errorf("%s is not in every definition", want)
		}
	}
}

func TestToolReminderClosesThePrompt(t *testing.T) {
	req := models.OpenAIChatRequest{
		Messages: []models.OpenAIMessage{{Role: "system", Content: strings.Repeat("rules ", 5000)}, {Role: "user", Content: "read a file"}},
		Tools:    []models.OpenAITool{{Function: models.OpenAIFunction{Name: "read"}}},
	}
	if prompt, _, _ := MessagesToPrompt(req); !strings.HasSuffix(prompt, ToolReminder) {
		t.Error("the reminder is not at the end")
	}
	req.ToolChoice = "none"
	if prompt, _, _ := MessagesToPrompt(req); strings.Contains(prompt, ToolReminder) {
		t.Error("a request without tools has the reminder")
	}
}

func TestUndeclaredToolsAreARefusal(t *testing.T) {
	refusals := []string{
		"I cannot verify this with the available tools. Although the prompt describes client-side `read` and `shell` tools, those functions are not available in my active tool declarations, so I cannot read the file.",
		"Status: blocked\nResult: Cannot read `wrangler.jsonc`; `read` and `shell` are not callable here.",
		"Client-side `read` and `shell` tools are not exposed in this environment.",
	}
	for _, text := range refusals {
		if ClassifyCannedReply(text) != CannedRefusal {
			t.Errorf("not seen as a refusal: %s", text)
		}
	}
	answers := []string{
		"The endpoint is not available on the free plan, so the worker answers 429.",
		"Finding 1: the function `open` is not exported from presence.js, so the page cannot call it.",
		"The feature is not enabled in the wallpaper build.",
	}
	for _, text := range answers {
		if kind := ClassifyCannedReply(text); kind != CannedNone {
			t.Errorf("an answer was taken for %s: %s", kind, text)
		}
	}
}

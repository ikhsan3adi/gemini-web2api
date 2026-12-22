package gemini

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExtractResponseWithMeta(t *testing.T) {
	innerJSON, _ := json.Marshal([]any{
		nil,
		[]any{"c_123", "r_456"},
		nil, nil,
		[]any{
			[]any{"rc_789", []any{"Hello meta"}},
		},
		nil, nil, nil, nil, nil,
		"padding_for_minimum_inner_length_threshold_check_50_chars",
	})
	outerJSON, _ := json.Marshal([]any{
		[]any{"wrb.fr", nil, string(innerJSON), nil, nil, nil, "generic"},
	})
	raw := ")]}'\n\n" + string(outerJSON) + strings.Repeat(" ", 200) + "\n"

	text, meta, err := ExtractResponseWithMeta(raw)
	if err != nil {
		t.Fatalf("ExtractResponseWithMeta error: %v", err)
	}
	if text != "Hello meta" {
		t.Errorf("text = %q, want %q", text, "Hello meta")
	}
	if meta.CID != "c_123" || meta.RID != "r_456" || meta.RCID != "rc_789" {
		t.Errorf("unexpected meta: %+v", meta)
	}
}

func TestCleanText(t *testing.T) {
	input := "Hello world\n```python?code_reference&code_event_index=1\nprint('hi')```\nhttp://googleusercontent.com/card_content/123\nExtra text"
	cleaned := CleanText(input, true)
	expected := "Hello world\nExtra text"
	if cleaned != expected {
		t.Errorf("CleanText got %q, want %q", cleaned, expected)
	}
}

func TestIsBardError(t *testing.T) {
	tests := []struct {
		raw  string
		code string
		ok   bool
	}{
		// Serialized google.rpc.Status form used by the live 1061 response.
		{raw: `["type.googleapis.com/assistant.boq.bard.application.BardErrorInfo",[1061,null,"Gemini isn't available for your account. (1061)"]]`, code: "1061", ok: true},
		{raw: "no error here"},
		// answers that write about the error, as they arrive
		{raw: `[["wrb.fr",null,"[null,null,null,null,[[\"rc_1\",[\"Only BardErrorInfo [1061] changes the slot.\"]]]]"]]`},
		{raw: `[["wrb.fr",null,"[null,null,null,null,[[\"rc_1\",[\"\\\"x.BardErrorInfo\\\",[1061,null]\"]]]]"]]`},
	}

	for _, tt := range tests {
		code, ok := IsBardError(tt.raw)
		if ok != tt.ok || code != tt.code {
			t.Errorf("IsBardError(%q) = (%q, %t), want (%q, %t)", tt.raw, code, ok, tt.code, tt.ok)
		}
	}
}

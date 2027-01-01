package format

import (
	"encoding/json"
	"testing"
)

func TestParseToolCallsRepairsHandwrittenJSON(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		want []map[string]any
	}{
		"last bracket left out": {
			"```tool_call\n{\"name\": \"edit\", \"arguments\": {\"path\": \"a.rs\", \"text\": \"fn a() {}\"}\n```",
			[]map[string]any{{"path": "a.rs", "text": "fn a() {}"}},
		},
		"a call each, both without the last bracket": {
			"```tool_call\n{\"name\": \"edit\", \"arguments\": {\"path\": \"a\"}\n```\n```tool_call\n{\"name\": \"edit\", \"arguments\": {\"path\": \"b\"}\n```",
			[]map[string]any{{"path": "a"}, {"path": "b"}},
		},
		"raw line breaks and tabs": {
			"```tool_call\n{\"name\": \"edit\", \"arguments\": {\"text\": \"if x {\n\ty\n}\"}}\n```",
			[]map[string]any{{"text": "if x {\n\ty\n}"}},
		},
		"backslash that escapes nothing": {
			"```tool_call\n{\"name\": \"edit\", \"arguments\": {\"text\": \"it\\'s C:\\\\x\"}}\n```",
			[]map[string]any{{"text": `it\'s C:\x`}},
		},
		"fences inside a string": {
			"```tool_call\n{\"name\": \"edit\", \"arguments\": {\"text\": \"```go\\nx\\n```\"}}\n```",
			[]map[string]any{{"text": "```go\nx\n```"}},
		},
		"bracket too many": {
			"```tool_call\n{\"name\": \"edit\", \"arguments\": {\"path\": \"a\"}}}\n```",
			[]map[string]any{{"path": "a"}},
		},
		"arguments beside the name": {
			"```tool_call\n{\"name\": \"edit\", \"path\": \"a\"}\n```",
			[]map[string]any{{"path": "a"}},
		},
		"without a fence": {
			"{\"name\": \"edit\", \"arguments\": {\"path\": \"a\"}",
			[]map[string]any{{"path": "a"}},
		},
	} {
		clean, calls := ParseToolCalls(tc.in)
		if clean != "" || len(calls) != len(tc.want) {
			t.Errorf("%s: got %q and %d calls", name, clean, len(calls))
			continue
		}
		for i, call := range calls {
			var args map[string]any
			if err := json.Unmarshal([]byte(call.Function.Arguments), &args); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			got, _ := json.Marshal(args)
			want, _ := json.Marshal(tc.want[i])
			if call.Function.Name != "edit" || string(got) != string(want) {
				t.Errorf("%s: got %s %s, want %s", name, call.Function.Name, got, want)
			}
		}
	}
}

func TestParseToolCallsRefusesWhatWasCutOff(t *testing.T) {
	for _, in := range []string{
		"```tool_call\n{\"name\": \"edit\", \"arguments\": {\"text\": \"half a sen",
		"```tool_call\n{\"name\": \"edit\", \"arguments\": {\"text\": \"an \"open\" quote\"}}\n```",
	} {
		clean, calls := ParseToolCalls(in)
		if len(calls) != 0 || clean != in {
			t.Errorf("got %d calls from %q", len(calls), in)
		}
		if !HasUnreadToolCall(in, calls) {
			t.Errorf("%q is not asked for again", in)
		}
	}
	if HasUnreadToolCall("```go\nx\n```", nil) {
		t.Error("code was taken for a tool call")
	}
}

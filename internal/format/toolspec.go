package format

import (
	"encoding/json"
	"log"
	"unicode/utf8"
)

// maxToolSpecBytes bounds the tool definitions written into a prompt.
const maxToolSpecBytes = 30000

// ToolReminder closes a prompt: behind a long system prompt the model otherwise looks for the
// tools among its native declarations, does not find them there and refuses.
const ToolReminder = "[Client protocol]: The tools under \"# Tool Use\" are a text protocol between you and the client. " +
	"They are not in your native tool declarations and need not be: write a ```tool_call block as text and the client runs it and replies with the result. " +
	"Do not use native tools in their place, do not check whether they are declared, and do not say they are unavailable. " +
	"If the next step needs a tool, reply with only the tool_call block(s), using the exact argument names of its definition."

// toolSpec is one definition of any API flavour, ready to be shortened.
type toolSpec struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters,omitempty"`
}

// marshalToolSpecs writes the definitions, shortening descriptions step by step until they fit. Argument
// names, types, enums and required lists always stay: without them the model invents arguments.
func marshalToolSpecs(specs []toolSpec) string {
	out, _ := json.Marshal(specs)
	full := len(out)
	for _, limit := range []struct{ tool, argument int }{{1200, 160}, {500, 60}, {200, 0}, {80, 0}} {
		if len(out) <= maxToolSpecBytes {
			break
		}
		short := make([]toolSpec, len(specs))
		for i, spec := range specs {
			short[i] = toolSpec{Name: spec.Name, Description: clip(spec.Description, limit.tool), Parameters: clipSchema(spec.Parameters, limit.argument)}
		}
		out, _ = json.Marshal(short)
	}
	if len(out) != full {
		log.Printf("Tool defs shortened from %d to %d bytes, arguments kept", full, len(out))
	}
	return string(out)
}

func clip(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// clipSchema copies a JSON schema with its prose shortened. A property that happens to be named
// "description" holds a schema, not a string, and is kept.
func clipSchema(node any, limit int) any {
	switch v := node.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, value := range v {
			if text, ok := value.(string); ok && key == "description" {
				if limit > 0 {
					out[key] = clip(text, limit)
				}
				continue
			}
			out[key] = clipSchema(value, limit)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, value := range v {
			out[i] = clipSchema(value, limit)
		}
		return out
	default:
		return node
	}
}

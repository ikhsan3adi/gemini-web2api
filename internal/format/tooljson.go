package format

import (
	"encoding/json"
	"fmt"
	"strings"
)

// decodeToolPayload reads the JSON object or array at the start of text and returns it with its length.
// The model writes tool calls by hand, so what it gets wrong most is put right: a closing bracket left
// out at the end, line breaks left raw inside a string and backslashes that escape nothing. Text that
// ends inside a string was cut off and is refused.
func decodeToolPayload(text string) (any, int, bool) {
	if text == "" || (text[0] != '{' && text[0] != '[') {
		return nil, 0, false
	}
	var payload any
	dec := json.NewDecoder(strings.NewReader(text))
	if dec.Decode(&payload) == nil {
		return payload, int(dec.InputOffset()), true
	}

	repaired, end, ok := repairJSON(text)
	if !ok || json.Unmarshal([]byte(repaired), &payload) != nil {
		return nil, 0, false
	}
	return payload, end, true
}

func repairJSON(text string) (string, int, bool) {
	var out strings.Builder
	var closers []byte
	inString := false
	end := len(text)

scan:
	for i := 0; i < len(text); i++ {
		c := text[i]
		if inString {
			switch {
			case c == '"':
				inString = false
			case c == '\\' && i+1 < len(text) && strings.IndexByte(`"\/bfnrtu`, text[i+1]) >= 0:
				out.WriteByte(c)
				i++
				c = text[i]
			case c == '\\':
				out.WriteByte(c)
			case c == '\n':
				out.WriteString(`\n`)
				continue
			case c == '\r':
				out.WriteString(`\r`)
				continue
			case c == '\t':
				out.WriteString(`\t`)
				continue
			case c < ' ':
				fmt.Fprintf(&out, `\u%04x`, c)
				continue
			}
			out.WriteByte(c)
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{':
			closers = append(closers, '}')
		case '[':
			closers = append(closers, ']')
		case '}', ']':
			if closers[len(closers)-1] != c {
				return "", 0, false
			}
			closers = closers[:len(closers)-1]
			if len(closers) == 0 {
				out.WriteByte(c)
				end = i + 1
				break scan
			}
		case '`':
			end = i
			break scan
		}
		out.WriteByte(c)
	}
	if inString {
		return "", 0, false
	}
	for i := len(closers) - 1; i >= 0; i-- {
		out.WriteByte(closers[i])
	}
	return out.String(), end, true
}

// decodeToolFence reads every JSON value of a fence whose body starts text and returns how far it read.
// The values are read before the closing fence is looked for, as their strings may hold fences too.
func decodeToolFence(text string) ([]any, int) {
	var payloads []any
	at := 0
	for {
		// A closing bracket too many is passed over like the commas and line breaks between values.
		at += len(text[at:]) - len(strings.TrimLeft(text[at:], " \t\r\n,;}]"))
		payload, n, ok := decodeToolPayload(text[at:])
		if !ok {
			return payloads, at
		}
		payloads = append(payloads, payload)
		at += n
	}
}

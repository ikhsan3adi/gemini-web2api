package format

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"

	"github.com/ikhsan3adi/gemini-web2api/internal/models"
	"github.com/ikhsan3adi/gemini-web2api/internal/multimodal"
)

var reDataURL = regexp.MustCompile(`(?s)^data:([^;,]+)?(;base64)?,(.*)$`)

func RandHex(n int) string {
	bytes := make([]byte, (n+1)/2)
	_, _ = rand.Read(bytes)
	return hex.EncodeToString(bytes)[:n]
}

// DecodeDataURL decodes a `data:<mime>[;base64],<payload>` URL into bytes and MIME.
// Mirrors upstream _decode_data_url: base64 payloads are strictly decoded,
// non-base64 payloads are percent-decoded.
func DecodeDataURL(dataURL string) ([]byte, string, error) {
	m := reDataURL.FindStringSubmatch(dataURL)
	if m == nil {
		return nil, "", fmt.Errorf("not a data URL")
	}
	mime := m[1]
	if mime == "" {
		mime = "image/png"
	}
	payload := m[3]
	if m[2] != "" {
		decoded, err := multimodal.DecodeBase64Raw(payload)
		if err != nil {
			return nil, "", fmt.Errorf("base64 decode failed: %w", err)
		}
		if m[1] == "" {
			mime = multimodal.DetectImageMime(decoded)
		}
		return decoded, mime, nil
	}
	decodedStr, err := url.PathUnescape(payload)
	if err != nil {
		return nil, "", fmt.Errorf("data URL percent-decode failed: %w", err)
	}
	decoded := []byte(decodedStr)
	if m[1] == "" {
		mime = multimodal.DetectImageMime(decoded)
	}
	return decoded, mime, nil
}

// ImageFromURL returns an Image with URL set for remote passthrough.
func ImageFromURL(rawURL string) Image {
	// Try to extract MIME from URL extension
	mime := "image/png"
	if extIdx := strings.LastIndex(rawURL, "."); extIdx != -1 {
		ext := strings.ToLower(rawURL[extIdx:])
		// Strip query params
		if qIdx := strings.Index(ext, "?"); qIdx != -1 {
			ext = ext[:qIdx]
		}
		switch ext {
		case ".jpg", ".jpeg":
			mime = "image/jpeg"
		case ".png":
			mime = "image/png"
		case ".gif":
			mime = "image/gif"
		case ".webp":
			mime = "image/webp"
		case ".bmp":
			mime = "image/bmp"
		case ".svg":
			mime = "image/svg+xml"
		}
	}
	return Image{URL: rawURL, MIME: mime}
}

// imageFromURLString resolves a URL string (remote or data:) into an Image.
func imageFromURLString(rawURL, mimeHint string) (Image, bool) {
	if rawURL == "" {
		return Image{}, false
	}
	if strings.HasPrefix(rawURL, "data:") {
		data, mime, err := DecodeDataURL(rawURL)
		if err != nil {
			return Image{}, false
		}
		return Image{Data: data, MIME: mime}, true
	}
	img := ImageFromURL(rawURL)
	if mimeHint != "" {
		img.MIME = mimeHint
	}
	return img, true
}

func partMime(m map[string]any) string {
	for _, k := range []string{"mime_type", "mime", "media_type"} {
		if s, _ := m[k].(string); s != "" {
			return s
		}
	}
	return ""
}

// ImageFromPart parses an OpenAI-style content part (image_url, input_image, image) into an Image.
// Mirrors upstream _image_from_part, including image_url as a plain string.
func ImageFromPart(mapItem map[string]any) (Image, bool) {
	iType, _ := mapItem["type"].(string)

	switch iType {
	case "image_url":
		raw := mapItem["image_url"]
		if urlObj, ok := raw.(map[string]any); ok {
			urlStr, _ := urlObj["url"].(string)
			mimeHint := partMime(urlObj)
			return imageFromURLString(urlStr, mimeHint)
		}
		if urlStr, ok := raw.(string); ok {
			return imageFromURLString(urlStr, "")
		}
	case "input_image", "image":
		var urlRaw any
		if u, ok := mapItem["image_url"]; ok {
			urlRaw = u
		} else if u, ok := mapItem["url"]; ok {
			urlRaw = u
		}
		if urlObj, ok := urlRaw.(map[string]any); ok {
			urlStr, _ := urlObj["url"].(string)
			mimeHint := partMime(urlObj)
			if mimeHint == "" {
				mimeHint = partMime(mapItem)
			}
			if urlStr != "" {
				return imageFromURLString(urlStr, mimeHint)
			}
		} else if urlStr, ok := urlRaw.(string); ok && urlStr != "" {
			if mimeHint := partMime(mapItem); mimeHint != "" {
				return imageFromURLString(urlStr, mimeHint)
			}
			return imageFromURLString(urlStr, "")
		}
		var imageData string
		if s, ok := mapItem["data"].(string); ok && s != "" {
			imageData = s
		} else if s, ok := mapItem["base64"].(string); ok && s != "" {
			imageData = s
		}
		if imageData != "" {
			mime := partMime(mapItem)
			if strings.HasPrefix(imageData, "data:") {
				data, decMime, err := DecodeDataURL(imageData)
				if err != nil {
					return Image{}, false
				}
				if mime == "" {
					mime = decMime
				}
				return Image{Data: data, MIME: mime}, true
			}
			decoded, err := multimodal.DecodeBase64Raw(imageData)
			if err != nil {
				return Image{}, false
			}
			if mime == "" {
				mime = multimodal.DetectImageMime(decoded)
			}
			return Image{Data: decoded, MIME: mime}, true
		}
	}

	return Image{}, false
}

// BuildToolChoiceInstruction returns a prompt suffix based on the tool_choice parameter.
func BuildToolChoiceInstruction(toolChoice any) string {
	if strChoice, ok := toolChoice.(string); ok {
		if strChoice == "none" {
			return "\n\nIMPORTANT: Do NOT call any tools. Respond with text only."
		}
		if strChoice == "required" {
			return "\n\nIMPORTANT: You MUST call at least one tool. Do not respond with text only."
		}
	} else if mapChoice, ok := toolChoice.(map[string]any); ok {
		if fn, ok := mapChoice["function"].(map[string]any); ok {
			if name, ok := fn["name"].(string); ok && name != "" {
				return fmt.Sprintf("\n\nIMPORTANT: You MUST call the tool \"%s\". Do not call other tools.", name)
			}
		}
	}
	return ""
}

func MessagesToPrompt(req models.OpenAIChatRequest) (string, []Image, error) {
	var parts []string
	var images []Image

	strChoice, isStr := req.ToolChoice.(string)
	if (!isStr || strChoice != "none") && len(req.Tools) > 0 {
		var toolDefs []models.OpenAIFunction
		for _, tool := range req.Tools {
			fn := tool.Function
			if fn.Name == "" {
				fn.Name = tool.Name
			}
			if fn.Description == "" {
				fn.Description = tool.Description
			}
			if fn.Parameters == nil {
				fn.Parameters = tool.Parameters
			}
			if fn.Parameters == nil {
				fn.Parameters = map[string]any{}
			}

			toolDefs = append(toolDefs, fn)
		}

		if len(toolDefs) > 0 {
			constraint := BuildToolChoiceInstruction(req.ToolChoice)
			defsJSON, _ := json.Marshal(toolDefs)
			// Tool slimming: if tool definitions exceed 30KB, re-marshal with name+description only.
			if len(defsJSON) > 30000 {
				log.Printf("Tool defs too large (%d bytes), slimming to name+description only", len(defsJSON))
				slimmed := make([]models.OpenAIFunction, len(toolDefs))
				for i, fn := range toolDefs {
					slimmed[i] = models.OpenAIFunction{
						Name:        fn.Name,
						Description: fn.Description,
					}
				}
				defsJSON, _ = json.Marshal(slimmed)
			}
			parts = append(parts, fmt.Sprintf(
				"# Tool Use\n\n"+
					"The tools below are provided by the client application and are executed by the client, not by you. "+
					"Never claim you lack file, shell, network, or tool access while these tools are available. "+
					"Call format:\n"+
					"```tool_call\n{\"name\": \"tool_name\", \"arguments\": {...}}\n```\n"+
					"When the user asks for an action a tool can perform, emit at least one tool_call block and do not answer with advice instead. "+
					"You may emit multiple tool_call blocks, one per tool. "+
					"When calling tools, output ONLY the tool_call block(s) and never invent tool results.\n\n"+
					"Available tools:\n%s%s",
				string(defsJSON),
				constraint,
			))
		}
	}

	for _, msg := range req.Messages {
		role := msg.Role
		if role == "" {
			role = "user"
		}

		var contentStr string
		if strContent, ok := msg.Content.(string); ok {
			contentStr = strContent
		} else if contentList, ok := msg.Content.([]any); ok {
			var textParts []string
			for _, item := range contentList {
				if mapItem, ok := item.(map[string]any); ok {
					iType, _ := mapItem["type"].(string)
					if iType == "text" || iType == "input_text" || iType == "output_text" {
						if t, ok := mapItem["text"].(string); ok {
							textParts = append(textParts, t)
						}
					} else if img, ok := ImageFromPart(mapItem); ok {
						images = append(images, img)
						textParts = append(textParts, "[Image attached]")
					}
				} else if s, ok := item.(string); ok && s != "" {
					textParts = append(textParts, s)
				}
			}
			contentStr = strings.Join(textParts, " ")
		}

		switch role {
		case "system":
			parts = append(parts, fmt.Sprintf("[System instruction]: %s", contentStr))
		case "assistant":
			if len(msg.ToolCalls) > 0 {
				var tcStrs []string
				for _, tc := range msg.ToolCalls {
					argsStr := tc.Function.Arguments
					if argsStr == "" {
						argsStr = "{}"
					}
					tcStrs = append(tcStrs, fmt.Sprintf("```tool_call\n{\"name\": \"%s\", \"arguments\": %s}\n```", tc.Function.Name, argsStr))
				}
				parts = append(parts, fmt.Sprintf("[Assistant]: %s\n%s", contentStr, strings.Join(tcStrs, "\n")))
			} else {
				parts = append(parts, fmt.Sprintf("[Assistant]: %s", contentStr))
			}
		case "tool":
			label := msg.Name
			if msg.ToolCallID != "" {
				label = msg.ToolCallID
				if msg.Name != "" {
					label = fmt.Sprintf("%s %s", msg.Name, msg.ToolCallID)
				}
			}
			parts = append(parts, fmt.Sprintf("[Tool result for %s]: %s", label, contentStr))
		default:
			if contentStr != "" {
				parts = append(parts, contentStr)
			}
		}
	}

	return strings.Join(parts, "\n\n"), images, nil
}

var reToolFence = regexp.MustCompile("(?s)```[ \\t]*([A-Za-z_-]+)[ \\t]*\\r?\\n(.*?)(?:```|$)")

var toolArgumentKeys = []string{"arguments", "parameters", "args", "input"}

// ParseToolCalls extracts tool calls from the raw string output of the model.
// It accepts tool_call, tool-call, function_call, and json fences, plus bare
// JSON objects or arrays that look like calls, then removes the extracted
// blocks from the returned text.
func ParseToolCalls(text string) (string, []models.OpenAIToolCall) {
	clean, calls, ok := parseFencedToolCalls(text)
	if ok {
		return clean, calls
	}
	if clean, calls, ok := parseBareToolCalls(text); ok {
		return clean, calls
	}
	return text, nil
}

func parseFencedToolCalls(text string) (string, []models.OpenAIToolCall, bool) {
	matches := reToolFence.FindAllStringSubmatchIndex(text, -1)
	if len(matches) == 0 {
		return text, nil, false
	}

	var calls []models.OpenAIToolCall
	firstStart := -1
	found := false

	for _, m := range matches {
		tag := strings.ToLower(strings.ReplaceAll(text[m[2]:m[3]], "-", "_"))
		var parsed []models.OpenAIToolCall
		switch tag {
		case "tool_call", "function_call":
			parsed = extractToolCalls(text[m[4]:m[5]], false)
		case "json":
			parsed = extractToolCalls(text[m[4]:m[5]], true)
		default:
			continue
		}
		if len(parsed) == 0 {
			continue
		}
		if firstStart == -1 {
			firstStart = m[0]
		}
		calls = append(calls, parsed...)
		found = true
	}

	if !found {
		return text, nil, false
	}
	// Keep only prose that appeared before the first tool call. Anything the
	// model writes after a call is usually an invented result and is dropped.
	return strings.TrimSpace(text[:firstStart]), calls, true
}

func parseBareToolCalls(text string) (string, []models.OpenAIToolCall, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') {
		return text, nil, false
	}
	calls := extractToolCalls(trimmed, false)
	if len(calls) == 0 {
		return text, nil, false
	}
	return "", calls, true
}

func extractToolCalls(content string, requireArgs bool) []models.OpenAIToolCall {
	content = strings.TrimSpace(content)
	content = strings.TrimSuffix(content, "```")
	if content == "" {
		return nil
	}

	var payload any
	if err := json.Unmarshal([]byte(content), &payload); err != nil {
		return nil
	}

	var items []any
	switch v := payload.(type) {
	case map[string]any:
		items = []any{v}
	case []any:
		items = v
	default:
		return nil
	}

	var calls []models.OpenAIToolCall
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if fn, ok := m["function"].(map[string]any); ok {
			m = fn
		}
		name, _ := m["name"].(string)
		if name == "" {
			continue
		}

		argsStr := "{}"
		if rawArgs, ok := toolArguments(m); ok {
			switch v := rawArgs.(type) {
			case string:
				if strings.TrimSpace(v) != "" {
					argsStr = v
				}
			default:
				if b, err := json.Marshal(v); err == nil {
					argsStr = string(b)
				}
			}
		} else if requireArgs {
			continue
		}

		calls = append(calls, models.OpenAIToolCall{
			ID:   fmt.Sprintf("call_%s", RandHex(8)),
			Type: "function",
			Function: models.OpenAIToolCallFunction{
				Name:      name,
				Arguments: argsStr,
			},
		})
	}
	return calls
}

func toolArguments(m map[string]any) (any, bool) {
	for _, key := range toolArgumentKeys {
		if v, ok := m[key]; ok && v != nil {
			return v, true
		}
	}
	return nil, false
}

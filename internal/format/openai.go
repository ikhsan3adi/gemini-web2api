package format

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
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
	mime := strings.ToLower(m[1])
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
	mime := "image/png"
	if parsed, err := url.Parse(rawURL); err == nil {
		if named := mimeForName(parsed.Path); named != "" {
			mime = named
		}
	}
	return Image{URL: rawURL, MIME: mime}
}

// mimeForName guesses a MIME type from a file name's extension; "" when unknown.
func mimeForName(name string) string {
	switch ext := strings.ToLower(path.Ext(name)); ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	case ".svg":
		return "image/svg+xml"
	default:
		return audioMimeFromFormat(ext)
	}
}

// imageFromURLString resolves a URL string (remote or data:) into an Image.
func imageFromURLString(rawURL, mimeHint string) (Image, bool) {
	if strings.HasPrefix(rawURL, "data:") {
		data, mime, err := DecodeDataURL(rawURL)
		if err != nil {
			return Image{}, false
		}
		return Image{Data: data, MIME: mime}, true
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return Image{}, false
	}
	return remoteImage(rawURL, mimeHint), true
}

// remoteImage keeps a declared MIME type; without one the URL extension is only a guess.
func remoteImage(rawURL, mimeHint string) Image {
	img := ImageFromURL(rawURL)
	if mimeHint != "" {
		img.MIME = mimeHint
	} else {
		img.Guessed = true
	}
	return img
}

func partMime(m map[string]any) string {
	for _, k := range []string{"mime_type", "mime", "media_type"} {
		if s, _ := m[k].(string); s != "" {
			return strings.ToLower(s)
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
	case "input_audio":
		var dataStr, fmtStr, mimeStr, filename string
		if obj, ok := mapItem["input_audio"].(map[string]any); ok {
			dataStr, _ = obj["data"].(string)
			fmtStr, _ = obj["format"].(string)
			mimeStr = partMime(obj)
			filename, _ = obj["filename"].(string)
		}
		if dataStr == "" {
			dataStr, _ = mapItem["data"].(string)
		}
		if dataStr == "" {
			dataStr, _ = mapItem["base64"].(string)
		}
		if fmtStr == "" {
			fmtStr, _ = mapItem["format"].(string)
		}
		if mimeStr == "" {
			mimeStr = partMime(mapItem)
		}
		if filename == "" {
			filename, _ = mapItem["filename"].(string)
		}
		if dataStr == "" {
			return Image{}, false
		}
		var data []byte
		if strings.HasPrefix(dataStr, "data:") {
			decoded, decMime, err := DecodeDataURL(dataStr)
			if err != nil {
				return Image{}, false
			}
			data = decoded
			if mimeStr == "" && strings.HasPrefix(decMime, "audio/") {
				mimeStr = decMime
			}
		} else {
			decoded, err := multimodal.DecodeBase64Raw(dataStr)
			if err != nil {
				return Image{}, false
			}
			data = decoded
		}
		if mimeStr == "" {
			mimeStr = audioMimeFromFormat(fmtStr)
		}
		if mimeStr == "" {
			mimeStr = multimodal.DetectMediaMime(data)
		}
		// Uploading it as anything else would have the model answer about audio it never got.
		if !strings.HasPrefix(mimeStr, "audio/") {
			return Image{}, false
		}
		return Image{Data: data, MIME: mimeStr, Filename: filename}, true
	case "file", "input_file":
		var src map[string]any
		if obj, ok := mapItem["file"].(map[string]any); ok {
			src = obj
		} else {
			src = mapItem
		}
		filename, _ := src["filename"].(string)
		if filename == "" {
			filename, _ = mapItem["filename"].(string)
		}
		mimeStr := partMime(src)
		if mimeStr == "" {
			mimeStr = partMime(mapItem)
		}
		var dataStr string
		isURL := false
		for _, source := range []map[string]any{src, mapItem} {
			for _, k := range []string{"file_data", "data", "base64", "url", "file_url"} {
				if s, _ := source[k].(string); s != "" && dataStr == "" {
					dataStr = s
					isURL = k == "url" || k == "file_url"
				}
			}
		}
		if dataStr == "" {
			return Image{}, false
		}
		lower := strings.ToLower(dataStr)
		if isURL || strings.HasPrefix(dataStr, "data:") || strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			img, ok := imageFromURLString(dataStr, mimeStr)
			if !ok {
				return Image{}, false
			}
			img.Filename = filename
			if mimeStr != "" {
				img.MIME = mimeStr
			} else if named := mimeForName(filename); named != "" && img.URL != "" {
				img.MIME = named
			}
			return img, true
		}
		decoded, err := multimodal.DecodeBase64Raw(dataStr)
		if err != nil {
			return Image{}, false
		}
		if mimeStr == "" {
			mimeStr = multimodal.DetectMediaMime(decoded)
		}
		return Image{Data: decoded, MIME: mimeStr, Filename: filename}, true
	}

	return Image{}, false
}

// fetchRemote downloads a remote attachment so that the prompt names what it turned out to be.
func fetchRemote(img *Image, fetch func(string) ([]byte, string, error)) error {
	data, served, err := fetch(img.URL)
	if err != nil {
		return err
	}
	img.Data = data
	if served != "" && img.Guessed {
		img.MIME = served
	}
	if img.MIME == "image/png" {
		img.MIME = multimodal.DetectMediaMime(data)
	}
	return nil
}

// isAttachmentPart reports whether a content part type carries a file. One that
// cannot be used must fail the request: without it the model answers about
// something it never got.
func isAttachmentPart(partType string) bool {
	switch partType {
	case "image_url", "input_image", "image", "input_audio", "audio_url", "audio",
		"file", "input_file", "document", "video_url", "input_video", "video":
		return true
	}
	return false
}

func badAttachment(index int, partType string) error {
	return fmt.Errorf("%w: attachment %d (%s) is broken or unsupported", multimodal.ErrBadAttachment, index, partType)
}

func audioMimeFromFormat(format string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(format), ".")) {
	case "mp3", "mpeg":
		return "audio/mpeg"
	case "wav", "wave":
		return "audio/wav"
	case "ogg", "opus":
		return "audio/ogg"
	case "flac":
		return "audio/flac"
	case "aac":
		return "audio/aac"
	case "m4a", "mp4":
		return "audio/mp4"
	case "webm":
		return "audio/webm"
	default:
		return ""
	}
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
	reminder := ""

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
			specs := make([]toolSpec, len(toolDefs))
			for i, fn := range toolDefs {
				specs[i] = toolSpec{Name: fn.Name, Description: fn.Description, Parameters: fn.Parameters}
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
				marshalToolSpecs(specs),
				constraint,
			))
			reminder = ToolReminder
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
					} else if isAttachmentPart(iType) {
						img, ok := ImageFromPart(mapItem)
						if !ok || (img.URL == "" && len(img.Data) == 0) {
							return "", nil, badAttachment(len(images)+1, iType)
						}
						if img.URL != "" && req.Fetch != nil {
							if err := fetchRemote(&img, req.Fetch); err != nil {
								return "", nil, fmt.Errorf("attachment %d: %w", len(images)+1, err)
							}
						}
						images = append(images, img)
						textParts = append(textParts, mediaPlaceholder(img.MIME))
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

	if reminder != "" {
		parts = append(parts, reminder)
	}
	return strings.Join(parts, "\n\n"), images, nil
}

var reToolFenceOpen = regexp.MustCompile("```[ \\t]*([A-Za-z_-]+)[ \\t]*\\r?\\n")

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
	var calls []models.OpenAIToolCall
	firstStart := -1

	for at := 0; ; {
		m := reToolFenceOpen.FindStringSubmatchIndex(text[at:])
		if m == nil {
			break
		}
		start, body := at+m[0], at+m[1]
		tag := strings.ToLower(strings.ReplaceAll(text[at+m[2]:at+m[3]], "-", "_"))
		at = body
		if tag == "tool_call" || tag == "function_call" || tag == "json" {
			payloads, n := decodeToolFence(text[body:])
			at += n
			var parsed []models.OpenAIToolCall
			for _, payload := range payloads {
				parsed = append(parsed, toolCallsOf(payload, tag == "json")...)
			}
			if len(parsed) > 0 && firstStart == -1 {
				firstStart = start
			}
			calls = append(calls, parsed...)
		}
		closing := strings.Index(text[at:], "```")
		if closing < 0 {
			break
		}
		at += closing + len("```")
	}

	if firstStart == -1 {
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
	payload, n, ok := decodeToolPayload(trimmed)
	if !ok || strings.Trim(trimmed[n:], " \t\r\n`}]") != "" {
		return text, nil, false
	}
	calls := toolCallsOf(payload, false)
	if len(calls) == 0 {
		return text, nil, false
	}
	return "", calls, true
}

func toolCallsOf(payload any, requireArgs bool) []models.OpenAIToolCall {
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
		} else if loose := looseArguments(m); len(loose) > 0 {
			if b, err := json.Marshal(loose); err == nil {
				argsStr = string(b)
			}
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

// looseArguments are those written beside the name instead of inside "arguments".
func looseArguments(m map[string]any) map[string]any {
	args := make(map[string]any, len(m))
	for key, v := range m {
		if key != "name" && key != "id" && key != "type" && !slices.Contains(toolArgumentKeys, key) {
			args[key] = v
		}
	}
	return args
}

package format

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/ikhsan3adi/gemini-web2api/internal/models"
)

func normalizeFunctionArguments(raw any) string {
	switch v := raw.(type) {
	case string:
		if strings.TrimSpace(v) != "" {
			return v
		}
	case nil:
	default:
		if b, err := json.Marshal(v); err == nil {
			return string(b)
		}
	}
	return "{}"
}

func ResponsesInputToMessages(input any, instructions string) ([]map[string]any, error) {
	var messages []map[string]any

	if instructions != "" {
		messages = append(messages, map[string]any{
			"role":    "system",
			"content": instructions,
		})
	}

	if strInput, ok := input.(string); ok {
		messages = append(messages, map[string]any{
			"role":    "user",
			"content": strInput,
		})
	} else if listInput, ok := input.([]any); ok {
		var pendingCalls []map[string]any
		callSeq := 0
		flushCalls := func() {
			if len(pendingCalls) == 0 {
				return
			}
			messages = append(messages, map[string]any{
				"role":       "assistant",
				"content":    nil,
				"tool_calls": pendingCalls,
			})
			pendingCalls = nil
		}

		for _, item := range listInput {
			if strItem, ok := item.(string); ok {
				flushCalls()
				messages = append(messages, map[string]any{
					"role":    "user",
					"content": strItem,
				})
			} else if mapItem, ok := item.(map[string]any); ok {
				itemType, _ := mapItem["type"].(string)
				itemRole, _ := mapItem["role"].(string)

				if itemType == "function_call" {
					callID, _ := mapItem["call_id"].(string)
					if callID == "" {
						callID, _ = mapItem["id"].(string)
					}
					if callID == "" {
						callSeq++
						callID = fmt.Sprintf("call_%d", callSeq)
					}
					name, _ := mapItem["name"].(string)
					pendingCalls = append(pendingCalls, map[string]any{
						"id":   callID,
						"type": "function",
						"function": map[string]any{
							"name":      name,
							"arguments": normalizeFunctionArguments(mapItem["arguments"]),
						},
					})
					continue
				}

				flushCalls()
				if itemType == "function_call_output" {
					callID, _ := mapItem["call_id"].(string)
					name, _ := mapItem["name"].(string)
					output, _ := mapItem["output"].(string)
					messages = append(messages, map[string]any{
						"role":         "tool",
						"tool_call_id": callID,
						"name":         name,
						"content":      output,
					})
				} else if itemRole == "assistant" || (itemType == "message" && itemRole == "assistant") {
					rawContent := mapItem["content"]
					var textAcc string
					var tcList []map[string]any

					if cpList, ok := rawContent.([]any); ok {
						for _, cp := range cpList {
							if cpMap, ok := cp.(map[string]any); ok {
								cpType, _ := cpMap["type"].(string)
								switch cpType {
								case "output_text":
									t, _ := cpMap["text"].(string)
									textAcc += t
								case "function_call":
									tcList = append(tcList, cpMap)
								}
							}
						}
					} else if strCp, ok := rawContent.(string); ok {
						textAcc = strCp
					}

					m := map[string]any{
						"role":    "assistant",
						"content": textAcc,
					}
					if textAcc == "" {
						m["content"] = nil
					}

					if len(tcList) > 0 {
						var toolCalls []map[string]any
						for i, tc := range tcList {
							callID, _ := tc["call_id"].(string)
							if callID == "" {
								callID = fmt.Sprintf("call_%d", i)
							}
							name, _ := tc["name"].(string)
							args := normalizeFunctionArguments(tc["arguments"])
							toolCalls = append(toolCalls, map[string]any{
								"id":   callID,
								"type": "function",
								"function": map[string]any{
									"name":      name,
									"arguments": args,
								},
							})
						}
						m["tool_calls"] = toolCalls
					}
					messages = append(messages, m)
				} else {
					role := itemRole
					if role == "" {
						role = "user"
					}
					// Preserve raw content (list or string) so downstream
					// MessagesToPrompt can extract image parts. Flattening to
					// a string here would silently drop image data.
					rawContent := mapItem["content"]
					if rawContent == nil {
						rawContent = ""
					}
					if cList, ok := rawContent.([]any); ok {
						// Normalize text-only lists to a joined string for
						// cleaner prompts, but keep the list when it contains
						// attachments, broken ones included.
						hasAttachment := false
						for _, c := range cList {
							if cMap, ok := c.(map[string]any); ok {
								if cType, _ := cMap["type"].(string); isAttachmentPart(cType) {
									hasAttachment = true
									break
								}
							}
						}
						if !hasAttachment {
							var parts []string
							for _, c := range cList {
								if cMap, ok := c.(map[string]any); ok {
									cType, _ := cMap["type"].(string)
									if cType == "text" || cType == "input_text" || cType == "output_text" {
										if txt, ok := cMap["text"].(string); ok {
											parts = append(parts, txt)
										}
									}
								} else if s, ok := c.(string); ok {
									parts = append(parts, s)
								}
							}
							rawContent = strings.Join(parts, " ")
						}
					}

					messages = append(messages, map[string]any{
						"role":    role,
						"content": rawContent,
					})
				}
			}
		}
		flushCalls()
	}

	return messages, nil
}

func BuildResponseOutput(text string, toolCalls []models.OpenAIToolCall, msgID string) []map[string]any {
	var output []map[string]any

	if len(toolCalls) > 0 {
		for _, tc := range toolCalls {
			output = append(output, map[string]any{
				"type":      "function_call",
				"id":        tc.ID,
				"call_id":   tc.ID,
				"name":      tc.Function.Name,
				"arguments": tc.Function.Arguments,
				"status":    "completed",
			})
		}
	}

	if text != "" || len(toolCalls) == 0 {
		output = append(output, map[string]any{
			"type":   "message",
			"id":     msgID,
			"role":   "assistant",
			"status": "completed",
			"content": []map[string]any{
				{
					"type":        "output_text",
					"text":        text,
					"annotations": []any{},
				},
			},
		})
	}

	return output
}

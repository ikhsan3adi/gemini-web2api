package server

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/format"
	"github.com/ikhsan3adi/gemini-web2api/internal/models"
)

func (a *App) handleResponses(w http.ResponseWriter, r *http.Request) {
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil || len(bodyBytes) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "invalid JSON"}})
		return
	}

	var req map[string]any
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "invalid JSON"}})
		return
	}

	modelStr, _ := req["model"].(string)
	if modelStr == "" {
		modelStr = a.Cfg.DefaultModel
	}

	reasoning, _ := req["reasoning"].(map[string]any)
	effort, _ := reasoning["effort"].(string)
	resolved, err := a.resolveModel(models.WithEffort(modelStr, effort))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": err.Error()}})
		return
	}
	setModelHeaders(w, resolved)

	inputRaw := req["input"]
	instructions, _ := req["instructions"].(string)

	messages, err := format.ResponsesInputToMessages(inputRaw, instructions)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "invalid input structure"}})
		return
	}

	var reqMessages []models.OpenAIMessage
	for _, m := range messages {
		role, _ := m["role"].(string)
		content := m["content"]
		name, _ := m["name"].(string)
		toolCallID, _ := m["tool_call_id"].(string)
		msg := models.OpenAIMessage{Role: role, Content: content, Name: name, ToolCallID: toolCallID}
		if rawCalls, ok := m["tool_calls"].([]map[string]any); ok {
			for _, rawCall := range rawCalls {
				id, _ := rawCall["id"].(string)
				fn, _ := rawCall["function"].(map[string]any)
				fnName, _ := fn["name"].(string)
				args, _ := fn["arguments"].(string)
				msg.ToolCalls = append(msg.ToolCalls, models.OpenAIToolCall{
					ID:   id,
					Type: "function",
					Function: models.OpenAIToolCallFunction{
						Name:      fnName,
						Arguments: args,
					},
				})
			}
		}
		reqMessages = append(reqMessages, msg)
	}

	var reqTools []models.OpenAITool
	if toolsRaw, ok := req["tools"].([]any); ok {
		for _, t := range toolsRaw {
			if tm, ok := t.(map[string]any); ok {
				var fn models.OpenAIFunction
				if f, ok := tm["function"].(map[string]any); ok {
					fn.Name, _ = f["name"].(string)
					fn.Description, _ = f["description"].(string)
					fn.Parameters = f["parameters"]
				} else {
					fn.Name, _ = tm["name"].(string)
					fn.Description, _ = tm["description"].(string)
					fn.Parameters = tm["parameters"]
				}
				reqTools = append(reqTools, models.OpenAITool{Function: fn})
			}
		}
	}

	toolChoice := req["tool_choice"]
	if toolChoice == nil {
		toolChoice = "auto"
	}

	chatReq := models.OpenAIChatRequest{
		Messages:   reqMessages,
		Tools:      reqTools,
		ToolChoice: toolChoice,
	}

	prompt, _, err := format.MessagesToPrompt(chatReq)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": err.Error()}})
		return
	}
	if strings.TrimSpace(prompt) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "empty input"}})
		return
	}

	rid := fmt.Sprintf("resp_%s", format.RandHex(16))
	mid := fmt.Sprintf("msg_%s", format.RandHex(12))

	stream, _ := req["stream"].(bool)

	seqNum := 0
	emit := func(eventType string, fields map[string]any) {
		seqNum++
		event := map[string]any{
			"type":            eventType,
			"sequence_number": seqNum,
		}
		for k, v := range fields {
			event[k] = v
		}
		_ = writeSSEEvent(w, eventType, event)
	}

	baseResp := map[string]any{
		"id":         rid,
		"object":     "response",
		"created_at": time.Now().Unix(),
		"model":      resolved.Name,
	}
	withStatus := func(status string, output any, use map[string]any) map[string]any {
		r := map[string]any{
			"id":         baseResp["id"],
			"object":     baseResp["object"],
			"created_at": baseResp["created_at"],
			"model":      baseResp["model"],
			"status":     status,
			"output":     output,
			"usage":      use,
		}
		return r
	}
	openStream := func() bool {
		if !startSSE(w) {
			return false
		}
		emit("response.created", map[string]any{
			"response": withStatus("in_progress", []any{}, nil),
		})
		emit("response.in_progress", map[string]any{
			"response": withStatus("in_progress", []any{}, nil),
		})
		return true
	}

	var text string
	var plan *SessionPlan
	var opened bool
	if stream {
		text, plan, opened, err = a.generateKeepingAlive(w, r, resolved, chatReq, openStream, func() {
			emit("response.in_progress", map[string]any{"response": withStatus("in_progress", []any{}, nil)})
		})
	} else {
		text, plan, err = a.generateWithSession(w, r, resolved, chatReq)
	}
	if err != nil {
		switch {
		case opened:
			a.Logf("Responses stream error: %v", err)
			failed := withStatus("failed", []any{}, nil)
			failed["error"] = map[string]any{"code": "server_error", "message": fmt.Sprintf("upstream error: %v", err)}
			emit("response.failed", map[string]any{"response": failed})
		case isClientError(err):
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": err.Error()}})
		default:
			writeJSON(w, upstreamStatus(w, err), map[string]any{"error": map[string]any{"message": fmt.Sprintf("upstream error: %v", err)}})
		}
		return
	}

	strChoice, isStr := toolChoice.(string)
	isToolNone := isStr && strChoice == "none"

	var toolCalls []models.OpenAIToolCall
	if len(reqTools) > 0 && text != "" && !isToolNone {
		text, toolCalls = format.ParseToolCalls(text)
	}

	outputItems := format.BuildResponseOutput(text, toolCalls, mid)

	promptTokens := len(prompt) / 4
	if plan != nil && plan.PromptTokens > 0 {
		promptTokens = plan.PromptTokens
	}
	outputTokens := len(text) / 4

	if stream {
		if !opened && !openStream() {
			return
		}

		usage := map[string]any{
			"input_tokens":  promptTokens,
			"output_tokens": outputTokens,
			"total_tokens":  promptTokens + outputTokens,
		}
		for itemIdx, item := range outputItems {
			iType, _ := item["type"].(string)
			itemID, _ := item["id"].(string)

			switch iType {
			case "function_call":
				pending := map[string]any{
					"type":      "function_call",
					"id":        item["id"],
					"call_id":   item["call_id"],
					"name":      item["name"],
					"arguments": "",
					"status":    "in_progress",
				}
				emit("response.output_item.added", map[string]any{
					"output_index": itemIdx,
					"item":         pending,
				})

				args, _ := item["arguments"].(string)
				emit("response.function_call_arguments.delta", map[string]any{
					"item_id":      itemID,
					"output_index": itemIdx,
					"delta":        args,
				})
				emit("response.function_call_arguments.done", map[string]any{
					"item_id":      itemID,
					"output_index": itemIdx,
					"arguments":    args,
				})
				emit("response.output_item.done", map[string]any{
					"output_index": itemIdx,
					"item":         item,
				})
			case "message":
				pending := map[string]any{
					"type":    "message",
					"id":      item["id"],
					"role":    "assistant",
					"status":  "in_progress",
					"content": []any{},
				}
				emit("response.output_item.added", map[string]any{
					"output_index": itemIdx,
					"item":         pending,
				})

				if content, ok := item["content"].([]map[string]any); ok {
					for ci, cp := range content {
						eventFields := map[string]any{
							"item_id":       itemID,
							"output_index":  itemIdx,
							"content_index": ci,
						}
						emit("response.content_part.added", map[string]any{
							"item_id":       eventFields["item_id"],
							"output_index":  eventFields["output_index"],
							"content_index": eventFields["content_index"],
							"part": map[string]any{
								"type":        "output_text",
								"text":        "",
								"annotations": []any{},
							},
						})
						cpText, _ := cp["text"].(string)
						emit("response.output_text.delta", map[string]any{
							"item_id":       eventFields["item_id"],
							"output_index":  eventFields["output_index"],
							"content_index": eventFields["content_index"],
							"delta":         cpText,
						})
						emit("response.output_text.done", map[string]any{
							"item_id":       eventFields["item_id"],
							"output_index":  eventFields["output_index"],
							"content_index": eventFields["content_index"],
							"text":          cpText,
						})
						emit("response.content_part.done", map[string]any{
							"item_id":       eventFields["item_id"],
							"output_index":  eventFields["output_index"],
							"content_index": eventFields["content_index"],
							"part":          cp,
						})
					}
				}

				emit("response.output_item.done", map[string]any{
					"output_index": itemIdx,
					"item":         item,
				})
			}
		}

		emit("response.completed", map[string]any{
			"response": withStatus("completed", outputItems, usage),
		})
	} else {
		writeJSON(w, http.StatusOK, map[string]any{
			"id":         rid,
			"object":     "response",
			"created_at": time.Now().Unix(),
			"status":     "completed",
			"model":      resolved.Name,
			"output":     outputItems,
			"usage": map[string]any{
				"input_tokens":  promptTokens,
				"output_tokens": outputTokens,
				"total_tokens":  promptTokens + outputTokens,
			},
		})
	}
}

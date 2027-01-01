package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/ikhsan3adi/gemini-web2api/internal/accounts"
	"github.com/ikhsan3adi/gemini-web2api/internal/format"
	"github.com/ikhsan3adi/gemini-web2api/internal/gemini"
	"github.com/ikhsan3adi/gemini-web2api/internal/models"
)

func (a *App) handleGoogleGenerate(w http.ResponseWriter, r *http.Request) {
	target := r.PathValue("target")
	if target == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}

	modelName := target
	stream := false

	if idx := strings.LastIndex(target, ":"); idx != -1 {
		action := target[idx+1:]
		modelName = target[:idx]
		if action == "streamGenerateContent" {
			stream = true
		} else if action != "generateContent" {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
			return
		}
	}

	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil || len(bodyBytes) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "invalid JSON"}})
		return
	}

	var req models.GoogleGenerateRequest
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "invalid JSON"}})
		return
	}

	if modelName == "" {
		modelName = a.Cfg.DefaultModel
	}

	resolved, err := a.resolveModel(modelName)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": err.Error()}})
		return
	}
	setModelHeaders(w, resolved)

	fcMode := "AUTO"
	if req.ToolConfig != nil && req.ToolConfig.FunctionCallingConfig != nil && req.ToolConfig.FunctionCallingConfig.Mode != "" {
		fcMode = req.ToolConfig.FunctionCallingConfig.Mode
	}

	hasTools := len(req.Tools) > 0 && fcMode != "NONE"

	prompt, images, err := format.GoogleContentsToPrompt(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": err.Error()}})
		return
	}
	if len(prompt) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "empty content"}})
		return
	}

	gemOpt := gemini.ModelOptions{
		ModelName:   resolved.Name,
		ModelID:     resolved.Mode,
		ThinkMode:   resolved.Think,
		ModelHeader: resolved.Header,
		Extra:       resolved.Extra,
	}

	a.Logf("Google API: model=%s stream=%t tools=%t prompt_len=%d images=%d", resolved.Name, stream, hasTools, len(prompt), len(images))

	if stream && !hasTools {
		started, fullText, emitErr := a.googleStreamWithFailover(r.Context(), w, prompt, gemOpt, images, resolved.Name)
		if emitErr != nil {
			if !started {
				writeJSON(w, upstreamStatus(w, emitErr), map[string]any{"error": map[string]any{"message": fmt.Sprintf("upstream error: %v", emitErr)}})
			} else {
				a.Logf("Google stream error: %v", emitErr)
			}
			return
		}
		if !started {
			if !startSSE(w) {
				return
			}
		}
		promptTokens := len(prompt) / 4
		candidatesTokens := len(fullText) / 4
		finalChunk := models.GoogleGenerateResponse{
			Candidates: []models.GoogleCandidate{
				{
					Index:        0,
					FinishReason: "STOP",
				},
			},
			UsageMetadata: &models.GoogleUsageMetadata{
				PromptTokenCount:     promptTokens,
				CandidatesTokenCount: candidatesTokens,
				TotalTokenCount:      promptTokens + candidatesTokens,
			},
			ModelVersion: resolved.Name,
		}
		_ = writeSSEData(w, finalChunk)
		return
	}

	text, err := a.googleGenerateWithFailover(r.Context(), prompt, gemOpt, images)
	if err != nil {
		writeJSON(w, upstreamStatus(w, err), map[string]any{"error": map[string]any{"message": fmt.Sprintf("upstream error: %v", err)}})
		return
	}

	var responseParts []models.GooglePart
	if hasTools && text != "" {
		cleanText, fnCalls := format.ParseGoogleFunctionCalls(text)
		if len(fnCalls) > 0 {
			if cleanText != "" {
				responseParts = append(responseParts, models.GooglePart{Text: cleanText})
			}
			for _, fc := range fnCalls {
				responseParts = append(responseParts, models.GooglePart{
					FunctionCall: &models.GoogleFunctionCall{
						Name: fc.Name,
						Args: fc.Args,
					},
				})
			}
		} else {
			responseParts = append(responseParts, models.GooglePart{Text: text})
		}
	} else {
		fallbackText := text
		if fallbackText == "" {
			fallbackText = "I apologize, but I was unable to generate a response. Please try again."
		}
		responseParts = append(responseParts, models.GooglePart{Text: fallbackText})
	}

	promptTokens := len(prompt) / 4
	candidatesTokens := len(text) / 4

	responseObj := models.GoogleGenerateResponse{
		Candidates: []models.GoogleCandidate{
			{
				Index: 0,
				Content: &models.GoogleContent{
					Role:  "model",
					Parts: responseParts,
				},
				FinishReason: "STOP",
			},
		},
		UsageMetadata: &models.GoogleUsageMetadata{
			PromptTokenCount:     promptTokens,
			CandidatesTokenCount: candidatesTokens,
			TotalTokenCount:      promptTokens + candidatesTokens,
		},
		ModelVersion: resolved.Name,
	}

	if stream {
		if !startSSE(w) {
			return
		}
		_ = writeSSEData(w, responseObj)
	} else {
		writeJSON(w, http.StatusOK, responseObj)
	}
}

func (a *App) googleGenerateWithFailover(ctx context.Context, prompt string, gemOpt gemini.ModelOptions, images []format.Image) (string, error) {
	if a.Pool == nil {
		fileRefs, err := a.uploadImages(images)
		if err != nil {
			a.Logf("Google API image upload error: %v", err)
			return "", err
		}
		return a.Gem.GenerateContext(ctx, prompt, gemOpt, fileRefs)
	}

	maxAttempts := a.poolMaxAttempts()
	tried := make(map[string]bool, maxAttempts)
	deadline := a.Pool.ThrottleDeadline()
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		acc, release, err := a.Pool.Acquire(ctx, "", tried, deadline)
		if err != nil {
			if lastErr != nil && !accounts.IsThrottled(err) {
				return "", lastErr
			}
			return "", err
		}
		tried[acc.Record.ID] = true

		fileRefs, upErr := a.uploadImagesFor(acc, images)
		if upErr != nil {
			a.Logf("Google API image upload error [%s]: %v", acc.Record.Label, upErr)
			a.Pool.MarkFailure(acc.Record.ID, upErr)
			release()
			lastErr = upErr
			if accounts.ShouldFailover(upErr) && attempt+1 < maxAttempts {
				continue
			}
			return "", upErr
		}

		text, genErr := acc.Client.GenerateContext(ctx, prompt, gemOpt, fileRefs)
		if genErr == nil {
			a.Pool.MarkSuccess(acc.Record.ID)
			release()
			return text, nil
		}

		a.Pool.MarkFailure(acc.Record.ID, genErr)
		release()
		lastErr = genErr
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if accounts.IsThrottled(genErr) {
			delete(tried, acc.Record.ID)
			attempt--
		}
		if accounts.ShouldFailover(genErr) && attempt+1 < maxAttempts {
			continue
		}
		return "", genErr
	}
	return "", lastErr
}

func (a *App) googleStreamWithFailover(ctx context.Context, w http.ResponseWriter, prompt string, gemOpt gemini.ModelOptions, images []format.Image, modelVersion string) (bool, string, error) {
	if a.Pool == nil {
		fileRefs, err := a.uploadImages(images)
		if err != nil {
			a.Logf("Google API image upload error: %v", err)
			return false, "", err
		}
		var started bool
		var fullBuf strings.Builder
		emitErr := a.Gem.GenerateStreamContext(ctx, prompt, gemOpt, fileRefs, func(delta string) error {
			if delta == "" {
				return nil
			}
			if !started {
				if !startSSE(w) {
					return fmt.Errorf("streaming unsupported")
				}
				started = true
			}
			fullBuf.WriteString(delta)
			chunkObj := models.GoogleGenerateResponse{
				Candidates: []models.GoogleCandidate{
					{
						Index: 0,
						Content: &models.GoogleContent{
							Role:  "model",
							Parts: []models.GooglePart{{Text: delta}},
						},
					},
				},
				ModelVersion: modelVersion,
			}
			return writeSSEData(w, chunkObj)
		})
		return started, fullBuf.String(), emitErr
	}

	maxAttempts := a.poolMaxAttempts()
	tried := make(map[string]bool, maxAttempts)
	deadline := a.Pool.ThrottleDeadline()
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return false, "", err
		}
		acc, release, err := a.Pool.Acquire(ctx, "", tried, deadline)
		if err != nil {
			if lastErr != nil && !accounts.IsThrottled(err) {
				return false, "", lastErr
			}
			return false, "", err
		}
		tried[acc.Record.ID] = true

		fileRefs, upErr := a.uploadImagesFor(acc, images)
		if upErr != nil {
			a.Logf("Google API image upload error [%s]: %v", acc.Record.Label, upErr)
			a.Pool.MarkFailure(acc.Record.ID, upErr)
			release()
			lastErr = upErr
			if accounts.ShouldFailover(upErr) && attempt+1 < maxAttempts {
				continue
			}
			return false, "", upErr
		}

		var started bool
		var fullBuf strings.Builder
		emitErr := acc.Client.GenerateStreamContext(ctx, prompt, gemOpt, fileRefs, func(delta string) error {
			if delta == "" {
				return nil
			}
			if !started {
				if !startSSE(w) {
					return fmt.Errorf("streaming unsupported")
				}
				started = true
			}
			fullBuf.WriteString(delta)
			chunkObj := models.GoogleGenerateResponse{
				Candidates: []models.GoogleCandidate{
					{
						Index: 0,
						Content: &models.GoogleContent{
							Role:  "model",
							Parts: []models.GooglePart{{Text: delta}},
						},
					},
				},
				ModelVersion: modelVersion,
			}
			return writeSSEData(w, chunkObj)
		})
		if emitErr == nil {
			a.Pool.MarkSuccess(acc.Record.ID)
			release()
			return started, fullBuf.String(), nil
		}

		a.Pool.MarkFailure(acc.Record.ID, emitErr)
		release()
		lastErr = emitErr
		if ctx.Err() != nil {
			return started, fullBuf.String(), ctx.Err()
		}
		if accounts.IsThrottled(emitErr) {
			delete(tried, acc.Record.ID)
			attempt--
		}
		if !started && accounts.ShouldFailover(emitErr) && attempt+1 < maxAttempts {
			continue
		}
		return started, fullBuf.String(), emitErr
	}
	return false, "", lastErr
}

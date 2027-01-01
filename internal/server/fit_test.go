package server

import (
	"strings"
	"testing"

	"github.com/ikhsan3adi/gemini-web2api/internal/config"
	"github.com/ikhsan3adi/gemini-web2api/internal/models"
)

func longHistory(results, size int) []models.OpenAIMessage {
	msgs := []models.OpenAIMessage{{Role: "user", Content: "BRIEF " + strings.Repeat("do this. ", 2000) + "BRIEF END"}}
	for range results {
		msgs = append(msgs,
			models.OpenAIMessage{Role: "assistant", Content: "looking"},
			models.OpenAIMessage{Role: "tool", ToolCallID: "call", Content: strings.Repeat("\uac00", size/3)},
		)
	}
	return append(msgs, models.OpenAIMessage{Role: "user", Content: "NEXT STEP"})
}

func TestLongHistoryFitsOneMessageAndKeepsTheBrief(t *testing.T) {
	for name, msgs := range map[string][]models.OpenAIMessage{
		"many results": longHistory(60, 30_000),
		"recent only":  longHistory(2, 900_000),
	} {
		cfg := config.Config{MaxContextTokens: 1_000_000, SessionRolloverRatio: 0.85, CompressThresholdRatio: 0.6, KeepRecentMessages: 6}
		before := textLen(msgs[2])
		prompt, _, _, compressed, err := buildCompressedFullPrompt(nil, msgs, "", models.OpenAIChatRequest{Messages: msgs}, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if !compressed || len(prompt) > maxPromptBytes || len(prompt) < maxPromptBytes/2 {
			t.Errorf("%s: compressed=%t with %d bytes", name, compressed, len(prompt))
		}
		for _, kept := range []string{msgs[0].Content.(string), "NEXT STEP"} {
			if !strings.Contains(prompt, kept) {
				t.Errorf("%s: %.20q is gone", name, kept)
			}
		}
		if textLen(msgs[2]) != before {
			t.Errorf("%s: the request itself was changed", name)
		}
	}
}

func TestShortHistoryIsSentAsItIs(t *testing.T) {
	msgs := longHistory(3, 3_000)
	fitted, ok := fitMessages(msgs, 0, 6)
	if !ok || textLen(fitted[2]) != textLen(msgs[2]) {
		t.Error("a history that fits was shortened")
	}
}

func TestQuestionTooLongIsNotCutHere(t *testing.T) {
	msgs := []models.OpenAIMessage{{Role: "user", Content: strings.Repeat("x", 900_000)}}
	if _, ok := fitMessages(msgs, 160_000, 6); ok {
		t.Error("there was no tool result to shorten")
	}
}

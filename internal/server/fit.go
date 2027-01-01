package server

import (
	"strings"

	"github.com/ikhsan3adi/gemini-web2api/internal/models"
)

// maxPromptBytes is what one message to Gemini Web may hold. A longer text is dropped without an error:
// with attachments the model sees them alone, without any it answers that it can't respond right now.
// Measured in January 2027: 760 kB of UTF-8 arrive, 780 kB do not.
const maxPromptBytes = 740_000

// shortestResult is what is left at least of an earlier tool result.
const shortestResult = 400

// fitMessages shortens tool results until the prompt made of msgs is smaller by excess bytes. The longest
// lose the most, earlier ones go before the recent ones, and what was asked for stays as it is.
func fitMessages(msgs []models.OpenAIMessage, excess, keepRecent int) ([]models.OpenAIMessage, bool) {
	if excess <= 0 {
		return msgs, true
	}
	for _, recent := range []int{min(max(keepRecent, 0), len(msgs)), 0} {
		until := len(msgs) - recent
		lowest, highest := shortestResult, 0
		for _, msg := range msgs[:until] {
			if msg.Role == "tool" {
				highest = max(highest, textLen(msg))
			}
		}
		if _, saved := shortenResults(msgs, until, lowest); saved < excess {
			continue
		}
		for highest-lowest > 1 {
			middle := (lowest + highest) / 2
			if _, saved := shortenResults(msgs, until, middle); saved >= excess {
				lowest = middle
			} else {
				highest = middle
			}
		}
		fitted, _ := shortenResults(msgs, until, lowest)
		return fitted, true
	}
	return msgs, false
}

func shortenResults(msgs []models.OpenAIMessage, until, longest int) ([]models.OpenAIMessage, int) {
	out := append([]models.OpenAIMessage(nil), msgs...)
	saved := 0
	for i := range out[:until] {
		if out[i].Role != "tool" {
			continue
		}
		short, changed := truncateMessageContent(out[i], longest)
		if !changed {
			continue
		}
		if s, ok := short.Content.(string); ok {
			short.Content = strings.ToValidUTF8(s, "")
		}
		if less := textLen(out[i]) - textLen(short); less > 0 {
			saved += less
			out[i] = short
		}
	}
	return out, saved
}

func textLen(msg models.OpenAIMessage) int {
	switch content := msg.Content.(type) {
	case string:
		return len(content)
	case []any:
		total := 0
		for _, part := range content {
			if m, ok := part.(map[string]any); ok {
				text, _ := m["text"].(string)
				total += len(text)
			}
		}
		return total
	}
	return 0
}

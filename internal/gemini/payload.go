package gemini

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/ikhsan3adi/gemini-web2api/internal/config"
)

func uuidV4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", h[0:8], h[8:12], h[12:16], h[16:20], h[20:32])
}

const GeminiPayloadSize = 102

func applyPersistenceFlags(inner []any, cfg config.Config) {
	if cfg.TemporaryChats {
		inner[41] = []any{1}
		inner[45] = 1
	} else {
		inner[41] = []any{2}
	}
}

// BuildBody constructs a stateless form-encoded payload (`f.req`) expected by Gemini's frontend RPC endpoint.
func BuildBody(prompt string, modelID, thinkMode int, fileRefs []string, extra map[int]any, cfg config.Config) string {
	return BuildBodyWithMeta(prompt, modelID, thinkMode, fileRefs, extra, cfg, SessionMeta{})
}

// FormatFileRef attaches an upload filename to a Scotty file reference.
func FormatFileRef(ref, filename string) string {
	if filename == "" {
		return ref
	}
	return ref + "\x00" + filename
}

// ParseFileRef splits an encoded file reference into its Scotty path and optional filename.
func ParseFileRef(encoded string) (string, string) {
	ref, name, ok := strings.Cut(encoded, "\x00")
	if !ok {
		return encoded, ""
	}
	return ref, name
}

// Thinking levels as Gemini Web sends them. The level in the model header decides; the payload repeats it.
const (
	thinkingLow    = 1
	thinkingHigh   = 2
	thinkingMedium = 4
)

// thinkingLevel converts an @think value (0 high, 2 medium, 4 low) to the level Gemini Web expects.
func thinkingLevel(thinkMode int, extra map[int]any) int {
	if level, ok := extra[80].(int); ok {
		return level
	}
	switch {
	case thinkMode <= 1:
		return thinkingHigh
	case thinkMode <= 3:
		return thinkingMedium
	default:
		return thinkingLow
	}
}

// BuildBodyWithMeta constructs the form-encoded payload (`f.req`) with optional
// conversation metadata (cid, rid, rcid) at index 2 to continue an existing Gemini thread.
func BuildBodyWithMeta(prompt string, modelID, thinkMode int, fileRefs []string, extra map[int]any, cfg config.Config, meta SessionMeta) string {
	inner := make([]any, GeminiPayloadSize)

	if len(fileRefs) > 0 {
		refs := make([]any, len(fileRefs))
		for i, ref := range fileRefs {
			r, name := ParseFileRef(ref)
			if name == "" {
				name = fmt.Sprintf("image_%d.png", i+1)
			}
			refs[i] = []any{[]any{r, 1}, name}
		}
		inner[0] = []any{prompt, 0, nil, refs, nil, nil, 0}
	} else {
		inner[0] = []any{prompt, 0, nil, nil, nil, nil, 0}
	}

	inner[1] = []any{"en"}
	inner[2] = []any{meta.CID, meta.RID, meta.RCID, nil, nil, nil, nil, nil, nil, ""}
	inner[6] = []any{0}
	inner[7] = 1
	inner[10] = 1
	inner[11] = 0
	inner[17] = []any{[]any{thinkMode}}
	inner[18] = 0
	inner[27] = 1
	inner[30] = []any{4}
	applyPersistenceFlags(inner, cfg)
	inner[53] = 0
	inner[59] = uuidV4()
	inner[61] = []any{}
	inner[68] = 1
	inner[79] = modelID
	level := thinkingLevel(thinkMode, extra)
	inner[80] = level
	if level != thinkingLow {
		inner[96] = 1
	}

	for k, v := range extra {
		if k >= 0 && k < len(inner) {
			inner[k] = v
		}
	}

	innerJSON, _ := json.Marshal(inner)
	outer := []any{nil, string(innerJSON)}
	outerJSON, _ := json.Marshal(outer)

	form := url.Values{}
	form.Set("f.req", string(outerJSON))
	if cfg.XSRFToken != "" {
		form.Set("at", cfg.XSRFToken)
	}

	return form.Encode()
}

// BuildURL constructs the Gemini API endpoint URL. If blOverride is non-empty, it is used instead of cfg.GeminiBL.
func BuildURL(cfg config.Config, blOverride string) string {
	reqid := time.Now().Unix() % 1000000
	prefix := AccountPrefix(cfg.AuthUser)
	bl := cfg.GeminiBL
	if blOverride != "" {
		bl = blOverride
	}
	return fmt.Sprintf(
		"https://gemini.google.com%s/_/BardChatUi/data/assistant.lamda.BardFrontendService/StreamGenerate?bl=%s&hl=en&_reqid=%d&rt=c",
		prefix,
		bl,
		reqid,
	)
}

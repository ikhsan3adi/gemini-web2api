package gemini

import (
	"encoding/json"
	"errors"
	"net/url"
	"testing"

	"github.com/ikhsan3adi/gemini-web2api/internal/config"
)

func TestThinkingLevelReachesHeaderAndPayload(t *testing.T) {
	cookies, err := NewInlineCookieCache("SAPISID=x; __Secure-1PSID=y")
	if err != nil {
		t.Fatal(err)
	}
	client := &Client{Cookies: cookies}
	for _, tt := range []struct{ think, level int }{{0, 2}, {2, 4}, {4, 1}} {
		header, _ := client.resolveModelHeader(ModelOptions{ModelHeader: "e6fa609c3fa255c0", ModelID: 3, ThinkMode: tt.think}, "id")
		var h []any
		if err := json.Unmarshal([]byte(header), &h); err != nil {
			t.Fatal(err)
		}
		if h[15] != float64(tt.level) {
			t.Errorf("@think=%d: header level %v, want %d", tt.think, h[15], tt.level)
		}

		form, err := url.ParseQuery(BuildBodyWithMeta("hi", 3, tt.think, nil, nil, config.Default(), SessionMeta{}))
		if err != nil {
			t.Fatal(err)
		}
		var outer []any
		var inner []any
		if err := json.Unmarshal([]byte(form.Get("f.req")), &outer); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(outer[1].(string)), &inner); err != nil {
			t.Fatal(err)
		}
		if inner[80] != float64(tt.level) || (inner[96] == float64(1)) != (tt.level != 1) {
			t.Errorf("@think=%d: payload level %v, flag %v", tt.think, inner[80], inner[96])
		}
	}
}

func TestCheckServedModel(t *testing.T) {
	answered := func(name string) string {
		return `[["wrb.fr",null,"[null,\"e6fa609c3fa255c0\",null,null,\"` + name + `\",true]"]]`
	}
	neon := ModelOptions{ModelName: "gemini-4-neon", ModelHeader: "e6fa609c3fa255c0"}
	for _, name := range []string{"Neon", "Neon High", "Helium"} {
		if err := checkServedModel(neon, answered(name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	var ue *UpstreamError
	if err := checkServedModel(neon, answered("3.5 Flash-Lite")); !errors.As(err, &ue) || ue.Kind != "downgrade" {
		t.Errorf("Flash-Lite answering for Neon: %v, want a downgrade error", err)
	}
	for _, name := range []string{"gemini-auto", "gemini-3.5-flash-lite"} {
		if err := checkServedModel(ModelOptions{ModelName: name, ModelHeader: "e6fa609c3fa255c0"}, answered("3.5 Flash-Lite")); err != nil {
			t.Errorf("%s may be answered by Flash-Lite: %v", name, err)
		}
	}
}

func TestSlotChangesOnlyOnRejection(t *testing.T) {
	if !isNoHangRetryable(&UpstreamError{Kind: "bard", Msg: "BardErrorInfo [1061]"}) {
		t.Error("a rejected slot must be retried")
	}
	if isNoHangRetryable(&UpstreamError{Kind: "transport", Msg: "context deadline exceeded"}) {
		t.Error("a slow answer must not switch to the slot that Flash-Lite answers")
	}
}

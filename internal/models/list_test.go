package models

import (
	"slices"
	"testing"
)

func names(entries []Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Name
	}
	return out
}

func TestListShowsEachModelOnce(t *testing.T) {
	got := names(List([]DynamicModel{
		{Name: "gemini-neon"}, {Name: "gemini-helium"}, {Name: "gemini-4-hydrogen"}, {Name: "gemini-auto"}, {Name: "gemini-4-krypton", Desc: "rare gas"},
	}))
	want := []string{"gemini-4-krypton", "gemini-4-neon", "gemini-auto", "gemini-helium"}
	if !slices.Equal(got, want) {
		t.Errorf("with a roster: %v, want %v", got, want)
	}

	for _, name := range names(List(nil)) {
		if MODELS[name].AliasOf != "" {
			t.Errorf("alias %s is listed", name)
		}
	}
}

func TestAliasesStillResolve(t *testing.T) {
	for name, m := range MODELS {
		if m.AliasOf == "" {
			continue
		}
		target, ok := MODELS[m.AliasOf]
		if !ok || target.AliasOf != "" {
			t.Fatalf("%s points at %s, which is not a listed model", name, m.AliasOf)
		}
		if m.Mode != target.Mode || m.Header != target.Header || m.Think != target.Think {
			t.Errorf("%s routes differently from %s", name, m.AliasOf)
		}
		if r, err := Resolve(name, ""); err != nil || r.Fallback || r.Header != target.Header {
			t.Errorf("Resolve(%s) = %+v, %v", name, r, err)
		}
	}
}

func TestWithEffort(t *testing.T) {
	for _, tt := range []struct{ name, effort, want string }{
		{"gemini-4-neon", "xhigh", "gemini-4-neon@think=0"},
		{"gemini-4-neon", "medium", "gemini-4-neon@think=2"},
		{"gemini-4-neon", "low", "gemini-4-neon@think=4"},
		{"gemini-4-neon", "", "gemini-4-neon"},
		{"gemini-4-neon@think=0", "low", "gemini-4-neon@think=0"},
	} {
		if got := WithEffort(tt.name, tt.effort); got != tt.want {
			t.Errorf("WithEffort(%q, %q) = %q, want %q", tt.name, tt.effort, got, tt.want)
		}
	}
}

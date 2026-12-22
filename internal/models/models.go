package models

import (
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
)

// Model represents a Gemini backend routing configuration.
// Mode corresponds to the Gemini upstream mode ID, Think specifies the default reasoning depth,
// and Extra contains index-based overrides for Gemini's sparse RPC request array.
type Model struct {
	Mode   int         `json:"mode"`
	Think  int         `json:"think"`
	Desc   string      `json:"desc"`
	Header string      `json:"header,omitempty"`
	Extra  map[int]any `json:"extra,omitempty"`

	// AliasOf names the model this entry duplicates. Aliases are accepted in requests but not listed.
	AliasOf string `json:"alias_of,omitempty"`
}

// DynamicModel represents an upstream model discovered at runtime from the
// account roster (otAQ7b). Ticket is the routing hash sent in the
// x-goog-ext-525001261-jspb header and Mode is the upstream mode category.
type DynamicModel struct {
	Name   string
	Ticket string
	Desc   string
	Mode   int
}

var MODELS = map[string]Model{
	"gemini-4-argon": {
		Mode:   8,
		Think:  4,
		Header: "95a4c0abcba24364",
		Desc:   "Frontier model for complex tasks (Gemini 4 Argon, requires Google AI Pro cookie)",
	},
	"argon": {
		Mode:    8,
		Think:   4,
		Header:  "95a4c0abcba24364",
		Desc:    "Alias for gemini-4-argon",
		AliasOf: "gemini-4-argon",
	},
	"gemini-4": {
		Mode:    8,
		Think:   4,
		Header:  "95a4c0abcba24364",
		Desc:    "Alias for gemini-4-argon",
		AliasOf: "gemini-4-argon",
	},
	"gemini-helium": {
		Mode:   1,
		Think:  4,
		Header: "56fdd199312815e2",
		Desc:   "Everyday help and agentic workflows (Gemini Helium, formerly 4 Hydrogen)",
	},
	"helium": {
		Mode:    1,
		Think:   4,
		Header:  "56fdd199312815e2",
		Desc:    "Alias for gemini-helium",
		AliasOf: "gemini-helium",
	},
	"gemini-4-hydrogen": {
		Mode:    1,
		Think:   4,
		Header:  "56fdd199312815e2",
		Desc:    "Alias for gemini-helium (upstream renamed Hydrogen to Helium)",
		AliasOf: "gemini-helium",
	},
	"hydrogen": {
		Mode:    1,
		Think:   4,
		Header:  "56fdd199312815e2",
		Desc:    "Alias for gemini-helium",
		AliasOf: "gemini-helium",
	},
	"gemini-4-carbon": {
		Mode:   8,
		Think:  4,
		Header: "f44d2958d1f0189a",
		Desc:   "Long-horizon agentic reasoning (Gemini 4 Carbon, Ultra accounts)",
	},
	"carbon": {
		Mode:    8,
		Think:   4,
		Header:  "f44d2958d1f0189a",
		Desc:    "Alias for gemini-4-carbon",
		AliasOf: "gemini-4-carbon",
	},
	"gemini-carbon": {
		Mode:    8,
		Think:   4,
		Header:  "f44d2958d1f0189a",
		Desc:    "Alias for gemini-4-carbon",
		AliasOf: "gemini-4-carbon",
	},
	"gemini-4-neon": {
		Mode:   3,
		Think:  4,
		Header: "e6fa609c3fa255c0",
		Desc:   "Deeper analysis and coding (Gemini 4 Neon, Pro/Ultra accounts)",
	},
	"neon": {
		Mode:    3,
		Think:   4,
		Header:  "e6fa609c3fa255c0",
		Desc:    "Alias for gemini-4-neon",
		AliasOf: "gemini-4-neon",
	},
	"gemini-neon": {
		Mode:    3,
		Think:   4,
		Header:  "e6fa609c3fa255c0",
		Desc:    "Alias for gemini-4-neon",
		AliasOf: "gemini-4-neon",
	},
	"gemini-3.8-flash": {
		Mode:    1,
		Think:   4,
		Header:  "56fdd199312815e2",
		Desc:    "Legacy everyday slot, now served by Gemini Helium",
		AliasOf: "gemini-helium",
	},
	"gemini-3.7-flash": {
		Mode:    1,
		Think:   4,
		Header:  "56fdd199312815e2",
		Desc:    "Alias for gemini-3.8-flash (now served by Gemini Helium)",
		AliasOf: "gemini-helium",
	},
	"gemini-3.6-flash": {
		Mode:    1,
		Think:   4,
		Header:  "56fdd199312815e2",
		Desc:    "Default fallback model, now served by Gemini Helium",
		AliasOf: "gemini-helium",
	},
	"gemini-3.5-flash": {
		Mode:    1,
		Think:   4,
		Header:  "56fdd199312815e2",
		Desc:    "Alias for gemini-3.6-flash (now served by Gemini Helium)",
		AliasOf: "gemini-helium",
	},
	"gemini-3.5-flash-thinking": {
		Mode:  2,
		Think: 0,
		Desc:  "Deep thinking mode, longest output (~20k chars)",
	},
	"gemini-3.1-pro": {
		Mode:  3,
		Think: 4,
		Desc:  "Pro model (requires cookie for real routing)",
	},
	"gemini-3.1-pro-enhanced": {
		Mode:  3,
		Think: 4,
		Desc:  "Pro with enhanced output (experimental)",
		Extra: map[int]any{31: 2, 80: 3},
	},
	"gemini-auto": {
		Mode:  4,
		Think: 4,
		Desc:  "Auto model selection",
	},
	"gemini-3.5-flash-thinking-lite": {
		Mode:  5,
		Think: 0,
		Desc:  "Dynamic thinking with adaptive depth",
	},
	"gemini-flash-lite": {
		Mode:  6,
		Think: 4,
		Desc:  "Lightweight fast model",
	},
}

// Entry is a model as the listing endpoints show it.
type Entry struct {
	Name string
	Desc string
}

// List returns each distinct model once, sorted by name. With a roster it lists what the accounts
// offer; without one it lists the static registry minus its aliases.
func List(roster []DynamicModel) []Entry {
	byName := make(map[string]string)
	for _, dm := range roster {
		name, desc := dm.Name, dm.Desc
		if m, ok := MODELS[name]; ok {
			if m.AliasOf != "" {
				name, m = m.AliasOf, MODELS[m.AliasOf]
			}
			desc = m.Desc
		}
		byName[name] = desc
	}
	if len(roster) == 0 {
		for name, m := range MODELS {
			if m.AliasOf == "" {
				byName[name] = m.Desc
			}
		}
	}
	out := make([]Entry, 0, len(byName))
	for name, desc := range byName {
		out = append(out, Entry{Name: name, Desc: desc})
	}
	slices.SortFunc(out, func(a, b Entry) int { return strings.Compare(a.Name, b.Name) })
	return out
}

type Resolved struct {
	Name     string
	Mode     int
	Think    int
	Header   string
	Fallback bool
	Extra    map[int]any
}

const DefaultModelName = "gemini-3.6-flash"

// Resolve maps a requested model string to its corresponding backend configuration.
// It supports model name suffixes like "@think=N" (e.g. "gemini-3.6-flash@think=0")
// to dynamically override the model's default thinking depth without modifying the model mapping.
// Optional dynamic models discovered from the account roster are consulted when the name is not
// present in the static registry; static entries always take precedence.
func Resolve(modelName, defaultName string, dynamic ...DynamicModel) (Resolved, error) {
	if defaultName == "" {
		defaultName = DefaultModelName
	}

	var thinkOverride *int
	if idx := strings.LastIndex(modelName, "@think="); idx != -1 {
		thinkStr := modelName[idx+len("@think="):]
		modelName = modelName[:idx]
		val, err := strconv.Atoi(thinkStr)
		if err != nil {
			return Resolved{}, fmt.Errorf("invalid think level: %s", thinkStr)
		}
		thinkOverride = &val
	}

	cfg, exists := MODELS[modelName]
	fallback := false
	if !exists {
		if dm, ok := lookupDynamic(modelName, dynamic); ok {
			thinkMode := 4
			if thinkOverride != nil {
				thinkMode = *thinkOverride
			}
			return Resolved{
				Name:   dm.Name,
				Mode:   dm.Mode,
				Think:  thinkMode,
				Header: dm.Ticket,
				Extra:  nil,
			}, nil
		}
		log.Printf("Unknown model '%s', falling back to '%s'", modelName, defaultName)
		modelName = defaultName
		cfg = MODELS[defaultName]
		fallback = true
	}

	thinkMode := cfg.Think
	if thinkOverride != nil {
		thinkMode = *thinkOverride
	}

	return Resolved{
		Name:     modelName,
		Mode:     cfg.Mode,
		Think:    thinkMode,
		Header:   cfg.Header,
		Fallback: fallback,
		Extra:    cfg.Extra,
	}, nil
}

// WithEffort adds the think level an OpenAI reasoning effort asks for to a model name. A name that
// already carries @think keeps it, and an unknown effort changes nothing.
func WithEffort(modelName, effort string) string {
	if strings.Contains(modelName, "@think=") {
		return modelName
	}
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "none", "minimal", "low":
		return modelName + "@think=4"
	case "medium":
		return modelName + "@think=2"
	case "high", "xhigh", "max":
		return modelName + "@think=0"
	}
	return modelName
}

func lookupDynamic(modelName string, dynamic []DynamicModel) (DynamicModel, bool) {
	name := strings.ToLower(modelName)
	for _, dm := range dynamic {
		candidate := strings.ToLower(dm.Name)
		if candidate == name || strings.TrimPrefix(candidate, "gemini-") == name {
			return dm, true
		}
	}
	return DynamicModel{}, false
}

// DynamicNameFromDisplay converts an upstream display label such as "4 Hydrogen"
// or "3.8 Flash" into an API model name like "gemini-4-hydrogen".
// Labels without a numeric generation ("Neon", "Helium", "Auto") become
// "gemini-<label>" so newer roster entries still register automatically.
func DynamicNameFromDisplay(display string) (string, bool) {
	fields := strings.Fields(strings.TrimSpace(display))
	if len(fields) == 0 || len(fields) > 2 {
		return "", false
	}
	if fields[0][0] < '0' || fields[0][0] > '9' {
		if len(fields) == 1 {
			return slugModelName(fields[0]), true
		}
		return "", false
	}
	label := strings.ToLower(fields[1])
	label = strings.ReplaceAll(label, " ", "-")
	return "gemini-" + fields[0] + "-" + label, true
}

func slugModelName(label string) string {
	label = strings.ToLower(strings.TrimSpace(label))
	label = strings.ReplaceAll(label, " ", "-")
	return "gemini-" + label
}

// DynamicNameFromModel picks the roster field that carries a model label and
// converts it to an API model name. A label with a generation prefix ("4
// Hydrogen") wins because it is the most specific. Otherwise the category is
// preferred, since roster displays can be descriptive ("Everyday help") while
// the category holds the model name ("Helium").
func DynamicNameFromModel(category, display string) (string, bool) {
	for _, label := range []string{display, category} {
		if hasGenerationPrefix(label) {
			return DynamicNameFromDisplay(label)
		}
	}
	if name, ok := DynamicNameFromDisplay(category); ok {
		return name, true
	}
	return DynamicNameFromDisplay(display)
}

func hasGenerationPrefix(label string) bool {
	fields := strings.Fields(strings.TrimSpace(label))
	return len(fields) == 2 && fields[0][0] >= '0' && fields[0][0] <= '9'
}

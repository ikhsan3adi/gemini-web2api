package format

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/ikhsan3adi/gemini-web2api/internal/models"
)

type CannedKind string

const (
	CannedNone    CannedKind = ""
	CannedFailure CannedKind = "failure"
	CannedRefusal CannedKind = "refusal"
)

var (
	reCannedFailure = []*regexp.Regexp{
		regexp.MustCompile(`i'?m having a hard time fulfilling your request`),
		regexp.MustCompile(`sorry,? something went wrong`),
		regexp.MustCompile(`something went wrong\.? please try`),
		regexp.MustCompile(`i seem to be encountering an error`),
		regexp.MustCompile(`i encountered an error doing what you asked`),
		regexp.MustCompile(`an error occurred\.? please try`),
		regexp.MustCompile(`i'?m unable to (?:process|complete) (?:that|this|your) request right now`),
	}
	reCannedRefusal = []*regexp.Regexp{
		regexp.MustCompile(`i'?m (?:just )?a language model,? (?:and|so) (?:i )?can'?t help`),
		regexp.MustCompile(`i'?m not able to help with that,? as i'?m only a language model`),
		regexp.MustCompile(`i'?m a text-based ai,? (?:and|so) that is outside of my capabilities`),
		regexp.MustCompile(`i can'?t assist (?:you )?with that,? as i'?m only a language model`),
	}
	reLeadFailure = []*regexp.Regexp{
		regexp.MustCompile(`\bi (?:cannot|can'?t|am unable to|'?m unable to|am not able to|'?m not able to) (?:execute|make|call|run|perform|use|access)(?: any| the)?(?: additional| more| further| file)? (?:tool|function)`),
		regexp.MustCompile(`\b(?:tool|function)[ -]call(?:ing)?s? (?:limit (?:has been |was )?reached|are exhausted|have been exhausted)`),
		regexp.MustCompile(`\bmaximum (?:number of )?(?:tool calls|tool call limit|call limit|limit) (?:has been |was )?reached`),
		regexp.MustCompile(`\bi(?: am|'m)? (?:unable|not able|cannot|can'?t)\b.{0,120}\b(?:tools?|tool calls?) (?:are|is) (?:currently |temporarily )?(?:unavailable|disabled|not available)`),
		regexp.MustCompile(`\b(?:tools?|tool calls?) (?:are|is) (?:currently |temporarily )?(?:unavailable|disabled|not available)\b.{0,120}\bi(?: am|'m)? (?:unable|not able|cannot|can'?t)\b`),
		regexp.MustCompile(`\bi(?: am|'m)? (?:unable|not able|cannot|can'?t) to (?:run|use|access|call|execute)\b[^.]{0,60}\btools?\b`),
		regexp.MustCompile(`\bwithout (?:tool|file) access\b`),
	}
	// The model looked for the client's tools among its native ones. These name the model's own surroundings,
	// so an answer that merely reports something as missing does not match.
	reUndeclared = []*regexp.Regexp{
		regexp.MustCompile(`\bnot\b.{0,40}\b(?:available|callable|exposed|bound|accessible|present|declared)\b.{0,40}\b(?:to me\b|here\b|in (?:my|this) (?:active |current |own |native )?(?:tool|function|environment|session|context|declaration))`),
		regexp.MustCompile(`\bmy (?:active |current |native )?(?:tool|function) declarations\b`),
	}
	reTutorialPhrasing = []*regexp.Regexp{
		regexp.MustCompile(`\byou can (?:use|make|apply|follow|add|update)\b`),
		regexp.MustCompile(`\bhere (?:are|is) (?:the )?(?:changes|updates|code|steps)\b`),
		regexp.MustCompile(`\bfollow(?:ing)? (?:these )?steps\b`),
		regexp.MustCompile(`\b(?:add|include|use) the following\b`),
		regexp.MustCompile(`\bto (?:complete|fulfill|accomplish) (?:your|this|the) request\b`),
	}
)

const cannedLeadChars = 200
const cannedMaxChars = 300
const undeclaredLeadChars = 700

// ClassifyCannedReply flags model replies that are transient failures or
// refusals instead of a real answer.
func ClassifyCannedReply(text string) CannedKind {
	t := strings.ToLower(strings.TrimSpace(text))
	t = strings.ReplaceAll(t, "\u2019", "'")
	if t == "" {
		return CannedNone
	}

	lead := t
	if len(lead) > cannedLeadChars {
		lead = lead[:cannedLeadChars]
	}
	for _, re := range reLeadFailure {
		if re.MatchString(lead) {
			return CannedRefusal
		}
	}
	head := t
	if len(head) > undeclaredLeadChars {
		head = head[:undeclaredLeadChars]
	}
	for _, re := range reUndeclared {
		if re.MatchString(head) {
			return CannedRefusal
		}
	}
	if len(t) > cannedMaxChars {
		return CannedNone
	}
	for _, re := range reCannedFailure {
		if re.MatchString(t) {
			return CannedFailure
		}
	}
	for _, re := range reCannedRefusal {
		if re.MatchString(t) {
			return CannedRefusal
		}
	}
	return CannedNone
}

// LooksLikeTutorial reports prose that explains how to make a change instead
// of using the provided tools.
func LooksLikeTutorial(text string) bool {
	t := strings.ToLower(text)
	if len(t) > 600 {
		t = t[:600]
	}
	if !strings.Contains(t, "```") {
		return false
	}
	for _, re := range reTutorialPhrasing {
		if re.MatchString(t) {
			return true
		}
	}
	return false
}

// UnreadToolCallNote asks for a tool call again that could not be read.
const UnreadToolCallNote = "\n\n[Correction requested by the client]\n" +
	"Your previous reply held a tool_call block that is not valid JSON, so nothing was run. Write the same call again: " +
	"escape every double quote, backslash and line break inside strings and close every bracket. Reply with only the tool_call block."

// HasUnreadToolCall reports a reply whose tool_call blocks are all broken beyond repair.
func HasUnreadToolCall(text string, calls []models.OpenAIToolCall) bool {
	if len(calls) > 0 {
		return false
	}
	for _, m := range reToolFenceOpen.FindAllStringSubmatch(text, -1) {
		if tag := strings.ToLower(strings.ReplaceAll(m[1], "-", "_")); tag == "tool_call" || tag == "function_call" {
			return true
		}
	}
	return false
}

// ToolCorrectiveNote returns an extra instruction to retry a tool-enabled
// turn, or "" when the reply does not need correction.
func ToolCorrectiveNote(kind CannedKind, tutorial bool, toolChoice any, toolCalls []models.OpenAIToolCall) string {
	requiredName, named := requestedToolName(toolChoice)
	if len(toolCalls) > 0 && !tutorial && kind == CannedNone {
		if !named || callsIncludeTool(toolCalls, requiredName) {
			return ""
		}
	}

	var notes []string
	switch kind {
	case CannedFailure, CannedRefusal:
		notes = append(notes, "Your previous reply was a canned failure or refusal. The tools above are real and the client executes them. Do not claim that tools, filesystem, shell, or network access is unavailable.")
	}
	if tutorial {
		notes = append(notes, "Your previous reply described changes instead of performing them. Use the available tools now and output only tool_call blocks.")
	}
	if named && len(toolCalls) > 0 && !callsIncludeTool(toolCalls, requiredName) {
		notes = append(notes, fmt.Sprintf("The client required the tool %q, but the previous reply called %s.", requiredName, calledToolNames(toolCalls)))
	}
	if len(toolCalls) == 0 {
		switch {
		case named:
			notes = append(notes, fmt.Sprintf("The client required the tool %q and the previous reply called none.", requiredName))
		case requiredToolChoice(toolChoice):
			notes = append(notes, "The client required a tool call and the previous reply contained none.")
		case kind == CannedNone && !tutorial:
			return ""
		}
	}
	if len(notes) == 0 {
		return ""
	}
	notes = append(notes, "Respond with one or more tool_call blocks in the exact format shown above, with no prose.")
	return "\n\n[Correction requested by the client]\n" + strings.Join(notes, " ")
}

func requiredToolChoice(toolChoice any) bool {
	if s, ok := toolChoice.(string); ok {
		return s == "required"
	}
	_, named := requestedToolName(toolChoice)
	return named
}

func requestedToolName(toolChoice any) (string, bool) {
	m, ok := toolChoice.(map[string]any)
	if !ok {
		return "", false
	}
	if t, _ := m["type"].(string); t != "" && t != "function" {
		return "", false
	}
	fn, ok := m["function"].(map[string]any)
	if !ok {
		return "", false
	}
	name, _ := fn["name"].(string)
	return name, name != ""
}

func callsIncludeTool(calls []models.OpenAIToolCall, name string) bool {
	for _, call := range calls {
		if call.Function.Name == name {
			return true
		}
	}
	return false
}

func calledToolNames(calls []models.OpenAIToolCall) string {
	var names []string
	seen := make(map[string]bool, len(calls))
	for _, call := range calls {
		name := call.Function.Name
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		names = append(names, fmt.Sprintf("%q", name))
	}
	if len(names) == 0 {
		return "no tool"
	}
	return strings.Join(names, ", ")
}

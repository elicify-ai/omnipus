// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Epic #2181 (delegation control), test 3 of the spec's test plan
// (docs/internal/specs/delegation-control-2181-spec.md §11): B3 — the
// `delegate` tool description must name the tree stop.
//
// PLAN (elicify-test-writing step 1)
//
//   - Behaviour under test: every `stop_all` mention an agent reads in the
//     delegate tool definition says it stops the helper AND every helper
//     under it; no sentence offers stop_all as the way to stop "it" alone.
//   - Specification source (the only oracle — never the implementation):
//     spec §4 US-1 Acceptance Scenario 2, §10 BDD scenario "Tool
//     description names the tree stop" ("Then each stop_all mention is
//     followed by 'and every helper under it'"), §12 FR-003.
//   - Unit boundary: the tool definition text itself — Description() and
//     the `action` parameter's description string. Both are what an agent
//     reads. The enum value list in Parameters() is deliberately NOT
//     scanned: an enum entry is a value name, not a sentence that claims
//     anything, so FR-003 ("every stop_all MENTION ... MUST say it stops")
//     cannot apply to it.
//   - Expected values: derived from the spec's own BDD row wording (the
//     phrase "every helper under it"), not from today's text.
//   - What would break this (mutations, deferred to CHECK per RED scope):
//     re-adding "stop_all to stop it" without the tree phrase; moving the
//     tree phrase out of the stop_all sentence.
//   - Known gap: the spec fixes the required phrase but not the whole
//     sentence; this test pins the phrase within the stop_all sentence,
//     exactly as the BDD row states it.
//
// RED expectation on release f3b441f5: the description carries at least two
// mentions without the tree phrase ("stop_all to stop it and its helpers"
// in the status/redirect sentence; "stop_all to stop it" in the
// redirect/3p sentence — both named by spec §3), so this test must FAIL on
// release, and pass only after the description fix.

package tools

import (
	"strings"
	"testing"
)

// delegate2181StopAllSentenceWindows returns, for every occurrence of
// "stop_all" in text, the remainder of the sentence the occurrence sits in
// (up to the next ". " sentence boundary or end of text). FR-003's
// "every mention must say it stops the helper and every helper under it"
// is checkable inside that window; anything the occurrence shares a
// sentence with is in scope, anything after the sentence is not.
func delegate2181StopAllSentenceWindows(text string) []string {
	var windows []string
	rest := text
	offset := 0
	for {
		at := strings.Index(rest, "stop_all")
		if at < 0 {
			break
		}
		abs := offset + at
		end := strings.Index(text[abs:], ". ")
		if end < 0 {
			end = len(text) - abs
		}
		windows = append(windows, text[abs:abs+end])
		rest = text[abs+len("stop_all"):]
		offset = abs + len("stop_all")
	}
	return windows
}

// TestDelegateDescription_StopAllNamesTree pins spec §4 US-1 AS-2 / §10 BDD
// "Tool description names the tree stop" / §12 FR-003: each stop_all
// mention in the delegate tool definition is followed by "and every helper
// under it" within its own sentence, so no sentence offers stop_all as the
// way to stop "it" alone.
func TestDelegateDescription_StopAllNamesTree(t *testing.T) {
	dt := NewDelegateTool("", 0, 0)

	// The two surfaces an agent reads: the tool description and the action
	// parameter's description. (The enum value list is not prose — see the
	// file-header plan.)
	surfaces := map[string]string{
		"tool description":    dt.Description(),
		"action param schema": actionDescriptionFor2181(t, dt),
	}

	for surface, text := range surfaces {
		windows := delegate2181StopAllSentenceWindows(text)
		if len(windows) == 0 {
			t.Fatalf("%s: no stop_all mention found — the tool definition changed shape; "+
				"FR-003 requires every stop_all mention to name the tree stop", surface)
		}
		for _, window := range windows {
			if !strings.Contains(window, "every helper under it") {
				t.Errorf("%s: stop_all sentence %q does not say it stops the helper and every "+
					"helper under it — FR-003 / spec US-1 AS-2 requires each stop_all mention to be "+
					"followed by \"and every helper under it\"; a sentence offering stop_all to stop "+
					"\"it\" alone is the advice that stopped 11 helpers on the live instance (spec §4 US-1)",
					surface, window)
			}
		}
	}
}

// actionDescriptionFor2181 extracts the `action` parameter's description
// string from the tool's parameter schema.
func actionDescriptionFor2181(t *testing.T, dt *DelegateTool) string {
	t.Helper()
	params := dt.Parameters()
	props, ok := params["properties"].(map[string]any)
	if !ok {
		t.Fatal("delegate Parameters() has no properties map")
	}
	action, ok := props["action"].(map[string]any)
	if !ok {
		t.Fatal("delegate Parameters() has no action property")
	}
	desc, ok := action["description"].(string)
	if !ok || desc == "" {
		t.Fatal("delegate action property has no description string")
	}
	return desc
}

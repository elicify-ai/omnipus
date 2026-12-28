// Omnipus — unit tests for the four interaction verbs (D2 Stream B).
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// NO BROWSER IS NEEDED FOR ANYTHING IN THIS FILE. Everything here is
// argument validation and error wording — the half of each tool that runs
// BEFORE any CDP round trip, and therefore the half a fast unit suite can
// hold to account. The real-Chrome behaviour (a change event actually firing,
// a hover not clicking) lives in interact_e2e_test.go.

package browser

import (
	"context"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestPressKey_TakesTextAsLocator is the spec's tool table row for
// browser_press_key: `key (any key or combination), L` — it takes a locator
// of ANY kind, text included. `key` is the value dispatched; `text` names the
// element to press it on. The table's L is the requirement: press_key names
// its target the same way the other locator tools do.
func TestPressKey_TakesTextAsLocator(t *testing.T) {
	// parseLocatorArgs with textIsLocator=true — the call the tool itself
	// makes — reads `text` as the locator.
	loc, err := parseLocatorArgs("browser_press_key", map[string]any{"text": "Submit"}, true)
	if err != nil {
		t.Fatalf("parseLocatorArgs refused a text locator on browser_press_key: %v", err)
	}
	if loc.Text != "Submit" {
		t.Errorf("browser_press_key did not read `text` as the locator (got %q); the table gives "+
			"it L, so text names the element the key is pressed on", loc.Text)
	}

	// validateLocator accepts it too: the text locator is a full citizen, not
	// a tolerated special case.
	if _, verr := validateLocator("browser_press_key", Locator{Text: "Submit"}); verr != nil {
		t.Fatalf("validateLocator refused a text locator on browser_press_key: %v", verr)
	}
}

// TestPressKey_UnknownKeyErrorsAndIsNeverTyped pins the refused side of the
// accepted set, and the error's honest shape.
//
// The dangerous failure here is not the error — it is the ABSENCE of one. A
// fall-through that typed the unrecognised name as literal text would put
// "Banana" into whatever field had focus: a plausible-looking, silent, wrong
// action that no error surface would ever mention.
func TestPressKey_UnknownKeyErrorsAndIsNeverTyped(t *testing.T) {
	// A single printable character IS a key (the table: "any key or
	// combination"; S-050.13 presses "a") — accepted and dispatched, never
	// refused with the named keys.
	keys, _, err := parseKeySpec("a")
	if err != nil {
		t.Fatalf("parseKeySpec(\"a\") refused a single character, which is a key: %v", err)
	}
	if keys != "a" {
		t.Errorf("parseKeySpec(\"a\") would dispatch %q, want \"a\"", keys)
	}

	for _, tc := range []struct{ spec, unknownPart string }{
		{"Banana", "Banana"},
		{"Ctrl+Banana", "Banana"},
	} {
		sent, _, specErr := parseKeySpec(tc.spec)
		if specErr == nil {
			t.Errorf("parseKeySpec(%q) accepted an unrecognised key and would dispatch %q", tc.spec, sent)
			continue
		}
		if sent != "" {
			t.Errorf("parseKeySpec(%q) returned a key sequence alongside its error", tc.spec)
		}
		// M-17 names the part it could not understand — for a combination, the
		// unknown PART, not the whole spec — and offers the near matches. That
		// is how the agent corrects itself without guessing by trying text.
		const m17 = `the key "Banana" is unknown`
		if !strings.Contains(specErr.Error(), m17) {
			t.Errorf("parseKeySpec(%q) error does not name the unknown part the way M-17 says (%s); got: %s",
				tc.spec, m17, specErr)
		}
		if !strings.Contains(specErr.Error(), "Did you mean") {
			t.Errorf("parseKeySpec(%q) error does not offer near matches: %s", tc.spec, specErr)
		}
	}

	// An empty spec has its own plain answer: say what is missing.
	keys, _, err = parseKeySpec("")
	if err == nil {
		t.Fatalf("parseKeySpec(\"\") must be refused: there is no key to press")
	}
	if keys != "" {
		t.Errorf("parseKeySpec(\"\") returned a key sequence alongside its error")
	}
	if !strings.Contains(err.Error(), "'key' parameter is required") {
		t.Errorf("the empty-key error does not say what is missing: %s", err)
	}
}

// TestPressKey_AcceptsEveryNamedKeyAndModifier is the positive control. Without
// it the test above passes against a build that rejects everything.
func TestPressKey_AcceptsEveryNamedKeyAndModifier(t *testing.T) {
	for name := range namedKeys {
		if _, _, err := parseKeySpec(name); err != nil {
			t.Errorf("parseKeySpec(%q) rejected a key its own accepted set names: %v", name, err)
		}
	}
	for mod := range namedModifiers {
		spec := mod + "+Enter"
		_, mods, err := parseKeySpec(spec)
		if err != nil {
			t.Errorf("parseKeySpec(%q): %v", spec, err)
			continue
		}
		if len(mods) != 1 {
			t.Errorf("parseKeySpec(%q) produced %d modifiers, want 1", spec, len(mods))
		}
	}
	// Multiple modifiers compose.
	if _, mods, err := parseKeySpec("Ctrl+Shift+Enter"); err != nil || len(mods) != 2 {
		t.Errorf("parseKeySpec(\"Ctrl+Shift+Enter\") = mods %v, err %v; want 2 modifiers and no error",
			mods, err)
	}
}

// TestPressKey_AcceptedKeyNamesIsStable pins that the accepted-set rendering
// is sorted. It is read straight into an agent-facing error and into the tool
// Description the model sees every request; Go map order is randomised per
// run, so an unsorted render would make the same build produce a different
// prompt on every boot.
func TestPressKey_AcceptedKeyNamesIsStable(t *testing.T) {
	first := acceptedKeyNames()
	for i := 0; i < 20; i++ {
		if got := acceptedKeyNames(); got != first {
			t.Fatalf("acceptedKeyNames() is not stable across calls:\n  %q\n  %q", first, got)
		}
	}
	if !strings.Contains(first, "ArrowDown, ArrowLeft") {
		t.Errorf("acceptedKeyNames() does not look sorted: %q", first)
	}
}

// TestSelectOption_ValueAndLabelConflictNamesBothFields (FR-009).
//
// Both populated is an ErrLocatorConflict-shaped error naming BOTH fields —
// the same contract the Locator matrix applies to locators. Never a
// precedence rule: an agent that supplied both and got a result cannot tell
// which one ran.
func TestSelectOption_ValueAndLabelConflictNamesBothFields(t *testing.T) {
	tool := &SelectOptionTool{}
	res := tool.Execute(t.Context(), map[string]any{
		"selector": "#country",
		"value":    "de",
		"label":    "Germany",
	})
	if res == nil {
		t.Fatal("browser_select_option returned no result")
	}
	if !res.IsError {
		t.Fatalf("browser_select_option accepted both `value` and `label`. With a precedence rule "+
			"the agent gets a success it cannot interpret: it does not know which of its two "+
			"instructions was applied. The tool answered: %s", res.ForLLM)
	}
	for _, want := range []string{"value", "label"} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("the conflict error does not name %q: %s", want, res.ForLLM)
		}
	}
	// It must fail BEFORE touching the browser. This tool has a nil resolver,
	// so any attempt to resolve a turn would produce the resolver error
	// instead — its absence is the evidence.
	if strings.Contains(res.ForLLM, "resolver") {
		t.Errorf("the conflict was detected only after the turn was resolved: %s", res.ForLLM)
	}
}

// TestSelectOption_RequiresOneOfValueOrLabel is the other half of the same
// rule. Neither supplied must be an error too, or a call with no instruction
// at all silently clears the selection.
func TestSelectOption_RequiresOneOfValueOrLabel(t *testing.T) {
	tool := &SelectOptionTool{}
	res := tool.Execute(t.Context(), map[string]any{"selector": "#country"})
	if res == nil {
		t.Fatal("browser_select_option returned no result")
	}
	if !res.IsError {
		t.Fatalf("browser_select_option accepted a call naming no option at all. The tool answered: %s", res.ForLLM)
	}
	for _, want := range []string{"label", "value"} {
		if !strings.Contains(res.ForLLM, want) {
			t.Errorf("the error does not tell the agent which parameter to supply (%q): %s",
				want, res.ForLLM)
		}
	}

	// An EMPTY array is a caller error, not "absent". Reading it as absent
	// would fall through to the message above and misdescribe what happened.
	empty := tool.Execute(t.Context(), map[string]any{"selector": "#c", "label": []any{}})
	if empty == nil {
		t.Fatal("browser_select_option returned no result for an empty `label` array")
	}
	if !empty.IsError {
		t.Fatalf("an empty `label` array was accepted. The tool answered: %s", empty.ForLLM)
	}
	if !strings.Contains(empty.ForLLM, "empty") {
		t.Errorf("an empty array is reported as if the parameter were missing: %s", empty.ForLLM)
	}
}

// TestStringOrStringArray covers the shared parameter reader, including the
// present-but-empty case the two callers both depend on.
func TestStringOrStringArray(t *testing.T) {
	cases := []struct {
		name    string
		args    map[string]any
		want    []string
		present bool
		wantErr bool
	}{
		{"absent", map[string]any{}, nil, false, false},
		{"nil", map[string]any{"v": nil}, nil, false, false},
		{"string", map[string]any{"v": "a"}, []string{"a"}, true, false},
		{"array", map[string]any{"v": []any{"a", "b"}}, []string{"a", "b"}, true, false},
		{"empty array", map[string]any{"v": []any{}}, []string{}, true, false},
		{"wrong element type", map[string]any{"v": []any{"a", 3}}, nil, true, true},
		{"wrong type", map[string]any{"v": 7}, nil, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, present, err := stringOrStringArray(tc.args, "v")
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if present != tc.present {
				t.Errorf("present = %v, want %v — 'absent' and 'supplied empty' are different "+
					"caller mistakes and must not collapse into one", present, tc.present)
			}
			if !tc.wantErr && len(got) != len(tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// TestUploadFile_RequiresPath pins that a missing path is refused before any
// filesystem or CDP work.
func TestUploadFile_RequiresPath(t *testing.T) {
	tool := &UploadFileTool{}
	res := tool.Execute(t.Context(), map[string]any{"selector": "input[type=file]"})
	if res == nil {
		t.Fatal("browser_upload_file returned no result")
	}
	if !res.IsError {
		t.Fatalf("browser_upload_file accepted a call with no `path`. The tool answered: %s", res.ForLLM)
	}
	if !strings.Contains(res.ForLLM, "path") {
		t.Errorf("the error does not name the missing parameter: %s", res.ForLLM)
	}
}

// TestInteractTools_LocatorMatrixMatchesTheirSchemas is the cross-check
// between the two places a tool's accepted locators are declared: the
// per-tool matrix resolveTarget enforces, and the JSON schema the model reads.
//
// They are separate declarations, so they can disagree — and the disagreement
// is silent in the direction that matters: a schema advertising `text` on a
// tool whose matrix rejects it teaches the model to make a call that always
// fails.
// TestInteractTools_LocatorKindsMatchTheirSchemas moves
// TestInteractTools_LocatorMatrixMatchesTheirSchemas. The matrix is gone; the
// rule it pinned is now: every tool with a locator takes ALL kinds, except
// text on browser_type (whose text argument is what gets typed). What a
// tool's schema offers must still be what it accepts — checked per tool,
// against the same validation the new search runs.
func TestInteractTools_LocatorKindsMatchTheirSchemas(t *testing.T) {
	allKinds := []struct {
		what string
		loc  Locator
	}{
		{"selector", Locator{Selector: "#a"}},
		{"text", Locator{Text: "Buy"}},
		{"role+name", Locator{Role: "button", Name: "Go"}},
	}
	for _, tc := range []struct {
		name   string
		params func() map[string]any
	}{
		{"browser_select_option", (&SelectOptionTool{}).Parameters},
		{"browser_press_key", (&PressKeyTool{}).Parameters},
		{"browser_hover", (&HoverTool{}).Parameters},
		{"browser_upload_file", (&UploadFileTool{}).Parameters},
	} {
		props, _ := tc.params()["properties"].(map[string]any)
		if props == nil {
			t.Errorf("%s exposes no properties", tc.name)
			continue
		}
		if _, ok := props["text"]; !ok {
			t.Errorf("%s does not advertise `text`, but every tool with a locator takes text as a "+
				"locator kind — the capability exists and no model will find it", tc.name)
		}
		if _, ok := props["role"]; !ok {
			t.Errorf("%s does not advertise `role`, but every tool with a locator takes role+name — "+
				"the capability exists and no model will find it", tc.name)
		}
		for _, kind := range allKinds {
			if _, err := validateLocator(tc.name, kind.loc); err != nil {
				t.Errorf("%s must accept the %s locator its schema offers; got %v", tc.name, kind.what, err)
			}
		}
	}

	// browser_type: text is what gets typed — so text WITH a field locator is
	// its NORMAL use (the table's "L2; text or saved_login"): the call is
	// accepted and the field is the target. The refusal is for text with NO
	// field at all: the payload alone names nothing to type into (FR-006).
	loc, err := parseLocatorArgs("browser_type", map[string]any{"text": "hello", "selector": "#field"}, false)
	if err != nil {
		t.Errorf("browser_type refused its normal use — text plus the field to type into: %v", err)
	} else if loc.Selector != "#field" {
		t.Errorf("browser_type did not read the selector as the field (got %q)", loc.Selector)
	}
	_, err = parseLocatorArgs("browser_type", map[string]any{"text": "hello"}, false)
	if err == nil {
		t.Error("browser_type must refuse text with no field: the payload alone names nothing to type into")
	} else if !strings.Contains(err.Error(), "text is what gets typed") {
		t.Errorf("the refusal must say that text is the payload and name the field; got %q", err)
	}
}

// ---------------------------------------------------------------------------
// Order 24a — the human-control gate, which IS the write-lease membership
// ---------------------------------------------------------------------------

// TestActionTools_DeferWhenHumanControls_Table drives all four new verbs
// through Execute while a human viewer holds control.
//
// WHY THIS IS NOT JUST ANOTHER DEFERRAL TEST. Under D1 §14 rule 3 a tool takes
// the write lease IFF it is controlledResult-gated. So this table is the only
// local evidence that these four are IN the lease at all — drop the
// controlledResult call from one of them and the lease silently loses it, with
// the failure surfacing in the OTHER document's test and no explanation here.
//
// The oracle is the NON-ERROR deferral shape, not merely "it did not act": an
// agent that receives IsError on a deferral treats a temporary condition as a
// permanent one and gives up.
//
// It uses the unreachable-CDP config, so no Chrome is required: any tool that
// failed to defer would fall through to a connection error instead, which is a
// visibly different result rather than a hang.
func TestActionTools_DeferWhenHumanControls_Table(t *testing.T) {
	registry, mgr := newPermissiveRegistry(t, controlTestCfg(t))
	ctx := context.Background()

	if !mgr.Live().TakeControl(testSessionID, "human-viewer") {
		t.Fatal("test setup: taking control must succeed on an uncontrolled session")
	}

	cases := []struct {
		tool string
		args map[string]any
	}{
		{"browser_select_option", map[string]any{"selector": "#country", "label": "Germany"}},
		{"browser_press_key", map[string]any{"key": "Enter"}},
		{"browser_hover", map[string]any{"selector": "#menu"}},
	}
	for _, tc := range cases {
		t.Run(tc.tool, func(t *testing.T) {
			result := mustGetTool(t, registry, tc.tool).Execute(ctx, tc.args)
			if result == nil {
				t.Fatalf("%s returned no result", tc.tool)
			}
			if result.IsError {
				t.Fatalf("%s reported an ERROR while deferring. A deferral is a temporary, "+
					"non-error condition — an agent that reads it as a failure gives up instead of "+
					"retrying after the human releases control: %s", tc.tool, result.ForLLM)
			}
			if !strings.Contains(result.ForLLM, humanControlDeferralMarker) {
				t.Errorf("%s did not defer. Under D1 §14 rule 3 that also removes it from the "+
					"write lease, and THAT failure surfaces only in the other document's test: %s",
					tc.tool, result.ForLLM)
			}
			if !strings.Contains(result.ForLLM, tc.tool) {
				t.Errorf("%s's deferral message does not name the deferred tool: %s",
					tc.tool, result.ForLLM)
			}
		})
	}

	// browser_upload_file is NOT in the registry (FR-029), so it is exercised
	// directly. Its gate must be wired NOW rather than at registration time,
	// or the day #659 closes it ships ungated and nobody re-checks.
	t.Run("browser_upload_file", func(t *testing.T) {
		tool := &UploadFileTool{res: newFixedResolver(mgr), agentHome: t.TempDir(), restrict: true}
		result := tool.Execute(ctx, map[string]any{"selector": "input", "path": "x.txt"})
		if result == nil || result.IsError {
			t.Fatalf("browser_upload_file did not produce a non-error deferral: %+v", result)
		}
		if !strings.Contains(result.ForLLM, humanControlDeferralMarker) {
			t.Errorf("browser_upload_file is not control-gated: %s", result.ForLLM)
		}
	})
}

// TestSnapshot_DefersButAnExemptToolDoesNot is the counterpart the table above
// needs to not be vacuous — a table asserting only "the action tools defer"
// would pass on a build where EVERY browser tool defers.
//
// RE-POINTED BY ADR-085 D5 (was TestSnapshot_NotDeferredByViewer; the old name
// is left here so a grep for it lands on this explanation). It asserted the
// opposite of what it asserts now, on the strength of the capability spec's
// FR-038 ("browser_snapshot is read-only: no controlledResult, no write
// lease"). ADR-085 D5 retires the first half of that requirement by name:
//
//	"The read-only capture tools — browser_screenshot, browser_get_text,
//	 browser_snapshot — are deliberately ungated today ('they don't inject
//	 input'). Under D1 the agent keeps running, so it can screenshot the
//	 operator's login form while they type into it. D1 makes this worse, so D5
//	 is required, not optional."
//
// The handover spec's FR-033 states the consequence ("browser_screenshot,
// browser_get_text and browser_snapshot MUST consult the control gate and
// return the same non-error deferral while the wheel is held"), and FR-035
// moves them into the new CAPTURE class: gated, but still never write-leased
// and never per-call audited. The SECOND half of the old FR-038 — no write
// lease — therefore survives untouched, and is still asserted by
// snapshot_test.go::TestSnapshot_IsNotWriteClass.
//
// This wave's write-set (ADR-085 wave W1) named this file, but only
// tools_control_test.go was actually updated, which is why the retired
// expectation shipped red.
//
// Both halves are asserted rather than only the new one, so the test still
// discriminates: browser_snapshot (capture class) MUST defer, and
// browser_wait (exempt class) MUST NOT — it reaches the unreachable-CDP
// endpoint and fails there instead, which is a visibly different result.
func TestSnapshot_DefersButAnExemptToolDoesNot(t *testing.T) {
	registry, mgr := newPermissiveRegistry(t, controlTestCfg(t))
	if !mgr.Live().TakeControl(testSessionID, "human-viewer") {
		t.Fatal("test setup: taking control must succeed")
	}

	tool := &SnapshotTool{res: newFixedResolver(mgr)}
	result := tool.Execute(context.Background(), map[string]any{})
	if result == nil {
		t.Fatal("browser_snapshot returned no result")
	}
	if result.IsError {
		t.Errorf("browser_snapshot reported an ERROR while deferring. A deferral is a temporary, "+
			"non-error condition — an agent that reads it as a failure gives up instead of "+
			"resuming once the operator sends the next prompt: %s", result.ForLLM)
	}
	if !strings.Contains(result.ForLLM, humanControlDeferralMarker) {
		t.Errorf("browser_snapshot did NOT defer to a human viewer. ADR-085 D5/FR-033 moved it out "+
			"of the exempt roster and into the capture class precisely because, under D1's "+
			"'the agent keeps running' turn model, an ungated snapshot describes whatever the "+
			"operator is mid-typing into: %s", result.ForLLM)
	}
	if result.Deferred == nil || result.Deferred.Gate != "browser_control" {
		t.Errorf("browser_snapshot must carry the STRUCTURAL browser_control deferral the turn "+
			"engine's ledger reads, not only the prose: %+v", result.Deferred)
	}

	// The discriminator: an EXEMPT-class tool under the same held wheel must
	// still reach the browser and fail on the unreachable endpoint. Without
	// this half, the assertions above would pass on a build where the gate
	// swallowed every browser tool.
	waitResult := mustGetTool(t, registry, "browser_wait").
		Execute(context.Background(), map[string]any{"selector": "#anything"})
	if waitResult == nil {
		t.Fatal("browser_wait returned no result")
	}
	if waitResult.Deferred != nil {
		t.Errorf("browser_wait must carry no structural deferral either; got gate %q", waitResult.Deferred.Gate)
	}
	if strings.Contains(waitResult.ForLLM, humanControlDeferralMarker) {
		t.Errorf("browser_wait DEFERRED to a human viewer. FR-034 keeps it ungated, and if every "+
			"browser tool defers then the assertions above prove nothing about the gate "+
			"discriminating at all: %s", waitResult.ForLLM)
	}
	if !waitResult.IsError {
		t.Errorf("browser_wait must attempt real execution and fail on the unreachable CDP "+
			"endpoint; a non-error result means it was short-circuited somewhere: %s",
			waitResult.ForLLM)
	}
}

// ---------------------------------------------------------------------------
// FR-029 — held means UNREGISTERED, not unseeded
// ---------------------------------------------------------------------------

// TestUploadFile_RegisteredAndAsks is FR-036's twentieth tool: the tool is
// REGISTERED (FR-029/#659's hold ended with #659), and the shipped state this
// test pins is registration PLUS the consent gate.
//
// It lives in this file rather than scope_test.go because it was silently lost
// once already when two writers overwrote that file in the same worktree, and
// register.go's own doc comment cites it by name — a comment pointing at a
// test that does not exist is worse than no comment, because it reads as
// evidence.
//
// FR-001/FR-043: every tool follows the normal tool permission, and
// browser_upload_file has "ask" in the shipped global list — new AND existing
// installations must have it. Both halves matter: registration without the
// shipped "ask" would offer the one browser verb that carries the operator's
// files outward to every agent by default, and the shipped "ask" without
// registration would describe a tool nothing offers. Auto-approve on, none of
// them asks (FR-043); in an unattended run a settled-nothing "ask" is refused
// at once, as today.
func TestUploadFile_RegisteredAndAsks(t *testing.T) {
	registry := tools.NewToolRegistry()
	mgr := &BrowserManager{}
	if err := RegisterTools(registry, newFixedResolver(mgr), true, t.TempDir(), true); err != nil {
		t.Fatalf("RegisterTools: %v", err)
	}

	if _, ok := registry.Get("browser_upload_file"); !ok {
		t.Fatal("browser_upload_file is NOT registered. FR-036 counts it among the 20 browser " +
			"tools and FR-029's hold ended with #659 — the held-back state was a temporary " +
			"answer, not the shipped one")
	}

	// Still in the catalog: the catalog-drift test compares
	// BrowserBuiltinMetadata against coreagent's allStaticToolNames, and the
	// name must be in both — registered, and known to the policy seeds.
	var inCatalog bool
	for _, tool := range BrowserBuiltinMetadata() {
		if tool.Name() == "browser_upload_file" {
			inCatalog = true
		}
	}
	if !inCatalog {
		t.Error("browser_upload_file is absent from BrowserBuiltinMetadata. The name must stay " +
			"in the catalog or the drift test against allStaticToolNames fails and the policy " +
			"seed describes a tool nothing knows about")
	}

	// FR-043: the shipped GLOBAL permission is "ask" — consent-gated at the
	// ceiling, because attaching a host file to a page on the operator's
	// signed-in session is the one browser action that moves their data
	// outward. DefaultConfig's Sandbox.ToolPolicies is that shipped global
	// list, the one new installs ship and old installs self-heal to
	// (ReconcileToolPolicyCeiling, ADR-077).
	if got := config.DefaultConfig().Sandbox.ToolPolicies["browser_upload_file"]; got != "ask" {
		t.Errorf("shipped global policy for browser_upload_file is %q, want \"ask\" (FR-043). "+
			"Without the ceiling entry the tool resolves to the browser family's \"allow\" and "+
			"the operator's files leave the machine with nothing asked", got)
	}

	// The positive control, in the same test, so a failure above cannot be
	// read as evidence that registration is broken for everything.
	for _, name := range []string{
		"browser_select_option", "browser_press_key", "browser_hover", "browser_snapshot",
	} {
		if _, ok := registry.Get(name); !ok {
			t.Errorf("%q is NOT registered, yet it is seeded and catalogued. Every agent's policy "+
				"then resolves allow for a tool the registry cannot produce", name)
		}
	}
}

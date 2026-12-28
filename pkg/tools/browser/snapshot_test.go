// Omnipus — browser_snapshot unit tests (D2 Stream D, §10 orders 22, 23).
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// The render-level rows drive outlineOf — the path the tool runs today —
// against real pages, keeping the expected values the old renderSnapshot unit
// rows pinned (that function is gone; it was only used by its own tests). The
// cap row drives the tool itself: the surface cap is a property of the answer
// the agent receives.

package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/chromedp/cdproto/accessibility"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// ---------------------------------------------------------------------------
// The outline rows. The old renderSnapshot unit tests went away with the
// function they pinned ("only used by its own tests"); the same expected
// values are asserted here through outlineOf — the path the tool runs —
// against real pages (TestSnapshot_RoutedThroughSensitive-Replacer and
// TestSnapshot_ReturnsFieldValuesByDefault run through outlineOf and keep
// their expected values; every other TestSnapshot_* with the same dependency
// moves the same way).
// ---------------------------------------------------------------------------

// snapshotOutline opens the page and returns the outline the tool builds:
// outlineOf's lines, joined. html names the page; the tab is the session's own.
func snapshotOutline(t *testing.T, html string) ([]outlineLine, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(html))
	}))
	t.Cleanup(srv.Close)
	registry, mgr := newPermissiveRegistry(t, testBrowserCfg(t))
	nav := mustGetTool(t, registry, "browser_navigate")
	navRes := nav.Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, navRes.IsError,
		"test setup: opening the page failed; the tool answered: %s", navRes.ForLLM)
	tabCtx, err := mgr.Session(testSessionID)
	require.NoError(t, err)
	c, stop := startTabCall(mgr, context.Background(), tabCtx, mgr.PageTimeout())
	defer stop()
	pages := newPageFrames(c)
	defer pages.close()
	require.NoError(t, pages.lookWhenLoaded())
	lines, err := outlineOf(pages, "browser_snapshot", "")
	require.NoError(t, err)
	require.NotEmpty(t, lines, "an outline of a real page is never empty")
	var all strings.Builder
	for _, l := range lines {
		all.WriteString(l.text)
	}
	return lines, all.String()
}

// TestSnapshot_Outline_RolesNamesHandles: the outline names what a thing IS
// (role), what it SAYS (name) and what it HOLDS (value), with the per-(role,
// name) occurrence handle, indented under its parent. Same expected values as
// the old renderSnapshot row.
func TestSnapshot_Outline_RolesNamesHandles(t *testing.T) {
	skipIfNoBrowser(t)
	_, text := snapshotOutline(t, `<!doctype html><html><body>
	  <form>
	    <label>Email <input type="text" value="someone@example.com"></label>
	    <button>Continue</button>
	  </form>
	</body></html>`)
	for _, want := range []string{
		`textbox "Email" value="someone@example.com" index=0`,
		`button "Continue" index=0`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("rendered outline is missing %q:\n%s", want, text)
		}
	}
	// The field stands in a form and a label, and the outline shows the
	// whole nesting: both wrapper lines are there and the field is nested
	// under them (the outline's names are Chrome's, so a person comparing
	// the outline with the page finds the same structure).
	for _, want := range []string{
		"\n" + snapshotIndent + "form",
		"\n" + strings.Repeat(snapshotIndent, 2) + "LabelText",
		"\n" + strings.Repeat(snapshotIndent, 3) + `textbox "Email" value="someone@example.com" index=0`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the outline does not show the page's own nesting (%q missing):\n%s", want, text)
		}
	}
}

// TestSnapshot_Outline_ReturnsFieldValuesByDefault (FR-018) is the operator
// ruling, asserted with a FIXED oracle: a filled field's value IS present,
// unconditionally. Moved to outlineOf with the same expected values; the audit
// count still says how many values went out.
func TestSnapshot_Outline_ReturnsFieldValuesByDefault(t *testing.T) {
	skipIfNoBrowser(t)
	lines, text := snapshotOutline(t, `<!doctype html><html><body>
	  <input type="text" aria-label="Password" value="hunter2">
	</body></html>`)
	if !strings.Contains(text, `value="hunter2"`) {
		t.Errorf("a filled field's value is NOT in the snapshot. Values are emitted "+
			"unconditionally by operator ruling (FR-018); if that has been reversed it must be "+
			"reversed in the ruling, not here:\n%s", text)
	}
	render, err := outlinePart("browser_snapshot", lines, 0, 1<<20)
	require.NoError(t, err)
	if render.ValueNodes != 1 {
		t.Errorf("ValueNodes = %d, want 1 — the audit event's value_nodes_emitted count is what "+
			"tells an operator a capture carried field contents at all", render.ValueNodes)
	}
}

// TestSnapshot_Outline_IgnoredNodesDroppedChildrenSurvive: a wrapper Chrome
// ignores must not become a line of its own, and its children must not be
// lost with it — they sit at the depth the wrapper would have had. Chrome
// renders a plain <div> as "generic" (measured, not ignored), so the fixture
// uses the two wrappers Chrome really ignores, both measured: the
// presentation role and a display:contents box.
func TestSnapshot_Outline_IgnoredNodesDroppedChildrenSurvive(t *testing.T) {
	skipIfNoBrowser(t)
	_, text := snapshotOutline(t, `<!doctype html><html><body>
	  <div role="presentation"><button>Buy</button></div>
	  <div style="display:contents"><button>Contents</button></div>
	</body></html>`)
	for _, want := range []string{
		`button "Buy" index=0`,
		`button "Contents" index=0`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("a visible node inside an ignored wrapper was LOST. Dropping an ignored "+
				"wrapper must not drop its subtree — that deletes most of a real page:\n%s", text)
		}
	}
	// Neither ignored wrapper was rendered as its own line.
	if strings.Contains(text, "generic") {
		t.Errorf("an ignored wrapper was rendered as its own line:\n%s", text)
	}
	// Each surviving button sits at the wrapper's own depth (a direct child
	// of the page here), not one deeper under a parent that is not shown.
	for _, want := range []string{
		"\n" + snapshotIndent + `button "Buy" index=0`,
		"\n" + snapshotIndent + `button "Contents" index=0`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the surviving child is not at the ignored wrapper's own depth:\n%s", text)
		}
	}
}

// TestSnapshot_Outline_HandleIsPerRoleNameOccurrence is FR-016, and it is the
// assertion the whole handle contract rests on: the action tools' `index`
// disambiguates among the elements matching a given role+name, so the outline
// must render the per-(role, name) occurrence. A global line number would
// render a handle that LOOKS usable and resolves to the wrong element.
func TestSnapshot_Outline_HandleIsPerRoleNameOccurrence(t *testing.T) {
	skipIfNoBrowser(t)
	_, text := snapshotOutline(t, `<!doctype html><html><body>
	  <button>Remove</button>
	  <a href="#d">Details</a>
	  <button>Remove</button>
	</body></html>`)
	if strings.Count(text, `button "Remove" index=0`) != 1 {
		t.Errorf("the first \"Remove\" button is not index=0:\n%s", text)
	}
	if strings.Count(text, `button "Remove" index=1`) != 1 {
		t.Errorf("the second \"Remove\" button is not index=1. If the handle were a global line "+
			"number it would read index=3 here, and browser_click{role:\"button\", name:\"Remove\", "+
			"index:3} would be out of range — or, on a page with four Remove buttons, would click "+
			"the wrong one:\n%s", text)
	}
	// The unrelated link restarts its own counter — proof the counter is keyed
	// on (role, name) rather than shared across the document.
	if !strings.Contains(text, `link "Details" index=0`) {
		t.Errorf("the index counter is not per (role, name):\n%s", text)
	}
}

// TestChokePoint_PerSurfaceCap_Snapshot (FR-017) moves to the tool's own
// result: a 4,001-node page is answered within the shared surface cap, valid
// UTF-8, whole nodes only, with the TOP of the tree retained. The old
// "[truncated at …]" marker belonged to the removed renderSnapshot format; the
// live path answers with the part that fits (fitText), so the cap is asserted
// by the size and the shape of what comes back.
// markerRe reads the continuation marker a cut snapshot answer ends with:
// "[characters 0 to 63999 of 153210; go on with from: 64000]". FR-029: a cut
// answer names the total and the `from` that goes with it.
var markerRe = regexp.MustCompile(`\[characters (\d+) to (\d+) of (\d+); go on with from: (\d+)\]`)

func TestChokePoint_PerSurfaceCap_Snapshot(t *testing.T) {
	skipIfNoBrowser(t)
	// The page carries 9,000 named buttons. Each button has an accessible NAME
	// (the aria-label) and inner text (第一); the outline renders the name.
	// 9,000 of them put the outline far over 64,000 characters, so the cap
	// really fires — 4,000 did not: that whole tree fit under the cap and the
	// row exercised nothing.
	var b strings.Builder
	b.WriteString("<!doctype html><html><body>")
	for i := 0; i < 9000; i++ {
		fmt.Fprintf(&b, `<button aria-label="ボタン%d">第一</button>`, i)
	}
	b.WriteString("</body></html>")

	registry, _ := newPermissiveRegistry(t, testBrowserCfg(t))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(b.String()))
	}))
	t.Cleanup(srv.Close)
	nav := mustGetTool(t, registry, "browser_navigate")
	navRes := nav.Execute(context.Background(), map[string]any{"url": srv.URL})
	require.False(t, navRes.IsError,
		"test setup: opening the page failed; the tool answered: %s", navRes.ForLLM)

	res := mustGetTool(t, registry, "browser_snapshot").Execute(context.Background(), map[string]any{})
	require.NotNil(t, res)
	require.False(t, res.IsError, "a big page is answered, not refused: %s", res.ForLLM)

	// FR-029: "The limit counts the text alone" — in CHARACTERS, never bytes.
	// What the tool puts around the text (the continuation marker) comes on
	// top, so the bound is the cap plus a marker's room. A byte measure here
	// flags correct answers: this page's Japanese names make the byte count
	// run far past the character count.
	runes := utf8.RuneCountInString(res.ForLLM)
	if runes > maxPartChars+200 {
		t.Errorf("the answer carries %d characters, beyond the %d-character surface cap plus the marker",
			runes, maxPartChars)
	}
	if !utf8.ValidString(res.ForLLM) {
		t.Error("the capped answer is not valid UTF-8 — a mid-character cut")
	}

	// FR-029: a cut answer says so and names where to read on — the marker
	// carries the total and the `from`. The total being BIGGER than the cap
	// proves the cap fired rather than the page happening to be small; the
	// part being the FIRST characters is the "its first 64,000" promise.
	m := markerRe.FindStringSubmatch(res.ForLLM)
	if m == nil {
		r := []rune(res.ForLLM)
		tail := r
		if len(tail) > 300 {
			tail = tail[len(tail)-300:]
		}
		t.Fatalf("a page over the cap must name the cut with total and from (FR-029); "+
			"the answer ends with: …%s", string(tail))
	}
	total, _ := strconv.Atoi(m[3])
	to, _ := strconv.Atoi(m[2])
	if total <= maxPartChars {
		t.Errorf("the marker's total is %d — not over the %d-character cap, so the cap never fired",
			total, maxPartChars)
	}
	if to >= maxPartChars {
		t.Errorf("the returned part runs to character %d — the first %d characters were promised",
			to, maxPartChars)
	}

	// The TOP of the tree survives — that is what makes the retained portion
	// worth having: the agent sees which page it is on. The button's NAME is
	// the aria-label, not its inner text, so the head is named ボタン0. When
	// the name is missing the outline itself is printed, so the row shows
	// what the tool answered instead of only that it disagreed.
	if !strings.Contains(res.ForLLM, "ボタン0") {
		head := strings.SplitN(strings.TrimRight(res.ForLLM, "\n"), "\n", 26)
		t.Errorf("the cap dropped the top of the tree (ボタン0 is nowhere in the answer; "+
			"%d button lines exist). Keeping the tail instead of the head would leave the "+
			"agent with the bottom of a page and no idea what page it is. The first lines:\n%s",
			strings.Count(res.ForLLM, "button "), strings.Join(head, "\n"))
	}

	// Whole nodes on every complete NAMED line: the index= handle belongs to a
	// (role, name) pair and is never cut away. An UNNAMED node (a wrapper, a
	// generic container) carries no handle by design — there is nothing for
	// index to disambiguate. FR-029 promises a cut at a CHARACTER boundary,
	// which may fall inside the last line — only the lines before it must be
	// complete. The page's root line names the page and carries no handle.
	body := markerRe.ReplaceAllString(res.ForLLM, "")
	lines := strings.Split(strings.TrimRight(body, "\n"), "\n")
	for i, line := range lines {
		if line == "" || strings.HasPrefix(line, "RootWebArea") || i == len(lines)-1 {
			continue
		}
		if strings.Contains(line, "\"") && !strings.Contains(line, "index=") {
			at := line
			if len(at) > 120 {
				at = at[:120]
			}
			t.Errorf("a rendered line lost its index= handle: %q", at)
			break
		}
	}

	// The cap the tool applies is the shared per-answer constant, not a
	// private number that goes stale silently the day that constant moves.
	if maxPartChars != config.DefaultBuiltinSuccessCap {
		t.Errorf("maxPartChars = %d but config.DefaultBuiltinSuccessCap = %d — the cap must be "+
			"the shared constant, or it goes stale silently the day that constant moves",
			maxPartChars, config.DefaultBuiltinSuccessCap)
	}
}

// TestSnapshot_Outline_RoutedThroughSensitiveReplacer (FR-027) — defence in
// depth only, and both halves asserted honestly: a registered credential
// plaintext IS substituted in the outline lines, and an arbitrary form value
// is NOT — the replacer substitutes REGISTERED credential plaintexts and
// nothing else.
func TestSnapshot_Outline_RoutedThroughSensitiveReplacer(t *testing.T) {
	skipIfNoBrowser(t)
	prev := sensitiveReplacer.Load()
	t.Cleanup(func() { sensitiveReplacer.Store(prev) })
	SetSensitiveDataReplacer(strings.NewReplacer("sk-live-abc123", "[FILTERED]"))

	_, text := snapshotOutline(t, `<!doctype html><html><body>
	  <input type="text" aria-label="API key" value="sk-live-abc123">
	  <input type="text" aria-label="Card number" value="4111111111111111">
	</body></html>`)

	if strings.Contains(text, "sk-live-abc123") {
		t.Errorf("a REGISTERED credential plaintext survived into the outline:\n%s", text)
	}
	if !strings.Contains(text, "[FILTERED]") {
		t.Errorf("the replacer did not run at all:\n%s", text)
	}
	if !strings.Contains(text, "4111111111111111") {
		t.Error("an arbitrary form value was removed. That is NOT what this control does, and a " +
			"test asserting it would misrepresent the tool's disclosure posture: the replacer " +
			"substitutes REGISTERED credential plaintexts and nothing else")
	}
}

// TestSnapshot_Outline_NilReplacerPassesThrough — the replacer is legitimately
// unset (filtering disabled, or a tool constructed outside the agent loop),
// and that must not panic or blank the outline.
func TestSnapshot_Outline_NilReplacerPassesThrough(t *testing.T) {
	skipIfNoBrowser(t)
	prev := sensitiveReplacer.Load()
	t.Cleanup(func() { sensitiveReplacer.Store(prev) })
	sensitiveReplacer.Store(nil)

	_, text := snapshotOutline(t, `<!doctype html><html><body><button>Go</button></body></html>`)
	if !strings.Contains(text, `button "Go"`) {
		t.Errorf("output was lost with no replacer installed: %q", text)
	}
}

// axValue builds an accessibility.Value carrying a JSON string, the shape CDP
// actually sends.
func axValue(s string) *accessibility.Value {
	raw, _ := json.Marshal(s)
	return &accessibility.Value{Value: raw}
}

// axNode builds one node. children are wired by the caller.
func axNode(id, role, name, value string, ignored bool, children ...string) *accessibility.Node {
	n := &accessibility.Node{
		NodeID:  accessibility.NodeID(id),
		Ignored: ignored,
		Role:    axValue(role),
		Name:    axValue(name),
	}
	if value != "" {
		n.Value = axValue(value)
	}
	for _, c := range children {
		n.ChildIDs = append(n.ChildIDs, accessibility.NodeID(c))
	}
	return n
}

// TestSnapshot_SchemaHasNoIncludeValues pins the ABSENCE of the parameter.
// A parameter that exists but must always be true is worse than none: an
// operator reading the schema would believe there is a control. The values
// ride by default (FR-041), so no such control exists to offer.
//
// The tool's own arguments are exactly the three the tool table gives it
// (FR-014, FR-021): find, from and frame. A fourth argument here would be a
// control the spec never granted.
func TestSnapshot_SchemaHasNoIncludeValues(t *testing.T) {
	schema := (&SnapshotTool{}).Parameters()
	props, _ := schema["properties"].(map[string]any)
	if _, ok := props["include_values"]; ok {
		t.Error("browser_snapshot's schema advertises include_values. FR-041 returns field " +
			"values by default, as today, so this parameter would be a control that does nothing")
	}
	for _, want := range []string{"find", "from", "frame"} {
		if _, ok := props[want]; !ok {
			t.Errorf("browser_snapshot's schema has no %q argument — the tool table gives the "+
				"tool find, from and frame (FR-014, FR-021)", want)
		}
	}
	if len(props) != 3 {
		t.Errorf("browser_snapshot takes exactly find, from and frame, but its schema declares %v", props)
	}
}

// TestSnapshot_AuditEventNameMatchesContractPattern (FR-028, SC-009).
//
// The AuditEntry contract pins the event-name shape. A dotted or
// capitalised name does not merely look untidy — a schema-invalid row blanks
// the operator's WHOLE Audit Log view rather than being skipped, so one bad
// event name costs them every other record too.
func TestSnapshot_AuditEventNameMatchesContractPattern(t *testing.T) {
	pattern := regexp.MustCompile(`^[a-z_]+$`)
	for _, name := range []string{audit.EventBrowserSnapshot, audit.EventBrowserUploadFile} {
		if !pattern.MatchString(name) {
			t.Errorf("audit event %q does not match %s. The AuditEntry contract permits dots as of "+
				"#667, but underscore-only satisfies BOTH the contract and FR-058 and needs no "+
				"adjudication between them", name, pattern)
		}
	}
	if audit.EventBrowserSnapshot != "browser_snapshot" {
		t.Errorf("the snapshot audit event is %q; it must equal the TOOL name so an operator "+
			"filtering the Audit Log by what they saw in the chat thread finds it",
			audit.EventBrowserSnapshot)
	}
	if audit.EventBrowserUploadFile != "browser_upload_file" {
		t.Errorf("the upload audit event is %q, want \"browser_upload_file\"",
			audit.EventBrowserUploadFile)
	}
}

// TestSnapshot_IsNotWriteClass (FR-038, amended by ADR-085 FR-035 into the
// three-way action/capture/exempt split) is the structural half of the
// classification, asserted against the same rosters the audit biconditional
// test reads — so the snapshot cannot drift into the wrong class without
// both tests noticing. browser_snapshot moved from "read-only/exempt" to
// CAPTURE under ADR-085: it now DOES call controlledResult (a human's typed
// credential could otherwise leak through an accessibility-tree read), but
// still calls neither the write lease nor recordBrowserAction.
func TestSnapshot_IsNotWriteClass(t *testing.T) {
	if writeClassBrowserTools["browser_snapshot"] {
		t.Error("browser_snapshot is classified action/write-class. It must call controlledResult " +
			"but neither the write lease nor recordBrowserAction (ADR-085 FR-035 capture-class): " +
			"it answers 'what is on the page' but never fights another tool for the lease")
	}
	if !captureBrowserTools["browser_snapshot"] {
		t.Error("browser_snapshot must be in captureBrowserTools (ADR-085 FR-035) — it is " +
			"control-gated (unlike browser_list_tabs/browser_wait/browser_handle_dialog) but never " +
			"leased or per-call audited")
	}
	if exemptBrowserTools["browser_snapshot"] {
		t.Error("browser_snapshot must NOT be in exemptBrowserTools any more — ADR-085 moved it to " +
			"capture-class, so it now defers to a held wheel exactly like a screenshot does")
	}
	for _, name := range []string{
		"browser_select_option", "browser_press_key", "browser_hover", "browser_upload_file",
	} {
		if !writeClassBrowserTools[name] {
			t.Errorf("%s is not write-class. All four call controlledResult, and under D1 §14 "+
				"rule 3's biconditional that IS their write-lease membership", name)
		}
	}
}

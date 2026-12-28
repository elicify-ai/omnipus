// Omnipus — browser_snapshot (ADR-075 D2, capability spec Stream D).
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_snapshot renders the page's accessibility tree as an indented
// `role "name"` outline that an agent can read and then act on directly.
//
// THREE THINGS ABOUT THIS TOOL ARE DELIBERATE AND EASY TO "FIX" WRONGLY.
//
//  1. It is CAPTURE-class, not exempt (ADR-085 D5/FR-033/FR-035, amending
//     the original FR-038 read-only classification): it DOES call
//     controlledResult and CAN return {"deferred": true} while a human
//     drives the tab — reading the page's accessible tree could describe a
//     credential a human is mid-typing, exactly like a screenshot could
//     capture one. It still calls NEITHER the D1 write lease NOR
//     recordBrowserAction — capture-class is gated but neither leased nor
//     per-call audited (it keeps its own metadata-only browser_snapshot
//     event below). It still stands ALONE among the write-class action
//     verbs in never fighting anyone for the lease.
//
//  2. Field VALUES are emitted unconditionally (FR-018, operator ruling).
//     There is no include_values parameter and no role-based omission. A
//     filled password field's value IS in the output. §2.3 of the spec records
//     the accepted risk; do not add a suppression here without reopening it.
//
//  3. A long outline comes in PARTS, not cut off at the end: the parts read in
//     a row give the whole outline, so a cut may fall inside a line. It counts
//     characters and never splits one. "from" goes on, "find" jumps to words
//     (page_outline.go, text_parts.go).

package browser

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// snapshotIndent is one level of outline indentation.
const snapshotIndent = "  "

// sensitiveReplacer is FR-027's defence-in-depth substitution, set at agent
// registration time (pkg/agent/loop.go, alongside SetActionabilityGate) and
// read per call.
//
// WHY A PACKAGE-LEVEL SEAM rather than a tool field: browser.RegisterTools
// takes no *config.Config and the tools are re-registered on every hot reload,
// so a field would have to be threaded through a signature four other units
// also edit. SetActionabilityGate on the same call site is the precedent.
//
// It is DEFENCE IN DEPTH ONLY, and the honest limit belongs in the code rather
// than only in the spec: it substitutes registered credential plaintexts and
// does NOTHING for an arbitrary form value the page happens to hold. The tool
// is not made safe by this; it is made marginally less unsafe.
var sensitiveReplacer atomic.Pointer[strings.Replacer]

// SetSensitiveDataReplacer installs the credential replacer FR-027 runs the
// rendered snapshot through. A nil replacer is legitimate — filtering can be
// unavailable — and the render then passes through unchanged.
func SetSensitiveDataReplacer(r *strings.Replacer) { sensitiveReplacer.Store(r) }

// applySensitiveReplacer runs the current replacer over one rendered line.
func applySensitiveReplacer(s string) string {
	r := sensitiveReplacer.Load()
	if r == nil || s == "" {
		return s
	}
	return r.Replace(s)
}

type SnapshotTool struct {
	tools.BaseTool
	browserAudit
	res ManagerResolver
}

func (t *SnapshotTool) Name() string                 { return "browser_snapshot" }
func (t *SnapshotTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *SnapshotTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

// Parameters has no include_values: FR-018 makes values unconditional, and a
// parameter that exists but must always be true is a control an operator would
// reasonably believe in.
func (t *SnapshotTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"frame": map[string]any{
				"type":        "string",
				"description": "Part of an embedded page's title, name or url; \"top\" = main page.",
			},
			"find": map[string]any{"type": "string"},
			"from": map[string]any{"type": "integer"},
		},
	}
}

// snapshotRender is the outcome of one render: the text plus the metadata the
// audit event carries. The counts are fields rather than derived afterwards so
// the event and the text can never disagree.
type snapshotRender struct {
	Text string
	// NodeCount is the number of nodes EMITTED (post-Ignored-filter,
	// post-truncation) — the number of lines the agent actually received. The
	// pre-filter total is not what an operator reading the trail is asking
	// about ("how much of this page did the agent see?").
	NodeCount int
	// OmittedCount is how many surviving nodes the cap dropped.
	OmittedCount int
	// ValueNodes is how many emitted nodes carried a value.
	ValueNodes int
	// Truncated reports whether the cap fired.
	Truncated bool
	// OutputBytes is len(Text), measured AFTER the replacer, because that is
	// the size actually returned. [FILTERED] is not the same length as the
	// plaintext it replaces, so a pre-replacer figure would not describe the
	// result.
	OutputBytes int
	// chars is how many characters of the outline Text holds. The rest of Text
	// says where they are.
	chars int
}

// renderSnapshotLine formats one node and advances its (role, name) occurrence
// counter.
func renderSnapshotLine(depth int, role, name, value string, occurrence map[string]int) string {
	var b strings.Builder
	b.WriteString(strings.Repeat(snapshotIndent, depth))
	if role == "" {
		role = "(unknown)"
	}
	b.WriteString(role)
	if name != "" {
		fmt.Fprintf(&b, " %q", name)
	}
	if value != "" {
		// value= is a separate labelled field, never concatenated into the
		// name: an agent must be able to tell "the button labelled Submit"
		// from "the field whose current contents are Submit".
		fmt.Fprintf(&b, " value=%q", value)
	}
	if role != "(unknown)" && name != "" {
		key := role + "\x00" + name
		idx := occurrence[key]
		occurrence[key] = idx + 1
		// index= is rendered on EVERY named node, including the first and
		// including unique ones. Rendering it only on duplicates would make
		// the agent's next call depend on a count it cannot see, and index=0
		// on a unique match resolves correctly (selectAXCandidate).
		fmt.Fprintf(&b, " index=%d", idx)
	}
	b.WriteString("\n")
	return b.String()
}

func (t *SnapshotTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	if refused := onlyOneOf(t.Name(), args, "find", "from"); refused != nil {
		return refused
	}
	from, _, err := wholeNumber(t.Name(), args, "from")
	if err != nil {
		return tools.ErrorResult(err.Error())
	}
	words, search := args["find"].(string)
	frame, _ := args["frame"].(string)

	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}
	// FR-051: this call is now IN FLIGHT against the workspace's browser, and
	// stays so until Execute returns. The pool reads this before evicting or
	// idle-closing, so that killing a Chrome never turns a running call into
	// an inexplicable error inside somebody's turn. Every browser tool
	// increments it — read-only ones too, because a screenshot that returns
	// "connection lost" mid-turn is no less confusing for having been
	// read-only. The defer is what makes a panicking or cancelled call
	// release; a leaked count is a browser that can never be reclaimed.
	defer mgr.EnterCall()()
	// ADR-085 D5/FR-033/FR-035: browser_snapshot is CAPTURE-class — gated by
	// controlledResult, but NO leaseWrite and NO recordBrowserAction. This
	// is not an omission; the structural test in this package asserts the
	// exact three-way partition (action / capture / exempt).
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}

	sessionCtx, err := mgr.SessionContext(ctx, sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", t.Name(), err))
	}
	c, cancelTimeout := startTabCall(mgr, ctx, sessionCtx, mgr.PageTimeout())
	defer cancelTimeout()

	pages := newPageFrames(c)
	defer pages.close()
	var lines []outlineLine
	if err = pages.lookWhenLoaded(); err == nil {
		lines, err = outlineOf(pages, t.Name(), frame)
	}
	// A person may have taken the browser meanwhile, and what they type is not
	// for the agent.
	if result := controlledResult(ctx, mgr, key, owner, t.Name(), &t.browserAudit); result != nil {
		return result
	}
	if err != nil {
		return tools.ErrorResult(c.pageError(sid, t.Name(), err))
	}

	var render snapshotRender
	result, err := fitText(ctx, func(limit int) (*tools.ToolResult, int, error) {
		var renderErr error
		if search {
			render, renderErr = outlineSearch(t.Name(), lines, words, limit)
		} else {
			render, renderErr = outlinePart(t.Name(), lines, from, limit)
		}
		return markCut(tools.SilentResult(render.Text), render.Truncated), render.chars, renderErr
	})
	if err != nil && len(lines) > 0 {
		return tools.ErrorResult(err.Error())
	}
	t.recordSnapshot(ctx, key, owner, hostOfActiveTab(mgr, sid), render)
	if len(lines) == 0 {
		return tools.ErrorResult(fmt.Sprintf(
			"%s: the page exposes no accessible elements. It is probably blank or still loading — "+
				"navigate first, or wait for content and retry.", t.Name()))
	}
	return result
}

// recordSnapshot writes FR-028's metadata-only audit event.
//
// METADATA ONLY, and the omission is the requirement: the tool renders field
// values by operator ruling, so putting the rendered text in an audit row
// would copy every password and card number the page held into a file whose
// whole purpose is to be retained and read later. The event answers "a capture
// happened, of this shape, on this origin"; the chat thread answers "what was
// captured".
func (t *SnapshotTool) recordSnapshot(
	ctx context.Context, key BrowsingKey, owner TabOwner, pageOrigin string, r snapshotRender,
) {
	log := t.auditLogger()
	if log == nil {
		return
	}
	entry := &audit.Entry{
		Timestamp: time.Now().UTC(),
		Event:     audit.EventBrowserSnapshot,
		Decision:  audit.DecisionAllow,
		AgentID:   tools.ToolAgentID(ctx),
		SessionID: tools.ToolTranscriptSessionID(ctx),
		Tool:      t.Name(),
		Details: map[string]any{
			"workspace_id":        key.WorkspaceID(),
			"browsing_key":        key.String(),
			"tab_owner":           owner.String(),
			"page_origin":         pageOrigin,
			"node_count":          r.NodeCount,
			"output_bytes":        r.OutputBytes,
			"value_nodes_emitted": r.ValueNodes,
			"truncated":           r.Truncated,
		},
	}
	if err := log.Log(entry); err != nil {
		slog.Error("browser audit: snapshot log write failed",
			"error", err, "tool", "browser_snapshot", "workspace_id", key.WorkspaceID())
	}
}

var _ tools.Tool = (*SnapshotTool)(nil)

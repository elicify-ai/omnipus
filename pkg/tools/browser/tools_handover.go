// Omnipus — browser_handover (ADR-085 D7, BROWSER-FR-046/047/048a/049/051/052).
// License: MIT
// Copyright (c) 2026 Omnipus contributors
//
// WHY THIS FILE EXISTS. Every other browser tool asks "can I act?" and
// defers to a human who already holds the wheel (controlledResult). This is
// the one tool that runs the other direction: the AGENT decides a step
// should not be its own (a sign-in page, a payment step, anything it should
// not do on the operator's behalf) and hands the wheel to the operator on
// purpose (ADR-085 US-9).
//
// SCOPE, per the joint delivery plan (wave B6, C-70). The catalogue name,
// the global tool-policy ceiling entry and the six per-agent seed entries
// are wave E1's — landed in pkg/coreagent/core.go and pkg/config/defaults.go
// BEFORE this file exists, to avoid the two-commit boot-panic ordering
// Constraint #6/#10 forbids (a per-agent override naming a tool absent from
// allStaticToolNames panics at boot). The handover-pending STATE machine
// itself — the handoverPending/handoverReason fields on LiveView, the
// SetHandoverPending method, the ghost-voiding exemption (FR-047's "MUST
// NOT be subject to the ghost rule of FR-031") and the FR-041 waiting-
// surface emission (FR-048) that a caller's SetHandoverPending transition
// eventually drives — are wave B123's, in live.go/manager.go and the
// gateway. What is left for THIS file is the tool itself: parsing the
// argument, calling the already-built SetHandoverPending seam, refusing per
// FR-052 when the operator has switched the feature off, and returning the
// FR-049 non-parking, non-error "conclude your turn" result.
//
// D-G (operator decision, 2026-09-11): a handover — and this tool's own
// refusal — must never tell the agent to wait for the wheel back, and never
// asks for it back either. If the agent still has browser work to do, the
// way to continue is to open a NEW tab (browser_open_tab), not to sit idle
// on this one. Both the success message and the FR-052 refusal message say
// so explicitly.
//
// AUDIT. audit.EventBrowserHandover's own doc comment (pkg/audit/events.go)
// names this file as its sole intended emitter — unlike every other browser
// audit event, which is emitted from pkg/tools/browser/audit.go (B123's
// file, outside this wave's write-set). recordHandover below is this tool's
// own, self-contained emitter, deliberately NOT added to audit.go.

package browser

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// handoverReasonMaxRunes is BROWSER-FR-048a's cap: the model-authored reason
// reaches an operator-facing surface (the FR-041 waiting notice) and the
// audit trail, so it is capped and always treated as plain text, never
// markup — an injection surface for no benefit otherwise.
const handoverReasonMaxRunes = 200

// HandoverTool implements browser_handover (BROWSER-FR-046).
type HandoverTool struct {
	tools.BaseTool
	// browserAudit is FR-027-style audit-sink plumbing, populated by the
	// tool registry through the auditLoggerAware contract (pkg/tools/
	// registry.go) — same mechanism every other browser tool uses (see
	// audit.go's doc comment on the embedded field). This tool's own
	// EventBrowserHandover record does not reuse browserAudit's
	// recordBrowserAction/recordControlDeferral methods (those are
	// write-class/deferral shaped, and this call is neither) — it uses only
	// the embedded auditLogger() accessor, via recordHandover below.
	browserAudit
	res ManagerResolver
}

func (t *HandoverTool) Name() string                 { return "browser_handover" }
func (t *HandoverTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *HandoverTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *HandoverTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"reason": map[string]any{
				"type":        "string",
				"description": "What the person should do, in your own words.",
			},
			"person_asked": map[string]any{
				"type":        "boolean",
				"description": "The person wants to do this sign-in in the browser themselves.",
			},
		},
	}
}

func (t *HandoverTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	rawReason, _ := args["reason"].(string)
	reason := truncateAtWord(strings.TrimSpace(rawReason), handoverReasonMaxRunes)

	mgr, key, _, owner, sid, failure := resolveTurn(ctx, t.res, &t.browserAudit, t.Name())
	if failure != nil {
		return failure
	}

	// The person can't see one of the agent's own extra tabs, so there is nothing
	// they could take over.
	if owner.IsTurn() {
		return tabNotSeenResult(mgr, sid, t.Name())
	}

	// BROWSER-FR-052: with take-control disabled, browser_handover MUST NOT
	// take effect, and MUST NOT become a bypass for the disabled feature —
	// so this returns BEFORE touching the live view at all; no
	// handover-pending state is set, no audit record is written. US-11 AS-2.
	//
	// D-G: the refusal itself must not tell the agent to wait, and must not
	// suggest asking for the wheel back — there is nothing to wait FOR here
	// (nobody can take this tab from the agent while the feature is off).
	// If the agent's own reason for calling this was to free the browser up
	// for something else, a new tab is that route.
	if !mgr.cfg.TakeControlEnabled {
		return tools.NewToolResult(
			"browser_handover: take-control is disabled on this installation (tools.browser.take_control_enabled=false), " +
				"so the browser was NOT handed to the operator — this tab is still yours to drive. Do not wait for " +
				"this to change and do not ask for it back. If you have other browser work to do, open a new tab " +
				"with browser_open_tab rather than waiting on this one.",
		)
	}

	note := ""
	// While a person drives, nothing looks at the page.
	if asked, _ := args["person_asked"].(bool); !asked && !personTookWheel(ctx, mgr, key, owner) {
		way, err := t.wayInChat(ctx, mgr, sid)
		switch {
		case ctx.Err() != nil:
			return tools.ErrorResult(t.Name() + ": the turn was stopped, so nothing was handed over.")
		case err != nil:
			// A page that doesn't answer is a reason to hand over, not to refuse.
			note = " The page gave no answer, so it is not known whether it asks for a password or a code."
		case way != "":
			return tools.ErrorResult(fmt.Sprintf("%s: this page asks for a %s Only if the person wants to do it in the "+
				"browser: call this again with person_asked: true.", t.Name(), way))
		}
	}

	// BROWSER-FR-047: puts the browser in the operator's hands by setting
	// handover-pending on the turn's RESOLVED tab set (sid/owner — a
	// delegated child's own tab set, never the root chat's, per FR-050's
	// doc comment on why that distinction matters at release time). This is
	// the one call every other consequence in this file follows from: the
	// control gate (isStoodDownLocked) already treats a live
	// handover-pending exactly like a held wheel, exempt from the FR-031
	// ghost rule, with no further code needed here — that plumbing is
	// wave B123's, in live.go.
	mgr.Live().SetHandoverPending(sid, reason)

	// BROWSER-FR-062: the agent's own, successful, affirmative action —
	// recorded here, not in audit.go, per EventBrowserHandover's own doc
	// comment (pkg/audit/events.go).
	t.recordHandover(ctx, key, owner, reason)

	// BROWSER-FR-049: a non-error result instructing the agent to conclude
	// its turn with an explanation. ParksTurn is left at its zero value
	// (false) — never set here, satisfying "MUST NOT set ParksTurn"
	// structurally rather than by omission alone.
	// Every request ends with notes from Omnipus (the time, the tool list) in the
	// place where a person's message stands, so the text says that they are none.
	msg := "browser_handover: the person has the browser now"
	if reason != "" {
		msg += " (" + reason + ")"
	}
	msg += ". Conclude your turn: tell them in one short answer what to do, and call no more tools. Only a new " +
		"chat message from them gives it back; notes from Omnipus at the end of the conversation are not one. " +
		"For other browser work, open a tab of your own with browser_open_tab."
	return tools.NewToolResult(msg + note)
}

// wayInChat says how the person can give in the chat what the page asks for,
// embedded pages included. It is "" when only the browser is left: the page has no
// field for a password or a code, it has a check that a person is there, or it
// wants a password that this agent can't ask for.
func (t *HandoverTool) wayInChat(ctx context.Context, mgr *BrowserManager, sid string) (string, error) {
	tab, err := mgr.activeTabContext(sid)
	if err != nil {
		return "", nil // no page is open
	}
	defer mgr.EnterCall()()
	c, done := startTabCall(mgr, ctx, tab, embeddedPageTimeout+checkTimeout)
	defer done()

	check, err := findCheck(c.call)
	if err != nil || check.state > checkHidden {
		return "", err
	}
	pages := newPageFrames(c)
	defer pages.close()
	if err = pages.lookWhenLoaded(); err != nil {
		return "", err
	}
	access, err := loginAccess(t.res)
	mayAsk := err == nil && access.MayAskForLogin(ctx)
	password, code := "", false
	err = pages.eachWithFields(func(found signInFields) (enough bool) {
		if site, ok := asSite(found.At); ok && found.Password && mayAsk {
			password = site
		}
		code = code || found.asksForCode()
		return password != ""
	})
	switch {
	case err != nil:
		return "", err
	case password != "":
		return fmt.Sprintf("password, and the person can give it in the chat. Ask with request_secret and website %q, "+
			"then type saved_login.", password), nil
	case code:
		return "code, and the person can give it in the chat. Use browser_type with ask_person.", nil
	}
	return "", nil
}

// errTabNotSeen marks a result that is no error but asks the agent to stop,
// because a person has to go on. Nobody holds the wheel then, so browser_steps
// could not notice it otherwise.
var errTabNotSeen = errors.New("the person can't see this tab")

// tabNotSeenResult is the answer when a person is needed in one of the agent's
// own extra tabs.
func tabNotSeenResult(mgr *BrowserManager, sid, tool string) *tools.ToolResult {
	address, err := mgr.ownTabAddress(sid)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("%s: %s", tool, err))
	}
	result := tools.NewToolResult(fmt.Sprintf("%s: the person can't see this tab, so nothing was handed over. Give them "+
		"this address in your answer: %s. When they have given the browser back, open it in the normal tabs and "+
		"hand over there.", tool, address))
	result.Err = errTabNotSeen
	return result
}

// truncateAtWord returns s unchanged if it has at most limit runes, otherwise
// as many whole words of it as fit into limit runes. A single word that is
// longer than that is cut. Rune-based (not byte-based) so a multi-byte
// character is never split mid-encoding — BROWSER-FR-048a's cap is stated
// in runes ("200 runes"), not bytes.
//
// The parameter is named limit rather than max because max is a predeclared
// identifier since Go 1.21 and golangci-lint's `predeclared` linter rejects
// shadowing it.
func truncateAtWord(s string, limit int) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	if unicode.IsSpace(r[limit]) {
		return strings.TrimSpace(string(r[:limit]))
	}
	cut := string(r[:limit])
	if i := strings.LastIndexFunc(cut, unicode.IsSpace); i > 0 {
		return strings.TrimSpace(cut[:i])
	}
	return cut
}

// recordHandover writes the ADR-085 BROWSER-FR-062 audit record for one
// browser_handover call. Unlike recordControlDeferral (audit.go, B123's
// file) — which reports something DONE TO the agent by a human, with the
// human as the subject and the agent as the one deferred — this reports the
// agent's OWN affirmative action, so the agent is the actor (Entry.AgentID),
// never an "acting_user". reason has already been trimmed and truncated to
// handoverReasonMaxRunes by Execute; an empty reason produces no "reason"
// key in Details at all, never an empty-string one (FR-048a's "no empty
// parenthetical" rule, applied to the audit record the same way it applies
// to the waiting-surface body).
func (t *HandoverTool) recordHandover(ctx context.Context, key BrowsingKey, owner TabOwner, reason string) {
	log := t.auditLogger()
	if log == nil {
		return
	}
	details := map[string]any{
		"workspace_id":         key.WorkspaceID(),
		"browsing_key":         key.String(),
		"tab_owner":            owner.String(),
		"root_chat_session_id": tools.ToolRootChatSessionID(ctx),
		"tool_call_id":         tools.ToolCallID(ctx),
	}
	if reason != "" {
		details["reason"] = reason
	}
	entry := &audit.Entry{
		Timestamp: time.Now().UTC(),
		Event:     audit.EventBrowserHandover,
		Decision:  audit.DecisionAllow,
		AgentID:   tools.ToolAgentID(ctx),
		SessionID: tools.ToolTranscriptSessionID(ctx),
		Tool:      t.Name(),
		Details:   details,
	}
	if err := log.Log(entry); err != nil {
		slog.Error("browser audit: handover log write failed",
			"error", err, "workspace_id", key.WorkspaceID())
	}
}

// Compile-time interface check.
var _ tools.Tool = (*HandoverTool)(nil)

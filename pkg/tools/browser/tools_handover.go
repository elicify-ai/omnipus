// Omnipus — browser_handover (ADR-085 D7).
// License: MIT
// Copyright (c) 2026 Omnipus contributors
//
// The agent asks the person to do a step in the browser that should not be the
// agent's own: a sign-in page, a payment, a check that a person is there. It is a
// request and no lock: the browser stays free for both, and the person says in the
// chat when they are done.

package browser

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// handoverReasonMaxRunes is BROWSER-FR-048a's cap: the model-authored reason
// reaches an operator-facing surface (the message in the chat) and the
// audit trail, so it is capped and always treated as plain text, never
// markup — an injection surface for no benefit otherwise.
const handoverReasonMaxRunes = 200

// HandoverTool implements browser_handover (BROWSER-FR-046).
type HandoverTool struct {
	tools.BaseTool
	// browserAudit is FR-027-style audit-sink plumbing, populated by the
	// tool registry through the auditLoggerAware contract (pkg/tools/
	// registry.go) — same mechanism every other browser tool uses (see
	// audit.go's doc comment on the embedded field).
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

	if why := mgr.nobodyCanAct(); why != "" {
		return tools.ErrorResult(fmt.Sprintf("%s: %s, so nobody can do this there. Tell the person what is needed.", t.Name(), why))
	}
	if err := mgr.showChatTab(ctx, sid); err != nil {
		return tabCallError(t.Name(), err)
	}
	if why := mgr.imitatedInFront(sid); why != "" {
		return tools.ErrorResult(t.Name() + ": " + why)
	}

	note := ""
	if asked, _ := args["person_asked"].(bool); !asked {
		way, err := t.wayInChat(ctx, mgr, sid)
		switch {
		case ctx.Err() != nil:
			return tools.ErrorResult(t.Name() + ": the turn was stopped, so nobody was asked.")
		case err != nil:
			// A page that doesn't answer is a reason to ask the person, not to refuse.
			note = " The page gave no answer, so it is not known whether it asks for a password or a code."
		case way != "":
			return tools.ErrorResult(fmt.Sprintf("%s: this page asks for a %s Only if the person wants to do it in the "+
				"browser: call this again with person_asked: true.", t.Name(), way))
		}
	}

	if err := mgr.Live().AskPerson(tools.ToolTranscriptSessionID(ctx), tools.ToolTurnID(ctx), sid, reason); err != nil {
		return notReached(t.Name(), "", err)
	}

	// BROWSER-FR-062: the agent's own, successful, affirmative action —
	// recorded here, not in audit.go, per EventBrowserHandover's own doc
	// comment (pkg/audit/events.go).
	t.recordHandover(ctx, key, owner, reason)

	// BROWSER-FR-049: a non-error result instructing the agent to conclude
	// its turn with an explanation. ParksTurn is left at its zero value
	// (false) — never set here, satisfying "MUST NOT set ParksTurn"
	// structurally rather than by omission alone.
	msg := "browser_handover: the person was asked to do this in the browser"
	if reason != "" {
		msg += " (" + reason + ")"
	}
	return tools.NewToolResult(msg + ". " + concludeAfterAsking + note)
}

// concludeAfterAsking tells the agent what to do once the person was asked. Every
// request ends with notes from Omnipus (the time, the tool list) in the place where a
// person's message stands, so the text says that they are none.
const concludeAfterAsking = "Conclude your turn: tell them in one short answer what to do and to write to you when " +
	"it is done, and call no more tools. Notes from Omnipus at the end of the conversation are not a message from them."

// notReached is the result when the request to the person did not get into the chat. why
// is what the tool wanted them for, "" when the agent said it itself.
func notReached(tool, why string, err error) *tools.ToolResult {
	return tools.ErrorResult(fmt.Sprintf("%s: %sThe person was not reached: %s. Ask them yourself: conclude your turn and "+
		"tell them in your answer what to do in the browser and to write to you when it is done.", tool, why, err))
}

// imitatedInFront says why nobody is asked to do something on the open page, "" when it
// is a real one.
func (m *BrowserManager) imitatedInFront(sid string) string {
	tab, _, err := m.activeTargetSnapshot(sid)
	if err != nil {
		return ""
	}
	return notFullyReal(tab, "Nobody was asked. ")
}

// nobodyCanAct says why no person can use the browser on this installation, "" when
// they can.
func (m *BrowserManager) nobodyCanAct() string {
	switch {
	case !m.cfg.LiveViewEnabled:
		return "the live view is off on this installation (tools.browser.live_view_enabled)"
	case !m.cfg.TakeControlEnabled:
		return "people can only watch the browser on this installation (tools.browser.take_control_enabled is off)"
	}
	return ""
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
// browser_handover call. The agent is the actor (Entry.AgentID), never an
// "acting_user". reason has already been trimmed and truncated to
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

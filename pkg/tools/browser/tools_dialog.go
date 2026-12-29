package browser

// tools_dialog.go — browser_handle_dialog, and the per-tab dialog bookkeeping
// it reads (ADR-075 D2, spec §3 Stream C).
//
// The failure this exists to end: a page calls alert(), confirm() or prompt(),
// Chrome blocks the tab's execution waiting for an answer, and every
// subsequent CDP command on that target hangs until it times out. Before this,
// nothing recorded that a dialog had opened and no verb could clear one, so
// the tab stayed wedged for the rest of the session and every tool call
// against it returned "context deadline exceeded".
//
// Two design points that look like oversights and are not:
//
//  1. browser_handle_dialog does NOT take the write lease and does not wait for a
//     person. It is a RECOVERY verb, not a write. The click that raised the
//     dialog is still running — that blockage IS the wedge — and it holds the
//     lease. Gating the one verb that unwedges a tab behind the mechanism the
//     fault itself disables is a deadlock, not a safety property.
//
//  2. Dialogs are never auto-dismissed. Silently accepting an onbeforeunload
//     confirm is indistinguishable from a click the agent did not make. The
//     tool is explicit; only the POINTER to it is automatic.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// dialogHandleTimeout bounds the single CDP call this tool makes. It is short
// on purpose: Page.handleJavaScriptDialog is answered by the browser process,
// not by the wedged renderer, so it does not queue behind the dialog.
const dialogHandleTimeout = 5 * time.Second

// noDialogMessage is what the browser says to an answer without a dialog.
const noDialogMessage = "No dialog is showing"

// dialogCheckTimeout is how long a page with a recorded dialog gets to show that
// the dialog doesn't block it.
const dialogCheckTimeout = 300 * time.Millisecond

// handleJavaScriptDialogFn is the CDP seam, swappable so a test can assert
// HOW MANY TIMES it was called rather than only what the tool returned.
//
// That distinction is the whole test. The "clear the map entry before the CDP
// call" invariant exists so two concurrent handles issue exactly ONE
// Page.handleJavaScriptDialog; a SEQUENTIAL test passes just as happily with
// the clear placed after the call — the placement the invariant forbids — so
// the assertion has to be made here, at the seam.
var handleJavaScriptDialogFn = func(ctx context.Context, accept bool, promptText string, isPrompt bool) error {
	params := page.HandleJavaScriptDialogParams{Accept: accept}
	if isPrompt {
		params.PromptText = promptText
	}
	_, err := chromedp.Call(ctx, page.HandleJavaScriptDialog, params)
	return err
}

// --- browser_handle_dialog ---

type HandleDialogTool struct {
	tools.BaseTool
	browserAudit
	res ManagerResolver
}

func (t *HandleDialogTool) Name() string                 { return "browser_handle_dialog" }
func (t *HandleDialogTool) Scope() tools.ToolScope       { return tools.ScopeCore }
func (t *HandleDialogTool) Category() tools.ToolCategory { return tools.CategoryBrowser }

func (t *HandleDialogTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"accept": map[string]any{
				"type": "boolean",
				"description": "true to ACCEPT the dialog (press OK), false to dismiss it (press Cancel). " +
					"Defaults to false. Dismissing unwedges the tab in every case; accepting is the " +
					"consequential one.",
			},
			"prompt_text": map[string]any{
				"type":        "string",
				"description": "Text to enter into a prompt() dialog. Ignored for alert, confirm and onbeforeunload.",
			},
		},
	}
}

func (t *HandleDialogTool) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	// `accept` defaults to FALSE when omitted: dismiss, not accept.
	accept, _ := args["accept"].(bool)
	promptText, _ := args["prompt_text"].(string)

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

	// FR-035: NO leaseWrite here, deliberately. See
	// this file's header. Execution goes straight from turn resolution to the
	// session.
	//
	// FR-041 is the compensating control, and it is argument-level rather
	// than policy-level because a tool policy cannot see an argument. On a
	// turn with nobody to approve anything, ACCEPTING a dialog — agreeing, on
	// the user's behalf, to whatever the page asked — is refused. Dismissing
	// is never refused in any state: refusing it would put the deadlock back.
	//
	// The question whether to leave the page is the exception when a step of the
	// agent raised it: accepting only finishes that step.
	unattended := accept && tools.ToolAutoDenyAsk(ctx)
	var unseen bool
	mayAnswer := func(dlg *PendingDialog, front context.Context) bool {
		unseen = mgr.unseenTab(ctx, sid, front)
		return !unseen && (!unattended || dlg.Type == string(page.DialogTypeBeforeunload) && dlg.ByAgent)
	}

	// No recordBrowserAction: the FR-027 action trail is write-class only,
	// and audit.go refuses this tool by name. Answering a dialog changes no
	// page state — it releases a blocked execution context — so recording it
	// as an action would be recording something that did not happen.
	tabCtx, dlg, taken, err := mgr.TakePendingDialog(ctx, sid, mayAnswer)
	if err != nil {
		return tools.ErrorResult(fmt.Sprintf("browser_handle_dialog: %s", err))
	}
	if unseen {
		return tools.ErrorResult(fmt.Sprintf("browser_handle_dialog: %s", mgr.errUnseenTab(sid)))
	}
	if unattended && !taken {
		return tools.ErrorResult("browser_handle_dialog: accepting a dialog agrees to whatever the page " +
			"asked, and this run has nobody to approve that. Call browser_handle_dialog{accept:false} to " +
			"dismiss it instead — that unwedges the tab just as well.")
	}
	if dlg == nil {
		// Not an error. "Is a dialog blocking this tab?" is a legitimate
		// question, and an agent that retries after the dialog is already
		// gone must not be told it did something wrong — nor must a second
		// Page.handleJavaScriptDialog be fired at a closed dialog, which CDP
		// errors on.
		return jsonResult(map[string]any{"dialog": nil})
	}

	c, cancel := startTabCallAtOnce(mgr, ctx, tabCtx, dialogHandleTimeout)
	defer cancel()

	// Counted before it goes out, because the page goes on at once, and before act, so that
	// it doesn't count against this call itself.
	tabs := sessionKey(key, owner)
	mgr.writeLeases().dialogAnswered(tabs)
	c.change.act()
	leaves := accept && dlg.Type == string(page.DialogTypeBeforeunload)
	if leaves {
		c.change.beginAt(dlg.Leaving) // the page may leave now
	}
	if err := handleJavaScriptDialogFn(c.call, accept, promptText, dlg.Type == string(page.DialogTypePrompt)); err != nil {
		if leaves {
			c.change.end() // nothing was answered, so there is no page to wait for
		}
		if refused := (*cdproto.Error)(nil); errors.As(err, &refused) && strings.Contains(refused.Message, noDialogMessage) {
			mgr.writeLeases().noDialogAnswered(tabs)
		}
		return tools.ErrorResult(fmt.Sprintf("browser_handle_dialog: answering %s failed: %s", dlg.Summary(), err))
	}

	answered := map[string]any{
		"type":    dlg.Type,
		"message": dlg.Message,
		"url":     dlg.URL,
	}
	if dlg.DefaultPrompt != "" {
		answered["default_prompt"] = dlg.DefaultPrompt
	}
	result := map[string]any{"dialog": answered, "accepted": accept}
	if leaves {
		// A download or an empty answer leaves the page as it is.
		c.change.wait()
		if c.change.hasLeft() {
			result["note"] = "Left the page; text that wasn't saved there is lost."
		}
	} else {
		// The script that opened the dialog goes on now, and may send a form.
		next, stop := watchForDialog(c)
		if !next.settle(c) && next.opened() == nil {
			if call, _ := ctx.Value(currentCallKey{}).(*browserCall); call != nil {
				call.silentTab = tabCtx // it may still be at it, and nobody saw what it did
			}
		}
		stop()
	}
	return jsonResult(result)
}

// ---------------------------------------------------------------------------
// Manager-side bookkeeping
// ---------------------------------------------------------------------------

// syncDialogListenersLocked arms a Page.javascriptDialogOpening listener on
// every tab of se that does not already have one, and evicts the state of
// every tab that has gone.
//
// One idempotent primitive rather than four bespoke edits, called from every
// site that adds or removes a tab. That matters more than it looks: a stale
// target id surviving a teardown makes the re-arm a silent no-op — the map
// says "already listening" for a ctx that died — and the original wedge comes
// back with no test failing anywhere obvious.
//
// Must be called with m.mu held. listenTab never waits for the browser, so
// this is safe under the lock — the same reasoning installTargetListenerLocked
// already records.
func (m *BrowserManager) syncDialogListenersLocked(sessionID string, se *sessionEntry) {
	if se == nil {
		return
	}
	live := make(map[target.ID]struct{}, len(se.tabs))
	for _, te := range se.tabs {
		if te != nil {
			live[te.targetID] = struct{}{}
		}
	}

	// Evict everything belonging to a tab that no longer exists.
	for id := range se.dialogListeners {
		if _, ok := live[id]; !ok {
			delete(se.dialogListeners, id)
			delete(se.pendingDialogs, id)
			delete(se.lastActivation, id)
		}
	}

	for _, te := range se.tabs {
		if te == nil || te.ctx == nil || te.targetID == "" {
			continue
		}
		if se.dialogListeners == nil {
			se.dialogListeners = make(map[target.ID]struct{})
		}
		if _, ok := se.dialogListeners[te.targetID]; ok {
			continue
		}
		// A context that is not a tab of the browser cannot report a dialog.
		// Skipped before the map entry, so the map never claims a listener
		// that does not exist.
		if chromedp.FromContext(te.ctx) == nil {
			continue
		}
		se.dialogListeners[te.targetID] = struct{}{}
		rememberAddress(te.ctx, te.url)
		tid := te.targetID
		main := cdp.FrameID(tid) // the main page has the id of the tab
		leaving := false         // events of a tab come one after the other
		listenTab(te.ctx, func(ev any) {
			switch e := ev.(type) {
			case *page.EventFrameStartedNavigating:
				leaving = leaving || e.FrameID == main
			case *page.EventFrameStoppedLoading:
				leaving = leaving && e.FrameID != main
			case *page.EventFrameNavigated:
				leaving = leaving && (e.Frame == nil || e.Frame.ID != main)
			case *page.EventNavigatedWithinDocument:
				leaving = leaving && e.FrameID != main
			case *page.EventJavascriptDialogOpening:
				m.mu.Lock()
				te.leaving = leaving
				m.mu.Unlock()
				m.recordPendingDialog(sessionID, tid, e)
			case *page.EventJavascriptDialogClosed:
				m.forgetPendingDialog(sessionID, tid)
			}
		})
	}
}

// recordPendingDialog is the listener callback. It runs on chromedp's event
// dispatch goroutine, so it takes m.mu and does nothing else — no CDP call,
// no blocking work, exactly the discipline handleTargetEvent documents.
//
// Every tool that acts on a page holds the write lease of the tab set while it
// runs, and no other tool does. So the lease tells whether a step of the agent
// raised the dialog, unless a person has acted since the step began: then it may be
// the person's click. The lease is asked before m.mu is taken: the lock order.
//
// The live view must not be asked here. chromedp holds the lock of the tab's
// listeners during this call, and the live view adds a listener while it holds its
// own lock: each would wait for the other.
func (m *BrowserManager) recordPendingDialog(sessionID string, tid target.ID, e *page.EventJavascriptDialogOpening) {
	if e == nil {
		return
	}
	byPerson := m.personActedLast(sessionID)
	acting := m.writeLeases().isHeld(sessionID) && !byPerson
	m.mu.Lock()
	defer m.mu.Unlock()
	se, ok := m.sessions[sessionID]
	if !ok || se == nil {
		return
	}
	if se.pendingDialogs == nil {
		se.pendingDialogs = make(map[target.ID]*PendingDialog)
	}
	tab := se.indexOfTarget(tid)
	se.pendingDialogs[tid] = &PendingDialog{
		Type:          string(e.Type),
		Message:       e.Message,
		URL:           e.URL,
		DefaultPrompt: e.DefaultPrompt,
		OpenedAt:      time.Now(),
		ByAgent:       acting && tab >= 0 && (tab == se.activeIdx || se.tabs[tab].inUse > 0),
		Leaving:       tab >= 0 && se.tabs[tab].leaving,
	}
	if tab >= 0 && !byPerson {
		se.pendingDialogs[tid].chat = se.tabs[tab].actor
	}
}

// forgetPendingDialog drops the record of a dialog that has closed, whoever
// answered it: a person can do that in the browser. Like recordPendingDialog it
// runs where the events come in, so a dialog that opens after that is kept.
func (m *BrowserManager) forgetPendingDialog(sessionID string, tid target.ID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if se := m.sessions[sessionID]; se != nil {
		delete(se.pendingDialogs, tid)
	}
}

// TakePendingDialog removes and returns the dialog blocking the session's
// ACTIVE tab, together with that tab's ctx. When that tab has none, it takes the
// newest dialog of the other tabs: a click can open a new tab and a dialog, and
// the new tab is then the active one. Without any dialog it returns the active
// tab and nil.
//
// The removal happens under m.mu and BEFORE the caller issues any CDP. That
// ordering is the whole concurrency contract: two goroutines racing on one
// open dialog means exactly one of them gets a non-nil dialog back and
// therefore exactly one Page.handleJavaScriptDialog is issued. Clearing after
// the CDP call instead would let both fire, and the second errors against a
// dialog that is already closed.
//
// browser_navigate's own onbeforeunload case is why this targets the ACTIVE
// tab rather than "the tab navigate returned": a confirm raised DURING a
// navigate wedges before navigate has a tab handle to give anyone. Navigate's
// target is by construction the active one, so the recovery verb reaches it.
//
// A chat in shared tabs answers for its own tab, and for the one that it came out of. The
// dialogs of all others belong to other chats or to a person.
//
// may decides whether the caller may answer the dialog. When it refuses, the
// dialog stays recorded and taken is false. The decision and the removal are one
// step, so that no other dialog can come in between and be answered in its place.
// may must not block. front is the tab that is open now if the dialog stands there.
func (m *BrowserManager) TakePendingDialog(ctx context.Context, sessionID string, may func(dlg *PendingDialog, front context.Context) bool) (
	tab context.Context, dlg *PendingDialog, taken bool, err error,
) {
	te, err := m.chatTab(ctx, sessionID)
	if err != nil {
		return nil, nil, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	se, ok := m.sessions[sessionID]
	if !ok || se == nil {
		return nil, nil, false, ErrNoBrowsingContext
	}
	shared, chat := inSharedTabs(ctx, sessionID), agentInChat(ctx).chat
	dlg = se.pendingDialogs[te.targetID]
	if shared && dlg != nil && dlg.chat != (chatName{}) && dlg.chat != chat {
		dlg = nil // another chat's, which works in this tab, too
	}
	front := te.ctx
	if dlg == nil {
		front = nil
		from := te.opener
		for _, other := range se.tabs {
			if shared && other.targetID != from {
				continue
			}
			if d := se.pendingDialogs[other.targetID]; d != nil && (!shared || d.chat == chat) && (dlg == nil || d.OpenedAt.After(dlg.OpenedAt)) {
				te, dlg = other, d
			}
		}
	}
	if dlg != nil && may(dlg, front) {
		delete(se.pendingDialogs, te.targetID)
		taken = true
	}
	return te.ctx, dlg, taken, nil
}

// PendingDialogOn reports the dialog recorded against the session's active
// tab WITHOUT removing it — the read every other tool does when it times out.
func (m *BrowserManager) PendingDialogOn(sessionID string) *PendingDialog {
	m.mu.Lock()
	defer m.mu.Unlock()
	se, ok := m.sessions[sessionID]
	if !ok || se == nil {
		return nil
	}
	te := se.active()
	if te == nil {
		return nil
	}
	return se.pendingDialogs[te.targetID]
}

// PendingDialogOnTab reports the dialog recorded against ONE tab — identified
// by the tab's own context, as the call captured it at its start — WITHOUT
// removing it. The diagnosis uses this instead of PendingDialogOn because the
// session's active tab can change while a call waits (a person or another
// call switching tabs): the dialog evidence must then describe the tab the
// failed call ran on, not whichever tab is active by the time the diagnosis
// runs (recheck of 88b1beb8e, code review N1). The identity comparison is the
// established one (see capture_frame_prepare.go's active().ctx == targetCtx).
func (m *BrowserManager) PendingDialogOnTab(sessionID string, tabCtx context.Context) *PendingDialog {
	m.mu.Lock()
	defer m.mu.Unlock()
	se, ok := m.sessions[sessionID]
	if !ok || se == nil || tabCtx == nil {
		return nil
	}
	for _, te := range se.tabs {
		if te != nil && te.ctx == tabCtx {
			return se.pendingDialogs[te.targetID]
		}
	}
	return nil
}

// blockedByDialog returns the dialog that blocks a tab now, or nil.
//
// The record alone doesn't decide: the browser may not have reported that the dialog
// closed. A page behind a dialog answers nothing, so a page that answers is not
// blocked.
func (m *BrowserManager) blockedByDialog(tab context.Context) *PendingDialog {
	if m.dialogOfTab(tab) == nil {
		return nil
	}
	check, cancel := context.WithTimeout(tab, dialogCheckTimeout)
	defer cancel()
	if _, err := ask(check, runtime.Evaluate, runtime.EvaluateParams{Expression: "1"}); err == nil {
		return nil
	}
	return m.dialogOfTab(tab) // it may have closed meanwhile
}

// dialogOfTab is PendingDialogOnTab for a caller that doesn't know the session.
func (m *BrowserManager) dialogOfTab(tab context.Context) *PendingDialog {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, se := range m.sessions {
		if se == nil {
			continue
		}
		for _, te := range se.tabs {
			if te != nil && te.ctx == tab {
				return se.pendingDialogs[te.targetID]
			}
		}
	}
	return nil
}

// NoteActivation records that a tool just completed an action on the session's
// active tab. Advisory wording only — nothing branches on it.
func (m *BrowserManager) NoteActivation(sessionID, action string) {
	if tab, _, err := m.activeTargetSnapshot(sessionID); err == nil {
		m.noteActivationIn(sessionID, tab, action)
	}
}

func (m *BrowserManager) noteActivationIn(sessionID string, tab context.Context, action string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	se := m.sessions[sessionID]
	te := se.tabOf(tab)
	if te == nil || action == "" {
		return
	}
	if se.lastActivation == nil {
		se.lastActivation = make(map[target.ID]string)
	}
	se.lastActivation[te.targetID] = action
}

func (m *BrowserManager) lastActivationOn(sessionID string, tab context.Context) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	se := m.sessions[sessionID]
	te := se.tabOf(tab)
	if te == nil {
		return ""
	}
	return se.lastActivation[te.targetID]
}

// ---------------------------------------------------------------------------
// FR-013 — the timeout error every other browser tool returns
// ---------------------------------------------------------------------------

// dialogAwareTimeout rewrites a CDP timeout into something an agent can act
// on. Two distinct messages, never one:
//
//   - A dialog IS recorded: say which one, and name the verb that clears it.
//   - No dialog is recorded: say so as a SUSPICION, hedged, and still name the
//     verb. A dialog opened before its listener existed is undetectable —
//     Page.javascriptDialogOpening is an event, not queryable state, and there
//     is no Page.getPendingDialog — so a tab adopted or re-attached after one
//     opened has an empty map and would otherwise get the bare timeout this
//     whole mechanism exists to replace.
//
// The predicate for the second case is deliberately WIDE: any CDP timeout on a
// tab with no recorded dialog. No "did this tab do something recently" test
// gates it, because the motivating case — a tab adopted after the dialog
// opened — has no completed command of its own, so a narrow predicate declines
// to fire in exactly the situation it was written for. A false positive costs
// one hedged sentence in an error the agent was already getting; a false
// negative costs the entire requirement.
//
// OBSERVED 2026-09-02, and the reason the suspected-case wording names two
// outcomes instead of one: three tools took this branch on a static fixture
// page that had no dialog at all and could not have had one.
//
// State the cause exactly, because I first recorded it here as "a renderer
// died under parallel load" and that was WRONG. The tab was alive and the page
// had not changed. The search for an element was calling DOM.getDocument, which RESETS the
// DevTools DOM agent node-id map; chromedp caches ids from that map, so the
// next command on that tab polled an id the browser no longer recognised and
// sat there until its deadline. Fixed in f8f28a020. A wedged tab is therefore
// evidence of neither a dialog NOR a dead tab — stale CDP state alone does it.
//
// The hedge held, but "may have an open dialog" as the ONLY named cause sends
// an agent to browser_handle_dialog, which answers "no dialog", leaving it
// with no next move. Naming the second outcome costs nothing when the guess is
// right and is the whole recovery when it is wrong — and re-navigate is the
// correct action for a dead tab and a stale-node-id one alike, which is why
// the message commits to the ACTION and hedges the CAUSE. Keep both outcomes.
//
// Returns (rewritten, true) when err was a CDP timeout it could say something
// better about, and (nil, false) otherwise. The bool is what callers branch on
// rather than comparing the result against the input: an identity comparison
// on an error reads as an errors.Is mistake, and is one wrapping away from
// being one.
func dialogAwareTimeout(mgr *BrowserManager, sessionID, toolName string, err error) (error, bool) {
	if err == nil || mgr == nil {
		return nil, false
	}
	front, _, noTab := mgr.activeTargetSnapshot(sessionID)
	if noTab != nil {
		front = nil
	}
	return dialogTimeoutIn(mgr, sessionID, front, toolName, err)
}

// dialogTimeoutIn is dialogAwareTimeout for a call that knows its tab.
func dialogTimeoutIn(mgr *BrowserManager, sessionID string, tab context.Context, toolName string, err error) (error, bool) {
	if !isCDPTimeout(err) {
		return nil, false
	}
	if dlg := mgr.PendingDialogOnTab(sessionID, tab); dlg != nil {
		return dialogBlockedError(toolName, dlg), true
	}
	return stuckTabError(mgr, sessionID, tab, toolName), true
}

// dialogBlockedError is the CONFIRMED-dialog message: a dialog is recorded
// against the tab, so the cause is known and the verb that clears it is named.
//
// The question whether to leave the page has its own text: dismissing it
// and trying again only brings the question back.
func dialogBlockedError(toolName string, dlg *PendingDialog) error {
	if dlg.Type == string(page.DialogTypeBeforeunload) {
		return fmt.Errorf("%s: the page asks whether to leave it. browser_handle_dialog{accept:true} leaves it and "+
			"loses what was entered there, {accept:false} stays.", toolName)
	}
	return fmt.Errorf("%s: the tab is blocked by %s — answer it with browser_handle_dialog{accept:false} and retry",
		toolName, dlg.Summary())
}

// suspectedDialogAdvice is the hedged advice body dialogAwareTimeout and
// elementAwareTimeout both return when NO dialog is recorded — the cause is a
// guess, so the message hedges the cause and commits to the action. Excludes
// the tool-name prefix so elementAwareTimeout can embed it after its own
// evidence clause; stuckTabError wraps it with the prefix, byte-identical to
// dialogAwareTimeout's historical message.
func suspectedDialogAdvice(mgr *BrowserManager, sessionID string, tab context.Context) string {
	after := ""
	if act := mgr.lastActivationOn(sessionID, tab); act != "" {
		after = " after " + act
	}
	return fmt.Sprintf("the tab stopped answering%s. It may have an open dialog that predates this session's "+
		"listener — try browser_handle_dialog{accept:false}; if that reports no dialog, the tab is wedged (crashed, "+
		"closed, or holding stale CDP state) and a re-navigate is what recovers it", after)
}

// staleStateAdvice is the advice body for the branches where the page
// ANSWERED the look (element present, or present and visible): there, "the
// tab stopped answering" would be a false claim, so the stale state is
// offered only as a hedged second possibility (recheck of 88b1beb8e,
// silent-failure F3). The strong wording above stays reserved for the one
// path where the tab truly gave no answer (stuckTabError).
func staleStateAdvice() string {
	return "the tab may be holding out-of-date page state or an open dialog that predates this session's " +
		"listener — try browser_handle_dialog{accept:false}; if that reports no dialog, opening the page again " +
		"is what recovers it"
}

// stuckTabError is the full hedged message for "this tab did not answer its
// deadline and there is no better evidence about why".
func stuckTabError(mgr *BrowserManager, sessionID string, tab context.Context, toolName string) error {
	if tab != nil {
		if missing := nextPageMissing(tab, toolName); missing != nil {
			return missing
		}
	}
	return fmt.Errorf("%s: %s", toolName, suspectedDialogAdvice(mgr, sessionID, tab))
}

// isCDPTimeout reports whether err is the "the tab stopped answering" shape,
// as opposed to a real, specific failure. A wedged tab surfaces as a deadline
// on the tool's own bounded context; the string check catches the same thing
// after chromedp has wrapped it.
func isCDPTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	return strings.Contains(err.Error(), "context deadline exceeded")
}

// ---------------------------------------------------------------------------
// Issue #1995 — locator tools decide "missing element" from the page itself
// ---------------------------------------------------------------------------

// elementProbeTimeout bounds the single page check elementAwareTimeout makes
// before it may claim anything about an element. Its own budget, deliberately
// small and deliberately SEPARATE from the caller's wait budget: a
// Runtime.evaluate round trip on a live renderer answers in milliseconds, but
// on a tab that is genuinely wedged or dead the evaluate never returns, and
// the diagnosis must then cost a fraction of the caller's 8s presence wait —
// never a second full wait. 3s clears any honest round trip (including a busy
// main thread finishing one long task) while keeping a dead tab's total at
// wait + 3s.
const elementProbeTimeout = 3 * time.Second

// locatorLook is what the page check answers: whether anything matches the
// selector in the live document right now and, when something does, whether
// that element is MEASURED visible (nonzero rendered box, not
// display:none/visibility:hidden). Both answers come from one live-DOM
// evaluate. Presence alone must never be promoted into a visibility claim —
// that exact promotion misdiagnosed a now-visible element as permanently
// hidden (review of 007217355, silent-failure F3): if the look did not
// measure hiddenness, the message may not claim it.
type locatorLook struct {
	Found   bool `json:"found"`
	Visible bool `json:"visible"`
}

// probeLocatorFn is the CDP seam for elementAwareTimeout's page check,
// swappable for the same reason handleJavaScriptDialogFn is: the diagnosis
// logic is assertable without Chrome (element_timeout_test.go asserts each
// branch at this seam), while element_timeout_e2e_test.go drives the real
// page check against real Chrome.
var probeLocatorFn = func(ctx context.Context, selector string) (locatorLook, error) {
	return probeLocatorPresent(ctx, selector)
}

// probeLocatorPresent asks the PAGE — one Runtime.evaluate, no chromedp
// cached node state — whether selector matches any element right now, and
// whether that element is measured visible.
//
// Why the page and not the tab's own CDP bookkeeping: a tab can be alive
// while its cached element numbers are stale (see dialogAwareTimeout's
// OBSERVED 2026-09-02 note — fixed in f8f28a020, but staleness of that kind
// is not a bug you delete once), and in exactly that state a wait runs into
// its deadline although the element EXISTS. document.querySelector and
// getBoundingClientRect consult the live document and cannot inherit that
// staleness, so a clean answer from here is page evidence, not a cached
// guess.
//
// The selector is embedded via json.Marshal — inert string data, never
// raw-concatenated; that must not be weakened, because the selector is model-supplied.
func probeLocatorPresent(ctx context.Context, selector string) (locatorLook, error) {
	selJSON, err := json.Marshal(selector)
	if err != nil {
		return locatorLook{}, err
	}
	script := fmt.Sprintf(`(function(){
  var el = document.querySelector(%s);
  if (!el) { return {found: false, visible: false}; }
  var box = el.getBoundingClientRect();
  var style = window.getComputedStyle(el);
  var visible = box.width > 0 && box.height > 0 &&
    style.display !== 'none' && style.visibility !== 'hidden';
  return {found: true, visible: visible};
})()`, selJSON)
	look, err := chromedp.Run(ctx, chromedp.Evaluate[locatorLook](script))
	if err != nil {
		return locatorLook{}, err
	}
	return look, nil
}

// elementAwareTimeout is the locator-tool counterpart of dialogAwareTimeout —
// same rewrite contract, one more input of evidence. dialogAwareTimeout's
// callers act on whole tabs or pages, so any CDP deadline there IS tab
// trouble and the hedged stuck-tab message is the best available answer. The
// locator tools (browser_get_text, browser_wait) are different: their
// deadline often simply means "the element never appeared", and reporting
// that as a stuck tab sends the agent answering dialogs and re-navigating for
// a selector typo — issue #1995.
//
// The extra input is page evidence, and dialogAwareTimeout's long comment is
// why "the tab answered something recently" would NOT do: a tab can be alive
// while its cached element numbers are stale, and then the wait also runs
// into its deadline although the element EXISTS. So the decision is made from
// the page itself — one separately bounded look (probeLocatorPresent,
// elementProbeTimeout) — split seven ways:
//
//   - A dialog IS recorded: dialogAwareTimeout's confirmed-dialog message,
//     and the look never runs — the wedged renderer cannot answer it, and
//     the dialog IS the answer.
//   - The look gets no answer within its own budget (a deadline on a tab
//     that is still alive): the tab really is not answering — exactly
//     today's hedged stuck-tab message, byte for byte (stuckTabError). This
//     is the ONLY path to the stuck-tab text, and the look's own context —
//     not the error text — decides it (recheck of 88b1beb8e, silent-failure
//     F2): a page that answers with an exception containing "context
//     deadline exceeded" keeps its cause in the message.
//   - The look got no answer for another reason (a JavaScript error, a
//     protocol failure, the page changed under the check): the cause is
//     named, never converted into stuck-tab or not-found wording. A page
//     that answers with an error has ANSWERED.
//   - The tab went away (closed, crashed) before or during the look: say so
//     — nothing is left to check. The look's failure is read against the
//     tab's own context FIRST (fix round 5, P2): a closing tab cancels the
//     look instead of letting its budget run out, so only this check can
//     name it. When a stop lands during the same look, the tab answer wins;
//     a stop with the tab still alive keeps the look's own cause instead.
//     (The look derives its budget from the caller's start-of-call tab
//     context, so it is never born dead when the caller's wait context
//     expired first; a closed tab ends it at once, and so does the turn
//     context's cancellation — the hard stop — via stopCtx.)
//   - The look answers and nothing matches: "element %q not found", naming the
//     locator the agent used — never the stuck-tab text.
//   - The look answers, the element is there and MEASURED hidden, and the
//     caller awaited VISIBILITY (browser_wait): "did not become visible",
//     with the measured state named — the truthful answer, and only ever
//     from a look that measured it.
//   - The look answers, the element is there and VISIBLE now (wait case):
//     the wait ended without finishing — trying the same wait again is the
//     right step, with the stale state only as a hedged second possibility
//     (staleStateAdvice). Where only PRESENCE was awaited (browser_get_text),
//     the same shape: the element is on the page, try the same call again,
//     and the stale state hedged — never "the tab stopped answering", which
//     the look's own success just disproved (recheck of 88b1beb8e,
//     silent-failure F3).
//
// Returns (rewritten, true) / (nil, false) under the same contract as
// dialogAwareTimeout. The caller passes the CSS selector the failed call
// addressed and the locator as the AGENT wrote it (displayTarget) for the
// message. Two contexts are passed, with strictly separate roles (recheck of
// 88b1beb8e, code review N1): tabCtx is the TAB's own long-living context
// captured at the START of the failed call, before its page deadline was
// layered on — the look's budget derives from it, the dialog evidence and
// the probe all answer THAT tab, and a mid-wait tab switch cannot redirect
// them. stopCtx is the caller's TURN context, used ONLY as a stop signal: its
// cancellation — the hard stop, which a person's Stop reaches only after its
// ask phase — ends the look instead of letting it run to its budget, but it
// never bounds the look, because a page limit may already have expired that
// context. Never call this from a tool that does not act on an element:
// without a locator the look has nothing to ask the page, and
// dialogAwareTimeout is already the right answer there.
func elementAwareTimeout(
	mgr *BrowserManager,
	sessionID, toolName string,
	err error,
	targetSelector, displayTarget string,
	awaitVisibility bool,
	tabCtx, stopCtx context.Context,
) (error, bool) {
	if err == nil || mgr == nil || !isCDPTimeout(err) {
		return nil, false
	}

	// The dialog evidence is bound to THIS tab — the one the failed call
	// captured at its start — not to whichever tab is active by the time the
	// diagnosis runs: a person or another call can switch tabs during the
	// wait, and the answer must still describe the tab the call ran on
	// (recheck of 88b1beb8e, code review N1).
	if dlg := mgr.PendingDialogOnTab(sessionID, tabCtx); dlg != nil {
		return dialogBlockedError(toolName, dlg), true
	}

	// The look's budget derives from the TAB's own context the caller
	// captured at the START of the call, before its page deadline was layered
	// on — never from the caller's wait context, which may already be expired
	// (a page limit that ended before the tool's own wait; review of
	// 007217355, silent-failure F2), and never from a FRESH active-tab lookup
	// here, which after a mid-wait switch would probe the wrong tab and
	// report it (recheck of 88b1beb8e, code review N1). Deriving from the
	// captured tab keeps the other property too: a closed tab cancels this
	// context and ends the look at once. A nil tabCtx means the caller never
	// had a tab at all — nothing is left to check.
	if tabCtx == nil {
		return fmt.Errorf("%s: the tab went away (closed or crashed), so there is nothing left to check — "+
			"re-open the page and retry", toolName), true
	}
	liveCtx := tabCtx
	probeCtx, probeCancel := context.WithTimeout(liveCtx, elementProbeTimeout)
	if stopCtx != nil {
		// The caller's TURN context being cancelled ends the look instead of
		// letting it run to its full budget (docs check of 88b1beb8e, F5).
		// This is the HARD stop: a person's Stop first asks the agent to
		// stop and cancels the model call — the turn context is cancelled
		// later, by the hard stop — so an already-running look may still
		// finish first, within its budget. The caller's context is ONLY a
		// stop signal here, never the look's budget: it may already be
		// expired by the page limit, and a look created from it would be
		// born dead.
		watchDone := make(chan struct{})
		go func() {
			defer close(watchDone)
			select {
			case <-stopCtx.Done():
				probeCancel()
			case <-probeCtx.Done():
			}
		}()
		defer func() {
			probeCancel()
			<-watchDone
		}()
	} else {
		defer probeCancel()
	}
	look, perr := probeLocatorFn(probeCtx, targetSelector)
	// The probe's OWN deadline is read here, before the look's context is
	// torn down (recheck of 88b1beb8e, silent-failure F2): only a look whose
	// own budget really ran out may become the stuck-tab answer — errors.Is
	// against DeadlineExceeded, because ANY ended context is not the same
	// thing (fix round 4, K2): the caller's context can also be cancelled —
	// the hard stop — and a page error carrying the deadline TEXT that
	// arrives while that happens must keep its cause, never become the
	// stuck-tab answer. isCDPTimeout
	// also matches the error TEXT, so a page that answers with an exception
	// containing "context deadline exceeded" must never be classified by it
	// alone.
	deadlineOver := errors.Is(probeCtx.Err(), context.DeadlineExceeded)
	probeCancel()

	switch {
	case perr != nil:
		// A dialog recorded while the look ran IS the answer (it wedged the
		// renderer between the wait's deadline and the look).
		if dlg := mgr.PendingDialogOnTab(sessionID, tabCtx); dlg != nil {
			return dialogBlockedError(toolName, dlg), true
		}
		// The tab's own context ended during the look: the tab went away —
		// that is a different answer from a tab that sits there and does not
		// answer. Read FIRST among the failure causes, before the deadline
		// (fix round 5, P2): a closing tab cancels the look's context instead
		// of letting its budget run out, so the deadline reading below never
		// sees it and the answer would fall through to "the final check
		// failed". Order when both land during one look: the TAB answer wins
		// over a Stop — this branch requires the tab's own context to have
		// really ended, which is the fact an agent can act on. A Stop with
		// the tab still alive never reaches it: liveCtx.Err() is nil then,
		// and the stop-cancelled look keeps its own answer below (its cause,
		// fix round 4, K2).
		if liveCtx.Err() != nil {
			return fmt.Errorf("%s: the tab went away (closed or crashed) while the final check ran — "+
				"re-open the page and retry", toolName), true
		}
		if deadlineOver && isCDPTimeout(perr) {
			// The page would not answer even the tiny, freshly-budgeted
			// look: a genuinely stuck tab, and today's advice is the right
			// answer. This is the ONLY path to the stuck-tab text.
			return stuckTabError(mgr, sessionID, tabCtx, toolName), true
		}
		// The page ANSWERED — with a script error, a protocol failure, or an
		// execution context that changed under the check. Say what came
		// back; never swallow it into stuck-tab or not-found wording.
		return fmt.Errorf("%s: the final check on element %q failed before it could answer: %v — "+
			"the page may have changed during the check; retry the %s",
			toolName, displayTarget, perr, toolName), true
	case !look.Found:
		// Page evidence: nothing matching the locator is on the page. The
		// issue #1995 answer — and never the stuck-tab text.
		return fmt.Errorf("%s: element %q not found — nothing matching it is on the page",
			toolName, displayTarget), true
	case awaitVisibility && !look.Visible:
		// Measured hidden: the look observed the element's rendered state,
		// so the visibility answer is EARNED. It stays bounded to what was
		// observed — no claim that a future wait can never succeed (the
		// element may simply become visible).
		return fmt.Errorf("%s: element %q is on the page but did not become visible within the wait "+
			"budget — the check measured it hidden right now (no rendered box, display:none, "+
			"visibility:hidden, or equivalent), so a visibility wait cannot succeed while it stays hidden; "+
			"use browser_get_text, which reads DOM presence rather than visibility, when you only need "+
			"the element's content or to confirm it exists",
			toolName, displayTarget), true
	case awaitVisibility:
		// The element is there and VISIBLE right now — the wait failed
		// anyway. What is KNOWN is said first (it is there and visible; try
		// the same wait again); the stale state is only a hedged second
		// possibility, because a healthy page whose element appeared just
		// after the deadline reaches this branch too (recheck of 88b1beb8e,
		// silent-failure F3) — nothing here may claim the tab stopped
		// answering, when the look just proved the page answers.
		return fmt.Errorf("%s: element %q is on the page and visible right now, so the wait ended without "+
			"finishing — trying the same wait again is the right step; if it keeps failing, %s",
			toolName, displayTarget, staleStateAdvice()), true
	default:
		// The element IS on the page and the caller only awaited presence:
		// the call ended without finishing, on a page the look just proved
		// answers. Same shape as the visible branch: the known facts first
		// (it is there now; try again), the stale state hedged as the second
		// possibility — never "the tab stopped answering".
		return fmt.Errorf("%s: element %q is on the page right now, so this was not a missing element — "+
			"the call ended without finishing; try the same %s again. If it keeps failing, %s",
			toolName, displayTarget, toolName, staleStateAdvice()), true
	}
}

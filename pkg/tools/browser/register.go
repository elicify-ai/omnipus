package browser

import (
	"context"
	"errors"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// ManagerResolver hands a tool the BrowserManager for the turn it is executing
// in. Implemented in pkg/agent over ResolveBrowsingKey + BrowserManagerForKey;
// faked in pkg/tools/browser tests. The interface lives in pkg/tools/browser
// and is implemented in pkg/agent because the import direction forbids the
// reverse — pkg/tools/browser cannot import pkg/agent.
type ManagerResolver interface {
	// ManagerFor resolves this turn's browser, launching it on first use.
	// Returns ErrNoBrowsingContext, ErrNoTabOwner, or a launch error. It NEVER
	// returns "pool full" — there is no pool cap at all (D1.5a, §0.6).
	//
	// It also returns the turn's OWN TabOwner — its "home" tab set:
	// TabOwnerSession(tools.ToolTranscriptSessionID(ctx)) for every ordinary
	// tool call. When the turn carries no transcript session id this returns
	// ErrNoTabOwner — it does NOT fall back to the workspace-owned set, which
	// would let a transcript-less turn drive the operator's tabs.
	//
	// This is the turn's HOME set, not necessarily the set the call acts on.
	// An agent reaches the operator's workspace-owned tabs by ACTING on one it
	// was shown by browser_list_tabs (FR-070: implicit acquisition, no tool,
	// no policy entry, no wire field) — resolveTurn resolves that, not this
	// interface, because it is a property of the call rather than of the turn.
	ManagerFor(ctx context.Context) (*BrowserManager, BrowsingKey, TabOwner, error)
}

// evaluateEnabled does not control registration — browser_evaluate is ALWAYS
// registered, and always was. What it controls is EXECUTION, via the per-tool
// executeEnabled gate inside EvaluateTool.Execute.
//
// It is sourced from cfg.Sandbox.BrowserEvaluateEnabled, which is now SEEDED
// TRUE (ADR D1.9b ruling 2), so on a standard installation the tool executes
// and WHICH AGENTS may call it is decided by tool policy — Jim holds the only
// agent-level grant. The flag is the operator's installation-wide kill switch,
// not the per-agent control it used to read as.
//
// The executeEnabled gate below is the one and only thing stopping
// browser_evaluate at runtime (#438; the pkg/policy declarative mirror of this
// intent was removed as dead code, #70 — do not reintroduce it as a substitute
// for this gate).
//
// All tools registered:
//   - browser_navigate  — navigate to a URL (SSRF-checked)
//   - browser_click     — click an element by CSS selector
//   - browser_type      — type text into an input
//   - browser_screenshot — capture a full-page JPEG screenshot
//   - browser_get_text  — extract inner text from an element
//   - browser_wait      — wait for an element to appear
//   - browser_evaluate  — execute JS (policy-gated deny-by-default, SEC-04)
//   - browser_list_tabs  — list the open tabs + which is active (ADR-041)
//   - browser_switch_tab — make a tab active; tools + live view follow it (ADR-041)
//   - browser_close_tab  — close a tab; never leaves zero tabs (ADR-041)
//   - browser_open_tab   — open a NEW tab (does not reuse the current one) and optionally navigate it
//   - browser_handover   — voluntarily hand the browser to the human operator (ADR-085 D7, BROWSER-FR-046)
//   - browser_login      — keep, load, clear or delete the login of a website
//   - browser_upload_file — attach files to the page
//   - browser_steps      — run several browser tools in one call
//
// agentHome is the agent's fixed home directory and restrict maps to
// fspolicy.FSScopeConfined (true) / FSScopeUnrestricted (false) — both are
// threaded through solely for ScreenshotTool's ResolvePath-based write
// (ADR-046 FR-009), mirroring the restrict/agentHome pair every other
// path-taking tool receives from its own constructor.
// RegisterTools registers browser automation tools with the given registry.
//
// The manager is RESOLVED PER CALL, not captured at registration (FR-002a).
// Before ADR-075 this function constructed one BrowserManager and closed every
// tool struct over it, which is what made a tool's browser a property of the
// agent that happened to be registered rather than of the turn being executed.
// No tool struct holds a *BrowserManager after this change — the structural
// test TestRegisterTools_NoBoundManagerField asserts it.
func RegisterTools(
	registry *tools.ToolRegistry,
	res ManagerResolver,
	evaluateEnabled bool,
	agentHome string,
	restrict bool,
) error {
	if registry == nil {
		return errors.New("browser: RegisterTools requires a tool registry")
	}
	if res == nil {
		return errors.New("browser: RegisterTools requires a ManagerResolver")
	}

	// RegisterReplacing, not Register: this function re-runs on EVERY hot
	// reload (registerSharedTools via ReloadProviderAndConfig, any Settings
	// save, UpsertAgentFast), and each re-run must install tools carrying the
	// operator's CURRENT security state — EvaluateTool.executeEnabled and the
	// screenshot workspace confinement.
	// #278 hardened Register to keep the incumbent and DISCARD a same-name
	// newcomer, which is right for an untrusted claim but silently voided
	// this first-party re-wire: disabling browser_evaluate in Settings
	// reported success and left the JS-execution gate open. Regression test:
	// TestRegisterTools_RewireMustApplyNewSecurityState.

	files := fileAccess{agentHome: agentHome, restrict: restrict}
	register := func(tool interface {
		tools.Tool
		setFileAccess(files fileAccess)
	},
	) {
		tool.setFileAccess(files)
		registry.RegisterReplacing(tool)
	}

	register(&NavigateTool{res: res})
	register(&ClickTool{res: res})
	register(&TypeTool{res: res})
	register(&ScreenshotTool{res: res, agentHome: agentHome, restrict: restrict})
	register(&GetTextTool{res: res})
	register(&WaitTool{res: res})
	// browser_evaluate is always registered so the LLM sees it; the evaluateEnabled
	// flag is forwarded to the tool's Execute method, which is the SOLE live gate
	// (deny-by-default unless the operator opts in) — see the doc comment above.
	register(&EvaluateTool{res: res, executeEnabled: evaluateEnabled})
	// ADR-041 D3 — tab-management tools.
	register(&ListTabsTool{res: res})
	register(&SwitchTabTool{res: res})
	register(&CloseTabTool{res: res})
	// Opens a NEW tab (the agent-facing counterpart to the human "+" button)
	// — distinct from browser_navigate, which reuses the current tab.
	register(&OpenTabTool{res: res})
	// ADR-075 D2 — the interaction verbs and the accessibility snapshot.
	//
	// EVERY ONE OF THESE LINES LANDS IN THE SAME COMMIT AS ITS POLICY SEED
	// (pkg/coreagent/core.go's allStaticToolNames + per-agent maps and
	// pkg/config/defaults.go's global ceiling). Under the ADR-077 two-layer
	// model, a registered tool with no pkg/config/defaults.go ceiling entry
	// DOES abort boot: ReconcileToolPolicyCeiling has no shipped default to
	// reconcile from, so ValidateToolPolicyCoverage finds a genuine
	// both-sides gap and aborts loudly (the never-firing tripwire, firing).
	// A tool with a global ceiling entry but no per-agent seed simply rides
	// that ceiling value for every agent — the intended, normal state, not a
	// defect.
	register(&SelectOptionTool{res: res})
	register(&PressKeyTool{res: res})
	register(&HoverTool{res: res})
	// Read-only (FR-038): browser_snapshot takes neither the human-control
	// gate nor the write lease, so it answers while a human is driving the tab.
	register(&SnapshotTool{res: res})
	// Recovery verb (FR-035): browser_handle_dialog takes neither the
	// human-control gate nor the write lease either, but for a different
	// reason than the snapshot's. The snapshot is exempt because it only
	// reads; this one is exempt because the fault it repairs is what holds
	// both gates. The turn that raised the dialog is still blocked on CDP and
	// still owns the lease, and a human staring at a wedged tab has no button
	// — so gating this behind either one is a deadlock, not a safety
	// property.
	register(&HandleDialogTool{res: res})
	// browser_handover (ADR-085 D7, BROWSER-FR-046): voluntarily hand the
	// browser to the human operator. Registered unconditionally, like every
	// other browser tool — its own FR-052 refusal (take-control disabled)
	// is a runtime check inside HandoverTool.Execute, not a registration
	// gate, matching browser_evaluate's executeEnabled pattern above: an
	// operator reading the tool catalog should see the tool exists, and
	// learn from calling it (not from its absence) that it currently does
	// nothing.
	register(&HandoverTool{res: res})
	register(&LoginTool{res: res})
	// Default "ask"; under Auto-approve it runs without a question.
	register(&UploadFileTool{res: res, agentHome: agentHome, restrict: restrict})
	// Runs other browser tools. Each step takes the way of a call of its own, so
	// it is checked there and not here.
	register(&StepsTool{res: res})

	return nil
}

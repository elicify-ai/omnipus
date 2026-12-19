// shell_blind_preflight.go — P8 Decision 3 (Q3 = A, SEC-P8-1/2): one
// approval card for a command Omnipus cannot read, under Auto with a kernel
// sandbox enforcing.
//
// ClassifyPathOperations returning ok=false used to trigger two independent
// asks: D7's fs_preflight_blind and D8's blind network need. Now one answer
// settles both:
//
//   - the network part needs escalation (no running allowance covers it):
//     one card of kind "blind_preflight". Approve Once runs this command with
//     a single-use proxy token and stores nothing; Allow for X stores ONLY the
//     network part, RecordNetworkGrantFor(agent, hosts, X). No file grant,
//     exact-command grant or prefix grant is ever recorded here.
//   - the network part is already covered (or not network-capable): one
//     file-only "fs_preflight_blind" card that stores nothing; its note says
//     network is already allowed until the allowance ends and the click adds
//     no network access.
//
// The card is the LAST app-level gate: D3 deny/ask and the tool policy ran
// before enforceShellPermissionMode reached this point, and the protected-
// file and command-text guards (guardCommandClassified) run here before the
// card, with the same grants and cwd executeRun later re-checks them with —
// so a timed allowance is only stored for a command that will start.

package tools

import (
	"context"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Card kinds of the blind path. blindPreflightKind is new (P8); the file-only
// kind keeps the existing name the gateway already treats as one-request.
const (
	blindPreflightKind   = "blind_preflight"
	fsBlindPreflightKind = "fs_preflight_blind"
)

var ctxKeyShellRunCWD = &toolCtxKey{"shellRunCWD"}

// withShellRunCWD carries executeRun's resolved working directory to the
// blind card's app-level gate, so that gate judges the command exactly as
// executeRun's later guard does.
func withShellRunCWD(ctx context.Context, cwd string) context.Context {
	return context.WithValue(ctx, ctxKeyShellRunCWD, cwd)
}

// shellRunCWD returns the cwd executeRun resolved for this call, else the
// turn's base directory (a direct enforceShellPermissionMode caller).
func (t *ExecTool) shellRunCWD(ctx context.Context) string {
	if cwd, ok := ctx.Value(ctxKeyShellRunCWD).(string); ok && cwd != "" {
		return cwd
	}
	if d := TurnWorkspaceDir(ctx); d != "" {
		return d
	}
	return t.workingDir
}

// enforceBlindPreflight asks the one card for an unreadable command and
// settles the call's network posture from the answer. result is the Auto
// result enforceShellPermissionMode built; it is returned filled in, or a
// refusal (nothing runs, nothing is stored).
func (t *ExecTool) enforceBlindPreflight(ctx context.Context, command string, result *shellPermissionResult) (*shellPermissionResult, *ToolResult) {
	sessionID, agentID, toolCallID := ToolTranscriptSessionID(ctx), ToolAgentID(ctx), ToolCallID(ctx)
	existing := t.approvalGrants.PathGrantsFor(sessionID, agentID)
	if refused := t.blindAppGate(ctx, command, existing); refused != nil {
		return nil, refused
	}

	sites, residual := programSiteSplit(turnProgramsFrom(ctx), command)
	need := t.evaluateNetworkNeed(residual, sessionID, agentID)
	escalate := need.verdict.NeedsEscalation()
	kind, hosts := fsBlindPreflightKind, []string(nil)
	if escalate {
		kind, hosts = blindPreflightKind, need.verdict.Hosts
	}
	approved, reason, allowFor := t.requestPreflightApproval(ctx, sessionID, agentID, toolCallID, command,
		kind, t.blindCardNote(agentID, need, escalate), hosts)
	if !escalate || !approved {
		allowFor = 0 // a file-only card, or a refusal, never stores anything
	}
	t.auditBlindAnswer(ctx, blindAnswer{
		sessionID: sessionID, agentID: agentID, toolCallID: toolCallID, command: command,
		need: need, escalate: escalate, approved: approved, reason: reason, allowFor: allowFor,
	})
	if !approved {
		return nil, shellDenialResult(ctx, reason, preflightDenialMessage("unreadable-command", reason))
	}

	result.pathGrants = existing
	if escalate {
		result.networkGranted, result.egressToken = t.grantApprovedNetwork(sessionID, agentID, hosts, allowFor)
	} else {
		result.networkGranted, result.egressToken = t.coveredNetwork(need, sessionID, agentID)
	}
	if len(sites) > 0 {
		result.networkGranted = true
		result.egressToken = t.grantProgramSites(result.egressToken, sites, sessionID, agentID)
	}
	return result, nil
}

// blindAppGate runs executeRun's own command guards (substitution guard,
// protected internal files, the workspace text scan) BEFORE the card, with
// the grants and cwd executeRun re-checks them with afterwards. A refused
// command never shows a card (T-BC-9c).
func (t *ExecTool) blindAppGate(ctx context.Context, command string, grants []fspolicy.PathGrant) *ToolResult {
	msg, protected := t.guardCommandClassified(ctx, command, t.shellRunCWD(ctx), grants)
	switch {
	case msg == "":
		return nil
	case protected:
		return ProtectedInternalFileResult(t.Name(), msg)
	default:
		return ErrorResult(msg)
	}
}

// blindCardNote is the card's server-built note (P8 §5.2): only the text the
// server alone can build. The card itself shows the headline and the files
// rule (the combined card) or the headline (the file-only card), so the note
// never repeats them. The combined card's note is the visible addresses and
// the platform-truthful reach; the file-only card's note says until when a
// running network allowance already covers the command. A file-only card for
// a command that needs no network has no allowance to name; its note is the
// files rule, because the card shows the banner only with a non-empty note
// and shows no files rule of its own.
func (t *ExecTool) blindCardNote(agentID string, need networkNeed, escalate bool) string {
	switch {
	case escalate:
		return blindAddressSentence(need.verdict.Hosts) + " " + blindReachSentence()
	case need.verdict.Flagged:
		return "Network is already allowed " + t.networkAllowanceUntil(agentID, need.verdict.Hosts) +
			", and this click adds no network access."
	default:
		return "This run only. No file access is added; the sandbox and protected-file rules still apply."
	}
}

// blindAddressSentence names the addresses visible in the command text, and
// says plainly that they are not the boundary.
func blindAddressSentence(hosts []string) string {
	if len(hosts) == 0 {
		return "No address is visible in the command text."
	}
	return "Addresses visible in the command: " + strings.Join(hosts, ", ") +
		". Variables, scripts or configuration can name others."
}

// blindReachSentence states what the kernel lets an approved command reach:
// the default connect ports to any address, plus the egress proxy's port.
// Each platform gets its true boundary (P8-GATE-SEC-03):
//   - macOS: Seatbelt limits TCP and UDP destination ports alike;
//   - Linux with Landlock network rules (ABI 4+): only TCP connect ports are
//     limited (computeRights handles TCP rights only), UDP ports are not;
//   - Linux below ABI 4: port limits are not enforced at all.
func blindReachSentence() string {
	const proxyList = "the proxy's address list still applies to traffic sent through it."
	ports := portList(sandbox.DefaultConnectPorts)
	if runtime.GOOS == "linux" && sandbox.ProbeLandlockABI() >= 4 {
		return "Approving lets this command reach any address on TCP destination ports " + ports +
			", plus Omnipus's local proxy port when one is running. The operating system limits TCP ports, " +
			"not addresses; UDP ports are not confined. The proxy's address list still applies to traffic sent through it."
	}
	sentence := "Approving lets this command reach any address on ports " + ports +
		", plus Omnipus's local proxy port when one is running. The operating system limits ports, not addresses; " +
		proxyList
	if runtime.GOOS == "linux" {
		sentence += " Port limits are not enforced on this system, so approving allows any port."
	}
	return sentence
}

// portList renders ports as "53, 80 and 443".
func portList(ports []uint16) string {
	words := make([]string, 0, len(ports))
	for _, p := range ports {
		words = append(words, strconv.Itoa(int(p)))
	}
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// networkAllowanceUntil renders the end of the running allowance that covers
// hosts ("until 14:05 UTC on 5 Dec 2026"). An allowance with no end lives in
// memory until Omnipus restarts.
func (t *ExecTool) networkAllowanceUntil(agentID string, hosts []string) string {
	end, ok := t.approvalGrants.NetworkAllowanceEnd(agentID, hosts)
	switch {
	case !ok:
		return "until this agent's current network allowance ends"
	case end.IsZero():
		return "until Omnipus restarts"
	default:
		return "until " + end.UTC().Format("15:04 MST on 2 Jan 2006")
	}
}

// blindAnswer is one answered blind card, for its audit events.
type blindAnswer struct {
	sessionID, agentID, toolCallID, command string
	need                                    networkNeed
	escalate, approved                      bool
	reason                                  string
	allowFor                                time.Duration
}

// auditBlindAnswer records, after the one answer, the escalation and decision
// events of the checks actually involved (P8 §5.2 item 4): the filesystem
// part always; the network part only when it escalated — a network part a
// running allowance covered emits nothing. Every event carries the tool-call
// id and the chosen duration. No-op without an audit logger.
func (t *ExecTool) auditBlindAnswer(ctx context.Context, a blindAnswer) {
	if t.auditLogger == nil {
		return
	}
	extra := map[string]any{"tool_call_id": a.toolCallID, "duration": a.allowFor.String()}
	audit.EmitShellPreflightEscalationWith(ctx, t.auditLogger, audit.ShellPreflightFilesystem, a.agentID, a.sessionID, t.Name(), a.command,
		"the command could not be parsed for filesystem references (FR-020 blind spot)",
		"unknown — classifier could not extract path/operation references", extra)
	if a.escalate {
		audit.EmitShellPreflightEscalationWith(ctx, t.auditLogger, audit.ShellPreflightNetwork, a.agentID, a.sessionID, t.Name(), a.command,
			a.need.verdict.PolicyRule, networkEscalationNote(a.need.verdict.Hosts), extra)
	}
	audit.EmitShellApprovalDecisionWith(ctx, t.auditLogger, blindOutcome(a.approved, false), a.agentID, a.sessionID, t.Name(), a.command,
		fsBlindPreflightKind, a.reason, extra)
	if a.escalate {
		audit.EmitShellApprovalDecisionWith(ctx, t.auditLogger, blindOutcome(a.approved, a.allowFor > 0), a.agentID, a.sessionID, t.Name(), a.command,
			"network_preflight", a.reason, extra)
	}
}

// blindOutcome maps an answer to its audit outcome (as emitApprovalDecision).
func blindOutcome(approved, recordsGrant bool) audit.ShellApprovalOutcome {
	switch {
	case !approved:
		return audit.ShellApprovalDeny
	case recordsGrant:
		return audit.ShellApprovalAllowWithGrant
	default:
		return audit.ShellApprovalAllowOnce
	}
}

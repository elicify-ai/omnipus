// auto_approve_gate.go: ADR-092 D9 — the agent loop's one Auto-approve check
// (docs/internal/specs/adr-092-auto-for-other-tools-design.md §2, §5.1, §5.4).
//
// autoApproveActive is the single answer to "is Auto on for this call?".
// bash's shell mode (ShellPermissionGate.liveMode) and every other tool's
// Auto verdict (autoApproveFor) both read it, so the two can never disagree
// about whether Auto applies. autoApproveFor then asks pkg/tools'
// classifier whether this particular call may run without a prompt.

package agent

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// autoApproveActive reports whether Auto-approve is in force for calls in
// sessionID. Both of the following must hold:
//
//   - a config is loaded and God Mode is off (God Mode floors the ceiling at
//     allow and has no Auto machinery of its own);
//   - SessionAutoApprove is on: the chat's per-session modifier when set,
//     otherwise the global default. A delegated turn runs in its own session
//     that inherited its parent's modifier (inheritSessionPermissions), so a
//     helper of an auto-approve chat is auto-approved exactly as its parent.
//
// [2026-09-24, founder decision] Auto no longer requires an enforcing kernel
// sandbox (ADR-092 D1/J13, revised). It applies to every tool, bash
// included, whether or not Landlock/Seatbelt is enforcing — that covers
// Windows, a sandbox that failed to start, and permissive mode. Without a
// kernel sandbox, bash's D7/D8 pre-flights and the text-based guards are the
// only checks on what a command touches; see ADR-092's 2026-09-24 revision
// note for the accepted risk. Whether a kernel sandbox was enforcing at call
// time is still recorded on the tool.auto_approved audit row
// (emitToolAutoApprovedAudit below) so an operator can find every
// auto-approval that ran unconfined.
func (al *AgentLoop) autoApproveActive(sessionID string) bool {
	if al == nil {
		return false
	}
	cfg := al.GetConfig()
	if cfg == nil || GodModeActive(cfg) {
		return false
	}
	return al.SessionAutoApprove(sessionID)
}

// autoApproveActiveFor is autoApproveActive for the calling turn's own
// acting session.
func (al *AgentLoop) autoApproveActiveFor(ts *turnState) bool {
	if ts == nil {
		return false
	}
	return al.autoApproveActive(ts.transcriptSessionID)
}

// skillAsksSettled says which questions about a skill are settled in sessionID
// without a person: all of them while God Mode is in force, the permission of
// the skill while Auto-approve is on. Nothing is recorded as approved.
func (al *AgentLoop) skillAsksSettled(sessionID string) tools.SkillAsksSettled {
	switch {
	case al == nil:
		return tools.SkillAsksNone
	case GodModeActive(al.GetConfig()):
		return tools.SkillAsksAll
	case al.autoApproveActive(sessionID):
		return tools.SkillAsksPermission
	default:
		return tools.SkillAsksNone
	}
}

// autoApproveFor returns the Auto verdict for a call whose effective policy
// is Ask. It applies the runtime exceptions before consulting the tool table.
func (ex *agentLoopRunTurnToolsExecute) autoApproveFor() tools.AutoVerdict {
	rt := ex.rx.rr.rq.ri.rf.rt
	ts := rt.ts
	if ex.toolName == "bash" {
		return tools.AutoVerdict{Class: tools.AutoVerdictClassAsks, Reason: "bash is decided by its own shell permission mode"}
	}
	// The two email tools ask in a chat and run in a task whose Auto is on,
	// also while God Mode is in force. A turn that refuses approvals at once,
	// such as a finished run that is woken, is no running task.
	if tools.AutoApproveClassOf(ex.toolName) == tools.AutoAsksInChats {
		if !ts.opts.AutoDenyAsk && rt.al.inTaskRun(ts.transcriptSessionID) && rt.al.SessionAutoApprove(ts.transcriptSessionID) {
			return tools.AutoVerdict{Run: true, Class: tools.AutoVerdictClassAsksInChats,
				Reason: ex.toolName + " runs under Auto in the run of a task"}
		}
		return tools.AutoVerdict{Class: tools.AutoVerdictClassAsksInChats, Reason: ex.toolName + " asks in a chat"}
	}
	if !rt.al.autoApproveActiveFor(ts) {
		return tools.AutoVerdict{Class: tools.AutoVerdictClassAsks, Reason: "Auto-approve is not active"}
	}
	// A file tool that writes into a skill folder changes a skill. When that
	// needs approval, edit_skill's class decides, not the file tool's.
	if ex.skillWriteKey != "" && rt.al.editSkillPolicy(ts) == string(config.ToolPolicyAsk) {
		return tools.ClassifyAutoApprove(rt.turnCtx, "edit_skill", nil, ex.toolArgs)
	}
	var instance tools.Tool
	if ts.agent != nil && ts.agent.Tools != nil {
		if t, ok := ts.agent.Tools.Get(ex.toolName); ok {
			instance = t
		}
	}
	return tools.ClassifyAutoApprove(rt.turnCtx, ex.toolName, instance, ex.toolArgs)
}

// emitToolAutoApprovedAudit writes the §5.5 tool.auto_approved row for a
// call Auto is about to run without a prompt. kernel_sandbox on the row
// records sandbox.TurnPolicyBaseInstalled() at this exact moment
// [2026-09-24, founder decision]: since Auto no longer requires an
// enforcing kernel sandbox, this is the only place that records whether THIS
// particular auto-approval ran confined or not.
func (al *AgentLoop) emitToolAutoApprovedAudit(ctx context.Context, ts *turnState, toolName string, verdict tools.AutoVerdict) {
	if ts == nil {
		return
	}
	audit.EmitToolAutoApproved(ctx, al.auditLogger, ts.agentID, ts.sessionKey, toolName, string(verdict.Class), verdict.Reason, nil,
		sandbox.TurnPolicyBaseInstalled())
}

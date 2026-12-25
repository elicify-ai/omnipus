// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Issue #875 follow-on (test-only): the two rows the release coverage stops
// short of. Release already proves that a hand-back keeps the unattended
// mark — no approval request, no run (TestHandBackKeepsUnattended_875, the
// #875 rider). Still missing as tests, per the issue's Done-when and the
// 22 Dec follow-on note:
//
//   - TestHandBackAuditReasonTaskRun_875 — the audit record's unattended
//     reason after a hand-back: an unattended run that delegates, then hits
//     an Ask tool after the hand-back, is refused immediately, with the
//     unattended reason in the audit. The defect this row pins is the
//     timeout shape: a resumed turn that lost its mark opened an approval
//     nobody could answer and the audit showed the expiry, not the
//     refusal.
//   - TestHandBackAttendedChatStillAsks_875 — the attended case: the same
//     delegate-then-hand-back flow in a person's live chat still shows the
//     approval card, in the person's own chat.
//
// ORACLE (never the code): issue #875's Done-when sentences, quoted above;
// the two tests it asks for are exactly these rows. Expected GREEN on
// release: the fix is in, these rows close what the issue left open.
//
// PLAN (elicify-test-writing step 1)
//
//   - Behaviour under test: at a hand-back continuation, the attendance
//     classification decides ask vs refuse, and the refusal's audit record
//     names the unattended reason.
//   - Specification source: issue #875's Done-when (this file's header) and
//     the follow-on note naming the two missing tests. The audit reason's
//     value space (a task or plan chain refuses with the task-run reason,
//     never a cron reason) is the documented reason table the audit row is
//     written from.
//   - Unit boundary: REAL — the same fixtures the rider rows use (real
//     loop, real task executor, real delegate tool, real completion
//     hand-back delivery, real audit logger writing a file). Scripted only
//     at process edges: the model provider (scenario / parked provider),
//     the ask-policy bash stub, and the PolicyApprover stand-in whose call
//     record IS the fact "an approval card was raised".
//   - Observables: the audit record (event tool.policy.ask.denied, fields
//     tool_name + reason); the approver's call record; the bash stub's
//     executed flag; the approval's routing session.
//   - Mutations this row set must die to (deferred to CHECK): the audit
//     written with a wrong reason; the attended chain classified
//     unattended at the hand-back (the card never raised).
//
// Tests cite the issue number only; they name no workspace, pod, job or
// provider.

package agent

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// TestHandBackAuditReasonTaskRun_875 — issue #875 Done-when, first test:
// an unattended run that delegates, then hits an Ask tool after the
// hand-back, is refused immediately, with the unattended reason in the
// audit. Expected GREEN on release.
func TestHandBackAuditReasonTaskRun_875(t *testing.T) {
	auditDir := t.TempDir()
	// The audited fixture installs the audit logger before the task
	// goroutines start — a post-start assignment races with turn goroutines
	// reading al.auditLogger — and the oracle below reads the chain's audit
	// trail from auditDir.
	f, _, parentID := newAtt2181HandBackTreeAudited(t, "handback-875-audit", auditDir)
	// Positive control for correlation: an earlier refusal in this same
	// session must exist, but must NOT be mistaken for the resumed turn's.
	require.Eventually(t, func() bool {
		records, err := readScheduledAuditRecords(filepath.Join(auditDir, "audit.jsonl"))
		if err != nil {
			return false
		}
		for _, rec := range records {
			fields, ok := rec["fields"].(map[string]any)
			if rec["event"] == audit.EventToolPolicyAskDenied && ok &&
				fields["session_id"] == parentID && fields["turn_id"] == f.handback.initialTurnID &&
				fields["tool_name"] == att2181AskTool && fields["reason"] == string(audit.AskDenyReasonTaskRun) {
				return true
			}
		}
		return false
	}, 10*time.Second, 50*time.Millisecond, "issue #875 setup: earlier task refusal audit control missing")

	// The hand-back: the parent's continuation turn runs from it and calls
	// the ask-policy tool — the same drive the #875 rider row uses.
	f.att2181HandBack(t)

	// "Refused immediately": no approval was ever raised (so nothing could
	// time out either) and the ask-policy tool never executed.
	require.Empty(t, f.approver.recorded(),
		"issue #875: an unattended run's post-hand-back Ask call must be refused before any "+
			"approval is raised — an approval was recorded instead")
	require.False(t, f.stub.wasCalled2181(),
		"issue #875: the ask-policy tool must never execute in an unattended chain")

	// THE ORACLE: the audit carries the unattended reason for the refused
	// call — tool.policy.ask.denied naming the tool with the task-run
	// reason. A resumed turn that lost its mark would show the expiry of an
	// approval nobody could answer instead.
	found := false
	require.Eventually(t, func() bool {
		records, err := readScheduledAuditRecords(filepath.Join(auditDir, "audit.jsonl"))
		if err != nil {
			return false
		}
		for _, rec := range records {
			if rec["event"] != audit.EventToolPolicyAskDenied {
				continue
			}
			fields, ok := rec["fields"].(map[string]any)
			if ok && fields["tool_name"] == att2181AskTool &&
				fields["agent_id"] == testDefaultAgentID && fields["session_id"] == parentID &&
				fields["turn_id"] == f.handback.resumedTurnID &&
				fields["reason"] == string(audit.AskDenyReasonTaskRun) &&
				fields["approval_id"] == "" && fields["approver_user_id"] == "" {
				found = true
				return true
			}
		}
		return false
	}, 10*time.Second, 50*time.Millisecond,
		"issue #875: the audit must carry the unattended reason (%q) for the refused ask-policy "+
			"call after the hand-back in parent %q resumed turn %q — an earlier refusal or "+
			"an approval's expiry cannot satisfy this record (found=%t)",
		audit.AskDenyReasonTaskRun, parentID, f.handback.resumedTurnID, found)
}

// TestHandBackAttendedChatStillAsks_875 — issue #875 Done-when, second
// test: the same flow in an attended live chat still shows the approval
// card. Expected GREEN on release.
func TestHandBackAttendedChatStillAsks_875(t *testing.T) {
	// The person chat's post-hand-back continuation: the ask-policy call,
	// then the final text.
	scenario := testutil.NewScenario().
		WithToolCall(att2181AskTool, `{"command":"`+att2181AskCommand+`"}`).
		WithText("finished after the hand-back")
	f := newAtt2181Fixture(t, scenario)

	// The helper parks at the process edge, exactly like the unattended
	// hand-back tree's helper, so the hand-back happens under the row's
	// control.
	helperInst, ok := f.al.GetRegistry().GetAgent(att2181HelperAgent)
	require.True(t, ok, "SETUP: the helper agent is not registered")
	park := &att2181ParkedHelper{release: make(chan struct{})}
	helperInst.Provider = park
	t.Cleanup(func() { park.release2181() })

	// A person's live chat delegates the helper through the real delegate
	// tool (an attended root: no task, no plan).
	personChat := newTestSteeringSession(t, f.al, att2181Workspace)
	ctx := tools.WithTranscriptSessionID(context.Background(), personChat)
	ctx = tools.WithAgentID(ctx, testDefaultAgentID)
	ctx = tools.WithToolCallID(ctx, "att2181-handback-875b")
	res := delegateToolFor(t, f.al).Execute(ctx, map[string]any{
		"action": "run", "agent_id": att2181HelperAgent, "task": "finish the helper part",
	})
	require.NotNil(t, res, "SETUP: the delegate tool returned no result")
	require.False(t, res.IsError, "SETUP: the chat's delegate run refused: %s", res.ForLLM)

	require.Eventually(t, func() bool { return park.enteredCount() >= 1 },
		15*time.Second, 20*time.Millisecond,
		"SETUP: the delegated helper never reached its provider")

	// The hand-back: release the helper and drive its real completion
	// hand-back wake into the person's chat — exactly the delivery the bus
	// publishes.
	park.release2181()
	select {
	case wake := <-f.al.bus.InboundChan():
		hctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := f.al.processSystemMessage(hctx, wake)
		require.NoError(t, err, "the person chat's post-hand-back turn failed: %v", err)
	case <-time.After(15 * time.Second):
		t.Fatal("the released helper never published its completion hand-back wake")
	}

	// THE ORACLE: the attended chat still asks — the approval card is
	// raised after the hand-back.
	require.Eventually(t, func() bool { return len(f.approver.recorded()) >= 1 },
		15*time.Second, 20*time.Millisecond,
		"issue #875, second test: the same delegate-then-hand-back flow in an attended live "+
			"chat must still show the approval card — no approval was raised")

	// ... and it appears in the person's own chat, not a side session.
	reqs := f.approver.recorded()
	require.Equal(t, personChat, reqs[0].SessionID,
		"issue #875, second test: the post-hand-back approval must surface in the person's own "+
			"chat; got %q, want %q", reqs[0].SessionID, personChat)

	// The person answers (the fixture's approver approves), so the call
	// runs and the turn finishes — an attended chain is never refused.
	require.Eventually(t, func() bool { return f.stub.wasCalled2181() },
		15*time.Second, 20*time.Millisecond,
		"issue #875, second test: the ask-policy call must execute once the person approves — "+
			"an attended chain's post-hand-back call is never refused")
	require.Eventually(t, func() bool { return f.prov.CallCount() >= 2 },
		15*time.Second, 20*time.Millisecond,
		"the person chat's post-hand-back turn never finished its scripted responses")
}

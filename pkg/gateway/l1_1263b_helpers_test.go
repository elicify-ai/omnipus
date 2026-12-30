package gateway

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/stretchr/testify/require"
)

type l11263Latch struct {
	ch   chan struct{}
	once sync.Once
}

func newL11263Latch() *l11263Latch { return &l11263Latch{ch: make(chan struct{})} }
func (l *l11263Latch) release()    { l.once.Do(func() { close(l.ch) }) }

// RE-AIMED to B4 (a) + U1 (CA 13:58Z; founder B4 answer A 10 Dec 2026; spec
// L189/L453; Auto is a separate switch and never settles an ask-listed call,
// HC#6): a person's Board Run now with Auto ON globally but the probe
// ask-policy raises the approval in the run's own chat and it WAITS for the
// person — the per-chat Auto off switch (the supported off switch, chief
// 2026-10-18 Q1 A; #1221 removed the per-agent Never-Auto switch) only
// removes auto-approve, it never becomes a refusal. The person's approve
// lets the real write execute and the run settles.
func TestL11263B_PerChatAutoOff_PersonRun_AsksOnce_InRunChat(t *testing.T) {
	gate := newL11263Latch()
	worker := l11263Script(l11263Write(), l11263Claim())
	worker.steps[0].wait = gate.ch // model-edge barrier, not a policy stub
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	t.Cleanup(gate.release)
	id := h.startCheckedRoute2305(t, "board")
	created, err := h.api.taskStore.Get(id)
	require.NoError(t, err)
	require.NotEmpty(t, created.SessionID)
	require.True(t, h.api.agentLoop.SessionModes().Set(created.SessionID, false))
	gate.release()
	entry := h.awaitPersonApproval(t, created.SessionID)
	h.awaitApprovalWaits(t, entry)
	h.answerApproval(t, entry, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, id)
	h.requireTaskOrigin(t, final.SessionID)
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the person's approve lets the real write_file execute")
	require.Equal(t, l11263Content, string(data))
	h.requireOneApprovalEntryTotal(t)
}

// #2305 §3/FR-012: only the box on the task counts. Box on, Auto off in its run chat: one card in the run chat.
func TestL11263B_PerChatAutoOffPlanRunAsksInRunChat(t *testing.T) {
	gate := newL11263Latch()
	worker := l11263Script(l11263Write(), l11263Claim())
	worker.steps[0].wait = gate.ch // model-edge barrier, not a policy stub
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	t.Cleanup(gate.release)
	id := h.startCheckedRoute2305(t, "plan")
	created, err := h.api.taskStore.Get(id)
	require.NoError(t, err)
	require.NotEmpty(t, created.SessionID)
	require.True(t, h.api.agentLoop.SessionModes().Set(created.SessionID, false))
	gate.release()
	entry := h.approveTaskWrite2305(t, id, created.SessionID)
	final := h.awaitTaskAnswered(t, id)
	h.requireTaskOrigin(t, final.SessionID)
	h.requireWrittenTaskProbe2305(t, worker, entry)
}

// RE-AIMED to B4 (a) (CA 13:58Z; founder B4 answer A 10 Dec 2026; spec
// L27 (a)/L180/L189): the ROOT is a person's Board Run now, so the delegated
// leaf's ask-policy write_file call asks in the run's OWN chat — one
// approval, answerable there (the H-3a rule), never a refusal; the person's
// approve lets the real write execute and the chain settles. The
// chain-topology asserts (real delegate receipts, parent chain, task origin,
// helper settling) are unchanged.
func TestL11263B_TaskNestedHelpers_PersonRoot_AsksOnce_InRunChat(t *testing.T) {
	gate := newL11263Latch()
	root := l11263Script(l11263Delegate(l11263Middle), l11263Claim())
	root.steps[1].wait = gate.ch
	middle := l11263Script(l11263Delegate(l11263Leaf), l11263Call("report-child", "message_parent", map[string]any{"kind": "progress", "text": "child probe observed"}))
	middle.steps[1].wait = gate.ch
	leaf := l11263Script(l11263Write())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{
		l11263Agent: root, l11263Middle: middle, l11263Leaf: leaf,
	})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	t.Cleanup(gate.release)
	created := h.createCheckedTask2305(t)
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitOneAskApproval(t)
	require.NoFileExists(t, filepath.Join(h.workDir, l11263File),
		"the delegated probe must not execute before the person answers")
	h.requireApprovalFrameTargets(t, entry, runSession,
		"B4 (a): the leaf's ask is answerable in the person-started run's own chat (the H-3a rule)")
	h.answerApproval(t, entry, ApprovalActionApprove)
	h.awaitObservedWithoutPrompt(t, leaf)
	// Grok re-aim check (CHECK-2181-reaim13-grok.md, row 8): after the
	// approve the real write must have LANDED — the file present with the
	// exact fixture bytes, not merely some tool result observed (a denial
	// result would leave the file absent).
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
		return err == nil && string(data) == l11263Content
	}, 10*time.Second, 10*time.Millisecond,
		"after the person's approve the leaf's write_file must really land the exact fixture bytes — a denial result would leave the file absent or wrong")
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the person's approve lets the real write_file execute")
	require.Equal(t, l11263Content, string(data), "the landed write carries the exact fixture bytes")
	rootTask, err := h.api.taskStore.Get(created.Id)
	require.NoError(t, err)
	h.requireTaskOrigin(t, rootTask.SessionID)
	middleID := l11263DelegateSession(t, root, l11263Middle)
	leafID := l11263DelegateSession(t, middle, l11263Leaf)
	h.requireParent(t, middleID, rootTask.SessionID)
	h.requireParent(t, leafID, middleID)
	h.awaitHelperTerminal(t, leafID)
	gate.release()
	final := h.awaitTaskAnswered(t, created.Id)
	require.Equal(t, runSession, final.SessionID, "the run that asked is the run that finishes")
	h.awaitHelperTerminal(t, middleID)
	h.requireOneApprovalEntryTotal(t)
}

func TestL11263B_PlanHelperAsksInRunChat(t *testing.T) {
	gate := newL11263Latch()
	root := l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
	root.steps[1].wait = gate.ch
	leaf := l11263Script(l11263Write())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: root, l11263Leaf: leaf})
	t.Cleanup(gate.release)
	created := h.startCheckedPlanForReentry2305(t)
	run := h.awaitTaskRunSession(t, created.Id)
	awaitL11263Receipt2305(t, root, "delegate-"+l11263Leaf)
	rootTask, err := h.api.taskStore.Get(created.Id)
	require.NoError(t, err)
	h.requireTaskOrigin(t, rootTask.SessionID)
	leafID := l11263DelegateSession(t, root, l11263Leaf)
	h.requireParent(t, leafID, rootTask.SessionID)
	entry := h.approveTaskWrite2305(t, created.Id, run)
	require.Equal(t, leafID, entry.SessionID)
	h.requireWrittenTaskProbe2305(t, leaf, entry)
	h.awaitHelperTerminal(t, leafID)
	gate.release()
	final := h.awaitTaskAnswered(t, created.Id)
	require.Equal(t, run, final.SessionID)
}

func (h *l11263Harness) awaitObservedWithoutPrompt(t *testing.T, p *l11263Provider) {
	t.Helper()
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		h.forbidPrompt(t)
		select {
		case <-p.observed:
			h.forbidPrompt(t)
			return
		case <-tick.C:
		case <-deadline.C:
			t.Fatal("helper/turn never received its tool result; no approval observed (dispatch or harness failure, not no-prompt RED)")
		}
	}
}

func l11263DelegateSession(t *testing.T, parent *l11263Provider, target string) string {
	t.Helper()
	result, ok := parent.result("delegate-" + target)
	require.True(t, ok, "parent must receive the real delegate launch receipt")
	var receipt gen.DelegateSessionResponse
	require.NoError(t, json.Unmarshal([]byte(result), &receipt), "delegate must actually launch, not refuse: %s", result)
	require.NotEmpty(t, receipt.SessionId)
	return receipt.SessionId
}

func (h *l11263Harness) requireParent(t *testing.T, child, parent string) {
	t.Helper()
	meta, err := h.api.agentLoop.GetSessionStore().GetMeta(child)
	require.NoError(t, err)
	require.Equal(t, parent, meta.ParentSessionID, "real helper's ancestry must reach the task root")
	rec, err := h.api.agentLoop.GetSessionLifecycleStore().Load(child)
	require.NoError(t, err)
	require.NotNil(t, rec.SteeredBy)
	require.Equal(t, parent, rec.SteeredBy.SteeringSessionID)
	require.Equal(t, session.OriginKindDelegate, rec.Origin.Kind)
}

func (h *l11263Harness) awaitHelperTerminal(t *testing.T, id string) {
	t.Helper()
	require.Eventually(t, func() bool {
		rec, err := h.api.agentLoop.GetSessionLifecycleStore().Load(id)
		return err == nil && session.IsTerminalLifecycleState(rec.State)
	}, 15*time.Second, 10*time.Millisecond, "helper must really settle before data-root cleanup")
}

func TestL11263B_InteractiveHelperStillPrompts(t *testing.T) {
	gate := newL11263Latch()
	parent := l11263Script(l11263Delegate(l11263Leaf), l11263Call("read-after-child", "list_tasks", map[string]any{}))
	parent.steps[1].wait = gate.ch
	leaf := l11263Script(l11263Write())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: parent, l11263Leaf: leaf})
	done := make(chan error, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, err := h.api.agentLoop.ProcessDirectAs(ctx, l11263Agent, "Delegate the file write", "l11263-interactive-parent")
		done <- err
	}()
	t.Cleanup(func() {
		gate.release()
		for _, e := range h.reg.pendingApprovals() {
			h.reg.resolve(e.ApprovalID, ApprovalActionCancel, false)
		}
		cancel()
		select {
		case <-done:
		case <-time.After(15 * time.Second):
			t.Error("interactive parent cleanup did not join")
		}
	})
	entry := h.awaitInteractiveApproval(t)
	require.Equal(t, l11263Leaf, entry.AgentID, "being a child does not make an interactive chain unattended")
	require.NoFileExists(t, filepath.Join(h.workDir, l11263File))
	frame := apprResReadFrame(t, h.tab, "tool_approval_required")
	require.Equal(t, entry.ApprovalID, frame["approval_id"])
	resolved, gone := h.reg.resolve(entry.ApprovalID, ApprovalActionApprove, false)
	require.True(t, resolved && !gone)
	h.awaitHelperTerminal(t, entry.SessionID)
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err)
	require.Equal(t, l11263Content, string(data))
	gate.release()
	select {
	case err := <-done:
		require.NoError(t, err)
		done <- nil
	case <-time.After(15 * time.Second):
		t.Fatal("interactive parent failed to finish")
	}
	h.reg.mu.Lock()
	count := len(h.reg.entries)
	h.reg.mu.Unlock()
	require.Equal(t, 1, count, "exactly one real helper approval")
}

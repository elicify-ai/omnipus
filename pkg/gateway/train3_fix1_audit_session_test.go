package gateway

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// l1AskDeniedSessionIDs reads the tool.policy.ask.denied audit rows for one
// tool. The gate-round-1 security S1 oracle it carried ("the refusal's row
// names the ACTING session") belongs to the refusal world; under B4 the
// person-started forms below reuse the reader for the re-aimed oracle: NO
// such row may exist, because the person was ASKED instead (founder B4
// answer A 10 Dec 17:59:58Z supersedes #1263 R5; CA 13:58Z sort).
func l1AskDeniedSessionIDs(t *testing.T, h *l11263Harness, tool string) []string {
	t.Helper()
	f, err := os.Open(filepath.Join(h.api.homePath, "system", "audit.jsonl"))
	require.NoError(t, err)
	defer func() { require.NoError(t, f.Close()) }()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), 1024*1024)
	var ids []string
	for scan.Scan() {
		var rec map[string]any
		require.NoError(t, json.Unmarshal(scan.Bytes(), &rec))
		if rec["event"] != "tool.policy.ask.denied" {
			continue
		}
		fields, ok := rec["fields"].(map[string]any)
		require.True(t, ok)
		if fields["tool_name"] != tool {
			continue
		}
		id, _ := fields["session_id"].(string)
		ids = append(ids, id)
	}
	require.NoError(t, scan.Err())
	return ids
}

// RE-AIMED to B4 (a) (CA 13:58Z sort; founder B4 answer A 10 Dec 17:59:58Z;
// name kept from the refusal era for traceability with the CA re-aim pack):
// a person's Board run raises exactly ONE approval for the probe's
// write_file call in the run's OWN chat, the person's approve lets the real
// write execute, and the run settles — and because the call was ASKED, the
// task-run auto-deny audit row must NOT exist for any session (the old S1
// row would mean the product auto-denied a person's run behind their back).
func TestTrain3Fix1_TaskRefusalAuditNamesTheActingSession(t *testing.T) {
	worker := l11263Script(l11263Write(), l11263Claim())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	created := h.createTask(t, "")
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitPersonApproval(t, runSession)
	h.requireApprovalFrameTargets(t, entry, runSession,
		"B4 (a): the probe's ask is answerable in the person-started run's own chat")
	require.NoFileExists(t, filepath.Join(h.workDir, l11263File),
		"the probe must not execute before the person answers")
	h.answerApproval(t, entry, ApprovalActionApprove)
	final := h.awaitTaskAnswered(t, created.Id)
	h.requireTaskOrigin(t, final.SessionID)
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the person's approve lets the real write_file execute")
	require.Equal(t, l11263Content, string(data))
	require.Empty(t, l1AskDeniedSessionIDs(t, h, "write_file"),
		"a person-started run is ASKED, never auto-denied: no tool.policy.ask.denied audit row may exist for write_file")
	h.requireOneApprovalEntryTotal(t)
}

// RE-AIMED to B4 (a) (CA 13:58Z sort; founder B4 answer A 10 Dec 17:59:58Z;
// name kept from the refusal era for traceability with the CA re-aim pack):
// a person's Board run delegates to a helper whose ask-policy write_file
// lands the ask in the RUN's OWN chat (the H-3a rule); the person's approve
// lets the real write execute and the chain settles — and no task-run
// auto-deny audit row may name the helper's session: the helper was ASKED
// and answered by a person, never auto-denied.
func TestTrain3Fix1_TaskHelperRefusalAuditNamesTheHelperSession(t *testing.T) {
	gate := newL11263Latch()
	root := l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
	root.steps[1].wait = gate.ch
	leaf := l11263Script(l11263Write())
	h := newL11263Harness(t, false, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: root, l11263Leaf: leaf})
	// The gateway's REAL main resolver — the card-target oracle must be
	// exercised with the live parent chain present, not a parentless run
	// session that lands the card on the run chat trivially.
	h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
	t.Cleanup(gate.release)
	created := h.createTask(t, "")
	h.startBoard(t, created)
	runSession := h.awaitTaskRunSession(t, created.Id)
	entry := h.awaitOneAskApproval(t)
	require.NoFileExists(t, filepath.Join(h.workDir, l11263File),
		"the delegated probe must not execute before the person answers")
	h.requireApprovalFrameTargets(t, entry, runSession,
		"B4 (a): the leaf's ask is answerable in the person-started run's own chat (the H-3a rule)")
	h.answerApproval(t, entry, ApprovalActionApprove)
	h.awaitObservedWithoutPrompt(t, leaf)
	data, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the person's approve lets the helper's real write_file execute")
	require.Equal(t, l11263Content, string(data))
	leafID := l11263DelegateSession(t, root, l11263Leaf)
	require.Empty(t, l1AskDeniedSessionIDs(t, h, "write_file"),
		"the helper was ASKED in the run chat and answered by the person — no tool.policy.ask.denied audit row may name the helper's session")
	h.awaitHelperTerminal(t, leafID)
	gate.release()
	final := h.awaitTaskAnswered(t, created.Id)
	h.requireTaskOrigin(t, final.SessionID)
	h.requireOneApprovalEntryTotal(t)
}

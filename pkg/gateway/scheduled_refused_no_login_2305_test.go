//go:build goolm && stdjson && s1seams

package gateway

// A system wake of a finished scheduled task must refuse an operator Ask
// without starting a child command, showing an approval card, or minting
// an egress login. The same rule on an active run waits for Yes instead.
// The testseam mint observer is live only in the s1seams job; the existing
// positive control in pkg/agent TestProgramNetwork_ActualMintHistory proves it
// sees a real once-token mint, and this test re-checks the observer itself
// before resetting the count.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestScheduledRefusedTurnNoChildNoCardNoLogin_2305(t *testing.T) {
	pinNoKernelSandboxFor2181(t)
	const callID = "approval-shell" // the model harness signals receipt for this ID
	command, rule := scheduledShellRuleAskProbe2305()
	args := map[string]any{"command": command}
	initial := l11263Script(l11263Write(), l11263Call("2305-wake-setup-met", "goal_claim",
		map[string]any{"status": "met", "evidence": "Wrote the fixture file."}))
	h := newL11263Harness(t, true, config.ToolPolicyAllow, map[string]*l11263Provider{l11263Agent: initial},
		func(cfg *config.Config) {
			cfg.Sandbox.CommandRules = []shellrule.Rule{rule}
			cfg.Sandbox.ToolPolicies["write_file"] = string(config.ToolPolicyAllow)
			offerToolLevels(cfg, "write_file", "goal_claim", "bash")
		})
	// Let the real adjudicator prove the setup work; a blocked claim cannot
	// create the finished successful run that this wake probe needs.
	const criterion = `[{"kind":"behavior","text":"Write the setup fixture once","behavior":{"tool":"write_file","min_count":1,"max_count":1,"scope":"task_session"},"author":{"kind":"user","id":"tester"}}]`
	const done = `[{"kind":"behavior","text":"The completed task session records one fixture file write","behavior":{"tool":"write_file","min_count":1,"max_count":1,"scope":"task_session"},"author":{"kind":"user","id":"tester"}}]`
	response := postTask(t, h.api, fmt.Sprintf(`{"title":"Finished wake fixture","action":"llm","agent_id":%q,"workspace_id":%q,"criteria":%s,"dod":%s}`,
		l11263Agent, testHarnessWorkspaceMembershipID, criterion, done))
	require.Equal(t, http.StatusCreated, response.Code, "create the task with a deterministic completion check: %s", response.Body.String())
	var created gen.Task
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &created))
	advanceTaskToNext(t, h.api, created.Id)
	h.startScheduled(t, created) // Box off, so Bash reaches its operator rule under Auto on wake.
	final := h.awaitTaskNoDrain(t, created.Id)
	require.Equal(t, task.StatusDone, final.Status, "the initial run must finish successfully")
	wrote, err := os.ReadFile(filepath.Join(h.workDir, l11263File))
	require.NoError(t, err, "the setup must perform the real write before the wake")
	require.Equal(t, l11263Content, string(wrote))
	h.requireFinishedBeforeSystemWake2305(t, final)
	gate := &agent.ShellPermissionGate{Loop: h.api.agentLoop}
	require.Equal(t, tools.ShellModeAuto, gate.ResolveShellMode(context.Background(), l11263Agent, final.SessionID),
		"Bash must reach the operator rule, not be refused by the upfront tool policy")
	marker := filepath.Join(h.workDir, ruleAskReceipt2305)
	_, err = os.Lstat(marker)
	require.ErrorIs(t, err, os.ErrNotExist, "the marker must start absent")

	mgr := tools.GetSharedSessionManager()
	before := map[string]bool{}
	for _, info := range mgr.List() {
		before[info.ID] = true
	}

	var mu sync.Mutex
	var mints []string
	t.Cleanup(testseam.ObserveEgressTokenMints(func(kind string) {
		mu.Lock()
		defer mu.Unlock()
		mints = append(mints, kind)
	}))
	// Instrument control: a real mint reaches the observer, then reset.
	testseam.EgressTokenMinted(testseam.EgressTokenOnce)
	mu.Lock()
	control := append([]string(nil), mints...)
	mints = nil
	mu.Unlock()
	require.Contains(t, control, testseam.EgressTokenOnce,
		"instrument: the mint observer must see a mint when one happens")
	mintCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(mints)
	}

	probe := l11263Script(l11263Call(callID, "bash", args))
	inst, ok := h.api.agentLoop.GetRegistry().GetAgent(l11263Agent)
	require.True(t, ok)
	inst.Provider = probe
	h.startPump(t)
	h.reenter(t, "system", final.SessionID, l11263Agent)
	h.awaitObservedWithoutPrompt(t, probe)
	h.awaitTurnSettled(t, final.SessionID)
	h.requireSameFinishedMember2305(t, final, "after the system wake")
	h.requireNoApprovals(t)

	result, ok := probe.result(callID)
	require.True(t, ok, "the woken model receives an immediate result")
	var denial map[string]any
	require.NoError(t, json.Unmarshal([]byte(result), &denial), "the refusal reaches the woken model as JSON")
	require.Equal(t, map[string]any{
		"error": "permission_denied", "tool": "bash", "reason": l11263Reason,
		"permanent": true, "message": l11263UnattendedRefusalMessage("bash", args),
	}, denial, "the finished wake must get the scheduled task's shell refusal")
	_, err = os.Lstat(marker)
	require.ErrorIs(t, err, os.ErrNotExist, "a refused system wake must not run the command")

	for _, info := range mgr.List() {
		if before[info.ID] {
			continue
		}
		sess, err := mgr.Get(info.ID)
		if err == nil && sess.OwnerSessionID == final.SessionID {
			t.Fatalf("a refused scheduled turn started a child process session %s", info.ID)
		}
		t.Fatalf("a refused scheduled turn created a new process session %s", info.ID)
	}
	require.Zero(t, mintCount(),
		"a refused scheduled turn must mint no egress login (count 0)")
}

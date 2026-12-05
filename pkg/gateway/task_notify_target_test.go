// task_notify_target_test.go — brief-15 RED for gate round-1 finding B1
// (§7.6 task target identifiers): a task-run notification's target carries
// `run_id` AND `session_id` when a run exists.
//
// Oracle (notifications spec, frozen at 8c23aef87):
//   - §7.6, screen `task`: "Required ids: `workspace_id`, `task_id`;
//     `run_id` + `session_id` when a run exists."
//   - §8.1 "Task outcome source" step 1: the dispatch origin captured at
//     execution entry carries "task id, workspace id, task session id, … and
//     the run id when `openRun` succeeded" — one immutable copy.
//
// The chain is the REAL one end to end: a real agent loop (the gateway
// harness's production session-launcher wiring) executes a real task through
// TaskExecutor.ExecuteTask — the origin is captured at the real entry, the
// mock worker's run terminates through the real completion write — and the
// REAL gateway producer `taskNotifier` (wired as the loop's task-notification
// hook) builds and stores the centre entry. The test reads the entry back
// from the notification store and pins the target identifiers.
package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestTaskRunNotification_TargetCarriesRunAndSession_S76(t *testing.T) {
	cfg := producersConfig()
	// The mock worker never claims, so the run ends Failed through the real
	// completion write after one goal try and one attempt (the
	// gateway_boot_test.go recipe) — a failed run is a notification too
	// (§8.1), and its target must carry the same identifiers.
	cfg.Planning = config.PlanningConfig{GoalMaxRounds: 1, TaskMaxAttempts: 1}
	cfg.Agents.Defaults.Home = t.TempDir()
	// ADR-067 FR-016: the agent's model must resolve to a CONFIGURED provider
	// row or the pre-turn gate refuses every turn (the tracker-fixture
	// pattern). The edge answers a plain completion, so the worker's turn
	// returns without a goal_claim and the run spends its goal try.
	edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"working on it"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	t.Cleanup(edge.Close)
	// ADR-066: the context window must be known (a row override) or the
	// pre-turn gate refuses the turn before any run opens.
	window := 128000
	cfg.Agents.List = []config.AgentConfig{{
		ID:                    "mia",
		Home:                  cfg.Agents.Defaults.Home,
		Model:                 &config.AgentModelConfig{Primary: "edge-m", Provider: "tprov-edge"},
		ContextWindowOverride: &window,
	}}
	cfg.Providers = append(cfg.Providers,
		&config.ModelConfig{Provider: "tprov-edge", Model: "edge-m", Custom: true, Protocol: "openai-compatible", APIBase: edge.URL + "/p/edge"})
	cfg.Sandbox.ToolPolicies = map[string]string{"goal_claim": "allow"}

	al := mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{})

	store := notifications.NewStore(t.TempDir())
	producersEnable(t, store, "dana", "task_failed")
	producersEnable(t, store, "bob", "task_failed")
	// The REAL gateway producer, wired exactly as boot wires it
	// (notifications_producers.go), so the target is the production build.
	al.SetTaskNotificationHook(taskNotifier(store, nil, func() *config.Config { return cfg }))

	tExecutor := agent.GetTaskExecutor(al)
	require.NotNil(t, tExecutor, "the loop must construct a task executor")
	tStore := agent.GetTaskStore(al)
	require.NotNil(t, tStore, "the loop must construct a task store")

	tsk := &task.Task{
		Title:       "target-identifier-run",
		AgentID:     "mia",
		Status:      task.StatusNext,
		WorkspaceID: "target-identifier-ws",
	}
	require.NoError(t, tStore.Create(tsk))
	// Pair the goal record the way production's fresh-creation path does
	// (pkg/tools.SyncTaskGoalRecord): without it the run has no goal loop and
	// the worker's turn is stopped before any run record opens.
	stored, err := tStore.Get(tsk.ID)
	require.NoError(t, err)
	require.NoError(t, tools.SyncTaskGoalRecord(
		goal.NewStore(config.OmnipusHomeDir()), stored, true,
		[]task.AcceptanceCriterion{{
			Kind: task.KindProse, Text: "the work is verified",
			Author: task.CriterionAuthor{Kind: task.AuthorKindUser, ID: "tester"},
		}}, true, func() int { return 1 }),
		"fixture: pair the goal record as fresh creation does")

	require.NoError(t, tExecutor.ExecuteTask(context.Background(), tsk.ID, nil),
		"fixture: the real dispatch runs the task to its terminal outcome")

	// ExecuteTask hands the run to its own goroutine, so everything below is
	// polled: the run record opens at the run's entry, the task's session is
	// minted there, and the terminal outcome publishes the entry.
	var (
		entry   notifications.Notification
		runs    []task.TaskRun
		session string
	)
	require.Eventually(t, func() bool {
		got, err := tStore.Get(tsk.ID)
		if err != nil || got.SessionID == "" {
			return false
		}
		list, err := tStore.ListRuns(tsk.ID)
		if err != nil || len(list) == 0 {
			return false
		}
		found := false
		for _, u := range []string{"dana", "bob"} {
			for _, e := range producersEntryFor(t, store, u) {
				if e.Type == "task_failed" && e.Target.TaskID == tsk.ID {
					entry, found = e, true
				}
			}
		}
		if !found {
			return false
		}
		runs, session = list, got.SessionID
		return true
	}, 15*time.Second, 20*time.Millisecond,
		"fixture: the run opened a record, minted the session and published the §8.1 R2 entry")

	require.Len(t, runs, 1, "fixture: exactly one run record for this execution")
	assert.Equal(t, "task", entry.Target.Screen, "§7.6")
	assert.Equal(t, "target-identifier-ws", entry.Target.WorkspaceID, "§7.6: workspace_id is required")
	assert.Equal(t, tsk.ID, entry.Target.TaskID, "§7.6: task_id is required")
	assert.Equal(t, runs[0].RunID, entry.Target.RunID,
		"§7.6: run_id present and equal to the really opened run record — never invented")
	assert.Equal(t, session, entry.Target.SessionID,
		"§7.6: session_id rides the target beside run_id when a run exists — the B1 defect dropped it from taskDispatchOrigin.event")
}

// listTaskRunsForFixture reads the task's run history back through the real
// store, so the asserted run id is the record the execution actually opened.

// notifications_producers_test.go — notifications spec T-24 / §8.1 (source
// and recipient map) + §6 (category) + §7.6 (target): every landing-1 kind
// has exactly one producing source, and its entry lands in the centre with
// the §6 category and the §7.6 target. Two kinds are driven through their
// REAL producers today (schedule_failed via scheduledRunner.onFailure;
// goal_paused via goalPausedNotifier); the new-shape fields are asserted
// through the REST list projection. The other nine kinds have no landing-1
// producer yet (the router, the task-executor dispatch origin, the goal
// outcome event and the §7.6 knowledge-drift mapping are WP-1 work) — their
// rows are BLOCKED-fatals naming the missing producer and section.

package gateway

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/cron"
)

func producersConfig() *config.Config {
	cfg := config.DefaultConfig()
	cfg.Gateway.Users = []config.UserConfig{{Username: "dana"}}
	return cfg
}

func producersList(t *testing.T, api *restAPI) generated.NotificationList {
	t.Helper()
	resp := notifRESTRequest(t, api, http.MethodGet, "/api/v1/notifications", nil)
	require.Equal(t, 200, resp.Code)
	var list generated.NotificationList
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &list))
	return list
}

func TestProducers_ScheduleFailureMapsCategoryAndTarget(t *testing.T) {
	api, store, _ := newNotificationsRESTAPI(t)
	cfg := producersConfig()
	runner := &scheduledRunner{notifs: store, getConfig: func() *config.Config { return cfg }}

	runner.onFailure(&cron.CronJob{ID: "job-1", Name: "Nightly report", AgentID: "mia", CreatedBy: "dana"},
		"sess-9", errors.New("provider unreachable"))

	list := producersList(t, api)
	require.Len(t, list.Items, 1, "instrument: onFailure must have written the entry")
	item := list.Items[0]
	assert.Equal(t, "schedule_failed", item.Type)
	assert.Equal(t, "tasks_plans", item.Category, "§6: schedule kinds land under tasks_plans")
	assert.Equal(t, "chat", item.Target.Screen, "§7.6: a gateway schedule failure with a session targets chat")
	require.NotNil(t, item.Target.SessionId)
	assert.Equal(t, "sess-9", *item.Target.SessionId)
	assert.GreaterOrEqual(t, list.Revision, int64(1), "§8.4.3: the list revision is real")
}

func TestProducers_ScheduleFailureWithoutSessionTargetsAgent(t *testing.T) {
	api, store, _ := newNotificationsRESTAPI(t)
	cfg := producersConfig()
	runner := &scheduledRunner{notifs: store, getConfig: func() *config.Config { return cfg }}

	// §7.6 `agent` row: a failure before any session existed (owner/setup).
	runner.onFailure(&cron.CronJob{ID: "job-3", Name: "Heartbeat", AgentID: "mia", CreatedBy: "dana"},
		"", errors.New("owner unavailable"))

	list := producersList(t, api)
	require.Len(t, list.Items, 1, "instrument: onFailure must have written the entry")
	item := list.Items[0]
	assert.Equal(t, "schedule_failed", item.Type)
	assert.Equal(t, "agent", item.Target.Screen, "§7.6: no session → target screen agent")
	require.NotNil(t, item.Target.AgentId)
	assert.Equal(t, "mia", *item.Target.AgentId, "§7.6: the agent target carries agent_id")
}

func TestProducers_GoalPausedMapsCategoryAndTarget(t *testing.T) {
	api, store, _ := newNotificationsRESTAPI(t)
	cfg := producersConfig()
	notifier := goalPausedNotifier(store, nil, func() *config.Config { return cfg })

	notifier(agent.GoalPausedEvent{
		SessionID: "sess-2", GoalID: "g-1", AgentID: "mia",
		ChatTitle: "Ops review", Owner: "dana", Reason: "waiting for you",
	})

	list := producersList(t, api)
	require.Len(t, list.Items, 1, "instrument: the notifier must have written the entry")
	item := list.Items[0]
	assert.Equal(t, "goal_paused", item.Type)
	assert.Equal(t, "needs_you", item.Category, "§6/D67: goal_paused is a Needs-you kind")
	assert.Equal(t, "chat", item.Target.Screen, "§7.6: goal kinds target their own session's chat")
	require.NotNil(t, item.Target.SessionId)
	assert.Equal(t, "sess-2", *item.Target.SessionId)
}

// TestProducers_RemainingKindsAreBlocked — the nine landing-1 kinds whose
// producer does not exist yet at red-l1 0de100d6f. Each row names the missing
// producer symbol and the section that requires it; the assertions each will
// make once GREEN (category + target through the list, §8.1 recipient rule).
func TestProducers_RemainingKindsAreBlocked(t *testing.T) {
	t.Run("approval_requested", func(t *testing.T) {
		t.Fatal("BLOCKED: centre-entry producer for pending approvals not implemented — required by §8.1 " +
			"(WSHandler.broadcastToolApprovalRequired sends the inline card; the centre entry comes from WP-1's router). " +
			"Will assert: a pending approval creates an approval_requested entry, category needs_you, " +
			"target chat with the root session's id (§7.6), recipient R1, for the root session owner.")
	})
	t.Run("question_asked", func(t *testing.T) {
		t.Fatal("BLOCKED: centre-entry producer for pending ask-user cards not implemented — required by §8.1 " +
			"(WSHandler.broadcastAskUserCard sends the card; the centre entry comes from WP-1's router). " +
			"Will assert: a pending card creates a question_asked entry, category needs_you, target chat, recipient R1.")
	})
	t.Run("task_started", func(t *testing.T) {
		t.Fatal("BLOCKED: task-executor dispatch-origin producer not implemented — required by §8.1 (task outcome source). " +
			"Will assert: an automatic run (queue drain, dependency unblock, plan dispatch) publishes task_started " +
			"at runTask entry; a manual Run now publishes none (the user's own action, §6 own-actions rule); " +
			"category tasks_plans, target task with workspace_id+task_id, recipient R2.")
	})
	t.Run("task_finished", func(t *testing.T) {
		t.Fatal("BLOCKED: task-executor completion producer not implemented — required by §8.1 (completeTaskWithResult applied). " +
			"Will assert: an applied done outcome publishes task_finished exactly once (the conditional status update is the " +
			"duplicate suppression), category tasks_plans, target task (run_id only when a run record exists), recipient R2.")
	})
	t.Run("task_failed", func(t *testing.T) {
		t.Fatal("BLOCKED: task-executor failure producer not implemented — required by §8.1 (task outcome source). " +
			"Will assert: a failed outcome without CancelReason publishes task_failed; a user-stopped run publishes nothing; " +
			"category tasks_plans, target task, recipient R2. The classification matrix itself is T-37 " +
			"(pkg/agent/task_run_classification_test.go).")
	})
	t.Run("schedule_finished", func(t *testing.T) {
		t.Fatal("BLOCKED: gateway job success hook not implemented — required by §8.1 (scheduledRunner.RunScheduled success path, new hook). " +
			"Will assert: a successful gateway job run publishes schedule_finished, category tasks_plans, " +
			"coalesce key schedule:<job_id>, recipient R1 with a session / R2 without.")
	})
	t.Run("goal_reached", func(t *testing.T) {
		t.Fatal("BLOCKED: goal outcome event producer not implemented — required by §8.1 (EventKindGoalOutcome, pkg/agent/goal_outcome.go). " +
			"Will assert: outcome met publishes goal_reached, category tasks_plans, target chat, recipient R1.")
	})
	t.Run("goal_given_up", func(t *testing.T) {
		t.Fatal("BLOCKED: goal outcome event producer not implemented — required by §8.1 (EventKindGoalOutcome, pkg/agent/goal_outcome.go). " +
			"Will assert: rounds_exhausted and other publish goal_given_up; stopped_by_user publishes nothing (own action); " +
			"category tasks_plans, target chat, recipient R1.")
	})
	t.Run("knowledge_drift", func(t *testing.T) {
		t.Fatal("BLOCKED: §7.6 knowledge-drift target mapping not implemented (T-43) — required by §7.6 R2-MAJ-012. " +
			"The existing knowledgeDriftNotifier still writes old-shape entries; the target must be built from the mount " +
			"registry (workspace_id, root_path, collection_id), no mount → no entry + one WARN. Will assert the mapping " +
			"and the §6 category system_wide once T-43 lands.")
	})
}

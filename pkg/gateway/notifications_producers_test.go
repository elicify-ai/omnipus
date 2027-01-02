// notifications_producers_test.go — notifications spec T-24 / §8.1 (source
// and recipient map) + §6 (category) + §7.6 (target): every landing-1 kind
// has exactly one producing source, and its entry lands in the centre with
// the §6 category, the §7.6 target and the §8.1 recipient rule. All eleven
// kinds are driven through their REAL landed producers: the gateway schedule
// runner (schedule_failed/finished), the goal pause/outcome notifiers, the
// WS approval/question producers, the task notifier (task_*), the plan-state
// notifier and the knowledge-drift notifier over a real lifecycle mount.
// FR-005a is asserted where it bites: recipients are never derived from
// attribution fields (a job whose CreatedBy is bob reaches the session's
// owner, never bob).

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

func producersConfig() *config.Config {
	cfg := config.DefaultConfig()
	// Two accounts: §8.1 R1 (session owner) must reach exactly one of them,
	// R2/R3 (every configured account) must reach both.
	cfg.Gateway.Users = []config.UserConfig{{Username: "dana"}, {Username: "bob"}}
	return cfg
}

// producersIdleProvider satisfies providers.LLMProvider without ever being
// called: the producers under test write entries, they do not run turns.
type producersIdleProvider struct{}

func (producersIdleProvider) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	return &providers.LLMResponse{Content: "unused"}, nil
}
func (producersIdleProvider) GetDefaultModel() string { return "producers-idle" }

// newProducersHandler builds a real WSHandler on a real AgentLoop whose chat
// session is owned by dana (§8.1 R1's readable owner), with the notification
// store wired. Returns the handler, the store and the session id.
func newProducersHandler(t *testing.T) (*WSHandler, *notifications.Store, string) {
	t.Helper()
	cfg := producersConfig()
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, producersIdleProvider{})
	h := newWSHandler(msgBus, al, "")
	store := notifications.NewStore(t.TempDir())
	h.notifStore = store
	meta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err, "setup: the chat session must be created")
	owner := "dana"
	require.NoError(t, al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{Owner: &owner}),
		"setup: stamp the session owner (§8.1 R1)")
	return h, store, meta.ID
}

// newProducersRunner wires a scheduledRunner over a real session store (the
// runner's R1 owner walk reads it) and the given notification store. The
// executor emits onto a subscriber-less bus — Emit is lossy by design, and
// these tests assert the stored entries, not the wire.
func newProducersRunner(t *testing.T, cfg *config.Config, sessions *session.UnifiedStore, store *notifications.Store) *scheduledRunner {
	t.Helper()
	return &scheduledRunner{
		notifs:    store,
		exec:      &pushStubExecutor{bus: agent.NewEventBus(), cfg: cfg, sessions: sessions},
		getConfig: func() *config.Config { return cfg },
	}
}

func producersList(t *testing.T, api *restAPI) generated.NotificationList {
	t.Helper()
	resp := notifRESTRequest(t, api, http.MethodGet, "/api/v1/notifications", nil)
	require.Equal(t, 200, resp.Code)
	var list generated.NotificationList
	require.NoError(t, json.Unmarshal(resp.Body.Bytes(), &list))
	return list
}

func producersEntryFor(t *testing.T, store *notifications.Store, user string) []notifications.Notification {
	t.Helper()
	list, err := store.ListForUser(user)
	require.NoError(t, err)
	return list
}

// producersEnable turns a kind's notify switch on for one user (§9): several
// producers' kinds ship notify off by default (§6 — task_started,
// task_finished, goal outcomes), so the routing assertions need the switch
// on to see the mapping at all.
func producersEnable(t *testing.T, store *notifications.Store, user string, kinds ...string) {
	t.Helper()
	patch := make(map[string]notifications.SwitchPatch, len(kinds))
	for _, k := range kinds {
		on := true
		patch[k] = notifications.SwitchPatch{Notify: &on}
	}
	_, err := store.UpdatePreferences(user, notifications.PreferencesUpdate{
		BaseRevision: store.Preferences(user).Revision,
		Global:       patch,
	}, func(string) bool { return true })
	require.NoError(t, err, "setup: the notify switch must turn on for %s", user)
}

func TestProducers_ScheduleFailureMapsCategoryAndTarget(t *testing.T) {
	h, _, sessID := newProducersHandler(t)
	api := &restAPI{notifStore: h.notifStore}
	cfg := producersConfig()
	runner := newProducersRunner(t, cfg, h.agentLoop.GetSessionStore(), h.notifStore)

	// FR-005a: CreatedBy is attribution, never a recipient. The session's
	// owner is dana; bob (the job's CreatedBy) must get nothing.
	runner.onFailure(&cron.CronJob{ID: "job-1", Name: "Nightly report", AgentID: "mia", CreatedBy: "bob"},
		sessID, errors.New("provider unreachable"))

	list := producersList(t, api)
	require.Len(t, list.Items, 1, "instrument: onFailure must have written the entry")
	item := list.Items[0]
	assert.Equal(t, "schedule_failed", item.Type)
	assert.Equal(t, "tasks_plans", item.Category, "§6: schedule kinds land under tasks_plans")
	assert.Equal(t, "chat", item.Target.Screen, "§7.6: a gateway schedule failure with a session targets chat")
	require.NotNil(t, item.Target.SessionId)
	assert.Equal(t, sessID, *item.Target.SessionId, "§7.6: the chat target carries the run's session id")
	assert.GreaterOrEqual(t, list.Revision, int64(1), "§8.4.3: the list revision is real")

	assert.Empty(t, producersEntryFor(t, h.notifStore, "bob"),
		"§8.1 R1/FR-005a: the session owner is the recipient — CreatedBy never is")
	assert.Len(t, producersEntryFor(t, h.notifStore, "dana"), 1,
		"§8.1 R1: a readable session owner is the one recipient")
}

func TestProducers_ScheduleFailureWithoutSessionTargetsAgent(t *testing.T) {
	h, store, _ := newProducersHandler(t)
	cfg := producersConfig()
	runner := newProducersRunner(t, cfg, h.agentLoop.GetSessionStore(), store)

	// §7.6 `agent` row: a failure before any session existed (owner/setup).
	// No session → R2: every configured account.
	runner.onFailure(&cron.CronJob{ID: "job-3", Name: "Heartbeat", AgentID: "mia", CreatedBy: "dana"},
		"", errors.New("owner unavailable"))

	for _, user := range []string{"dana", "bob"} {
		entries := producersEntryFor(t, store, user)
		require.Lenf(t, entries, 1, "§8.1 R2: %s is a configured account and holds the entry", user)
		assert.Equal(t, "schedule_failed", entries[0].Type)
		assert.Equal(t, "agent", entries[0].Target.Screen, "§7.6: no session → target screen agent")
		require.NotNil(t, entries[0].Target.AgentID, "§7.6: the agent target carries agent_id")
		assert.Equal(t, "mia", entries[0].Target.AgentID)
	}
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

// TestProducers_RemainingKinds — the nine kinds beyond the two gateway
// schedule rows, each through its real landed producer, asserting the §6
// category, the §7.6 target and the §8.1 recipient rule.
func TestProducers_RemainingKinds(t *testing.T) {
	t.Run("approval_requested", func(t *testing.T) {
		h, store, sessID := newProducersHandler(t)

		h.notifyApprovalRequested(&approvalEntry{
			ApprovalID: "ap-1", ToolCallID: "tc-1", ToolName: "bash",
			Args: map[string]any{"command": "rm -rf /tmp/old-build"}, AgentID: "mia", SessionID: sessID,
		}, approvalContext{RootSessionID: sessID})

		entries := producersEntryFor(t, store, "dana")
		require.Len(t, entries, 1, "§8.1 R1: the root session owner holds the entry")
		assert.Equal(t, "approval_requested", entries[0].Type)
		assert.Equal(t, "needs_you", entries[0].Category, "§6/D69: approval_requested is Needs-you")
		assert.Equal(t, "chat", entries[0].Target.Screen, "§7.6: the entry opens the root chat")
		assert.Equal(t, sessID, entries[0].Target.SessionID)
		assert.Equal(t, "approval:ap-1", entries[0].CoalesceKey, "§8.2: keyed per approval")
		assert.Empty(t, producersEntryFor(t, store, "bob"),
			"§8.1 R1: only the owner — never every account")
	})

	t.Run("question_asked", func(t *testing.T) {
		h, store, sessID := newProducersHandler(t)

		h.notifyQuestionCard(&askuser.PendingSet{
			CardID: "card-1", TranscriptSessionID: sessID, AgentID: "mia", Status: askuser.StatusPending,
		})

		entries := producersEntryFor(t, store, "dana")
		require.Len(t, entries, 1, "§8.1 R1: the root session owner holds the entry")
		assert.Equal(t, "question_asked", entries[0].Type)
		assert.Equal(t, "needs_you", entries[0].Category, "§6: question_asked is Needs-you")
		assert.Equal(t, "chat", entries[0].Target.Screen, "§7.6")
		assert.Equal(t, "ask:card-1", entries[0].CoalesceKey, "§8.2: keyed per card")
		assert.Empty(t, producersEntryFor(t, store, "bob"), "§8.1 R1")
	})

	t.Run("task_started", func(t *testing.T) {
		_, store, _ := newNotificationsRESTAPI(t)
		cfg := producersConfig()
		notify := taskNotifier(store, nil, func() *config.Config { return cfg })
		producersEnable(t, store, "dana", "task_started")
		producersEnable(t, store, "bob", "task_started")

		notify(agent.TaskNotificationEvent{
			Kind: generated.NotificationKindTaskStarted, TaskID: "t-1", TaskTitle: "Nightly ingest",
			WorkspaceID: "ws-1", AgentID: "mia",
		})

		entries := producersEntryFor(t, store, "dana")
		require.Len(t, entries, 1, "§8.1 R2: every configured account holds the entry")
		assert.Equal(t, "task_started", entries[0].Type)
		assert.Equal(t, "tasks_plans", entries[0].Category, "§6")
		assert.Equal(t, "task", entries[0].Target.Screen, "§7.6")
		assert.Equal(t, "ws-1", entries[0].Target.WorkspaceID, "§7.6: the task target carries workspace_id")
		assert.Equal(t, "t-1", entries[0].Target.TaskID, "§7.6: the task target carries task_id")
		assert.Len(t, producersEntryFor(t, store, "bob"), 1, "§8.1 R2: every configured account holds the entry")
	})

	t.Run("task_without_a_run_carries_neither_run_nor_session_id", func(t *testing.T) {
		// §7.6, gate finding N5: "run_id + session_id when a run exists" —
		// the pair travels together or not at all. §8.1's dispatch origin
		// always knows the task's session id but carries the run id only when
		// openRun succeeded, so an event with a session id and no run id is
		// the real no-run shape; its target must carry NEITHER id.
		_, store, _ := newNotificationsRESTAPI(t)
		cfg := producersConfig()
		notify := taskNotifier(store, nil, func() *config.Config { return cfg })
		producersEnable(t, store, "dana", "task_failed")
		producersEnable(t, store, "bob", "task_failed")

		notify(agent.TaskNotificationEvent{
			Kind: generated.NotificationKindTaskFailed, TaskID: "t-norun", TaskTitle: "No run",
			WorkspaceID: "ws-1", SessionID: "sess-origin-7", AgentID: "mia", Cause: "the model refused",
		})

		entries := producersEntryFor(t, store, "dana")
		require.Len(t, entries, 1, "§8.1 R2: the entry is stored")
		assert.Equal(t, "task", entries[0].Target.Screen, "§7.6")
		assert.Equal(t, "ws-1", entries[0].Target.WorkspaceID, "§7.6: workspace_id is required")
		assert.Equal(t, "t-norun", entries[0].Target.TaskID, "§7.6: task_id is required")
		assert.Empty(t, entries[0].Target.RunID,
			"§7.6: no run record exists — no run_id on the target")
		assert.Empty(t, entries[0].Target.SessionID,
			"§7.6: run_id and session_id travel together, only when a run exists — the origin's session id alone must not leak onto the target")
	})

	t.Run("task_finished_resolves_the_open_failure", func(t *testing.T) {
		_, store, _ := newNotificationsRESTAPI(t)
		cfg := producersConfig()
		notify := taskNotifier(store, nil, func() *config.Config { return cfg })
		producersEnable(t, store, "dana", "task_failed", "task_finished")
		producersEnable(t, store, "bob", "task_failed", "task_finished")

		notify(agent.TaskNotificationEvent{
			Kind: generated.NotificationKindTaskFailed, TaskID: "t-2", TaskTitle: "Report",
			WorkspaceID: "ws-1", AgentID: "mia", Cause: "the model refused",
		})
		notify(agent.TaskNotificationEvent{
			Kind: generated.NotificationKindTaskFinished, TaskID: "t-2", TaskTitle: "Report",
			WorkspaceID: "ws-1", RunID: "run-9", AgentID: "mia",
		})

		entries := producersEntryFor(t, store, "dana")
		require.Len(t, entries, 2, "§8.1: one failed + one finished entry for every account")
		var failed, finished notifications.Notification
		for _, e := range entries {
			switch e.Type {
			case "task_failed":
				failed = e
			case "task_finished":
				finished = e
			}
		}
		require.NotEmpty(t, failed.ID, "instrument: the failed entry exists")
		require.NotEmpty(t, finished.ID)
		assert.NotZero(t, failed.ResolvedAtMs, "§6: a later done run resolves the open task_failed entry")
		assert.True(t, failed.Read, "§8.3: the resolve sets read")
		assert.Equal(t, "run-9", finished.Target.RunID, "§7.6: run_id present when a run record exists")

		for _, user := range []string{"dana", "bob"} {
			assert.Lenf(t, producersEntryFor(t, store, user), 2, "§8.1 R2: %s holds both entries", user)
		}
	})

	t.Run("task_failed", func(t *testing.T) {
		_, store, _ := newNotificationsRESTAPI(t)
		cfg := producersConfig()
		notify := taskNotifier(store, nil, func() *config.Config { return cfg })

		notify(agent.TaskNotificationEvent{
			Kind: generated.NotificationKindTaskFailed, TaskID: "t-3", TaskTitle: "Index",
			WorkspaceID: "ws-1", AgentID: "mia", Cause: "the folder vanished",
		})

		entries := producersEntryFor(t, store, "dana")
		require.Len(t, entries, 1)
		assert.Equal(t, "task_failed", entries[0].Type)
		assert.Equal(t, "tasks_plans", entries[0].Category, "§6")
		assert.Equal(t, "task", entries[0].Target.Screen, "§7.6")
		assert.Equal(t, "error", entries[0].Severity, "§6: task_failed severity error")
		assert.Len(t, producersEntryFor(t, store, "bob"), 1, "§8.1 R2")
	})

	t.Run("schedule_finished", func(t *testing.T) {
		h, store, sessID := newProducersHandler(t)
		cfg := producersConfig()
		runner := newProducersRunner(t, cfg, h.agentLoop.GetSessionStore(), store)
		job := &cron.CronJob{ID: "job-sf", Name: "Nightly digest", AgentID: "mia", CreatedBy: "bob"}

		// A success with a session: the finished entry follows R1 (owner) and
		// the §6 trigger resolves the job's open schedule_failed entry first.
		runner.onFailure(job, sessID, errors.New("provider unreachable"))
		runner.onSuccess(job, sessID)

		entries := producersEntryFor(t, store, "dana")
		require.Len(t, entries, 2, "§8.1 R1: the resolved failure + the finished entry")
		var finished notifications.Notification
		for _, e := range entries {
			if e.Type == "schedule_finished" {
				finished = e
			}
		}
		require.NotEmpty(t, finished.ID)
		assert.Equal(t, "tasks_plans", finished.Category, "§6")
		assert.Equal(t, "schedule:job-sf", finished.CoalesceKey, "§8.2: keyed per job")
		assert.Empty(t, producersEntryFor(t, store, "bob"),
			"§8.1 R1/FR-005a: the owner — never CreatedBy bob")
	})

	t.Run("goal_reached", func(t *testing.T) {
		_, store, _ := newNotificationsRESTAPI(t)
		cfg := producersConfig()
		getCfg := func() *config.Config { return cfg }
		sessions, err := session.NewUnifiedStore(t.TempDir())
		require.NoError(t, err)
		closeStoreAtCleanup(t, sessions)
		meta, err := sessions.NewSession(session.SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		owner := "dana"
		require.NoError(t, sessions.SetMeta(meta.ID, session.MetaPatch{Owner: &owner}))
		resolve := func(id string) *session.UnifiedStore {
			if id == meta.ID {
				return sessions
			}
			return nil
		}

		producersEnable(t, store, "dana", "goal_reached")
		notifyOutcome := goalOutcomeNotifier(store, nil, getCfg, resolve)
		notifyOutcome(agent.GoalOutcomeEvent{
			SessionID: meta.ID, GoalID: "g-1", AgentID: "mia",
			ChatTitle: "Ops review", GoalText: "ship the release notes", Ending: generated.GoalOutcomeEndingMet,
		})

		entries := producersEntryFor(t, store, "dana")
		require.Len(t, entries, 1, "§8.1 R1: the goal's session owner holds the entry")
		assert.Equal(t, "goal_reached", entries[0].Type)
		assert.Equal(t, "tasks_plans", entries[0].Category, "§6: goal outcomes are tasks_plans")
		assert.Equal(t, "chat", entries[0].Target.Screen, "§7.6")
		assert.Equal(t, "goal:g-1", entries[0].CoalesceKey, "§8.2: keyed per goal")
	})

	t.Run("goal_given_up_and_stopped_by_user_produces_nothing", func(t *testing.T) {
		_, store, _ := newNotificationsRESTAPI(t)
		cfg := producersConfig()
		getCfg := func() *config.Config { return cfg }
		sessions, err := session.NewUnifiedStore(t.TempDir())
		require.NoError(t, err)
		closeStoreAtCleanup(t, sessions)
		meta, err := sessions.NewSession(session.SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		owner := "dana"
		require.NoError(t, sessions.SetMeta(meta.ID, session.MetaPatch{Owner: &owner}))
		resolve := func(id string) *session.UnifiedStore {
			if id == meta.ID {
				return sessions
			}
			return nil
		}
		producersEnable(t, store, "dana", "goal_given_up")
		notifyOutcome := goalOutcomeNotifier(store, nil, getCfg, resolve)

		notifyOutcome(agent.GoalOutcomeEvent{
			SessionID: meta.ID, GoalID: "g-2", AgentID: "mia",
			ChatTitle: "Ops review", GoalText: "clear the queue", Ending: generated.GoalOutcomeEndingRoundsExhausted,
		})
		entries := producersEntryFor(t, store, "dana")
		require.Len(t, entries, 1, "§8.1 R1")
		assert.Equal(t, "goal_given_up", entries[0].Type, "§8.1: rounds_exhausted → goal_given_up")
		assert.Equal(t, "warning", entries[0].Severity, "§6: goal_given_up severity warning")

		// stopped_by_user is the user's own action (§6 own-actions rule).
		notifyOutcome(agent.GoalOutcomeEvent{
			SessionID: meta.ID, GoalID: "g-3", AgentID: "mia",
			ChatTitle: "Ops review", GoalText: "clear the queue", Ending: generated.GoalOutcomeEndingStoppedByUser,
		})
		assert.Len(t, producersEntryFor(t, store, "dana"), 1,
			"§6: a goal the user stopped produces no entry")
	})

	t.Run("knowledge_drift", func(t *testing.T) {
		root := kltVault(t, map[string]string{"a.md": "# A\nalpha"})
		home := kltHome(t)
		store := notifications.NewStore(home + "/notifications")
		cfg := producersConfig()
		notify := knowledgeDriftNotifier(store, nil, func() *config.Config { return cfg })
		require.NotNil(t, notify)

		kl := kltLifecycle(t, KnowledgeLifecycleOptions{Home: home})
		require.NoError(t, kl.AttachMount(context.Background(), "ws-a", "vault", root),
			"setup: hold the collection through a real mount")
		trackLiveKnowledgeLifecycle(kl, true) // production tracks at Start(); the harness does not
		t.Cleanup(func() { trackLiveKnowledgeLifecycle(kl, false) })

		notify(unhealthyDriftReport(root))

		entries := producersEntryFor(t, store, "dana")
		require.Len(t, entries, 1, "§8.1 R2: every configured account holds the entry")
		assert.Equal(t, "knowledge_drift", entries[0].Type)
		assert.Equal(t, "system_wide", entries[0].Category, "§6: knowledge_drift is System-wide")
		assert.Equal(t, "knowledge_base", entries[0].Target.Screen, "§7.6: the target names the knowledge base")
		assert.Equal(t, "ws-a", entries[0].Target.WorkspaceID, "§7.6: workspace_id from the mount registry")
		assert.Equal(t, "vault", entries[0].Target.RootPath, "§7.6: root_path is the mount name")
		assert.NotEmpty(t, entries[0].Target.CollectionID, "§7.6: collection_id from the registry")
		assert.Len(t, producersEntryFor(t, store, "bob"), 1, "§8.1 R2")

		// No mount → no entry, one WARN (§7.6 R-NC-6; the report's root is
		// held by no live lifecycle).
		notify(unhealthyDriftReport(root + "-unmounted"))
		assert.Len(t, producersEntryFor(t, store, "dana"), 1,
			"§7.6: drift for a collection no mount holds makes no entry")
	})
}

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/cron"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/require"
)

const missedRunBootUser1604 = "routine-owner"

// FR-L2-8, S-L2-06 and U36: real boot records two missed occurrences from one
// daily routine, but the centre tells the person just once and not again on
// restart. A future routine is the negative control on the same boots.
func TestMissedRunNotificationOnGatewayBoot1604(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "config.json")
	t.Setenv("HOME", home)
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, path)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	cfg := config.DefaultConfig()
	cfg.Gateway.Host, cfg.Gateway.Port = "127.0.0.1", 0
	cfg.Gateway.Users = []config.UserConfig{{Username: missedRunBootUser1604}}
	cfg.Agents.Defaults.Home = filepath.Join(home, "workspace")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "missed-run-test"}
	cfg.Agents.List = []config.AgentConfig{{ID: "mia"}}
	require.NoError(t, cfgfile.Save(path, cfg))

	now := time.Now().UTC().Truncate(time.Minute)
	firstMiss := now.Add(-26 * time.Hour)
	secondMiss := firstMiss.Add(24 * time.Hour)
	// The next real firing of the missed routine is about 22 hours away;
	// the other routine has not started yet and will not come due for two days.
	tasks := task.New(filepath.Join(home, "tasks"))
	missedTask, missedJob := seedMissedRunRoutine1604(t, tasks, "Check stock", firstMiss)
	futureTask, futureJob := seedMissedRunRoutine1604(t, tasks, "Check deliveries", now.Add(48*time.Hour))
	jobDir := filepath.Join(home, "tasks_triggers")
	require.NoError(t, os.MkdirAll(jobDir, 0o700))
	jobs, err := json.Marshal(cron.CronStore{Version: 1, Jobs: []cron.CronJob{missedJob, futureJob}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(jobDir, "jobs.json"), jobs, 0o600))

	// Nothing else in the fixture publishes a notification or starts a turn.
	provider := &missedRunNoModel1604{}
	t.Cleanup(func() { require.Zero(t, provider.calls.Load(), "boot recovery must never call a model") })
	ctx, cancel := context.WithTimeout(t.Context(), 24*time.Second)
	defer cancel()
	creds := newUnlockedStore(t, home)
	first := bootAndReadMissedRuns1604(t, ctx, home, path, creds, provider, missedTask, futureTask, firstMiss, secondMiss)
	creds = credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, credentials.Unlock(creds), "reopen credentials for the same home after shutdown")
	second := bootAndReadMissedRuns1604(t, ctx, home, path, creds, provider, missedTask, futureTask, firstMiss, secondMiss)
	// A second delivery could update the same ID in place instead of adding a
	// second row. The persisted revision must not advance either.
	require.Equal(t, first.Revision, second.Revision, "restart must not update a coalesced notice for previously recorded times")
	require.Equal(t, first.ID, second.ID, "restart must preserve the original notice")
	require.NoError(t, ctx.Err(), "both boots and shutdowns must finish within the test budget")
}

func seedMissedRunRoutine1604(t *testing.T, tasks *task.Store, title string, at time.Time) (task.Task, cron.CronJob) {
	t.Helper()
	rule, tz, atMs := "FREQ=DAILY", "UTC", at.UnixMilli()
	routine := task.Task{
		Title: title, AgentID: "mia", WorkspaceID: "default", Status: task.StatusDone, Action: task.ActionLLM,
		SourceChannel: "webchat", SourceChatID: "boot-fixture-chat",
		Trigger: &task.Trigger{Type: task.TriggerRecurring, Config: task.TriggerConfig{Rrule: &rule, DtstartMs: &atMs, Tz: &tz}},
	}
	// Write the stopped server's saved state, not a live scheduler registration.
	require.NoError(t, tasks.Create(&routine))
	return routine, cron.CronJob{
		ID: "job-" + routine.ID, Name: "task:" + routine.ID, Enabled: true, AgentID: routine.AgentID,
		Schedule: cron.CronSchedule{Kind: "at", AtMS: &atMs},
		Payload:  cron.CronPayload{Kind: "agent_turn", Message: routine.ID},
		State:    cron.CronJobState{NextRunAtMS: &atMs},
	}
}

func bootAndReadMissedRuns1604(t *testing.T, ctx context.Context, home, path string, creds *credentials.Store,
	provider providers.LLMProvider, missedTask, futureTask task.Task, firstMiss, secondMiss time.Time,
) notifications.Notification {
	t.Helper()
	cfg, err := config.LoadConfigWithStore(path, creds)
	require.NoError(t, err)
	msgBus := bus.NewMessageBus()
	defer msgBus.Close()
	loop, err := agent.NewAgentLoop(cfg, msgBus, provider)
	require.NoError(t, err)
	bootCtx, cancel := context.WithCancel(ctx)
	var rs *services
	defer func() {
		cancel()
		if rs == nil {
			loop.Close()
			creds.Close()
			return
		}
		runGracefulShutdown(rs, loop, provider, shutdownBudget{total: 2 * time.Second, margin: time.Second}, backgroundStopsOf(rs))
	}()

	rs, err = setupAndStartServices(bootCtx, cfg, credentials.SecretBundle{}, loop, msgBus, home,
		creds, &SandboxApplyResult{}, tools.NewBuiltinRegistry(), tools.NewMCPRegistry(), false)
	require.NoError(t, err, "start the actual gateway composition root")
	require.NotNil(t, rs.TaskTrigger, "boot must start the task-trigger service")
	require.NotNil(t, rs.notifStore, "read the actual centre store opened by boot")

	// Preparation completes synchronously during boot. Check that the sweep
	// really recorded both times before treating a missing notice as a loss.
	storedTasks := agent.GetTaskStore(loop)
	require.NotNil(t, storedTasks)
	runs, err := storedTasks.ListRuns(missedTask.ID)
	require.NoError(t, err)
	require.Len(t, runs, 2, "boot must record exactly two missed occurrences and never run them")
	occurred := make([]int64, 0, len(runs))
	for _, run := range runs {
		require.Equal(t, task.StatusMissed, run.Status)
		require.NotNil(t, run.OccurrenceMs)
		occurred = append(occurred, *run.OccurrenceMs)
	}
	require.ElementsMatch(t, []int64{firstMiss.UnixMilli(), secondMiss.UnixMilli()}, occurred)
	futureRuns, err := storedTasks.ListRuns(futureTask.ID)
	require.NoError(t, err)
	require.Empty(t, futureRuns, "a future routine must not run or be recorded as missed")

	items, err := rs.notifStore.ListForUser(missedRunBootUser1604)
	require.NoError(t, err)
	var failures []notifications.Notification
	for _, item := range items {
		if item.Type == "schedule_failed" {
			failures = append(failures, item)
		}
	}
	require.Len(t, failures, 1, "two missed times produce one centre notice; the future routine produces none")
	notice := failures[0]
	require.Equal(t, `Scheduled task "Check stock" failed`, notice.Title)
	days := firstMiss.Format("Monday 2 January") + " and " + secondMiss.Format("Monday 2 January")
	require.Equal(t, "It did not run on "+days+" because the server was not running then. Missed runs are not run later; use Run now in the task if it is still needed.", notice.Body)
	require.Equal(t, &notifications.Target{Screen: "task", WorkspaceID: "default", TaskID: missedTask.ID}, notice.Target,
		"target is the missed routine without a run or session")
	require.Equal(t, "schedule:"+missedTask.ID, notice.CoalesceKey)
	return notice
}

type missedRunNoModel1604 struct{ calls atomic.Int32 }

func (p *missedRunNoModel1604) Chat(context.Context, []providers.Message, []providers.ToolDefinition, string, map[string]any) (*providers.LLMResponse, error) {
	p.calls.Add(1)
	return nil, errors.New("missed-run boot fixture must not call a model")
}

func (*missedRunNoModel1604) GetDefaultModel() string { return "missed-run-test" }

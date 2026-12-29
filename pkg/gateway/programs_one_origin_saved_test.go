package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

func TestOneOrigin08TaskFollowsLastInstructionWriter(t *testing.T) {
	w := newOriginSavedWorld(t)
	const initial = "Prepare the first command."
	w.model.setScript(w.dev, []providers.LLMResponse{originSavedTool("create-web-task", "create_task", map[string]any{
		"title": "Run the command later", "prompt": initial, "agent_id": "ops", "workspace_id": "sales",
		"criteria": []any{map[string]any{"text": "The command runs."}}, "dod": []any{map[string]any{"text": "The command reports back."}},
	}), wu5StopGW("task created")})
	w.web(t, w.dev, "dev", "Create the task for Ops.")
	var receipt struct {
		TaskID string `json:"task_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(w.result(w.dev, "create-web-task")), &receipt), "the real task creation must return a task ID")
	require.NotEmpty(t, receipt.TaskID)
	before, err := w.api.taskStore.Get(receipt.TaskID)
	require.NoError(t, err)
	require.Equal(t, initial, before.Prompt)
	const edited = "Run the environment check instead."
	w.model.setScript(w.dev, []providers.LLMResponse{originSavedTool("edit-web-task", "update_task", map[string]any{"task_id": before.ID, "prompt": edited}), wu5StopGW("task instructions changed")})
	w.connector(t, "Replace the saved task instructions.")
	after, err := w.api.taskStore.Get(before.ID)
	require.NoError(t, err)
	require.Equal(t, edited, after.Prompt, "the real connector turn must write the replacement instructions")
	_, result := w.boardRun(t, before.ID)
	originSavedReceipt(t, result, false)
	if strings.Count(result, originSavedNote) != 1 || !strings.Contains(result, "work that came from "+originSavedOff+".") {
		t.Error("the task command's only refusal note must name the last instruction writer's connection")
	}
}

func TestOneOrigin09AppJobsCanUseLogin(t *testing.T) {
	t.Run("heartbeat", func(t *testing.T) {
		w := newOriginSavedWorld(t)
		ws, err := readWorkspaceFile(w.home, "sales")
		require.NoError(t, err)
		ws.MemberConfigs = map[string]workspace.MemberConfig{"ops": {Heartbeat: &workspace.MemberHeartbeat{Enabled: true, IntervalMinutes: 15, Body: "Check the command environment."}}}
		require.NoError(t, workspace.SaveRecord(w.home, ws))
		records, err := listWorkspaceFiles(w.home)
		require.NoError(t, err)
		cs := w.cron(t)
		require.NoError(t, ReconcileHeartbeatSchedules(cs, records, configOnlyIsWorker(w.al.GetConfig())))
		jobs := cs.ListJobs(true)
		require.Len(t, jobs, 1)
		require.Equal(t, "heartbeat:sales:ops", jobs[0].Name)
		w.model.setScript(w.ops, []providers.LLMResponse{originSavedProbe(originSavedCall), wu5StopGW("Heartbeat command finished.")})
		sid, result := w.fire(t, cs, jobs[0].ID)
		require.Equal(t, w.ops, sid)
		originSavedReceipt(t, result, true)
	})
	t.Run("schedule_made_in_app", func(t *testing.T) {
		w := newOriginSavedWorld(t)
		cs := w.cron(t)
		var schedule gen.Schedule
		request := map[string]any{"name": "Check the command environment", "message": "Run the environment check.", "owner_agent_id": "ops", "run_isolated": true, "trigger": map[string]any{"kind": "every", "every_ms": (24 * time.Hour).Milliseconds()}}
		require.NoError(t, json.Unmarshal(originSavedPerson(t, w.api.HandleSchedules, http.MethodPost, "/api/v1/schedules", request, http.StatusCreated), &schedule))
		job, ok := cs.GetJob(schedule.Id)
		require.True(t, ok)
		require.Equal(t, "fixture-person", job.CreatedBy)
		sid, result := w.fire(t, cs, job.ID)
		require.NotEqual(t, w.ops, sid, "the created schedule is isolated")
		originSavedReceipt(t, result, true)
	})
	t.Run("task_made_in_app", func(t *testing.T) {
		w := newOriginSavedWorld(t)
		_, result := w.boardRun(t, w.personTask(t))
		originSavedReceipt(t, result, true)
	})
}

func TestOneOrigin11DamagedSavedOriginWithholdsAndReportsError(t *testing.T) {
	w := newOriginSavedWorld(t)
	_, control := w.boardRun(t, w.personTask(t))
	originSavedReceipt(t, control, true)
	id := w.personTask(t)
	originSavedDamage(t, w, id)
	logPath := filepath.Join(w.home, "origin-diagnostic.jsonl")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	logger.WarnCF("test", "origin-log-capture-control", nil)
	sid, result := w.boardRun(t, id)
	originSavedReceipt(t, result, false)
	lower := strings.ToLower(result)
	if strings.Count(result, originSavedNote) != 1 || !strings.Contains(lower, "origin") ||
		!(strings.Contains(lower, "damaged") || strings.Contains(lower, "unreadable") || strings.Contains(lower, "could not read")) {
		t.Error("command must explain that the saved origin could not be read, not merely that the login was withheld")
	}
	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	if !strings.Contains(string(raw), "origin-log-capture-control") {
		t.Fatal("the diagnostic log observer did not capture its control event")
	}
	if strings.Contains(string(raw), originSavedLogin) {
		t.Error("the fake login reached the diagnostic log")
	}
	if !originSavedLoggedDamage(string(raw), id, sid) {
		t.Error("no origin-read error was logged for the damaged task or run")
	}
}

func originSavedDamage(t *testing.T, w *originSavedWorld, id string) {
	t.Helper()
	path := filepath.Join(w.api.taskStore.Dir(), id+".json")
	lock := w.api.taskStore.Lock(id)
	lock.Lock()
	defer lock.Unlock()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &doc))
	// Keep the task itself valid JSON and change only the saved origin. The
	// old disk layout can express a connection origin with its ID truncated.
	if len(doc["provenance"]) == 0 {
		t.Fatal("BLOCKED: saved origin location needs the current disk layout — required by one-origin row 11")
	}
	doc["provenance"] = json.RawMessage(`["connector:"]`)
	damaged, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, damaged, 0o600))
}

func originSavedLoggedDamage(log, taskID, sessionID string) bool {
	for _, line := range strings.Split(log, "\n") {
		if !strings.Contains(line, taskID) && !strings.Contains(line, sessionID) {
			continue
		}
		lower := strings.ToLower(line)
		if strings.Contains(lower, "origin") && (strings.Contains(lower, "damaged") || strings.Contains(lower, "unreadable") || strings.Contains(lower, "could not read")) {
			return true
		}
	}
	return false
}

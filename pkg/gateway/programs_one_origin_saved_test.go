package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

func TestOneOrigin08TaskFollowsLastInstructionWriter(t *testing.T) {
	const (
		initial = "Prepare the first command."
		edited  = "Run the environment check instead."
	)
	t.Run("web_instructions_replaced_by_disabled_chat", func(t *testing.T) {
		w := newOriginSavedWorld(t)
		before := w.taskFromChat(t, true, initial)
		w.updateTaskFromChat(t, false, "replace-with-connector-instructions", "Replace the saved task instructions.", map[string]any{"task_id": before.ID, "prompt": edited})
		after, err := w.api.taskStore.Get(before.ID)
		require.NoError(t, err)
		require.Equal(t, edited, after.Prompt, "the connector turn must write the replacement instructions")
		_, result := w.boardRun(t, before.ID)
		originSavedReceipt(t, result, false)
		if strings.Count(result, originSavedNote) != 1 || !strings.Contains(result, "work that came from "+originSavedOff+".") {
			t.Error("the task command's only refusal note must name the last instruction writer's connection")
		}
	})
	t.Run("disabled_chat_instructions_replaced_by_web", func(t *testing.T) {
		w := newOriginSavedWorld(t)
		before := w.taskFromChat(t, false, initial)
		w.updateTaskFromChat(t, true, "replace-with-web-instructions", "Replace the saved task instructions.", map[string]any{"task_id": before.ID, "prompt": edited})
		after, err := w.api.taskStore.Get(before.ID)
		require.NoError(t, err)
		require.Equal(t, edited, after.Prompt, "the web turn must write the replacement instructions")
		originSavedCleanReceipt(t, w.runReadyTask(t, before.ID))
	})
	t.Run("disabled_chat_status_only_keeps_web_instructions", func(t *testing.T) {
		w := newOriginSavedWorld(t)
		before := w.taskFromChat(t, true, initial)
		url := "/api/v1/tasks/" + before.ID
		originSavedPerson(t, w.api.HandleTasks, http.MethodPatch, url, map[string]any{"status": "inbox"}, http.StatusOK)
		queued, err := w.api.taskStore.Get(before.ID)
		require.NoError(t, err)
		require.Equal(t, task.StatusInbox, queued.Status)
		w.updateTaskFromChat(t, false, "move-task-without-writing-instructions", "Move the task to Next without editing it.", map[string]any{"task_id": before.ID, "status": "next"})
		after, err := w.api.taskStore.Get(before.ID)
		require.NoError(t, err)
		require.Equal(t, task.StatusNext, after.Status, "the connector turn must really change the status")
		require.Equal(t, initial, after.Prompt, "the status-only update must leave the instructions intact")
		// Run without another app status write after the connector's edit.
		originSavedCleanReceipt(t, w.runReadyTask(t, before.ID))
	})
}

func (w *originSavedWorld) taskFromChat(t *testing.T, web bool, prompt string) *task.Task {
	t.Helper()
	const call = "create-chat-task"
	w.model.setScript(w.dev, []providers.LLMResponse{originSavedTool(call, "create_task", map[string]any{
		"title": "Run the command later", "prompt": prompt, "agent_id": "ops", "workspace_id": "sales",
		"criteria": []any{map[string]any{"text": "The command runs."}}, "dod": []any{map[string]any{"text": "The command reports back."}},
	}), wu5StopGW("task created")})
	w.taskChat(t, web, "Create the task for Ops.")
	var receipt struct {
		TaskID string `json:"task_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(w.result(w.dev, call)), &receipt), "the real task creation must return a task ID")
	require.NotEmpty(t, receipt.TaskID)
	stored, err := w.api.taskStore.Get(receipt.TaskID)
	require.NoError(t, err)
	require.Equal(t, prompt, stored.Prompt)
	return stored
}

func (w *originSavedWorld) updateTaskFromChat(t *testing.T, web bool, call, message string, args map[string]any) {
	t.Helper()
	w.model.setScript(w.dev, []providers.LLMResponse{originSavedTool(call, "update_task", args), wu5StopGW("task updated")})
	w.taskChat(t, web, message)
}

func (w *originSavedWorld) taskChat(t *testing.T, web bool, message string) {
	t.Helper()
	w.case8Model(t).expectInstruction(w.dev, message)
	if web {
		w.web(t, w.dev, "dev", message)
		return
	}
	w.connector(t, message)
}

// originSavedCase8Model answers only the intended case 8 instruction message.
// The connector turns also publish a reply-refusal note into the same session;
// that other turn gets a plain stop answer without a tool call and does not
// use up the scripted responses.
type originSavedCase8Model struct {
	world  *originSavedWorld
	mu     sync.Mutex
	expect map[string]string
	active map[string]bool
}

func (p *originSavedCase8Model) GetDefaultModel() string { return p.world.model.GetDefaultModel() }

func (p *originSavedCase8Model) expectInstruction(sid, message string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.expect[sid] = message
	p.active[sid] = false
}

func (p *originSavedCase8Model) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, opts map[string]any) (*providers.LLMResponse, error) {
	sid := tools.ToolTranscriptSessionID(ctx)
	p.mu.Lock()
	want := p.expect[sid]
	active := p.active[sid]
	p.mu.Unlock()
	if !active {
		if want == "" || originSavedInstructionMessage(msgs) != want {
			response := wu5StopGW("case 8: not the scripted instruction")
			return &response, nil
		}
		p.mu.Lock()
		p.active[sid] = true
		p.mu.Unlock()
	}
	response, err := p.world.model.Chat(ctx, msgs, defs, model, opts)
	if err == nil && response != nil && len(response.ToolCalls) == 0 {
		p.mu.Lock()
		p.active[sid] = false
		p.mu.Unlock()
	}
	return response, err
}

// originSavedInstructionMessage returns the current instruction of a turn:
// the trailing run of user messages, ignoring the request-only volatile
// context notes and the server's reply-refusal note (which is a separate
// non-instruction turn or injected steering, never the person's instruction).
func originSavedInstructionMessage(msgs []providers.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role != "user" {
			return ""
		}
		if m.Volatile || strings.HasPrefix(m.Content, "Not sent to ") {
			continue
		}
		return m.Content
	}
	return ""
}

func (w *originSavedWorld) case8Model(t *testing.T) *originSavedCase8Model {
	t.Helper()
	inst, ok := w.al.GetRegistry().GetAgent("dev")
	require.True(t, ok)
	if p, ok := inst.Provider.(*originSavedCase8Model); ok {
		return p
	}
	p := &originSavedCase8Model{world: w, expect: map[string]string{}, active: map[string]bool{}}
	inst.Provider = p
	return p
}

func (w *originSavedWorld) runReadyTask(t *testing.T, id string) string {
	t.Helper()
	require.NoError(t, w.api.taskExecutor.ExecuteTask(context.Background(), id, nil), "the ready task must dispatch without a new writer")
	saved, err := w.api.taskStore.Get(id)
	require.NoError(t, err)
	require.NotEmpty(t, saved.SessionID, "dispatch must bind a real task session")
	w.waitEnd(t, saved.SessionID)
	return w.result(saved.SessionID, originSavedCall)
}

func originSavedCleanReceipt(t *testing.T, result string) {
	t.Helper()
	originSavedReceipt(t, result, true)
	if strings.TrimSpace(result) != "ORIGIN_LOGIN:present:END" {
		t.Error("the command should return only its login-presence receipt, without a note")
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

const (
	originSavedDamageNote   = "Omnipus couldn't read who started this job, so this command ran without your logins. Start it again with a new message."
	originSavedDamageMarker = "fixture-record-content-do-not-log-9273"
)

func TestOneOrigin11DamagedSavedOriginWithholdsAndReportsError(t *testing.T) {
	w := newOriginSavedWorld(t)
	_, control := w.boardRun(t, w.personTask(t))
	originSavedReceipt(t, control, true)
	id := w.personTask(t)
	damagedPath := originSavedDamage(t, w, id)
	logPath := filepath.Join(w.home, "origin-diagnostic.jsonl")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	logger.WarnCF("test", "origin-log-capture-control", nil)
	sid, result := w.boardRun(t, id)
	originSavedReceipt(t, result, false)
	if strings.Count(result, originSavedDamageNote) != 1 {
		t.Error("command result must contain the exact unreadable-origin note once")
	}
	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	if !strings.Contains(string(raw), "origin-log-capture-control") {
		t.Fatal("the diagnostic log observer did not capture its control event")
	}
	if strings.Contains(string(raw), originSavedLogin) {
		t.Error("the fake login reached the diagnostic log")
	}
	if strings.Contains(string(raw), originSavedDamageMarker) {
		t.Error("the logger disclosed content from the damaged origin file")
	}
	if !originSavedLoggedDamage(string(raw), id, sid, damagedPath) {
		t.Error("one origin-read diagnostic must name both the job and the damaged file")
	}
}

func originSavedDamage(t *testing.T, w *originSavedWorld, id string) string {
	t.Helper()
	path := filepath.Join(w.api.taskStore.Dir(), id+".json")
	lock := w.api.taskStore.Lock(id)
	lock.Lock()
	defer lock.Unlock()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &doc))
	// Keep the task valid JSON. The first origin has a truncated connection ID;
	// the second value is recognizable if a diagnostic echoes the raw field.
	if len(doc["provenance"]) == 0 {
		t.Fatal("BLOCKED: saved origin location needs the current disk layout — required by one-origin row 11")
	}
	doc["provenance"], err = json.Marshal([]string{"connector:", originSavedDamageMarker})
	require.NoError(t, err)
	damaged, err := json.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, damaged, 0o600))
	return path
}

func originSavedLoggedDamage(log, taskID, sessionID, path string) bool {
	name := filepath.Base(path)
	for _, line := range strings.Split(log, "\n") {
		if !strings.Contains(line, name) {
			continue
		}
		// The task ID in the filename alone does not identify the job separately.
		withoutFile := strings.ReplaceAll(line, name, "")
		if !strings.Contains(withoutFile, taskID) && !strings.Contains(withoutFile, sessionID) {
			continue
		}
		lower := strings.ToLower(withoutFile)
		if !strings.Contains(lower, "origin") && !strings.Contains(lower, "who started") {
			continue
		}
		for _, reason := range []string{"damaged", "unreadable", "could not read", "couldn't read", "failed to read", "malformed", "invalid"} {
			if strings.Contains(lower, reason) {
				return true
			}
		}
	}
	return false
}

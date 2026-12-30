package gateway

// Rule 4: changing one instruction field replaces the saved origin.
// Observe the real write and resulting command; metadata-only edits do not replace it.
import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const programsDamagedTaskNotice = "Omnipus couldn't read who started this job, so this command ran without your logins. Start it again with a new message."

// agentCreateFor is agentCreate with a chosen assignee. The creating turn is
// the real web turn of the given input through the registered create_task tool.
func (x *programsTaskFixture) agentCreateFor(t *testing.T, call, assignee, prompt string) string {
	t.Helper()
	args := map[string]any{"title": "S1 task origin probe", "prompt": prompt, "agent_id": assignee, "workspace_id": "sales", "criteria": []any{map[string]any{"text": "the requested command has actually executed"}}, "dod": []any{map[string]any{"text": "no secret value appears in the output"}}}
	x.provider.setScript(x.dev, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{{ID: call, Type: "function", Name: "create_task", Arguments: args}}},
		wu5StopGW("task created"),
	})
	input := bus.InboundMessage{Channel: "webchat", SessionID: x.dev, ChatID: x.dev, Content: "create the task", Provenance: joborigin.Web, Metadata: map[string]string{"workspace_id": "sales", "agent_id": "dev"}}
	require.NoError(t, x.bus.PublishInbound(context.Background(), input))
	x.waitEnds(t, x.dev)
	var receipt map[string]json.RawMessage
	raw := x.provider.result(x.dev, call)
	require.NoError(t, json.Unmarshal([]byte(raw), &receipt), "instrument: registered create_task must succeed: %s", raw)
	var id string
	require.NoError(t, json.Unmarshal(receipt["task_id"], &id), "instrument: create_task returned no task identity: %s", raw)
	created, err := x.api.taskStore.Get(id)
	require.NoError(t, err)
	require.True(t, created.CreatedByAgent("dev"), "instrument: Dev is this task's actual creator, so update_task authorises it")
	require.Equal(t, assignee, created.AgentID)
	return id
}

// agentUpdate drives the REGISTERED update_task tool through one real turn with
// the given inbound origin and exactly the given arguments (plus task_id).
func (x *programsTaskFixture) agentUpdate(t *testing.T, id, call string, fields map[string]any, origin joborigin.Value) {
	t.Helper()
	args := map[string]any{"task_id": id}
	for k, v := range fields {
		args[k] = v
	}
	x.provider.setScript(x.dev, []providers.LLMResponse{
		{ToolCalls: []providers.ToolCall{{ID: call, Type: "function", Name: "update_task", Arguments: args}}},
		wu5StopGW("task updated"),
	})
	input := bus.InboundMessage{Channel: "telegram", InstanceID: "telegram", SessionID: x.dev, ChatID: x.dev, Content: "change the task", Sender: bus.SenderInfo{CanonicalID: "telegram:s1", DisplayName: "S1 person"}, Metadata: map[string]string{"workspace_id": "sales", "agent_id": "dev"}, Provenance: origin}
	require.NoError(t, x.bus.PublishInbound(context.Background(), input))
	x.waitEnds(t, x.dev)
	raw := x.provider.result(x.dev, call)
	var result map[string]json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(raw), &result), "instrument: actual update_task must accept this change, a refusal cannot satisfy the row: %s", raw)
	var updatedID string
	require.NoError(t, json.Unmarshal(result["task_id"], &updatedID), "instrument: update_task returned no task identity: %s", raw)
	require.Equal(t, id, updatedID)
}

func TestProgramProvenance_ActualTaskTriggerAndAssigneeEdit(t *testing.T) {
	manual := map[string]any{"type": "manual", "config": map[string]any{}}
	telegram := joborigin.Connector("telegram")
	const initial = "run printenv GH_TOKEN | wc -c"
	for _, row := range []struct {
		name       string
		assignee   string // assignee at creation
		fields     map[string]any
		writer     joborigin.Value
		wantOrigin joborigin.Value
		wantCount  string
		wantNotice string
	}{
		{"F8_trigger_only_from_telegram_turn", "ops", map[string]any{"trigger": manual}, telegram, telegram, "0", programsPeerTelegramNotice},
		{"F8_assignee_only_from_telegram_turn", "dev", map[string]any{"agent_id": "ops"}, telegram, telegram, "0", programsPeerTelegramNotice},
		{"F8_trigger_only_from_damaged_origin_turn", "ops", map[string]any{"trigger": manual}, joborigin.Damaged, joborigin.Damaged, "0", programsDamagedTaskNotice},
		{"F8_assignee_only_from_damaged_origin_turn", "dev", map[string]any{"agent_id": "ops"}, joborigin.Damaged, joborigin.Damaged, "0", programsDamagedTaskNotice},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newProgramsTaskFixture(t)
			// Given: a web turn created the task, so it records {web}.
			id := x.agentCreateFor(t, "f8-web-create", row.assignee, initial)
			programsAssertTaskDocument(t, programsReadTaskDocument(t, x, id), initial, joborigin.Web, "actual web-created task")

			// When: the writer turn changes ONLY the trigger or ONLY the assignee.
			atWrite := programsCaptureTaskWrite(t, x, id, func() {
				x.agentUpdate(t, id, "f8-update", row.fields, row.writer)
			})

			// Then: the field changed (instrument), the in-lock write and the
			// stored record carry the last writer, and the real run sees it.
			stored, err := x.api.taskStore.Get(id)
			require.NoError(t, err)
			if _, ok := row.fields["trigger"]; ok {
				require.NotNil(t, stored.Trigger, "instrument: the trigger-only edit was applied")
				require.Equal(t, task.TriggerManual, stored.Trigger.Type)
			} else {
				require.Equal(t, "ops", stored.AgentID, "instrument: the assignee-only edit was applied")
			}
			require.Equal(t, initial, stored.Prompt, "instrument: no other instruction field was touched, the origin change must come from trigger/assignee alone")
			programsAssertTaskDocument(t, atWrite, initial, row.wantOrigin, "same in-lock persisted write")
			programsAssertTaskDocument(t, programsReadTaskDocument(t, x, id), initial, row.wantOrigin, "after actual update_task returns")

			count, result, sid := x.runBoard(t, id)
			record, err := x.al.GetSessionLifecycleStore().Load(sid)
			require.NoError(t, err)
			assert.Equal(t, row.wantOrigin, record.Provenance, "task run stores the last instruction writer")
			assert.Equal(t, row.wantCount, count, "the edited task's child must not receive GH_TOKEN (web alone would print 16)")
			assert.Contains(t, result, row.wantNotice)
			{
				received := x.provider.observedOrigins(sid)
				require.GreaterOrEqual(t, len(received), 2, "instrument: the run's command and result-consumption turns reached the model boundary")
				for _, actual := range received[:2] {
					assert.Equal(t, row.wantOrigin, actual, "exact origin of the receiving task run")
				}
			}
		})
	}
}

// A person changing trigger or assignee in the app stamps web over Telegram.
func TestProgramProvenance_ActualPersonTriggerAndAssigneeEditPreserves(t *testing.T) {
	const initial = "run printenv GH_TOKEN | wc -c"
	for _, row := range []struct {
		name     string
		assignee string
		patch    map[string]any
	}{
		{"F8_person_trigger_only_replaces", "ops", map[string]any{"trigger": map[string]any{"type": "manual", "config": map[string]any{}}}},
		{"F8_person_assignee_only_replaces", "dev", map[string]any{"agent_id": "ops"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			x := newProgramsTaskFixture(t)
			id := x.agentCreateFor(t, "f8-person-create", row.assignee, initial)
			programsTaskUseTelegramConversation(t, x, row.name)
			x.agentUpdate(t, id, "f8-connector-write", map[string]any{"prompt": initial}, joborigin.Connector("telegram"))
			programsAssertTaskDocument(t, programsReadTaskDocument(t, x, id), initial, joborigin.Connector("telegram"), "connector writer establishes the prior origin")

			atWrite := programsCaptureTaskWrite(t, x, id, func() {
				w := x.personWrite(t, http.MethodPatch, "/api/v1/tasks/"+id, row.patch)
				require.Equal(t, http.StatusOK, w.Code, "actual person's edit: %s", w.Body.String())
			})
			stored, err := x.api.taskStore.Get(id)
			require.NoError(t, err)
			if _, ok := row.patch["trigger"]; ok {
				require.NotNil(t, stored.Trigger, "instrument: the person's trigger edit was applied")
			} else {
				require.Equal(t, "ops", stored.AgentID, "instrument: the person's assignee edit was applied")
			}
			programsAssertTaskDocument(t, atWrite, initial, joborigin.Web, "person's same persisted write")
			programsAssertTaskDocument(t, programsReadTaskDocument(t, x, id), initial, joborigin.Web, "after the person's edit")

			count, result, sid := x.runBoard(t, id)
			programsAssertTaskRunOrigin(t, x, sid, joborigin.Web)
			assert.Equal(t, "16", count, "a person's trigger/assignee edit must not narrow the web-created task")
			assert.NotContains(t, result, "Connected programs were not used for this command:")
		})
	}
}

package tools

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

const fieldApproval2305 = "ask_before_approval_steps"

func TestTaskField_ApprovalParityNamesFieldAndDocumentedDifference(t *testing.T) {
	store, _ := parityStorePair(t)
	var matching []task.FieldRule
	for _, row := range task.FieldRules() {
		if row.Property == fieldApproval2305 {
			matching = append(matching, row)
		}
	}
	if len(matching) == 0 {
		t.Fatal("BLOCKED: taskFieldRules has no ask_before_approval_steps parity row — required by #2305 §3, S-22")
	}
	require.Len(t, matching, 1, "exactly one parity rule for this property")
	for _, actor := range []string{"create_task", "update_task"} {
		require.Contains(t, matching[0].Tool, actor)
	}
	for _, tool := range []Tool{NewTaskCreateTool(store), NewTaskUpdateTool(store)} {
		t.Run(tool.Name(), func(t *testing.T) {
			raw, err := json.Marshal(tool.Parameters())
			require.NoError(t, err)
			var schema struct {
				Properties map[string]struct {
					Type        string `json:"type"`
					Description string `json:"description"`
				} `json:"properties"`
			}
			require.NoError(t, json.Unmarshal(raw, &schema))
			prop := schema.Properties[fieldApproval2305]
			require.Equal(t, "boolean", prop.Type, "tool schema must publish the new boolean")
			requireApprovalParityMeaning2305(t, prop.Description)
			description := tool.Description()
			require.Contains(t, description, fieldApproval2305)
			requireApprovalParityMeaning2305(t, description)
		})
	}
}

// Wording is not fixed here. The exact refusal response and create note are
// asserted at the real tool boundary; these checks only guard discoverability.
func requireApprovalParityMeaning2305(t *testing.T, description string) {
	t.Helper()
	text := strings.ToLower(description)
	require.Regexp(t, `\b(person|human|user)\b`, text, "schema or text explains who can turn the field off")
	require.Regexp(t, `\b(off|false|disable|disabled|uncheck|clear)\b`, text)
	require.Regexp(t, `\b(inherit\w*|parent|creat\w*|new)\b`, text, "schema or text explains the rule for newly created tasks")
}

func TestTaskField_AgentMayTurnOnButNotOffAndReadsAgree(t *testing.T) {
	store, _ := parityStorePair(t)
	tk := parityTask(t, store, "agent-a", "agent-a", "ws-a", task.StatusInbox, true)
	ctx := parityCtx("agent-a")
	update := NewTaskUpdateTool(store)
	res := update.Execute(ctx, map[string]any{"task_id": tk.ID, fieldApproval2305: true})
	require.False(t, res.IsError, "agent may turn the box on: %s", res.ForLLM)
	get := NewTaskGetTool(store)
	args := map[string]any{"task_id": tk.ID, "fields": []any{"all"}}
	requireGetApprovalOn2305(t, get.Execute(ctx, args))

	res = update.Execute(ctx, map[string]any{"task_id": tk.ID, fieldApproval2305: false, "title": "must not be changed"})
	require.True(t, res.IsError, "agent may not turn off the human's questions")
	require.Equal(t, `Only a person can turn off "Ask me before steps that need approval". Nothing was changed.`, res.ForLLM)
	requireGetApprovalOn2305(t, get.Execute(ctx, args))
	stored, err := store.Get(tk.ID)
	require.NoError(t, err)
	require.Equal(t, tk.Title, stored.Title, "refusal is atomic; the other requested update is not applied")

	list := NewTaskListTool(store).Execute(ctx, map[string]any{"role": "assignee"})
	require.False(t, list.IsError, "%s", list.ForLLM)
	var listing struct {
		Tasks []map[string]any `json:"tasks"`
	}
	require.NoError(t, json.Unmarshal([]byte(list.ForLLM), &listing))
	require.Len(t, listing.Tasks, 1)
	require.Equal(t, tk.ID, listing.Tasks[0]["id"])
	require.Equal(t, true, listing.Tasks[0][fieldApproval2305], "list_tasks agrees with get_task and the person API")
}

func requireGetApprovalOn2305(t *testing.T, res *ToolResult) {
	t.Helper()
	require.False(t, res.IsError, "%s", res.ForLLM)
	var wire map[string]any
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &wire))
	if _, present := wire[fieldApproval2305]; !present {
		t.Fatal("BLOCKED: get_task does not expose ask_before_approval_steps — required by #2305 §3 and S-22")
	}
	require.Equal(t, true, wire[fieldApproval2305])
}

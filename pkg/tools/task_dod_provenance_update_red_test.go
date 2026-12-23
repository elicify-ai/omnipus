package tools

// task_dod_provenance_update_red_test.go — #2084 F1, CA's extra case (RED).
//
// update_task re-sends a dod item with the SAME text but a NEW provenance.
//
// What today's code does with an unchanged text (read before writing this):
// update_task parses the dod list with parseCriteriaArgs (pkg/tools/task.go)
// and the paired goal record is written by SyncTaskGoalRecordJoining, which
// calls goal.Goal.SetDoD (pkg/goal/criteria.go). SetDoD REPLACES the whole
// list with the normalised submitted one (task.NormalizeCriteria): there is no
// match by text and no carry-over of an old entry's fields, so the submitted
// item is what is stored. Expectation therefore: the NEW provenance is
// stored, not kept from the old item and not lost.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/task"
)

func TestF1_UpdateTask_SameDoDText_NewProvenance_NewValueStored(t *testing.T) {
	const dodText = "the reviewer signed it off"
	lt := newGoalLifecycleTools2(t)
	create, update, store := lt.create, lt.update, lt.taskStore

	// Given: a task whose dod item already carries provenance "stated".
	res := create.Execute(goalLifecycleCtx(), map[string]any{
		"title": "lifecycle", "prompt": "do it", "agent_id": "agent-b",
		"criteria": proseArg("the work is done"),
		"dod":      []any{map[string]any{"kind": "prose", "text": dodText, "provenance": "stated"}},
	})
	id := createdTaskID(t, res)
	require.Equal(t, []task.CriterionProvenance{"stated"}, storedDoDProvenance(t, store, id),
		"instrument: the starting provenance must be stored (needs F1 on create_task)")

	// When: update_task re-sends the SAME text with provenance "inferred".
	args := map[string]any{"task_id": id, "dod": []any{
		map[string]any{"kind": "prose", "text": dodText, "provenance": "inferred"},
	}}
	require.NoError(t, validateToolArgs(update.Parameters(), args),
		"update_task's schema must accept provenance on a dod item (F1)")
	upd := update.Execute(goalLifecycleCtx(), args)
	require.False(t, upd.IsError, "update_task refused: %s", upd.ForLLM)

	// Then: the new value is stored, the text is unchanged, one item only.
	assert.Equal(t, []task.CriterionProvenance{"inferred"}, storedDoDProvenance(t, store, id),
		"same text, new provenance: exactly one dod item, carrying the NEW value (not dropped, not kept from the old item, no duplicate)")
}

// A dod provenance that is not text (a number, an object, true) is refused on
// create_task and update_task: the call writes nothing and the message names
// the dod item, the field and the allowed values.
// Oracle: /workspace/omnipus-coordination/task-links-2084/FIX-F1-F4-SCOPE.md,
// point F1.3 (an unknown value is refused, naming the allowed values: stated,
// workspace, floor, inferred). A value that is not text is an unknown value.
func TestF1_DoDProvenance_NotText_RefusedClearlyNothingWritten(t *testing.T) {
	bad := map[string]any{"number": 7, "object": map[string]any{"layer": "stated"}, "bool": true}
	for name, value := range bad {
		item := map[string]any{"kind": "prose", "text": "the report is reviewed", "provenance": value}
		assertClear := func(t *testing.T, msg string) {
			t.Helper()
			assert.Contains(t, msg, "provenance", "the message names the field")
			for _, v := range dodProvenanceValues {
				assert.Contains(t, msg, v, "the message names the allowed value %q", v)
			}
		}
		t.Run("create_task/"+name, func(t *testing.T) {
			lt := newGoalLifecycleTools2(t)
			res := lt.create.Execute(goalLifecycleCtx(), map[string]any{
				"title": "bad provenance", "prompt": "do it", "agent_id": "agent-b",
				"criteria": proseArg("the work is done"), "dod": []any{item},
			})
			require.True(t, res.IsError, "a non-text provenance must be refused, got: %s", res.ForLLM)
			assertClear(t, res.ForLLM)
			assert.Contains(t, res.ForLLM, "dod[0]", "the message names the dod item")
			assert.Zero(t, taskCount(t, lt.taskStore), "a refused call creates nothing")
		})
		t.Run("update_task/"+name, func(t *testing.T) {
			lt := newGoalLifecycleTools2(t)
			id := createGoalLifecycleTask(t, lt.create, lt.taskStore, "the work is done", "the reviewer signed it off")
			before := storedDoDProvenance(t, lt.taskStore, id)
			res := lt.update.Execute(goalLifecycleCtx(), map[string]any{"task_id": id, "dod": []any{item}})
			require.True(t, res.IsError, "a non-text provenance must be refused, got: %s", res.ForLLM)
			assertClear(t, res.ForLLM)
			assert.Contains(t, res.ForLLM, "dod[0]", "the message names the dod item")
			assert.Equal(t, before, storedDoDProvenance(t, lt.taskStore, id), "a refused update changes nothing")
			g, err := GoalStoreForTasks(lt.taskStore).GetByOwner(generated.GoalOwnerKindTask, id)
			require.NoError(t, err)
			require.Len(t, g.DoD, 1)
			assert.Equal(t, "the reviewer signed it off", g.DoD[0].Text, "the previous dod stays")
		})
	}
}

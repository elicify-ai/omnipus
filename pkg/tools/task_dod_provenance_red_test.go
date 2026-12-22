package tools

// task_dod_provenance_red_test.go — #2084 F1 (RED tests, written before the fix).
//
// Seen on the tester machine: a model that reuses set_goal's dod shape sends
// `provenance` on a create_task dod item; the argument schema refuses it
// ("unexpected property"), 3 of 3 create turns.
//
// Oracle: /workspace/omnipus-coordination/task-links-2084/FIX-F1-F4-SCOPE.md
// (Chief Architect scope, F1) and pkg/tools/set_goal.go::SetGoalTool.Parameters
// (the dod item's provenance enum and description).
//
//  1. `provenance` is accepted ONLY on dod items, never on criteria items.
//  2. Optional. Missing stays empty: no default, no guessed value.
//  3. Same four values and same description as set_goal, from ONE shared
//     source (the developer adds a shared helper; these tests compare the
//     advertised schemas, so they compile against today's code).
//  4. Both create_task and update_task.
//  5. Stored on the dod criterion record (AcceptanceCriterion.Provenance).
//  6. The task-level Task.Provenance is set from the turn only.
//
// create_task_in_workspace / update_task_in_workspace are retired (DEL-23;
// pkg/sysagent/tools/sessioncore_u9_task_family_test.go pins that they are
// absent), so nothing is written for pkg/sysagent/tools.
//
// Two layers are driven, as in task_judgment_arg_red_test.go: the schema
// check the registry runs before every Execute (validateToolArgs) and the
// real tool against a real store.

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/task"
)

var dodProvenanceValues = []string{"stated", "workspace", "floor", "inferred"}

// dodProvCreateArgs is a full valid create_task call whose single dod item
// carries the given provenance ("" leaves the key out) and whose criteria item
// carries critProv the same way.
func dodProvCreateArgs(dodProv, critProv string) map[string]any {
	dod := map[string]any{"kind": "prose", "text": "the report is reviewed"}
	if dodProv != "" {
		dod["provenance"] = dodProv
	}
	crit := map[string]any{"kind": "prose", "text": "the report is filed"}
	if critProv != "" {
		crit["provenance"] = critProv
	}
	return map[string]any{
		"title": "dod provenance", "prompt": "do it", "agent_id": "agent-b",
		"criteria": []any{crit}, "dod": []any{dod},
	}
}

// storedDoDProvenance reads the stored dod of the task's paired goal record.
func storedDoDProvenance(t *testing.T, store *task.Store, taskID string) []task.CriterionProvenance {
	t.Helper()
	g, err := GoalStoreForTasks(store).GetByOwner(generated.GoalOwnerKindTask, taskID)
	require.NoError(t, err)
	out := make([]task.CriterionProvenance, 0, len(g.DoD))
	for _, c := range g.DoD {
		out = append(out, c.Provenance)
	}
	return out
}

func taskCount(t *testing.T, store *task.Store) int {
	t.Helper()
	all, err := store.List(task.Filter{})
	require.NoError(t, err)
	return len(all)
}

func createdTaskID(t *testing.T, res *ToolResult) string {
	t.Helper()
	require.False(t, res.IsError, "create_task refused: %s", res.ForLLM)
	var out struct {
		TaskID string `json:"task_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &out))
	return out.TaskID
}

// ---- 1. create_task: the four valid values -------------------------------

func TestF1_CreateTask_DoDProvenance_ValidValuesAcceptedAndStored(t *testing.T) {
	for _, prov := range dodProvenanceValues {
		t.Run(prov, func(t *testing.T) {
			lt := newGoalLifecycleTools2(t)
			create := lt.create
			store := lt.taskStore
			args := dodProvCreateArgs(prov, "")
			err := validateToolArgs(create.Parameters(), args)
			require.NoError(t, err, "create_task's schema must accept provenance %q on a dod item "+
				"(F1: today it answers \"unexpected property\"); add `provenance` to the dod item schema", prov)
			id := createdTaskID(t, create.Execute(goalLifecycleCtx(), args))
			assert.Equal(t, []task.CriterionProvenance{task.CriterionProvenance(prov)}, storedDoDProvenance(t, store, id),
				"the stored dod criterion must carry the provenance the caller sent")
		})
	}
}

// ---- 2. missing: accepted, stays empty -----------------------------------

func TestF1_CreateTask_DoDProvenance_MissingStaysEmpty(t *testing.T) {
	lt := newGoalLifecycleTools2(t)
	create := lt.create
	store := lt.taskStore
	args := dodProvCreateArgs("", "")
	require.NoError(t, validateToolArgs(create.Parameters(), args))
	id := createdTaskID(t, create.Execute(goalLifecycleCtx(), args))
	assert.Equal(t, []task.CriterionProvenance{""}, storedDoDProvenance(t, store, id),
		"no provenance sent: the stored dod provenance stays empty (no default, no guessed value)")
}

// ---- 3. bogus: refused, names the four values ----------------------------

func TestF1_CreateTask_DoDProvenance_UnknownValueRefusedNamingAllowedValues(t *testing.T) {
	lt := newGoalLifecycleTools2(t)
	create := lt.create
	store := lt.taskStore
	args := dodProvCreateArgs("bogus", "")

	// Schema layer: provenance must be a KNOWN property of the dod item (so the
	// refusal is about the value, not "unexpected property").
	if err := validateToolArgs(create.Parameters(), args); err != nil {
		assert.NotContains(t, err.Error(), "unexpected property",
			"provenance is a known dod property after F1; a bad value must be refused as a bad value")
	}

	// Tool layer (the parser, reached when the schema lets a value through):
	// the message names the four allowed values and nothing is created.
	res := create.Execute(goalLifecycleCtx(), args)
	require.True(t, res.IsError, "provenance \"bogus\" must be refused, got success: %s", res.ForLLM)
	for _, v := range dodProvenanceValues {
		assert.Contains(t, res.ForLLM, v, "the refusal must name the allowed value %q", v)
	}
	assert.Contains(t, res.ForLLM, "bogus", "the refusal names the offending value")
	assert.Zero(t, taskCount(t, store), "a refused call creates nothing")
}

// ---- 4. criteria items: still refused ------------------------------------

func TestF1_CreateTask_CriteriaProvenance_StillRefusedNothingCreated(t *testing.T) {
	lt := newGoalLifecycleTools2(t)
	create := lt.create
	store := lt.taskStore
	args := dodProvCreateArgs("", "stated")
	err := validateToolArgs(create.Parameters(), args)
	require.Error(t, err, "provenance on a criteria item must stay refused by the schema (set_goal offers it only on dod)")
	assert.Contains(t, err.Error(), "provenance")
	assert.Zero(t, taskCount(t, store), "nothing created")
}

// ---- 5. update_task: same four cases -------------------------------------

func TestF1_UpdateTask_DoDProvenance_ValidValuesAcceptedAndStored(t *testing.T) {
	for _, prov := range dodProvenanceValues {
		t.Run(prov, func(t *testing.T) {
			create, update, _, store, _ := newGoalLifecycleTools(t)
			id := createGoalLifecycleTask(t, create, store, "the work is done", "the reviewer signed it off")
			args := map[string]any{"task_id": id, "dod": []any{
				map[string]any{"kind": "prose", "text": "the report is reviewed", "provenance": prov},
			}}
			require.NoError(t, validateToolArgs(update.Parameters(), args),
				"update_task's schema must accept provenance %q on a dod item (F1)", prov)
			res := update.Execute(goalLifecycleCtx(), args)
			require.False(t, res.IsError, "update_task refused: %s", res.ForLLM)
			assert.Equal(t, []task.CriterionProvenance{task.CriterionProvenance(prov)}, storedDoDProvenance(t, store, id))
		})
	}
}

func TestF1_UpdateTask_DoDProvenance_MissingStaysEmpty(t *testing.T) {
	create, update, _, store, _ := newGoalLifecycleTools(t)
	id := createGoalLifecycleTask(t, create, store, "the work is done", "the reviewer signed it off")
	args := map[string]any{"task_id": id, "dod": []any{map[string]any{"kind": "prose", "text": "the report is reviewed"}}}
	require.NoError(t, validateToolArgs(update.Parameters(), args))
	res := update.Execute(goalLifecycleCtx(), args)
	require.False(t, res.IsError, "update_task refused: %s", res.ForLLM)
	assert.Equal(t, []task.CriterionProvenance{""}, storedDoDProvenance(t, store, id), "no default")
}

func TestF1_UpdateTask_DoDProvenance_UnknownValueRefusedNamingAllowedValues(t *testing.T) {
	create, update, _, store, _ := newGoalLifecycleTools(t)
	id := createGoalLifecycleTask(t, create, store, "the work is done", "the reviewer signed it off")
	before := storedDoDProvenance(t, store, id)
	args := map[string]any{"task_id": id, "dod": []any{
		map[string]any{"kind": "prose", "text": "the report is reviewed", "provenance": "bogus"},
	}}
	if err := validateToolArgs(update.Parameters(), args); err != nil {
		assert.NotContains(t, err.Error(), "unexpected property")
	}
	res := update.Execute(goalLifecycleCtx(), args)
	require.True(t, res.IsError, "provenance \"bogus\" must be refused, got success: %s", res.ForLLM)
	for _, v := range dodProvenanceValues {
		assert.Contains(t, res.ForLLM, v, "the refusal must name the allowed value %q", v)
	}
	assert.Equal(t, before, storedDoDProvenance(t, store, id), "a refused update changes nothing")
	g, err := GoalStoreForTasks(store).GetByOwner(generated.GoalOwnerKindTask, id)
	require.NoError(t, err)
	require.Len(t, g.DoD, 1)
	assert.Equal(t, "the reviewer signed it off", g.DoD[0].Text, "the previous dod stays")
}

func TestF1_UpdateTask_CriteriaProvenance_StillRefused(t *testing.T) {
	lt := newGoalLifecycleTools2(t)
	update := lt.update
	args := map[string]any{"task_id": "task-x", "criteria": []any{
		map[string]any{"kind": "prose", "text": "the report is filed", "provenance": "stated"},
	}}
	err := validateToolArgs(update.Parameters(), args)
	require.Error(t, err, "provenance on an update_task criteria item must stay refused")
	assert.Contains(t, err.Error(), "provenance")
}

// ---- 6. schema: same enum + description as set_goal, one shared source ----

// dodItemProvenanceSchema returns the `provenance` property of the dod item of
// the given tool parameters, or nil when absent.
func dodItemProvenanceSchema(t *testing.T, params map[string]any, list string) map[string]any {
	t.Helper()
	items := criterionItemsSchema(t, params, list)
	props, ok := items["properties"].(map[string]any)
	require.True(t, ok, "%s items advertise properties", list)
	p, _ := props["provenance"].(map[string]any)
	return p
}

func TestF1_Schemas_DoDHasProvenanceSameAsSetGoal_CriteriaHasNone(t *testing.T) {
	setGoal := NewSetGoalTool(nil).Parameters()
	want := dodItemProvenanceSchema(t, setGoal, "dod")
	require.NotNil(t, want, "instrument: set_goal's dod item must advertise provenance")
	require.Nil(t, dodItemProvenanceSchema(t, setGoal, "criteria"), "instrument: set_goal offers provenance only on dod")

	lt := newGoalLifecycleTools2(t)
	update := lt.update
	for name, params := range map[string]map[string]any{
		"create_task": (&TaskCreateTool{}).Parameters(),
		"update_task": update.Parameters(),
	} {
		t.Run(name, func(t *testing.T) {
			got := dodItemProvenanceSchema(t, params, "dod")
			require.NotNil(t, got, "%s: the dod item must have a `provenance` property (F1)", name)
			assert.Equal(t, want["type"], got["type"], "%s: type", name)
			assert.Equal(t, want["enum"], got["enum"], "%s: the enum must equal set_goal's (stated, workspace, floor, inferred)", name)
			assert.Equal(t, want["description"], got["description"],
				"%s: the description must equal set_goal's (one shared source, not a copy)", name)
			assert.Nil(t, dodItemProvenanceSchema(t, params, "criteria"),
				"%s: the criteria item must NOT have a provenance property", name)
			items := criterionItemsSchema(t, params, "dod")
			assert.NotContains(t, anyStrings(items["required"]), "provenance",
				"%s: provenance is optional on create_task/update_task dod items (set_goal requires it)", name)
		})
	}
}

// TestF1_ProvenanceEnumHasOneSource fails if the enum advertised by set_goal,
// create_task and update_task ever differ, in values or order. (The developer
// should expose one shared list/helper and have all three schemas use it.)
func TestF1_ProvenanceEnumHasOneSource(t *testing.T) {
	lt := newGoalLifecycleTools2(t)
	update := lt.update
	enumOf := func(params map[string]any) []string {
		p := dodItemProvenanceSchema(t, params, "dod")
		if p == nil {
			return nil
		}
		e, _ := p["enum"].([]string)
		return e
	}
	setGoalEnum := enumOf(NewSetGoalTool(nil).Parameters())
	require.Equal(t, dodProvenanceValues, setGoalEnum, "instrument: set_goal's enum")
	for name, e := range map[string][]string{
		"create_task": enumOf((&TaskCreateTool{}).Parameters()),
		"update_task": enumOf(update.Parameters()),
	} {
		assert.Truef(t, reflect.DeepEqual(setGoalEnum, e),
			"%s dod provenance enum = %v, set_goal's = %v: they must come from one shared source", name, e, setGoalEnum)
	}
}

func anyStrings(v any) []string {
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		out := make([]string, 0, len(s))
		for _, x := range s {
			out = append(out, fmt.Sprint(x))
		}
		return out
	}
	return nil
}

// ---- 7. a dod provenance never changes the task-level Provenance ----------

func TestF1_DoDProvenance_CannotChangeTaskLevelProvenance(t *testing.T) {
	webTurn := func() context.Context {
		origin := NewTurnOrigin()
		origin.AddProvenance(bus.NewProvenance(bus.OriginWeb))
		return WithTurnOrigin(goalLifecycleCtx(), origin)
	}

	t.Run("create_task", func(t *testing.T) {
		lt := newGoalLifecycleTools2(t)
		create := lt.create
		store := lt.taskStore
		res := create.Execute(webTurn(), dodProvCreateArgs("floor", ""))
		id := createdTaskID(t, res)
		// Instrument: the dod value really was read (else this proves nothing).
		require.Equal(t, []task.CriterionProvenance{"floor"}, storedDoDProvenance(t, store, id),
			"instrument: the dod provenance must be stored on the dod criterion")
		got, err := store.Get(id)
		require.NoError(t, err)
		assert.Equal(t, []string{"web"}, got.Provenance,
			"Task.Provenance is set from the turn only; a dod provenance must not add to or replace it")
		for _, p := range got.Provenance {
			assert.False(t, strings.EqualFold(p, "floor"), "the dod value leaked into Task.Provenance")
		}
	})

	t.Run("update_task", func(t *testing.T) {
		create, update, _, store, _ := newGoalLifecycleTools(t)
		id := createGoalLifecycleTask(t, create, store, "the work is done", "the reviewer signed it off")
		before, err := store.Get(id)
		require.NoError(t, err)
		res := update.Execute(webTurn(), map[string]any{"task_id": id, "dod": []any{
			map[string]any{"kind": "prose", "text": "the report is reviewed", "provenance": "stated"},
		}})
		require.False(t, res.IsError, "update_task refused: %s", res.ForLLM)
		require.Equal(t, []task.CriterionProvenance{"stated"}, storedDoDProvenance(t, store, id),
			"instrument: the dod provenance must be stored on the dod criterion")
		after, err := store.Get(id)
		require.NoError(t, err)
		for _, p := range after.Provenance {
			assert.NotEqual(t, "stated", p, "the dod value leaked into Task.Provenance (was %v)", before.Provenance)
		}
	})
}

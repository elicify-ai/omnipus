package tools

// task_judgment_arg_red_test.go — P4 (#2084, folded in by the founder; the
// Mac finding is coordination/task-links-2084/mac-p3-p5/README.md "P4").
//
// Seen on the Mac: create_task refused with `invalid arguments for tool
// "create_task": property "criteria[0]": unexpected property "judgment"`.
//
// Oracles (never the implementation):
//   - ADR-080 D-TYPES (docs/internal/architecture/ADR-080-goal-statement-
//     judgment-types-dod-context-define-goal.md, "D-TYPES — every acceptance
//     criterion carries a required judgment kind", INV-1 amendment and the
//     exact contract delta): the criterion object carries text AND judgment;
//     judgment is a closed three-value enum.
//   - contracts/components/schemas/AcceptanceCriterionInput.yaml: judgment,
//     enum [boolean, quantitative, artifact], OPTIONAL at authoring time
//     (server infers it), an EXPLICIT judgment mismatching a technical kind
//     is a 400.
//   - The same enum already ships on set_goal's criteria schema
//     (pkg/tools/set_goal.go::SetGoalTool.Parameters) — one catalog, one
//     criterion shape.
//
// The tests drive the two real production surfaces a create_task call goes
// through: the schema validation the registry runs before every Execute
// (pkg/tools/validate.go::validateToolArgs, called from
// pkg/tools/registry.go's execute path with tool.Parameters()), then the real
// TaskCreateTool against a real store (the t8 fixture pattern).

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

// judgmentCreateArgs returns a full valid create_task argument set whose
// single criterion carries the given judgment value ("" omits the field).
func judgmentCreateArgs(judgment string) map[string]any {
	criterion := map[string]any{"kind": "prose", "text": "the migration report exists"}
	if judgment != "" {
		criterion["judgment"] = judgment
	}
	return map[string]any{
		"title":    "judged task",
		"prompt":   "do it",
		"agent_id": "worker",
		"criteria": []any{criterion},
		"dod":      validDoDArg(),
	}
}

// TestTaskCreate_CriterionJudgment_AcceptedBySchemaAndKeptByStore is P4's
// positive half: the schema must accept a criterion carrying a valid judgment
// (the validator refuses it today — that refusal is the seen P4 alert), and
// the stored criterion keeps that explicit judgment (ADR-080 D-TYPES;
// InferJudgment: an explicit valid judgment on prose wins).
func TestTaskCreate_CriterionJudgment_AcceptedBySchemaAndKeptByStore(t *testing.T) {
	f := newT8CreateFixture(t)
	args := judgmentCreateArgs("artifact")
	if err := validateToolArgs(f.tool.Parameters(), args); err != nil {
		t.Fatalf("create_task's argument schema refused a criterion carrying judgment: %v — "+
			"the tool's own parser reads judgment (pkg/tools/task.go::parseCriteriaArgs) and the "+
			"contract lists it with enum [boolean, quantitative, artifact] "+
			"(contracts/components/schemas/AcceptanceCriterionInput.yaml; ADR-080 D-TYPES), so "+
			"refusing the field rejects an input the code itself accepts (P4)", err)
	}
	res := f.tool.Execute(WithWorkspaceID(WithAgentID(context.Background(), "jim"), "ws-1"), args)
	require.False(t, res.IsError, "create_task refused: %s", res.ForLLM)
	var out struct {
		TaskID string `json:"task_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &out))
	got, err := f.store.Get(out.TaskID)
	require.NoError(t, err)
	require.Len(t, got.Criteria, 1)
	assert.Equal(t, task.JudgmentArtifact, got.Criteria[0].Judgment,
		"the stored criterion keeps the author's explicit judgment (ADR-080 D-TYPES)")
}

// TestTaskCreate_CriterionJudgment_InvalidValue_RefusedWithClearReason is
// P4's negative half: an invalid judgment value is refused, and the refusal
// NAMES the bad value so the model can correct it — never the shape refusal
// the Mac saw ("unexpected property" for a field the tool itself supports).
func TestTaskCreate_CriterionJudgment_InvalidValue_RefusedWithClearReason(t *testing.T) {
	f := newT8CreateFixture(t)
	args := judgmentCreateArgs("vibes")
	err := validateToolArgs(f.tool.Parameters(), args)
	if err == nil {
		// The schema accepted the field (the fixed shape): the refusal must
		// then come from the call itself (InferJudgment's closed enum).
		res := f.tool.Execute(WithWorkspaceID(WithAgentID(context.Background(), "jim"), "ws-1"), args)
		require.True(t, res.IsError, "judgment \"vibes\" is not in the contract enum — want a refusal, got success: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "vibes", "the clear refusal names the offending value")
		assert.NotContains(t, res.ForLLM, "unexpected property",
			"the refusal must explain the judgment, not misreport it as an unknown property (the seen P4 alert)")
		return
	}
	require.Error(t, err)
	assert.Contains(t, err.Error(), "vibes", "the clear refusal names the offending value")
	assert.NotContains(t, err.Error(), "unexpected property",
		"the refusal must explain the judgment, not misreport it as an unknown property (the seen P4 alert)")
}

// TestTaskCreate_CriterionJudgment_KindMismatch_RefusedWithTheConflict pins
// the contract's cross-field rule: an EXPLICIT judgment mismatching a
// technical kind (check is always boolean) is a 400 that names the conflict —
// InferJudgment (pkg/task/criterion.go::InferJudgment) already produces it.
func TestTaskCreate_CriterionJudgment_KindMismatch_RefusedWithTheConflict(t *testing.T) {
	f := newT8CreateFixture(t)
	args := judgmentCreateArgs("artifact")
	args["criteria"] = []any{map[string]any{
		"kind":     "check",
		"text":     "the suite passes",
		"judgment": "artifact",
		"check":    map[string]any{"command": "go test ./...", "expected_exit_code": 0},
	}}
	err := validateToolArgs(f.tool.Parameters(), args)
	if err == nil {
		res := f.tool.Execute(WithWorkspaceID(WithAgentID(context.Background(), "jim"), "ws-1"), args)
		require.True(t, res.IsError, "judgment \"artifact\" with kind \"check\" mismatches the kind's natural judgment — want a refusal, got success: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "incompatible", "the refusal names the conflict (InferJudgment's wording)")
		assert.NotContains(t, res.ForLLM, "unexpected property",
			"the refusal must explain the conflict, not misreport judgment as an unknown property (the seen P4 alert)")
		return
	}
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "unexpected property",
		"the refusal must explain the conflict, not misreport judgment as an unknown property (the seen P4 alert)")
}

// TestTaskCreate_CriterionJudgment_AllContractValues_AcceptedAndKept pins
// EVERY contract enum value end to end (CHECK finding F1: the pack pinned
// only `artifact` plus one negative, and the mutant M2a renaming
// `quantitative` survived it). Oracle:
// contracts/components/schemas/AcceptanceCriterionInput.yaml — judgment is a
// closed enum of boolean, quantitative, artifact, OPTIONAL at authoring
// time; prose accepts any of the three (the server infers it only when
// omitted). Each value must pass the create_task schema and be kept by the
// stored criterion.
func TestTaskCreate_CriterionJudgment_AllContractValues_AcceptedAndKept(t *testing.T) {
	for _, judgment := range []string{"boolean", "quantitative", "artifact"} {
		t.Run(judgment, func(t *testing.T) {
			f := newT8CreateFixture(t)
			args := judgmentCreateArgs(judgment)
			require.NoError(t, validateToolArgs(f.tool.Parameters(), args),
				"judgment %q is in the contract enum — the schema must accept it (AcceptanceCriterionInput.yaml)", judgment)
			res := f.tool.Execute(WithWorkspaceID(WithAgentID(context.Background(), "jim"), "ws-1"), args)
			require.False(t, res.IsError, "create_task refused judgment %q: %s", judgment, res.ForLLM)
			var out struct {
				TaskID string `json:"task_id"`
			}
			require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &out))
			got, err := f.store.Get(out.TaskID)
			require.NoError(t, err)
			require.Len(t, got.Criteria, 1)
			assert.Equal(t, task.JudgmentKind(judgment), got.Criteria[0].Judgment,
				"the stored criterion keeps the author's explicit judgment %q (ADR-080 D-TYPES)", judgment)
		})
	}
}

// TestTaskCreate_TaskUpdate_CriterionJudgment_EnumListEqualsTheContract pins
// the exact enum LIST at all four criteria/dod item schemas (CHECK finding
// F1: a value rename inside the enum must not survive). Oracle:
// contracts/components/schemas/AcceptanceCriterionInput.yaml — the enum is
// exactly, in order, boolean, quantitative, artifact. The tool schema's
// advertised list must equal it, list for list, at every site the tool
// advertises a criterion judgment (create_task and update_task, criteria and
// dod).
func TestTaskCreate_TaskUpdate_CriterionJudgment_EnumListEqualsTheContract(t *testing.T) {
	contractEnum := []string{"boolean", "quantitative", "artifact"} // AcceptanceCriterionInput.yaml enum, in file order
	updateStore, _ := parityStorePair(t)
	updateTool := NewTaskUpdateTool(updateStore)
	sites := []struct {
		name   string
		params map[string]any
		path   []string
	}{
		{"create_task criteria", (&TaskCreateTool{}).Parameters(), []string{"criteria"}},
		{"create_task dod", (&TaskCreateTool{}).Parameters(), []string{"dod"}},
		{"update_task criteria", updateTool.Parameters(), []string{"criteria"}},
		{"update_task dod", updateTool.Parameters(), []string{"dod"}},
	}
	for _, site := range sites {
		t.Run(site.name, func(t *testing.T) {
			// CriterionItemsSchema descends params.properties.<array>.items —
			// the canonical navigation used by criteria_behavior_adr074_test.go.
			itemsSchema := criterionItemsSchema(t, site.params, site.path...)
			itemProps, ok := itemsSchema["properties"].(map[string]any)
			require.True(t, ok, "%s items advertise properties", site.name)
			judgment, ok := itemProps["judgment"].(map[string]any)
			require.True(t, ok, "%s item schema advertises judgment (AcceptanceCriterionInput.yaml)", site.name)
			enumRaw, ok := judgment["enum"].([]string)
			require.True(t, ok, "the judgment enum is a []string list, got %T", judgment["enum"])
			assert.Equal(t, contractEnum, enumRaw,
				"%s judgment enum must equal the contract enum list exactly, in the contract's order (CHECK F1: a renamed value must not survive)", site.name)
		})
	}
}

// TestTaskUpdate_CriterionJudgment_EndToEnd_KeptAndInvalidRefused is CHECK
// finding F3: update_task's judgment was covered only through the parity
// mapping test, with no end-to-end update. Oracle:
// contracts/components/schemas/AcceptanceCriterionInput.yaml (judgment enum;
// an explicit judgment is kept; a value outside the enum is a 400) — the
// same contract the create side pins, applied through a real update_task
// call against a real store.
func TestTaskUpdate_CriterionJudgment_EndToEnd_KeptAndInvalidRefused(t *testing.T) {
	t.Run("a criterion updated with a judgment keeps it", func(t *testing.T) {
		store, _ := parityStorePair(t)
		tk := parityTask(t, store, "agent-a", "agent-a", "ws-a", task.StatusInbox, false)
		tool := NewTaskUpdateTool(store)
		res := t8BudgetExecute(t, tool, map[string]any{"task_id": tk.ID, "criteria": []any{
			map[string]any{"kind": "prose", "text": "the migration report exists", "judgment": "quantitative"},
		}})
		require.False(t, res.IsError, "update_task refused: %s", res.ForLLM)
		got, err := store.Get(tk.ID)
		require.NoError(t, err)
		require.Len(t, got.Criteria, 1)
		assert.Equal(t, task.JudgmentQuantitative, got.Criteria[0].Judgment,
			"the stored criterion keeps the author's explicit judgment (ADR-080 D-TYPES; AcceptanceCriterionInput.yaml)")
	})
	t.Run("a judgment value outside the enum is refused with a clear reason", func(t *testing.T) {
		store, _ := parityStorePair(t)
		tk := parityTask(t, store, "agent-a", "agent-a", "ws-a", task.StatusInbox, false)
		tool := NewTaskUpdateTool(store)
		res := t8BudgetExecute(t, tool, map[string]any{"task_id": tk.ID, "criteria": []any{
			map[string]any{"kind": "prose", "text": "the work is verified", "judgment": "vibes"},
		}})
		require.True(t, res.IsError, "judgment \"vibes\" is outside the contract enum — want a refusal, got success: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, "vibes", "the clear refusal names the offending value")
		assert.NotContains(t, res.ForLLM, "unexpected property",
			"the refusal must explain the judgment, not misreport it as an unknown property (the seen P4 alert)")
	})
}

// TestTaskCreate_CriterionWithoutJudgment_StillAccepted is the control: the
// contract keeps judgment OPTIONAL at authoring time — a criterion omitting
// it stays accepted, and the store backfills prose's default boolean. A fix
// that makes judgment REQUIRED would break this.
func TestTaskCreate_CriterionWithoutJudgment_StillAccepted(t *testing.T) {
	f := newT8CreateFixture(t)
	args := judgmentCreateArgs("")
	require.NoError(t, validateToolArgs(f.tool.Parameters(), args),
		"judgment is optional in the contract — a criterion without it must pass the schema")
	res := f.tool.Execute(WithWorkspaceID(WithAgentID(context.Background(), "jim"), "ws-1"), args)
	require.False(t, res.IsError, "create_task refused: %s", res.ForLLM)
	var out struct {
		TaskID string `json:"task_id"`
	}
	require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &out))
	got, err := f.store.Get(out.TaskID)
	require.NoError(t, err)
	require.Len(t, got.Criteria, 1)
	assert.Equal(t, task.JudgmentBoolean, got.Criteria[0].Judgment,
		"prose without an explicit judgment backfills boolean (InferJudgment's prose default)")
}

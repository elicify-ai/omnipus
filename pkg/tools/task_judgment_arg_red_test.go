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

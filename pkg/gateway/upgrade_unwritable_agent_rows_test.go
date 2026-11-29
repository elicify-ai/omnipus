//go:build goolm && stdjson

package gateway

// Test 70, rows of Dataset D13 where an AGENT RECORD cannot be converted or
// written (Skills & Tools #1963, spec rev 13b, C-19 "A file that cannot be
// written"; D13 rows 9 and 11).
//
// Row 9: Jim's old record holds Skill: deny (granted deep-research) and cannot
// be written: his record stays byte-identical, every other file is new, his
// deep-research is Deny in the converted view (the agent tab shows the
// override), the Error names Jim's file at each start; after the repair his
// record holds deep-research: deny and no Skill, and the folder is clean.
//
// Row 11: Ray's record is malformed: (a) invalid JSON, (b) valid JSON with
// tools.builtin.policies an array, (c) valid with an unknown unrelated field.
// (a) and (b): Ray's file is byte-identical, not partly converted, Ray cannot
// run, Warn naming Ray's file at each start; a person replaces it with a valid
// old record (Skill: allow) and it becomes new with no Skill. (c): converted,
// the unknown field kept.
//
// Row 11 (a) has two fixtures because the spec does not say what is left of the
// record: (a) cut before the old value, (a2) cut after it. Row 11 (c) is
// observed twice: after step A alone, and after the whole start (the row's own
// observation point), so a loss by another writer of the start is told apart
// from a loss by the conversion.
//
// "Cannot be written" is the spec's definition: the atomic write fails,
// injected with fileutil.SetWriteFaultForTest (watchFileWrites counts the
// attempts, so a start that never tried cannot pass).

import (
	"fmt"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uwRowAgentRecordCannotBeWritten is D13 row 9: two faulted starts, then the
// repaired start.
func uwRowAgentRecordCannotBeWritten(t *testing.T) {
	h := upgradefix.SeedS110(t)
	h.Write(t, upgradefix.JimRel, uwOldJimDeny)
	jimBefore := string(h.Read(t, upgradefix.JimRel))
	require.Equal(t, []string{"tools.builtin.policies.Skill"}, upgradefix.OldRecordValues(h.JSON(t, upgradefix.JimRel)),
		"fixture: Jim's record is in the old shape")

	attempts, disarm := watchFileWrites(t, "jim.json", true)
	for start := 1; start <= 2; start++ {
		why := fmt.Sprintf("faulted start %d", start)
		fired := attempts.Load()
		st := uwBoot(t, h.Dir)
		require.Greater(t, attempts.Load(), fired, "instrument (%s): the write of Jim's record was attempted and the fault fired", why)
		assert.Equal(t, jimBefore, string(h.Read(t, upgradefix.JimRel)), "%s: D13 row 9, Jim's record is byte-identical to before", why)
		uwRequireNewShape(t, h, why+": every other file is new", upgradefix.MiaRel, upgradefix.RayRel)
		assert.Equal(t, map[string]string{"deep-research": "deny"}, uwAgentOverrides(t, st.api, "jim"),
			"%s: D13 row 9, the agent tab shows Jim's deep-research Deny (converted view of his old Skill: deny)", why)
		uwRequireS110Globals(t, uwPermissions(t, st.api), why)
		uwRequireLine(t, "error", st.diag(t).errs, why+": D13 row 9 diagnostic, an Error naming Jim's file", "jim.json")
		st.stop()
	}

	disarm()
	st := uwBoot(t, h.Dir)
	defer st.stop()
	jim := h.JSON(t, upgradefix.JimRel)
	assert.Equal(t, map[string]string{"deep-research": "deny"}, uwStoredOverrides(jim),
		"D13 row 9 after the repair: Jim's record holds deep-research: deny")
	assert.False(t, uwHasSkillTool(jim), "D13 row 9 after the repair: Jim's record holds no Skill value")
	assert.Equal(t, map[string]string{"plan": "ask", nsProjectKey: "ask"}, uwStoredOverrides(h.JSON(t, upgradefix.MiaRel)),
		"S-110 end state: Mia's overrides plan and project:w1/notes are Ask")
	assert.Empty(t, uwCleanEndStateProblems(t, h.Dir), "D13 row 9 after the repair: clean end state")
	assert.False(t, uwHasLine(st.diag(t).errs, "jim.json"), "control: the repaired start logs no Error naming Jim's file, so the reader can tell a faulted start from a repaired one")
}

// uwRayVariant is one malformed state of Ray's record (D13 row 11).
type uwRayVariant struct {
	name   string
	record string
	closed bool // (a), (b): the file stays old and Ray cannot run
}

// Ray's malformed records of D13 row 11. The spec fixes only the kind of defect.
const (
	uwRayInvalidJSON         = `{"id":"ray","name":"Ray","skills":[],`
	uwRayInvalidJSONAfterOld = `{"id":"ray","name":"Ray","skills":[],"tools":{"builtin":{"policies":{"Skill":"allow","edit_skill":"den`
	uwRayPoliciesArray       = `{"id":"ray","name":"Ray","skills":[],"tools":{"builtin":{"policies":["Skill","allow"]}}}`
	uwRayUnknownField        = `{"id":"ray","name":"Ray","skills":[],"unrelated_note":{"keep":"me"},"tools":{"builtin":{"policies":{"Skill":"allow","edit_skill":"deny"}}}}`
)

var uwRayVariants = []uwRayVariant{
	{"D13 row 11a Ray's record is invalid JSON", uwRayInvalidJSON, true},
	{"D13 row 11a2 Ray's record is invalid JSON cut after the old value", uwRayInvalidJSONAfterOld, true},
	{"D13 row 11b Ray's tools.builtin.policies is an array", uwRayPoliciesArray, true},
	{"D13 row 11c Ray's record holds an unknown unrelated field", uwRayUnknownField, false},
}

// uwRowRayMalformed is D13 row 11 for one variant.
func uwRowRayMalformed(t *testing.T, v uwRayVariant) {
	h := upgradefix.SeedS110(t)
	h.Write(t, upgradefix.RayRel, v.record)
	rayBefore := string(h.Read(t, upgradefix.RayRel))
	if !v.closed {
		uwRowRayUnknownField(t, h)
		return
	}
	for start := 1; start <= 2; start++ {
		why := fmt.Sprintf("start %d", start)
		st := uwBoot(t, h.Dir)
		assert.Equal(t, rayBefore, string(h.Read(t, upgradefix.RayRel)), "%s: D13 row 11, Ray's file is byte-identical, not partly converted", why)
		uwRequireNewShape(t, h, why+": every other file is new", upgradefix.MiaRel, upgradefix.JimRel)
		_, registered := st.rc.agentLoop.GetRegistry().GetAgent("ray")
		assert.False(t, registered, "%s: D13 row 11, Ray cannot run (fails closed, as today)", why)
		uwRequireS110Globals(t, uwPermissions(t, st.api), why)
		uwRequireLine(t, "warn", st.diag(t).warns, why+": D13 row 11 diagnostic, a Warn naming Ray's file", "ray.json")
		st.stop()
	}

	h.Write(t, upgradefix.RayRel, upgradefix.OldRay) // a person replaces it with a valid old record, Skill: allow
	st := uwBoot(t, h.Dir)
	defer st.stop()
	assert.False(t, uwHasSkillTool(h.JSON(t, upgradefix.RayRel)), "D13 row 11 after the repair: Ray's record is new, no Skill")
	_, registered := st.rc.agentLoop.GetRegistry().GetAgent("ray")
	assert.True(t, registered, "D13 row 11 after the repair: Ray runs")
	assert.Empty(t, uwCleanEndStateProblems(t, h.Dir), "D13 row 11 after the repair: clean end state")
}

// uwRowRayUnknownFieldStepA is row 11 (c) observed after step A alone, with no
// start around it: the conversion writes the record once, drops the old value
// and keeps the unknown field.
func uwRowRayUnknownFieldStepA(t *testing.T) {
	h := upgradefix.SeedS110(t)
	h.Write(t, upgradefix.RayRel, uwRayUnknownField)
	t.Setenv(config.EnvHome, h.Dir)
	converted, err := upgradefix.ConvertAgentRecords(t)(h.Dir, agentstore.New(h.Dir))
	require.NoError(t, err, "step A on a writable folder")
	assert.Contains(t, converted, "ray", "step A names Ray's record among the records it wrote")
	ray := h.JSON(t, upgradefix.RayRel)
	assert.False(t, uwHasSkillTool(ray), "D13 row 11c after step A: Ray's record is converted, no Skill")
	assert.Equal(t, map[string]any{"keep": "me"}, ray["unrelated_note"], "D13 row 11c after step A: the unknown unrelated field is kept")
}

// uwRowRayUnknownField is row 11 (c) after the whole start: the record
// converts and the unknown field stays.
func uwRowRayUnknownField(t *testing.T, h *upgradefix.Home) {
	st := uwBoot(t, h.Dir)
	defer st.stop()
	ray := h.JSON(t, upgradefix.RayRel)
	assert.False(t, uwHasSkillTool(ray), "D13 row 11c: Ray's record is converted, no Skill")
	assert.Equal(t, map[string]any{"keep": "me"}, ray["unrelated_note"], "D13 row 11c after the whole start: the unknown unrelated field is kept")
	_, registered := st.rc.agentLoop.GetRegistry().GetAgent("ray")
	assert.True(t, registered, "D13 row 11c: Ray runs")
	assert.False(t, uwHasLine(st.diag(t).warns, "ray.json"), "D13 row 11c: nothing is logged about Ray's file")
	assert.Empty(t, uwCleanEndStateProblems(t, h.Dir), "D13 row 11c: clean end state at the first start")
}

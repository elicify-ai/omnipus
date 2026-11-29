//go:build goolm && stdjson

package gateway

// Test 70, Dataset D13 row 10 (Skills & Tools #1963, spec rev 13b, C-19 "A file
// that cannot be written"): config.json is old and cannot be written; the
// agent records are old.
//
//	<stored>      config.json byte-identical to before; agent records new
//	<effective>   converted view: skills Deny, the Skill tool Allow, levels per
//	              D7, trust Ask; GET /security/permissions shows exactly these; a
//	              PATCH answers 500 "Not saved: the settings file could not be
//	              written." and the next GET still shows the converted view
//	<diagnostic>  Error naming config.json at each start
//	<repair>      remove the write fault
//	<after_repair> config.json new; clean end state
//	Notes         "no screen claims a value that was not stored"
//
// This row runs the whole real start (nsBoot), so it is the gateway-level
// reproduction of the defect BE-21-1 team-lead queued: while config.json
// cannot be written, config.LoadConfig runs a second pass over the still-old
// file (the SearXNG scrub) that retries the failed write and aborts the load.
// The load-level reproduction is TestBootSkillHeal_WaitsForTheUpgrade. Every
// assertion after the start of this row is UNVERIFIED until that defect is
// fixed: none of it has run against production.

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const uwNotSavedConfig = "Not saved: the settings file could not be written."

func uwRowConfigCannotBeWritten(t *testing.T) {
	h := upgradefix.SeedS110(t)
	before := string(h.Read(t, upgradefix.ConfigRel))
	require.NotEmpty(t, upgradefix.OldConfigValues(h.JSON(t, upgradefix.ConfigRel)), "fixture: config.json is in the old shape")

	attempts, disarm := watchFileWrites(t, "config.json", true)
	for start := 1; start <= 2; start++ {
		why := fmt.Sprintf("faulted start %d", start)
		fired := attempts.Load()
		st := uwBoot(t, h.Dir) // BE-21-1: today the load aborts here
		require.Greater(t, attempts.Load(), fired, "instrument (%s): the write of config.json was attempted and the fault fired", why)
		assert.Equal(t, before, string(h.Read(t, upgradefix.ConfigRel)), "%s: D13 row 10, config.json is byte-identical to before", why)
		for _, rel := range upgradefix.AgentRels {
			assert.False(t, uwHasSkillTool(h.JSON(t, rel)), "%s: D13 row 10, %s is new", why, rel)
		}
		uwRequireS110Globals(t, uwPermissions(t, st.api), why+": the converted view")
		uwRequireLine(t, "error", st.diag(t).errs, why+": D13 row 10 diagnostic, an Error naming config.json", "config.json")
		uwRowConfigPatchRefused(t, h, st, before, why)
		st.stop()
	}

	disarm()
	st := uwBoot(t, h.Dir)
	defer st.stop()
	assert.Empty(t, upgradefix.OldConfigValues(h.JSON(t, upgradefix.ConfigRel)), "D13 row 10 after the repair: config.json is new")
	assert.Empty(t, uwCleanEndStateProblems(t, h.Dir), "D13 row 10 after the repair: clean end state")
	uwRequireS110Globals(t, uwPermissions(t, st.api), "after the repair")
	assert.False(t, uwHasLine(st.diag(t).errs, "config.json"), "control: the repaired start logs no Error naming config.json")
}

// uwRowConfigPatchRefused is the PATCH half of row 10: it answers 500 with the
// fixed sentence, stores nothing, and the next GET still shows the converted
// view (the page does not claim a value that was not stored).
func uwRowConfigPatchRefused(t *testing.T, h *upgradefix.Home, st *uwStart, before, why string) {
	t.Helper()
	w := nsPatch(st.api, `{"skill_trust":"deny"}`)
	assert.Equal(t, http.StatusInternalServerError, w.Code, "%s: D13 row 10, the PATCH answers 500; body %s", why, w.Body.String())
	assert.Contains(t, w.Body.String(), uwNotSavedConfig, "%s: D13 row 10, the PATCH says it could not write the file", why)
	assert.Equal(t, before, string(h.Read(t, upgradefix.ConfigRel)), "%s: a refused PATCH stores nothing", why)
	perms := uwPermissions(t, st.api)
	assert.Equal(t, "ask", string(perms.SkillTrust), "%s: D13 row 10, the next GET still shows the converted view, never the refused value", why)
}

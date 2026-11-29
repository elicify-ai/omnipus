//go:build goolm && stdjson

package gateway

// Test 70, TestUpgrade_UnwritableFileKeepsOldLimits (Skills & Tools redesign
// #1963, final spec rev 13b, test table row 70; S-110; Dataset D13 rows 9, 10,
// 11, 14, 15, 16, 19, 20, 21, 22; C-19 "A file that cannot be written" and "A
// file whose skill list is incomplete"; NM-02, NM-04, R2-02, W-02, W5-01, N5-01).
//
// A thin dispatcher: each row is a function of its own file
// (upgrade_unwritable_*_test.go), every row is a real start of a data folder
// written by hand from the dataset, observed through the stored bytes, GET
// /security/permissions, the agent tab, a real Skill call and the Error or Warn
// of each start. Never one test per file of the package: the subtests carry the
// dataset row in their names so one run can select one row.

import (
	"testing"

	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

func TestUpgrade_UnwritableFileKeepsOldLimits(t *testing.T) {
	nsGuardProcess(t)
	upgradefix.RequireStartSeams(t)

	t.Run("D13 row 9 an agent record cannot be written", uwRowAgentRecordCannotBeWritten)
	t.Run("D13 row 10 config.json cannot be written", uwRowConfigCannotBeWritten)
	for _, variant := range uwRayVariants {
		t.Run(variant.name, func(t *testing.T) { uwRowRayMalformed(t, variant) })
	}
	t.Run("D13 row 11c Ray's record holds an unknown unrelated field, step A keeps it", uwRowRayUnknownFieldStepA)

	// Instrument check of the real-turn observations (slice B2): the harness must
	// see Ask and Allow when nothing is deferred, or a red below could be its own.
	t.Run("D13 row 19 control, no cause: the harness sees Ask and Allow", uwRowTurnControlAllow)
	t.Run("D13 row 14 control, no cause: the harness sees Deny", uwRowTurnControlDeny)

	// Rows whose conversion is deferred because a skill list is incomplete (C-19).
	t.Run("D13 row 14 W1's mount folder is unavailable", func(t *testing.T) {
		uwRunDeferredRow(t, uwScenarioDenyMaster("D13 row 14", uwCauseMountFolder))
	})
	t.Run("D13 row 15 W1's mount record cannot be read", func(t *testing.T) {
		uwRunDeferredRow(t, uwScenarioDenyMaster("D13 row 15", uwCauseMountRecord))
	})
	t.Run("D13 row 16 the skills folder cannot be listed", func(t *testing.T) {
		uwRunDeferredRow(t, uwScenarioDenyMaster("D13 row 16", uwCauseSkillsFolder))
	})
	t.Run("D13 row 19 old global Skill allow, the cause of row 14", func(t *testing.T) {
		uwRunDeferredRow(t, uwScenarioAllowMaster(t, "D13 row 19", uwCauseMountFolder))
	})
	t.Run("D13 row 19 old global Skill allow, the cause of row 15", func(t *testing.T) {
		uwRunDeferredRow(t, uwScenarioAllowMaster(t, "D13 row 19", uwCauseMountRecord))
	})
	t.Run("D13 row 19 old global Skill allow, the cause of row 16", func(t *testing.T) {
		uwRunDeferredRow(t, uwScenarioAllowMaster(t, "D13 row 19", uwCauseSkillsFolder))
	})
	t.Run("D13 row 20 row 19 with the cause of row 14, four starts", uwRowRestartBeforeAndAfterRecovery)
	t.Run("D13 row 21 a kept master beside explicit per-skill values (W-02)", func(t *testing.T) {
		uwRunDeferredRow(t, uwScenarioKeptBesideExplicit(t))
	})

	// An ordinary save that would remove the last old value of a deferred file is
	// refused (C-19, Q-UPG1; D13 row 22; W5-01; N5-01), one subtest per writer.
	t.Run("D13 row 22 PATCH security permissions, trust warn_unverified to allow", uwRowRefusedTrustPatch)
	t.Run("D13 row 22 DELETE mcp-servers, the last deferred server", uwRowRefusedMCPDelete)
	t.Run("D13 row 22 PATCH mcp-servers, the last deferred server", uwRowRefusedMCPPatch)
	t.Run("D13 row 22 system agent remove_mcp_server, the last deferred server", uwRowRefusedRemoveTool)
	t.Run("D13 row 22 system agent add_mcp_server updates the last deferred server", uwRowAddToolKeepsDeferred)
	t.Run("D13 row 22 W5-01 a secret change on the last deferred server writes nothing", uwRowRefusedWritesNoSecretFirst)
	t.Run("D13 row 22 N5-01 the list of workspaces cannot be read", uwRowRefusedListUnreadable)

	// The other load-time repairs under row 10's write fault (slice D), each with
	// an unfaulted control, and the two writer sub-rows of row 70.
	for _, repair := range uwRepairs() {
		t.Run("D13 row 10 control, no fault: "+repair.name+" lands in the one start", uwRowRepairControl(repair))
		t.Run("D13 row 10 with "+repair.name+" pending", uwRowRepairFaulted(repair))
	}
	t.Run("D13 row 22 any other writer through UpdateConfigFile", uwRowOtherWriterProbe)
	t.Run("D13 row 22 command-line writer", uwRowCommandLineWriter)
	t.Run("D13 row 22 load-time repair of another feature", uwRowLoadRepairOfAnotherFeature)
}

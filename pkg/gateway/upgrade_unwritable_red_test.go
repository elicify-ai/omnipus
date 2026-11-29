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
}

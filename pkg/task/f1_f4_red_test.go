package task

// f1_f4_red_test.go — #2084 F1 and F4 on the shared task package (RED tests).
// Oracle: /workspace/omnipus-coordination/task-links-2084/FIX-F1-F4-SCOPE.md.

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// F1: dod[].provenance leaves the refused list (and becomes a mapped leaf);
// criteria[].provenance stays refused; the reason text matches.
func TestF1_FieldRules_DoDProvenanceNoLongerExcluded_CriteriaStays(t *testing.T) {
	excluded := map[string]FieldExclusion{}
	for _, e := range ExcludedRows() {
		excluded[e.Path+"|"+e.Side] = e
	}
	_, dodRefused := excluded["dod[].provenance|REST"]
	assert.False(t, dodRefused, "dod[].provenance must leave the refused list (criterionRecordLeaves) — F1")
	crit, critRefused := excluded["criteria[].provenance|REST"]
	assert.True(t, critRefused, "criteria[].provenance must stay refused")
	assert.Contains(t, crit.Reason, "provenance", "the criteria reason still says the tool leaves provenance to the store")

	// The other dod record leaves stay refused, and their reason must no longer
	// claim the tool leaves provenance to the store (it takes it on dod now).
	for _, leaf := range []string{"author.id", "author.kind", "clause_count", "id", "status"} {
		e, ok := excluded["dod[]."+leaf+"|REST"]
		assert.True(t, ok, "dod[].%s stays refused", leaf)
		assert.NotContains(t, strings.ToLower(e.Reason), "provenance",
			"dod[].%s reason must not list provenance among what the tool leaves out (it now takes it)", leaf)
	}
}

func TestF1_FieldRules_DoDProvenanceMappedOnCreateAndUpdate_CriteriaNot(t *testing.T) {
	has := func(path, tool string) bool {
		for _, m := range MappingRows() {
			if m.RESTPath == path && m.Tool == tool && m.ToolPath == path {
				return true
			}
		}
		return false
	}
	assert.True(t, has("dod[].provenance", "create_task"), "create_task takes dod[].provenance — mapping row needed")
	assert.True(t, has("dod[].provenance", "update_task"), "update_task takes dod[].provenance — mapping row needed")
	assert.False(t, has("criteria[].provenance", "create_task"), "criteria[].provenance is not taken by create_task")
	assert.False(t, has("criteria[].provenance", "update_task"), "criteria[].provenance is not taken by update_task")
}

// F4: the missing-dtstart refusal says what to add.
func TestF4_ValidateTrigger_RecurringWithoutDtstart_GuidanceMessage(t *testing.T) {
	rule := "FREQ=WEEKLY;BYDAY=MO"
	tz := "Europe/Berlin"
	tr := &Trigger{Type: TriggerRecurring, Config: TriggerConfig{Rrule: &rule, Tz: &tz}}
	err := ValidateTrigger(tr)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrValidation))
	msg := err.Error()
	assert.Contains(t, msg, "config.dtstart_ms", "(a) names the field")
	assert.Contains(t, msg, "first occurrence", "(b) what the value is")
	assert.Contains(t, msg, "Unix time in milliseconds", "(b) the unit")
	assert.Contains(t, msg, "13 digits", "(b) the length")
	assert.Regexp(t, regexp.MustCompile(`(^|\D)\d{13}(\D|$)`), msg, "(c) a worked example of exactly 13 digits")

	// No automatic default: the trigger is left as sent.
	assert.Nil(t, tr.Config.DtstartMs, "validation must not fill in a default start time")
	require.Error(t, ValidateTrigger(tr), "and the same call is still refused")
}

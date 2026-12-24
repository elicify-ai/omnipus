package tools

// task_dtstart_message_red_test.go — #2084 F4 (RED tests, written before the fix).
//
// Today a recurring trigger without config.dtstart_ms is refused with
// "trigger config.rrule requires config.dtstart_ms" (pkg/task/store.go::validateRRULE);
// a model sent a weekly rule without it 8 times. Oracle:
// /workspace/omnipus-coordination/task-links-2084/FIX-F1-F4-SCOPE.md (F4):
// the refusal says what to add (first occurrence as Unix time in milliseconds,
// 13 digits, with a worked example) and there is NO automatic default start time.
// The message is built in the shared store check, so create_task shows it too.

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var thirteenDigits = regexp.MustCompile(`(^|\D)\d{13}(\D|$)`)

func TestF4_CreateTask_RecurringWithoutDtstart_RefusedWithPlainGuidance(t *testing.T) {
	f := newT8CreateFixture(t)
	res := f.create(map[string]any{
		"trigger": triggerArg("recurring", map[string]any{"rrule": "FREQ=WEEKLY;BYDAY=MO", "tz": "Europe/Berlin"}),
	})
	require.True(t, res.IsError, "a recurring trigger with no dtstart_ms must be refused (no automatic default), got: %s", res.ForLLM)
	msg := res.ForLLM
	assert.Contains(t, msg, "config.dtstart_ms", "(a) names the field to add")
	assert.Contains(t, msg, "first occurrence", "(b) says what the value is")
	assert.Contains(t, msg, "Unix time in milliseconds", "(b) names the unit")
	assert.Contains(t, msg, "13 digits", "(b) says it has 13 digits")
	assert.Regexp(t, thirteenDigits, msg, "(c) contains a worked example number of exactly 13 digits")

	// No automatic default: nothing stored, so no task and no schedule exist.
	assert.Zero(t, f.count(), "a refused call creates nothing")
}

func TestF4_UpdateTask_RecurringWithoutDtstart_RefusedWithPlainGuidance(t *testing.T) {
	store, _ := parityStorePair(t)
	tk := parityTask(t, store, "agent-a", "agent-a", "ws-a", "inbox", false)
	res := NewTaskUpdateTool(store).Execute(parityCtx("agent-a"), map[string]any{
		"task_id": tk.ID,
		"trigger": triggerArg("recurring", map[string]any{"rrule": "FREQ=WEEKLY;BYDAY=MO", "tz": "Europe/Berlin"}),
	})
	require.True(t, res.IsError, "update_task must refuse too, got: %s", res.ForLLM)
	assert.Contains(t, res.ForLLM, "config.dtstart_ms")
	assert.Contains(t, res.ForLLM, "Unix time in milliseconds")
	assert.Contains(t, res.ForLLM, "13 digits")
	assert.Regexp(t, thirteenDigits, res.ForLLM)

	got, err := store.Get(tk.ID)
	require.NoError(t, err)
	assert.Nil(t, got.Trigger, "no trigger and no default start time were stored")
}

// A valid dtstart_ms is unchanged: still accepted and stored as sent.
func TestF4_CreateTask_RecurringWithDtstart_StillAccepted(t *testing.T) {
	f := newT8CreateFixture(t)
	res := f.create(map[string]any{
		"trigger": triggerArg("recurring", map[string]any{
			"rrule": "FREQ=WEEKLY;BYDAY=MO", "tz": "Europe/Berlin", "dtstart_ms": 1794816000000,
		}),
	})
	require.False(t, res.IsError, "a valid dtstart_ms is unchanged: %s", res.ForLLM)
	assert.Equal(t, 1, f.count())
}

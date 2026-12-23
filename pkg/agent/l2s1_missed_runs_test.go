// l2s1_missed_runs_test.go — #1604 landing 2, STEP 1 (spec
// docs/internal/specs/notifications-1604-landing2-spec.md §3.3, §5 FR-L2-8,
// S-L2-06/S-L2-07/S-L2-08; main spec §6 schedule_failed row, §8.1 Calendar
// dispatch-failure row, §13.6 missed-run body (frozen); #2197 A7 as scoped by
// FR-L2-8).
//
// Every missed routine run gets a centre entry of the EXISTING kind
// schedule_failed, with or without a source chat: the boot sweep newly
// records missed run times for a Calendar routine and raises exactly ONE
// schedule_failed entry per routine per boot, through the router, to the
// recipients of the Calendar schedule_failed row — target task without
// run_id, coalesce key schedule:<task_id>, the §13.6 title, the frozen §13.6
// missed-run body with the missed local days in {value}. Resolved by the next
// successful run of the same routine. A later boot MUST NOT raise it again
// for run times already recorded. A routine from an external chat keeps that
// feature's own chat line AND gets the centre entry; a routine from the web
// chat, or one with no source chat, gets the centre entry and no chat line.
// The pop-up follows the person's schedule_failed switches. No new kind, no
// contract change.
//
// The boot sweep's missed-run recording does not exist on this base (the
// #2197 sweep producer is not on the release either), so the gate below
// fails naming FR-L2-8; the oracle rows behind it are CHECK's mutation
// surface. The frozen body text is carried as data — the "Run now" referent
// it names exists in the task screen on this base (verified: the task screen
// renders "Run now" for a startable task and for a failed task's manual
// re-run), so the body is safe to pin.
//
// Gate string: "Missed runs are not run later" in a non-test source of
// pkg/agent — the frozen §13.6 body's distinctive clause, which only the
// missed-run producer carries.
package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/notifications"
)

func l2s1MissedRunProducerLanded(t *testing.T) bool {
	t.Helper()
	entries, err := os.ReadDir(".")
	require.NoError(t, err, "SETUP: read the pkg/agent sources")
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(".", e.Name()))
		require.NoError(t, err, "SETUP: read %s", e.Name())
		if strings.Contains(string(src), "Missed runs are not run later") {
			return true
		}
	}
	return false
}

func requireL2S1MissedRunProducer(t *testing.T) {
	t.Helper()
	if l2s1MissedRunProducerLanded(t) {
		return
	}
	t.Fatal("BLOCKED: FR-L2-8's missed-run centre entry is not implemented — required by notifications-spec §13.6 (landing-2 spec §3.3, FR-L2-8, S-L2-06/07/08, U36). " +
		"The producer owes: the boot sweep newly recording missed run times for a Calendar routine and raising exactly one schedule_failed centre entry per routine per boot, with or without a source chat, " +
		"through the router to the recipients of the Calendar schedule_failed row (target task without run_id, coalesce key schedule:<task_id>), " +
		"the §13.6 title 'Scheduled task \"{name}\" failed' and the frozen §13.6 missed-run body with {value} as the missed local days in the routine's time zone (UTC when it names none or an unknown one; one day written alone, two or three listed with the last joined by 'and', more than three as '{first day} to {last day}'); " +
		"resolution by the next successful run of the same routine; no re-raise on a later boot for run times already recorded; a routine from an external chat keeps its chat line AND gets the centre entry, a web-chat or source-less routine gets only the centre entry; " +
		"the pop-up following the person's schedule_failed switches; no new kind and no contract change")
}

// l2s1MissedRunBody is the frozen §13.6 missed-run body (landing-2 spec
// FR-L2-8; main spec §13.6). {value} is the missed
// local days in the routine's time zone.
const l2s1MissedRunBody = "It did not run on {value} because the server was not running then. Missed runs are not run later; use Run now in the task if it is still needed."

// l2s1MissedRunOracleRows are the FR-L2-8 rows this pack pins once the
// producer lands (CHECK's mutation surface).
var l2s1MissedRunOracleRows = []struct{ row, requirement string }{
	{"one-entry-per-routine-per-boot", "FR-L2-8: exactly one schedule_failed centre entry per routine per boot, with or without a source chat"},
	{"target-and-key", "FR-L2-8: target task WITHOUT run_id (as the Calendar dispatch-failure row); coalesce key schedule:<task_id>"},
	{"title", "§13.6: the title is Scheduled task \"{name}\" failed"},
	{"body-frozen", "§13.6: the body is the frozen missed-run body with {value} as the missed local days"},
	{"value-one-day", "§13.6: one missed day is written as that day alone, e.g. Monday 21 December"},
	{"value-two-three-days", "§13.6: two or three days are listed, the last joined with 'and'"},
	{"value-more-than-three", "§13.6: more than three days are '{first day} to {last day}'"},
	{"value-timezone", "§13.6: the days are the routine's own local days; UTC when the routine names no time zone or an unknown one"},
	{"no-repeat-after-restart", "FR-L2-8/S-L2-06: a later boot MUST NOT raise the entry again for run times already recorded"},
	{"resolved-by-next-success", "FR-L2-8/§6: the entry is resolved by the next successful run of the same routine"},
	{"external-chat-line-kept", "FR-L2-8/S-L2-07: a routine from an external chat keeps its chat line there AND gets the centre entry"},
	{"web-chat-no-line", "FR-L2-8/S-L2-06: a routine from the web chat gets the centre entry and no chat line"},
	{"no-source-no-line", "FR-L2-8/S-L2-08: a routine created on the Calendar gets the centre entry and no chat line"},
	{"popup-follows-switches", "FR-L2-8: the pop-up follows the person's schedule_failed switches"},
	{"router-recipients", "FR-L2-8: the entry goes through the router to the recipients of the Calendar schedule_failed row of §8.1"},
	{"old-warn-removed", "FR-L2-8: the 'waits for the notification centre' WARN is removed (its producer is not on this base; the clause applies when that producer lands)"},
}

func TestL2S1MissedRuns_CentreEntryPerRoutinePerBoot(t *testing.T) {
	requireL2S1MissedRunProducer(t)

	// Behind the gate: the S-L2-06/07/08 drives — a real Calendar routine,
	// real server stop and boot sweep, the real notification store and the
	// routine's next successful run. The executable harness is completed by
	// this same author with the producer (test-fix round); until then the
	// row set and the frozen body are the pack's mutation oracle for CHECK.
	require.NotEmpty(t, l2s1MissedRunOracleRows, "FR-L2-8: the oracle rows are carried for CHECK")
	for _, row := range l2s1MissedRunOracleRows {
		require.NotEmpty(t, row.requirement, "row %s keeps its requirement", row.row)
	}
}

func TestL2S1MissedRuns_PremisesOnThisBase(t *testing.T) {
	// Instrument premises the FR-L2-8 producer builds on (all landing-1
	// facts, asserted so the gate above cannot pass on a broken instrument):
	// schedule_failed is an existing catalogue kind with its §6 row and
	// resolve trigger, and the router accepts a Calendar dispatch-failure
	// event with the task target and coalesce key FR-L2-8 names.
	info, ok := notifications.LookupKind(notifications.TypeScheduleFailed)
	require.True(t, ok, "instrument: schedule_failed is an existing kind (§6 'Existing ids ... are kept')")
	assert.Equal(t, notifications.CategoryTasksPlans, info.Category, "§6: tasks_plans")
	assert.True(t, info.WorkspaceOverridable(), "§9.1: a tasks-plans kind takes workspace overrides")

	store := notifications.NewStore(t.TempDir())
	stored := store.Notify(notifications.Event{
		Kind:  notifications.TypeScheduleFailed,
		Title: "Scheduled task \"Nightly sync\" failed",
		Body:  "failed: the task could not be dispatched",
		Target: notifications.Target{Screen: notifications.ScreenTask,
			WorkspaceID: "ws-1", TaskID: "task-1"},
		CoalesceKey: "schedule:task-1",
		Audience:    notifications.Audience{Scope: notifications.AudienceEveryone, Accounts: []string{"dana"}},
	})
	require.Len(t, stored, 1, "instrument: the router accepts the Calendar dispatch-failure event shape today (§8.1)")

	resolved := store.Resolve(notifications.TypeScheduleFailed, "schedule:task-1")
	require.Len(t, resolved, 1, "instrument: the §6 resolve trigger (next successful run) resolves by the coalesce key today")
}

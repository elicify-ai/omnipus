package tools

// task_create_next_run_red_test.go — RED test for the backend half of the
// #2084 hands-on re-run fixes (team-lead brief, 5 Dec 19:45Z): "a weekly
// Monday 09:00 task created on a given day returns next_run_at_ms equal to
// the next Monday 09:00 in the task's time zone."
//
// ORACLES (never the implementation):
//  - The wire name is the brief's: `next_run_at_ms`, milliseconds since
//    1970, on the create_task result (the frontend consumes that exact key;
//    the row's card renders the occurrence it names).
//  - The VALUE is the schedule's next occurrence in the task's own zone —
//    the row's instance: a weekly Monday 09:00 task created Saturday
//    2026-12-05 (UTC) has its first occurrence Monday 2026-12-07 09:00 UTC
//    (the validator's read-back). The general rule the test pins comes from
//    RFC 5545 recurrence semantics as documented in docs/tasks.md (dtstart_ms
//    is the first occurrence; a scheduled task waits in Inbox for it): the
//    next run is the rule's next 09:00-Monday at or after creation, computed
//    in the trigger's own IANA zone — never re-read off the code.
//  - Wall-clock honesty: the store has no injected clock, so the test derives
//    the expected instant from its own reading of "now" with the same spec
//    rule (the row's Saturday-Dec-5 instantiation cannot be pinned without a
//    clock seam). One re-derivation is allowed for the millisecond window in
//    which the wall clock crosses the derived boundary between the test's
//    reading and the tool's — a timing race, not a weakened oracle.
//
// Unit under test: the real create_task against a real task.Store and real
// workspace records (the parity fixtures) — no mocks. The create is the
// row's own-workspace scheduled create: it lands in Inbox and waits for its
// first occurrence.
//
// RED on 15402c5d4: the create result carries no next_run_at_ms at all — the
// test fails naming the missing field (missing implementation, not a skip).
//
// Mutations this suite must die under (deferred to CHECK): reporting dtstart
// verbatim when it is in the past (the zone/next-occurrence arithmetic is
// wrong); computing the occurrence in UTC while the trigger names a zone;
// dropping the field from a scheduled create; CHECK mutant M1 on the final
// head (TriggerNextOccurrence anchored at epoch 0 instead of now — hidden by
// a future dtstart, killed by the past-dtstart case below).

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nextWeeklyMonday0900 returns the rule's next 09:00-Monday at or after the
// given instant, in loc — the RFC 5545 reading of
// FREQ=WEEKLY;BYDAY=MO with a 09:00-in-zone time of day.
func nextWeeklyMonday0900(after time.Time, loc *time.Location) time.Time {
	local := after.In(loc)
	candidate := time.Date(local.Year(), local.Month(), local.Day(), 9, 0, 0, 0, loc)
	if shift := (int(time.Monday) - int(candidate.Weekday()) + 7) % 7; shift != 0 {
		candidate = candidate.AddDate(0, 0, shift)
	} else if !candidate.After(after) {
		candidate = candidate.AddDate(0, 0, 7)
	}
	return candidate
}

func TestCreateTask_ScheduledCreate_ReportsNextRunAtMs(t *testing.T) {
	home := t.TempDir()
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "ws-a", Name: "A", Status: "active", CoreTeam: []string{"agent-a"},
	}))
	store, _ := parityStorePair(t)
	tool := parityCreateTool(store)
	tool.SetHome(home)

	for _, tc := range []struct {
		name string
		tz   string
		loc  *time.Location
	}{
		// UTC — the row's zone (the Mac card read "(UTC time)").
		{"UTC", "UTC", time.UTC},
		// Asia/Jakarta, the hands-on browser zone (+07:00, no DST): 09:00 in
		// the task's zone is 02:00 UTC, and a Monday there can differ from a
		// UTC Monday near midnight.
		{"Asia/Jakarta", "Asia/Jakarta", time.FixedZone("WIB", 7*60*60)},
	} {
		t.Run(tc.tz, func(t *testing.T) {
			before := time.Now()
			args := map[string]any{
				"title":    "TL-02 weekly",
				"prompt":   "write the weekly report",
				"agent_id": "agent-a",
				"criteria": validCriteriaArg(),
				"dod":      validDoDArg(),
				"trigger": triggerArg("recurring", map[string]any{
					"rrule":      "FREQ=WEEKLY;BYDAY=MO",
					"dtstart_ms": nextWeeklyMonday0900(before, tc.loc).UnixMilli(),
					"tz":         tc.tz,
				}),
			}
			res := tool.Execute(parityCtx("agent-a"), args)
			require.False(t, res.IsError, "the row's scheduled own-workspace create succeeds: %s", res.ForLLM)

			var out struct {
				TaskID      string `json:"task_id"`
				NextRunAtMs *int64 `json:"next_run_at_ms"`
			}
			require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &out), "create result: %s", res.ForLLM)

			// The field exists (the brief's wire name) — missing is the RED
			// reason at 15402c5d4.
			require.NotNil(t, out.NextRunAtMs,
				"the create result must carry next_run_at_ms (the brief; the card's \"Open calendar\" link is built from it) — missing at this head: %s", res.ForLLM)

			// Its value is the rule's next occurrence in the task's zone. The
			// expected value derives from the spec rule over the clock the
			// tool saw (between `before` and now); one re-derivation absorbs
			// the wall-clock boundary race documented in the header.
			want := nextWeeklyMonday0900(before, tc.loc)
			got := time.UnixMilli(*out.NextRunAtMs)
			if !got.Equal(want) {
				want = nextWeeklyMonday0900(time.Now(), tc.loc)
			}
			assert.True(t, got.Equal(want),
				"next_run_at_ms must be the schedule's next Monday 09:00 in the task's zone (%s): got %s, want %s (result %s)",
				tc.tz, got, want, res.ForLLM)
		})
	}

	// Past-dtstart case (CHECK mutant M1 kill; lead brief 5 Dec 23:45Z): the
	// schedule STARTED two Mondays ago — dtstart_ms is in the PAST, on a
	// Monday 09:00 in the task's zone. RFC 5545 FREQ=WEEKLY;BYDAY=MO with a
	// past DTSTART: occurrences fall on every Monday at DTSTART's local time,
	// so the NEXT one after the create instant is the coming Monday 09:00 in
	// that zone. That expected instant is derived from the rule over the
	// clock the tool saw — echoing the past dtstart, taking "next after
	// dtstart", or anchoring the computation at epoch 0 (M1) cannot produce
	// it. Every existing case above keeps a FUTURE dtstart, which is exactly
	// why M1 survived them.
	t.Run("Asia/Jakarta past dtstart", func(t *testing.T) {
		loc := time.FixedZone("WIB", 7*60*60)
		before := time.Now()
		dtstart := nextWeeklyMonday0900(before, loc).AddDate(0, 0, -14) // two Mondays ago, 09:00 WIB
		require.True(t, dtstart.Before(before),
			"the case needs a dtstart in the past: dtstart %s vs now %s", dtstart, before)
		args := map[string]any{
			"title":    "TL-02 weekly",
			"prompt":   "write the weekly report",
			"agent_id": "agent-a",
			"criteria": validCriteriaArg(),
			"dod":      validDoDArg(),
			"trigger": triggerArg("recurring", map[string]any{
				"rrule":      "FREQ=WEEKLY;BYDAY=MO",
				"dtstart_ms": dtstart.UnixMilli(),
				"tz":         "Asia/Jakarta",
			}),
		}
		res := tool.Execute(parityCtx("agent-a"), args)
		require.False(t, res.IsError,
			"a scheduled create with a past dtstart succeeds and waits for its next occurrence: %s", res.ForLLM)

		var out struct {
			TaskID      string `json:"task_id"`
			NextRunAtMs *int64 `json:"next_run_at_ms"`
		}
		require.NoError(t, json.Unmarshal([]byte(res.ForLLM), &out), "create result: %s", res.ForLLM)
		require.NotNil(t, out.NextRunAtMs,
			"the create result must carry next_run_at_ms (the brief; the card's \"Open calendar\" link is built from it) — missing at this head: %s", res.ForLLM)

		// The value: the rule's coming Monday 09:00 WIB after the create
		// instant — same rule-derived expectation and one-re-derivation
		// wall-clock race window as the cases above.
		want := nextWeeklyMonday0900(before, loc)
		got := time.UnixMilli(*out.NextRunAtMs)
		if !got.Equal(want) {
			want = nextWeeklyMonday0900(time.Now(), loc)
		}
		assert.True(t, got.Equal(want),
			"next_run_at_ms must be the COMING Monday 09:00 in the task's zone — never the past dtstart, its follower, or an epoch-anchored guess (M1): got %s, want %s, dtstart %s (result %s)",
			got, want, dtstart, res.ForLLM)
	})
}

// rest_tasks_2418_calendar_red_test.go — RED tests for issue #2418 (workspace
// Calendar leaves out scheduled tasks over 200 tasks).
//
// Specification (source of every expected value here):
//   - Issue #2418 "What has to hold": every scheduled task of the workspace
//     appears, however old it is and however many other tasks there are; the
//     API either tells a caller the answer was cut, or does not cut it.
//   - Agreed behavior, 2026-12-30 (wins over the issue where they differ):
//     `GET /tasks` without `limit` cuts nothing; an explicit
//     `limit` works as today; `mapToCalendarEvents` reports dates that arrive
//     without their task; no paging and no scheduled-only filter unless 1,000
//     tasks take over 1 second.
//   - contracts/openapi.yaml::listTasks: no `limit` means no cut; an explicit
//     `limit` is capped at 1000; `offset` paginates; the handler sorts newest-first by
//     created_at (rest_tasks.go::handleTaskList).
//
// RED/GUARD matrix on release 1cc341668a:
//   - TestTaskList2418_NoLimitReturnsOlderScheduledTasksBeyond200  → RED
//   - TestTaskList2418_NoLimitReturnsOlderScheduledTasksBeyond1000 → RED
//   - TestTaskList2418_ExplicitLimitAndOffsetUnchanged             → guard (green)
//   - TestTaskList2418_WorkspaceScopedNoCrossWorkspaceTasks        → guard (green)
//
// The seeded task files are written directly to the store directory as real
// task JSON files (the same shape Store.load parses), with explicit created_at
// timestamps so newest-first ordering is deterministic and the older scheduled
// tasks are unambiguously older than every newer task.
package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// getTaskList2418 issues GET /api/v1/tasks with rawQuery through the real
// HandleTasks route and returns the recorder.
func getTaskList2418(t *testing.T, api *restAPI, rawQuery string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	path := "/api/v1/tasks"
	if rawQuery != "" {
		path += "?" + rawQuery
	}
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.URL.Path = "/api/v1/tasks"
	r.URL.RawQuery = rawQuery
	api.HandleTasks(w, r)
	return w
}

// seedTaskFile2418 writes one real task JSON file into the test store.
func seedTaskFile2418(t *testing.T, api *restAPI, tk task.Task) {
	t.Helper()
	dir := filepath.Join(api.homePath, "tasks")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	data, err := json.Marshal(tk)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, tk.ID+".json"), data, 0o600))
}

func rfc3339S2418(base time.Time, addSeconds int) string {
	return base.Add(time.Duration(addSeconds) * time.Second).Format(time.RFC3339)
}

// olderScheduledTasks2418 returns the five older scheduled tasks the spec names:
// one daily, one weekly, one monthly repeating task, one one-time task and one
// due-date task. Their created_at timestamps are strictly older than any
// "newer" plain task seeded by the tests below.
func olderScheduledTasks2418(wsID string) []task.Task {
	base := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	rrule := func(body string) *string { return &body }
	tz := "UTC"
	dtstart := int64(1789000000000) // 2026-09-09T...Z, arbitrary valid anchor
	at := int64(1790000000000)      // one-time fire instant
	common := func(id, title string, offset int) task.Task {
		return task.Task{
			ID:          id,
			Title:       title,
			Action:      task.ActionLLM,
			Status:      task.StatusNext,
			WorkspaceID: wsID,
			CreatedAt:   rfc3339S2418(base, offset),
			UpdatedAt:   rfc3339S2418(base, offset),
		}
	}
	daily := common("older-daily-2418", "Older daily repeating", 0)
	daily.Trigger = &task.Trigger{
		Type: task.TriggerRecurring,
		Config: task.TriggerConfig{
			Rrule: rrule("FREQ=DAILY"), DtstartMs: &dtstart, Tz: &tz,
		},
	}
	weekly := common("older-weekly-2418", "Older weekly repeating", 1)
	weekly.Trigger = &task.Trigger{
		Type: task.TriggerRecurring,
		Config: task.TriggerConfig{
			Rrule: rrule("FREQ=WEEKLY"), DtstartMs: &dtstart, Tz: &tz,
		},
	}
	monthly := common("older-monthly-2418", "Older monthly repeating", 2)
	monthly.Trigger = &task.Trigger{
		Type: task.TriggerRecurring,
		Config: task.TriggerConfig{
			Rrule: rrule("FREQ=MONTHLY"), DtstartMs: &dtstart, Tz: &tz,
		},
	}
	once := common("older-once-2418", "Older one-time", 3)
	once.Trigger = &task.Trigger{
		Type:   task.TriggerOnce,
		Config: task.TriggerConfig{AtMs: &at},
	}
	due := common("older-due-2418", "Older due-date", 4)
	due.Due = "2027-01-15T09:00:00Z"
	return []task.Task{daily, weekly, monthly, once, due}
}

// newerPlainTasks2418 returns count plain scheduled-less tasks newer than every
// olderScheduledTasks2418 task, with strictly increasing created_at values.
func newerPlainTasks2418(wsID string, count int) []task.Task {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	out := make([]task.Task, 0, count)
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("newer-%05d-2418", i)
		out = append(out, task.Task{
			ID:          id,
			Title:       fmt.Sprintf("Newer plain task %d", i),
			Action:      task.ActionLLM,
			Status:      task.StatusNext,
			WorkspaceID: wsID,
			CreatedAt:   rfc3339S2418(base, i),
			UpdatedAt:   rfc3339S2418(base, i),
		})
	}
	return out
}

func taskIDs2418(tasks []gen.Task) []string {
	ids := make([]string, len(tasks))
	for i, tk := range tasks {
		ids[i] = tk.Id
	}
	return ids
}

// expectedIDs2418 builds the exact newest-first order: newer tasks descending,
// then the five older scheduled tasks descending (due, once, monthly, weekly,
// daily — each seeded one second newer than the previous).
func expectedIDs2418(newerCount int) []string {
	ids := make([]string, 0, newerCount+5)
	for i := newerCount - 1; i >= 0; i-- {
		ids = append(ids, fmt.Sprintf("newer-%05d-2418", i))
	}
	ids = append(ids,
		"older-due-2418",
		"older-once-2418",
		"older-monthly-2418",
		"older-weekly-2418",
		"older-daily-2418",
	)
	return ids
}

func listTasksNoLimit2418(t *testing.T, api *restAPI, rawQuery string) []gen.Task {
	t.Helper()
	w := getTaskList2418(t, api, rawQuery)
	require.Equal(t, http.StatusOK, w.Code, "GET /api/v1/tasks?%s must return 200; body=%.500s", rawQuery, w.Body.String())
	var tasks []gen.Task
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &tasks))
	return tasks
}

// TestTaskList2418_NoLimitReturnsOlderScheduledTasksBeyond200 is RED on the
// release: handleTaskList defaults to a 200-task cut when no limit is given, so
// the five older scheduled tasks (daily, weekly, monthly, one-time, due-date)
// behind 200 newer tasks are silently dropped.
func TestTaskList2418_NoLimitReturnsOlderScheduledTasksBeyond200(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	wsID := createWorkspaceViaAPI(t, api, "Calendar 2418 beyond 200", "")

	const newerCount = 200
	for _, tk := range newerPlainTasks2418(wsID, newerCount) {
		seedTaskFile2418(t, api, tk)
	}
	older := olderScheduledTasks2418(wsID)
	for _, tk := range older {
		seedTaskFile2418(t, api, tk)
	}

	got := listTasksNoLimit2418(t, api, "workspace_id="+wsID)
	require.Len(t, got, newerCount+len(older),
		"GET /tasks without limit must return every matching task — %d newer + 5 older scheduled = %d; "+
			"a shorter answer silently drops older scheduled tasks (issue #2418)",
		newerCount, newerCount+len(older))

	gotIDs := taskIDs2418(got)
	require.Equal(t, expectedIDs2418(newerCount), gotIDs,
		"all five older scheduled tasks (daily, weekly, monthly, one-time, due-date) must come back, "+
			"in newest-first order after the newer tasks")

	// Explicit named presence assertions so a failure names the missing tasks.
	byID := make(map[string]bool, len(got))
	for _, id := range gotIDs {
		byID[id] = true
	}
	for _, tk := range older {
		require.True(t, byID[tk.ID],
			"older scheduled task %q (trigger=%+v due=%q) must appear in GET /tasks without limit",
			tk.ID, tk.Trigger, tk.Due)
	}
}

// TestTaskList2418_NoLimitReturnsOlderScheduledTasksBeyond1000 is RED on the
// release (default cut 200) and also catches a fix that merely raises the
// default to the 1,000 explicit-limit cap: with 1,005 newer tasks the five
// older scheduled tasks must still all come back.
func TestTaskList2418_NoLimitReturnsOlderScheduledTasksBeyond1000(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	wsID := createWorkspaceViaAPI(t, api, "Calendar 2418 beyond 1000", "")

	const newerCount = 1005 // more than the release's 1,000 explicit-limit maximum
	for _, tk := range newerPlainTasks2418(wsID, newerCount) {
		seedTaskFile2418(t, api, tk)
	}
	older := olderScheduledTasks2418(wsID)
	for _, tk := range older {
		seedTaskFile2418(t, api, tk)
	}

	got := listTasksNoLimit2418(t, api, "workspace_id="+wsID)
	require.Len(t, got, newerCount+len(older),
		"GET /tasks without limit must return every matching task — %d newer + 5 older scheduled = %d; "+
			"the release cuts to 200 (and an explicit limit clamps at 1000)",
		newerCount, newerCount+len(older))
	require.Equal(t, expectedIDs2418(newerCount), taskIDs2418(got),
		"all %d tasks must come back in newest-first order, including all five older scheduled tasks",
		newerCount+len(older))
}

// TestTaskList2418_ExplicitLimitAndOffsetUnchanged is a GUARD (green on the
// release): the CA decision keeps an explicit limit and offset working as
// today, including the 1,000 cap.
func TestTaskList2418_ExplicitLimitAndOffsetUnchanged(t *testing.T) {
	t.Run("limit_and_offset_slice_newest_first", func(t *testing.T) {
		api := newTestRestAPIWithHome(t)
		wsID := createWorkspaceViaAPI(t, api, "Calendar 2418 limit offset", "")

		const total = 12
		for _, tk := range newerPlainTasks2418(wsID, total) {
			seedTaskFile2418(t, api, tk)
		}
		// Newest-first order: newer-00011, newer-00010, ..., newer-00000.
		order := expectedIDs2418(total)[:total]

		got := listTasksNoLimit2418(t, api, "workspace_id="+wsID+"&limit=3&offset=2")
		require.Equal(t, []string{order[2], order[3], order[4]}, taskIDs2418(got),
			"limit=3&offset=2 must return the 3rd..5th newest tasks")

		got = listTasksNoLimit2418(t, api, "workspace_id="+wsID+"&limit=5")
		require.Equal(t, order[:5], taskIDs2418(got),
			"limit=5 must return the 5 newest tasks")

		got = listTasksNoLimit2418(t, api, "workspace_id="+wsID+"&limit=100&offset=10")
		require.Equal(t, order[10:], taskIDs2418(got),
			"limit=100&offset=10 must return the remaining 2 oldest tasks")

		got = listTasksNoLimit2418(t, api, "workspace_id="+wsID+"&limit=5&offset=12")
		require.Empty(t, got, "offset == total must return an empty list")
	})

	t.Run("explicit_limit_caps_at_1000", func(t *testing.T) {
		api := newTestRestAPIWithHome(t)
		wsID := createWorkspaceViaAPI(t, api, "Calendar 2418 limit cap", "")

		const newerCount = 1005
		for _, tk := range newerPlainTasks2418(wsID, newerCount) {
			seedTaskFile2418(t, api, tk)
		}
		older := olderScheduledTasks2418(wsID)
		for _, tk := range older {
			seedTaskFile2418(t, api, tk)
		}
		all := expectedIDs2418(newerCount) // 1010 ids newest-first

		for _, limit := range []string{"1000", "1001"} {
			got := listTasksNoLimit2418(t, api, "workspace_id="+wsID+"&limit="+limit)
			require.Equal(t, all[:1000], taskIDs2418(got),
				"limit=%s must return exactly the newest 1000 tasks (contract maximum)", limit)
		}

		got := listTasksNoLimit2418(t, api, "workspace_id="+wsID+"&limit=1000&offset=1000")
		require.Equal(t, all[1000:], taskIDs2418(got),
			"limit=1000&offset=1000 must return the remaining 10 tasks (5 newer + 5 older scheduled)")
	})
}

// TestTaskList2418_WorkspaceScopedNoCrossWorkspaceTasks is a GUARD (green on
// the release): another workspace's tasks never appear in the answer, with or
// without an explicit limit.
func TestTaskList2418_WorkspaceScopedNoCrossWorkspaceTasks(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	wsA := createWorkspaceViaAPI(t, api, "Calendar 2418 workspace A", "")
	wsB := createWorkspaceViaAPI(t, api, "Calendar 2418 workspace B", "")

	// Workspace A: only the 5 older scheduled tasks (fewer than the 200 cut, so
	// the no-limit query is green on the release and stays green after the fix).
	olderA := olderScheduledTasks2418(wsA)
	for _, tk := range olderA {
		seedTaskFile2418(t, api, tk)
	}
	// Workspace B: 205 plain tasks (more than the release's 200 cut).
	const bCount = 205
	newerB := make([]task.Task, 0, bCount)
	baseB := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := 0; i < bCount; i++ {
		newerB = append(newerB, task.Task{
			ID:          fmt.Sprintf("wsb-%05d-2418", i),
			Title:       fmt.Sprintf("Workspace B task %d", i),
			Action:      task.ActionLLM,
			Status:      task.StatusNext,
			WorkspaceID: wsB,
			CreatedAt:   rfc3339S2418(baseB, i),
			UpdatedAt:   rfc3339S2418(baseB, i),
		})
	}
	for _, tk := range newerB {
		seedTaskFile2418(t, api, tk)
	}

	// No limit, workspace A: exactly A's 5 tasks, never B's.
	gotA := listTasksNoLimit2418(t, api, "workspace_id="+wsA)
	require.Equal(t,
		[]string{"older-due-2418", "older-once-2418", "older-monthly-2418", "older-weekly-2418", "older-daily-2418"},
		taskIDs2418(gotA),
		"workspace_id=%s must return only workspace A's 5 older scheduled tasks", wsA)
	for _, id := range taskIDs2418(gotA) {
		require.NotContains(t, id, "wsb-", "workspace B task %q leaked into workspace A's list", id)
	}

	// Explicit limit, workspace B: all 205 B tasks, never A's.
	gotB := listTasksNoLimit2418(t, api, "workspace_id="+wsB+"&limit=1000")
	require.Len(t, gotB, bCount, "workspace_id=%s&limit=1000 must return all 205 workspace B tasks", wsB)
	for _, id := range taskIDs2418(gotB) {
		require.NotContains(t, id, "older-", "workspace A task %q leaked into workspace B's list", id)
	}
}

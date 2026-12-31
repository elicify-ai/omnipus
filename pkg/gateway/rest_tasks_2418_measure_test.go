// rest_tasks_2418_measure_test.go — measurement for issue #2418 (Calendar
// leaves out scheduled tasks over 200 tasks) and the Chief Architect's
// 2026-12-30 decision: no paging and no scheduled-only filter unless 1,000
// tasks take over 1 second.
//
// This test is a measurement, not an acceptance test. It seeds REAL task files
// through the real REST create handler (which also writes the paired goal
// record, as production does), then times:
//   - GET /api/v1/tasks?workspace_id=...&limit=1000 through the real handler at
//     540 and 1,000 tasks (the limit the release supports; the release caps the
//     answer at 1,000);
//   - the store's full List plus JSON encoding at 5,000 tasks. This is NOT the
//     HTTP handler: it skips buildRollupIndex (a second full List),
//     buildTaskGoalIndex, toWireTask and response writing.
//
// Server-side time only. The time until a screen is usable is not measured.
package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sort"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/task"
)

const measure2418Repeats = 10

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

// seedTasksViaREST2418 creates n tasks in wsID through the real POST
// /api/v1/tasks handler (real task + paired goal files on disk).
func seedTasksViaREST2418(t *testing.T, api *restAPI, wsID string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		body := fmt.Sprintf(`{"workspace_id":%q,"title":"measure task %d",`+minimalCriteriaDodJSON+`}`, wsID, i)
		w := postTask(t, api, body)
		if w.Code != http.StatusCreated {
			t.Fatalf("seed task %d: status %d body=%.500s", i, w.Code, w.Body.String())
		}
	}
}

func durationStatsMs(ds []time.Duration) (medianMs, slowestMs, fastestMs float64) {
	sorted := make([]time.Duration, len(ds))
	copy(sorted, ds)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	slowestMs = float64(sorted[len(sorted)-1]) / float64(time.Millisecond)
	fastestMs = float64(sorted[0]) / float64(time.Millisecond)
	if len(sorted)%2 == 1 {
		medianMs = float64(sorted[len(sorted)/2]) / float64(time.Millisecond)
	} else {
		mid := (sorted[len(sorted)/2-1] + sorted[len(sorted)/2]) / 2
		medianMs = float64(mid) / float64(time.Millisecond)
	}
	return medianMs, slowestMs, fastestMs
}

func TestTaskList2418MeasureScale(t *testing.T) {
	if testing.Short() {
		t.Fatal("TestTaskList2418MeasureScale is a measurement, not a short test; run it without -short")
	}
	host, _ := os.Hostname()
	t.Logf("MEASURE machine hostname=%s numcpu=%d goos=%s goarch=%s", host, runtime.NumCPU(), runtime.GOOS, runtime.GOARCH)

	// 540 and 1,000 tasks through the real handler, limit=1000 (the release's
	// maximum explicit limit; at 540 it returns all 540).
	for _, size := range []int{540, 1000} {
		api := newTestRestAPIWithHome(t)
		wsID := createWorkspaceViaAPI(t, api, fmt.Sprintf("Measure %d", size), "")
		seedStart := time.Now()
		seedTasksViaREST2418(t, api, wsID, size)
		t.Logf("MEASURE n=%d fixture=rest-handler-created-task-and-goal-files seed_ms=%.3f",
			size, float64(time.Since(seedStart))/float64(time.Millisecond))

		q := "workspace_id=" + wsID + "&limit=1000"
		// Warm-up (not timed).
		warm := getTaskList2418(t, api, q)
		require.Equal(t, http.StatusOK, warm.Code)
		var warmTasks []json.RawMessage
		require.NoError(t, json.Unmarshal(warm.Body.Bytes(), &warmTasks))
		require.Len(t, warmTasks, size, "warm-up response must return every seeded task at limit=1000")

		durations := make([]time.Duration, 0, measure2418Repeats)
		answerBytes := 0
		returned := 0
		for i := 0; i < measure2418Repeats; i++ {
			start := time.Now()
			w := getTaskList2418(t, api, q)
			elapsed := time.Since(start)
			if w.Code != http.StatusOK {
				t.Fatalf("repeat %d: status %d body=%.300s", i, w.Code, w.Body.String())
			}
			durations = append(durations, elapsed)
			answerBytes = w.Body.Len()
			var got []json.RawMessage
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
				t.Fatalf("repeat %d: decode response: %v", i, err)
			}
			returned = len(got)
		}
		medianMs, slowestMs, fastestMs := durationStatsMs(durations)
		t.Logf("MEASURE n=%d path=handler GET /api/v1/tasks?workspace_id=...&limit=1000 warmup=1 repeats=%d "+
			"median_ms=%.3f slowest_ms=%.3f fastest_ms=%.3f returned=%d answer_bytes=%d",
			size, measure2418Repeats, medianMs, slowestMs, fastestMs, returned, answerBytes)
	}

	// 5,000 tasks: the store's full list plus JSON encoding. NOT the HTTP handler.
	{
		const size = 5000
		api := newTestRestAPIWithHome(t)
		wsID := createWorkspaceViaAPI(t, api, "Measure 5000", "")
		seedStart := time.Now()
		seedTasksViaREST2418(t, api, wsID, size)
		t.Logf("MEASURE n=%d fixture=rest-handler-created-task-and-goal-files seed_ms=%.3f",
			size, float64(time.Since(seedStart))/float64(time.Millisecond))

		// Each repeat: full store List + JSON encoding of the full []task.Task.
		measureStoreEncode := func() ([]task.Task, []byte, time.Duration, error) {
			start := time.Now()
			tasks, err := api.taskStore.List(task.Filter{WorkspaceID: wsID})
			if err != nil {
				return nil, nil, 0, err
			}
			encoded, err := json.Marshal(tasks)
			elapsed := time.Since(start)
			return tasks, encoded, elapsed, err
		}

		// Warm-up (not timed).
		warmTasks, _, _, err := measureStoreEncode()
		require.NoError(t, err)
		require.Len(t, warmTasks, size)

		durations := make([]time.Duration, 0, measure2418Repeats)
		answerBytes := 0
		for i := 0; i < measure2418Repeats; i++ {
			tasks, encoded, elapsed, err := measureStoreEncode()
			if err != nil {
				t.Fatalf("repeat %d: %v", i, err)
			}
			if len(tasks) != size {
				t.Fatalf("repeat %d: expected %d tasks, got %d", i, size, len(tasks))
			}
			if i == 0 {
				answerBytes = len(encoded)
			}
			durations = append(durations, elapsed)
		}
		medianMs, slowestMs, fastestMs := durationStatsMs(durations)
		t.Logf("MEASURE n=%d path=store.List+json.Marshal(raw []task.Task) NOT-the-HTTP-handler warmup=1 repeats=%d "+
			"median_ms=%.3f slowest_ms=%.3f fastest_ms=%.3f returned=%d answer_bytes=%d",
			size, measure2418Repeats, medianMs, slowestMs, fastestMs, size, answerBytes)
	}
}

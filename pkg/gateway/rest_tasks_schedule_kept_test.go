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

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Changing only the title or assignee leaves the saved recurring schedule intact.
func TestRestTasks_TitleOnlyPatchPreservesRecurringTrigger(t *testing.T) {
	const (
		title      = "Original series"
		rule       = "FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,TH;COUNT=10"
		zone       = "Europe/Berlin"
		otherAgent = "calendar-worker"
	)
	start := time.Date(2035, time.January, 8, 9, 0, 0, 0, time.UTC).UnixMilli()
	wantTrigger := fmt.Sprintf(`{"type":"recurring","config":{"rrule":%q,"dtstart_ms":%d,"tz":%q}}`, rule, start, zone)

	for _, tc := range []struct{ name, field, value string }{
		{"title only", "title", "Renamed series"},
		{"agent only", "agent_id", otherAgent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newTestRestAPIAlignedStoresWithProvider(t, &restMockProvider{}, config.AgentConfig{ID: otherAgent})
			wsID := ensureTestWorkspace(t, api)
			created := createRecurringTaskViaAPI(t, api, wsID, title, rule, start, zone, "")
			setWorkspaceCoreTeam(t, api, wsID, []string{"mia", otherAgent})

			get := func() map[string]json.RawMessage {
				t.Helper()
				w := httptest.NewRecorder()
				api.HandleTasks(w, httptest.NewRequest(http.MethodGet, "/api/v1/tasks/"+created.Id, nil))
				require.Equal(t, http.StatusOK, w.Code, "GET task body: %s", w.Body.String())
				var fields map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &fields), "decode GET task body")
				return fields
			}
			readDiskTrigger := func() string {
				t.Helper()
				data, err := os.ReadFile(filepath.Join(api.taskStore.Dir(), created.Id+".json"))
				require.NoError(t, err, "read saved task")
				var fields map[string]json.RawMessage
				require.NoError(t, json.Unmarshal(data, &fields), "decode saved task")
				return string(fields["trigger"])
			}

			before := get()
			require.Equal(t, fmt.Sprintf("%q", title), string(before["title"]), "fixture title")
			require.Equal(t, `"mia"`, string(before["agent_id"]), "fixture assignee")
			require.JSONEq(t, wantTrigger, string(before["trigger"]), "GET before PATCH must match the complete trigger sent on create")
			beforeDisk := readDiskTrigger()
			require.JSONEq(t, wantTrigger, beforeDisk, "saved trigger before PATCH must match the complete trigger sent on create")

			w := patchTask(t, api, created.Id, fmt.Sprintf(`{%q:%q}`, tc.field, tc.value))
			require.Equal(t, http.StatusOK, w.Code, "PATCH %s body: %s", tc.field, w.Body.String())

			after := get()
			require.Equal(t, fmt.Sprintf("%q", tc.value), string(after[tc.field]), "GET must reflect the patched %s", tc.field)
			require.Equal(t, string(before["trigger"]), string(after["trigger"]), "GET after PATCH %s must preserve the complete trigger", tc.field)
			require.Equal(t, beforeDisk, readDiskTrigger(), "saved task after PATCH %s must preserve the complete trigger", tc.field)
		})
	}
}

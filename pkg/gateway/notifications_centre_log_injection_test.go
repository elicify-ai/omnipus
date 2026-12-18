// notifications_centre_log_injection_test.go — CodeQL go/log-injection on
// pkg/gateway/notifications_centre.go:226 and :298 (#1604, CA ruling
// 2026-12-10 22:55Z: fix both sites with a real failing test and a mutant
// proof, reusing the Team A #1094 escape of e5f6da99c, logsafeError).
//
// Both lines log the store's error text. That text names the store file
// path (os.PathError), so whatever the path holds reaches the log line. The
// tests put a line break and a forged record into the store directory name
// and force the failure: the "error" attribute must reach the log handler
// with its content kept and its line breaks escaped. The recorder
// (rawAttrRecorder, stop_notice_log_injection_test.go) sees each value as the
// call site handed it over, before any handler-side quoting.

package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/notifications"
)

const forgedStoreDirName = "notif\nlevel=ERROR msg=\"forged record\"\r"

// newBrokenNotificationsRESTAPI returns an API whose store directory is a
// regular file with a forged record in its name: every read under it fails
// with "not a directory", every write fails at MkdirAll.
func newBrokenNotificationsRESTAPI(t *testing.T) *restAPI {
	t.Helper()
	dir := filepath.Join(t.TempDir(), forgedStoreDirName)
	require.NoError(t, os.WriteFile(dir, []byte("not a directory"), 0o600))
	return &restAPI{notifStore: notifications.NewStore(dir)}
}

func assertErrorAttrEscaped(t *testing.T, rec *rawAttrRecorder) {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	got, ok := rec.values["error"]
	if !ok {
		t.Fatalf("no error attribute was logged; got %v", rec.values)
	}
	if !strings.Contains(got, "forged record") {
		t.Fatalf("error attribute lost its content: %q", got)
	}
	for key, value := range rec.values {
		if strings.ContainsAny(value, "\r\n") {
			t.Errorf("attribute %q reached the log handler with a raw line break: %q", key, value)
		}
	}
}

// notifications_centre.go:226 — GET /api/v1/notifications, list failed.
func TestNotificationsCentre_ListFailureLogEscapesError(t *testing.T) {
	api := newBrokenNotificationsRESTAPI(t)
	rec := recordRawSlogAttrs(t)
	resp := notifRESTRequest(t, api, http.MethodGet, "/api/v1/notifications", nil)
	require.Equal(t, http.StatusInternalServerError, resp.Code, "body %s", resp.Body.String())
	assertErrorAttrEscaped(t, rec)
}

// notifications_centre.go:298 — PATCH /api/v1/notification-preferences, save
// failed for a reason other than the four mapped ones.
func TestNotificationsCentre_PreferencesSaveFailureLogEscapesError(t *testing.T) {
	api := newBrokenNotificationsRESTAPI(t)
	rec := recordRawSlogAttrs(t)
	resp := notifPrefsRequest(t, api, http.MethodPatch, map[string]any{
		"base_revision": 0,
		"global":        map[string]any{"task_failed": map[string]any{"notify": false}},
	})
	require.Equal(t, http.StatusInternalServerError, resp.Code, "body %s", resp.Body.String())
	assertErrorAttrEscaped(t, rec)
}

//go:build linux || darwin

package gateway

// Re-aim authority: /workspace/omnipus-coordination/decisions/2026-12-03-ca-1519-r8-v1-v7.md,
// "06:35Z #2051 CodeQL clean-up: validateEntityID refuses control characters".

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// #1618 follow-up brings the response-write warning into scope. Only the
// response transport fails; the real request parser, store and handler run.
// Control-bearing stored filenames use the existing Linux/macOS fixture scope.
type codeQL1618WriteFailure struct {
	header    http.Header
	status    int
	attempted []byte
	calls     int
	failure   error
}

func (w *codeQL1618WriteFailure) Header() http.Header { return w.header }

func (w *codeQL1618WriteFailure) WriteHeader(status int) { w.status = status }

func (w *codeQL1618WriteFailure) Write(data []byte) (int, error) {
	w.calls++
	w.attempted = append(w.attempted, data...)
	return 0, w.failure
}

func TestCodeQL1618_ToolResultWriteResponseLogHasSafeIdentifiers(t *testing.T) {
	for _, field := range []string{"session_id", "ref"} {
		// CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051): the route-driven loop keeps exactly the cases that
		// still pass validation; the refused controls follow below.
		for _, sample := range codeQL2051RouteAdmittedCases() {
			t.Run("route/"+field+"/"+sample.name, func(t *testing.T) {
				logs := captureRedactionSlog(t)
				api := &restAPI{homePath: t.TempDir()}
				sessionID, ref := "session-write-1618", "result-write-1618"
				var inputID string
				if field == "session_id" {
					sessionID += sample.value + "-item"
					inputID = sessionID
				} else {
					ref += sample.value + "-item"
					inputID = ref
				}
				require.NoError(t, validateEntityID(sessionID), "fixture: the request must reach the response writer, not fail ID validation")
				require.NoError(t, validateEntityID(ref), "fixture: the ref must reach the response writer, not fail validation")
				body := []byte(`{"fixture":"codeql1618 complete response body"}`)
				storedRef, ok := newToolResultStore(api.homePath).saveJSON(sessionID, body)
				require.True(t, ok, "fixture: persist real JSON before requesting it")
				dir := filepath.Join(api.homePath, "tool_results", sessionID)
				require.NoError(t, os.Rename(filepath.Join(dir, storedRef+".json"), filepath.Join(dir, ref+".json")))

				response := &codeQL1618WriteFailure{
					header:  make(http.Header),
					failure: errors.New("response transport failed for " + inputID + ": closed pipe"),
				}
				require.EqualError(t, response.failure, "response transport failed for "+inputID+": closed pipe")
				require.Contains(t, response.failure.Error(), inputID, "fixture: the transport error must really embed the raw request-derived identifier")
				api.HandleToolResults(response, codeQL1618ToolResultRequest(t, sessionID, ref))

				require.Equal(t, http.StatusOK, response.status, "fixture: result retrieval must succeed before the response transport fails")
				require.Equal(t, "application/json", response.header.Get("Content-Type"))
				require.Equal(t, 1, response.calls, "fixture: reach exactly one failing response write")
				require.Equal(t, body, response.attempted, "fixture: the handler must attempt the complete stored JSON, not a validation or storage error body")
				record := codeQL1618SingleRecord(t, logs, "rest: tool-results: write response failed")
				codeQL1618AssertSafeErrorRecord(t, record, "session_id", "ref")
				codeQL1666AssertRecordSafe(t, record, "session_id", "ref", "error")
				codeQL1666AssertCaptureControlFree(t, logs)
			})
		}
	}
	// Both chosen ids now stop at the existing 400 before the store. The
	// transport error is a separate carrier and keeps its full control
	// alphabet at this site's raw-record assertions below.
	for _, field := range []string{"session_id", "ref"} {
		t.Run("route_refuses_control_character_"+field, func(t *testing.T) {
			logs := captureRedactionSlog(t)
			api := &restAPI{homePath: t.TempDir()}
			sessionID, ref := "session-write-1618", "result-write-1618"
			var guarded string
			if field == "session_id" {
				sessionID += "\n-item"
				guarded = sessionID
			} else {
				ref += "\n-item"
				guarded = ref
			}
			require.Error(t, validateEntityID(guarded),
				"CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051)")
			recorder := httptest.NewRecorder()
			api.HandleToolResults(recorder, codeQL1618ToolResultRequest(t, sessionID, ref))
			require.Equal(t, http.StatusBadRequest, recorder.Code,
				"CA 2026-12-04 06:31Z, validateEntityID refuses control characters (#2051)")
			if field == "session_id" {
				require.JSONEq(t, `{"error":"invalid session_id"}`, recorder.Body.String())
			} else {
				require.JSONEq(t, `{"error":"invalid ref"}`, recorder.Body.String())
			}
			codeQL2051RequireNoSiteRecord(t, logs, "rest: tool-results: write response failed")
		})
	}
	// The transport error is independent of the validated ids: it can still
	// carry controls, so keep those reaching the real response-write log site.
	codeQL2051TransportErrorCases(t)
}

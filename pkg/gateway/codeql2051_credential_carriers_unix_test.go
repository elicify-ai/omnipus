//go:build linux || darwin

package gateway

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/stretchr/testify/require"
)

// The raw observer records the log site's arguments BEFORE the production
// bridge masks credentials and JSON-encodes fields. The downstream bridge is
// still real: masking assertions continue to read the production file sink.
// This prevents downstream escaping/masking from concealing a missing
// safeLogValue at the site during a mutation probe.
type codeQL2051LogObserver struct {
	first, downstream slog.Handler
}

func (h *codeQL2051LogObserver) Enabled(ctx context.Context, level slog.Level) bool {
	return h.first.Enabled(ctx, level) || h.downstream.Enabled(ctx, level)
}

func (h *codeQL2051LogObserver) Handle(ctx context.Context, record slog.Record) error {
	if err := h.first.Handle(ctx, record.Clone()); err != nil {
		return err
	}
	return h.downstream.Handle(ctx, record)
}

func (h *codeQL2051LogObserver) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &codeQL2051LogObserver{h.first.WithAttrs(attrs), h.downstream.WithAttrs(attrs)}
}

func (h *codeQL2051LogObserver) WithGroup(name string) slog.Handler {
	return &codeQL2051LogObserver{h.first.WithGroup(name), h.downstream.WithGroup(name)}
}

func codeQL2051WithRawFileSink(t *testing.T, credentials ...string) (string, *redactionLogCapture) {
	t.Helper()
	path := codeQL1666WithMaskedFileSink(t, credentials...)
	logs := &redactionLogCapture{}
	slog.SetDefault(slog.New(&codeQL2051LogObserver{logs, slog.Default().Handler()}))
	return path, logs
}

// Extend the two credential re-aims with every still-admitted carrier class
// (including U+2029 and invalid UTF-8), independent of the credential itself.
// Composed errors also keep every refused control on the direct serveMedia
// path. No production log call is synthesized by these fixtures.
func codeQL2051CredentialCarrierCases(t *testing.T, composed bool) {
	t.Helper()
	samples := codeQL2051RouteAdmittedCases()
	if composed {
		samples = append(samples, codeQL2051RouteRefusedCases()...)
	}
	for _, sample := range samples {
		pathKind := "route/"
		if codeQL2051IsRouteRefused(sample.name) {
			pathKind = "seam/"
		}
		t.Run("carrier/"+pathKind+sample.name, func(t *testing.T) {
			logPath, logs := codeQL2051WithRawFileSink(t, codeQL1666PlainCredential)
			api := &restAPI{homePath: t.TempDir()}
			response := httptest.NewRecorder()
			id := "id-" + codeQL1666PlainCredential + "-" + sample.value + "-item"
			message := "rest: tool-results: read failed"
			if composed {
				message = "rest: media: resolve failed"
				store := media.NewFileMediaStore()
				store.SetWorkspaceLibraryProvider(func(workspaceID string) (media.WorkspaceLibraryResolver, error) {
					return nil, fmt.Errorf("workspace library unavailable for %q", workspaceID)
				})
				api.mediaStore = store
				if codeQL2051IsRouteRefused(sample.name) {
					ref := media.WorkspaceRefPrefix + id + "/media-2051"
					api.serveMedia(response, httptest.NewRequest(http.MethodGet, "/api/v1/media/workspace/", nil),
						ref, media.WithCallerWorkspace(id), ref)
				} else {
					require.NoError(t, validateEntityID(id), "fixture: admitted carrier must reach the log site")
					api.HandleMediaByRef(response, codeQL1666MediaByRefRequest(t, id, "media-2051"))
				}
				require.Equal(t, http.StatusInternalServerError, response.Code)
				require.JSONEq(t, `{"error":"internal server error"}`, response.Body.String())
				codeQL1666AssertComposedCredentialMasked(t, logPath, sample.name, codeQL1666PlainCredential, message)
				codeQL1666AssertRecordSafe(t, codeQL1618SingleRecord(t, logs, message), "ref", "error")
			} else {
				require.NoError(t, validateEntityID(id), "fixture: admitted carrier must reach the log site")
				require.NoError(t, os.MkdirAll(filepath.Join(api.homePath, "tool_results", id, "result-2051.json"), 0o700))
				api.HandleToolResults(response, codeQL1618ToolResultRequest(t, id, "result-2051"))
				require.Equal(t, http.StatusInternalServerError, response.Code)
				require.JSONEq(t, `{"error":"could not read tool result"}`, response.Body.String())
				codeQL1666AssertCredentialMasked(t, logPath, sample.name, codeQL1666PlainCredential, message)
				codeQL1666AssertRecordSafe(t, codeQL1618SingleRecord(t, logs, message), "session_id", "ref", "error")
			}
			codeQL1666AssertCaptureControlFree(t, logs)
		})
	}
}

// A filename is not an entity id. Keep the entire filesystem-safe alphabet
// reaching the upload open-error log, even when the session id is now refused.
func codeQL2051UploadFilenameCases(t *testing.T) {
	t.Helper()
	for _, sample := range codeQL1618ControlCases(false) {
		t.Run("filename/"+sample.name, func(t *testing.T) {
			logs := captureRedactionSlog(t)
			api := &restAPI{homePath: codeQL1666ShortTempDir(t)}
			const sessionID = "s2051"
			filename := "f" + sample.value + ".txt"
			dir := filepath.Join(api.homePath, "uploads", sessionID)
			require.NoError(t, os.MkdirAll(dir, 0o700))
			codeQL1666PlantUnopenableInode(t, filepath.Join(dir, filename))
			request := httptest.NewRequest(http.MethodGet,
				"/api/v1/uploads/"+sessionID+"/"+url.PathEscape(filename), nil)
			require.Equal(t, "/api/v1/uploads/"+sessionID+"/"+filename, request.URL.Path,
				"fixture: the real request parser must preserve the filename carrier")
			response := httptest.NewRecorder()
			api.HandleServeUpload(response, request)
			require.Equal(t, http.StatusInternalServerError, response.Code)
			require.JSONEq(t, `{"error":"could not read file"}`, response.Body.String())
			record := codeQL1618SingleRecord(t, logs, "rest: uploads: serve failed")
			codeQL1666AssertRecordSafe(t, record, "session_id", "error")
			codeQL1666AssertCaptureControlFree(t, logs)
		})
	}
}

// A transport error is independent of the validated ids. Inject only that
// process-edge failure while the real store and response-write handler run.
func codeQL2051TransportErrorCases(t *testing.T) {
	t.Helper()
	for _, sample := range codeQL1618ControlCases(true) {
		t.Run("transport_error/"+sample.name, func(t *testing.T) {
			logs := captureRedactionSlog(t)
			api := &restAPI{homePath: t.TempDir()}
			const sessionID = "session-transport-2051"
			body := []byte(`{"fixture":"codeql2051 complete response body"}`)
			ref, ok := newToolResultStore(api.homePath).saveJSON(sessionID, body)
			require.True(t, ok, "fixture: persist real JSON before requesting it")
			response := &codeQL1618WriteFailure{
				header:  make(http.Header),
				failure: errors.New("response transport failed: before" + sample.value + "after"),
			}
			api.HandleToolResults(response, codeQL1618ToolResultRequest(t, sessionID, ref))
			require.Equal(t, http.StatusOK, response.status)
			require.Equal(t, "application/json", response.header.Get("Content-Type"))
			require.Equal(t, 1, response.calls, "fixture: exactly one failing response write")
			require.Equal(t, body, response.attempted, "fixture: the whole stored JSON reaches the transport")
			record := codeQL1618SingleRecord(t, logs, "rest: tool-results: write response failed")
			codeQL1618AssertSafeErrorRecord(t, record, "session_id", "ref")
			codeQL1666AssertRecordSafe(t, record, "session_id", "ref", "error")
			codeQL1666AssertCaptureControlFree(t, logs)
		})
	}
}

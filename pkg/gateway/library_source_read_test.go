package gateway

// Epic #2034 landing 1 — T-24, spec §10 / S-27 / FR-028.
//
// CHARACTERISATION TEST, written before the extraction (the spec's own label):
// the retry route's file locator and bounded read currently live inline in
// rest_preview_retry.go; the landing extracts them unchanged into the shared
// helper pkg/gateway/library_source_read.go, and THIS suite must stay green
// byte-for-byte through that refactor — that is the whole point of the row.
// A red here at RED time would mean the route is already broken; the expected
// RED for the landing's new code is the missing-route probe in
// rest_library_office_pdf_test.go, not this file.
//
// The four pinned answers come from the spec's S-27 wording ("the retry route
// answers exactly as before — happy retry 202/200, not-in-library 403,
// source-version-changed 409, renderer-unavailable 503") and match the route's
// current contract (rest_preview_retry.go: previewRetryCodeNotInLibrary /
// previewRetryCodeChanged / previewRetryCodeUnavailable). Codes are asserted
// because the codes are the observable contract the SPA branches on; the
// message sentences are the route's own and stay pinned by the existing
// unedited retry suites.

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/preview"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/officepreview"
	"github.com/stretchr/testify/require"
)

func TestLibrarySourceLocator_RetryRouteParity(t *testing.T) {
	content := officepreview.PDF(1)

	t.Run("happy retry is accepted 202 and the result frame reaches the person", func(t *testing.T) {
		f := newOfficeRetryFixture(t)
		f.seedLibraryFile(t, "report.pdf", content)
		f.record(t, "report.pdf", content) // digest matches the seeded bytes
		// The dummy registration looks ready so the route admits and starts
		// (G1's shape); the render itself fails fast on this fixture.
		gatefixReadyDummyRenderer(t, f.api.homePath)

		w := f.retry(t, f.sid)
		require.Equal(t, http.StatusAccepted, w.Code, "%s", w.Body.String())
		require.Contains(t, w.Body.String(), "started",
			"202 carries the started status — the render continues in the background (S-27)")

		// The frame is the background goroutine's last act: receiving it pins
		// S-27's delivery contract AND keeps the test from ending while the
		// goroutine still writes under the temp home.
		frame := officeReceiveMedia(t, f.conn)
		require.NotNil(t, frame.ToolCallId)
		require.Equal(t, "retry-original-call", *frame.ToolCallId,
			"the retry result arrives under the original call's id (S-27)")
	})

	t.Run("a successful retry settles the original record with the success outcome (real renderer)", func(t *testing.T) {
		f := newOfficeRetryFixture(t)
		f.seedLibraryFile(t, "report.pdf", content)
		f.record(t, "report.pdf", content)
		// The REAL renderer fixture (the SF-04 shape): with it the render
		// succeeds and the settle path runs. Needs OMNIPUS_TEST_RENDERER_ROOT;
		// on a runner without it the fixture blocks loudly by name and the
		// row belongs to the dedicated real-program CI job (a coordination
		// item recorded in the RED report).
		officeRetrySharedRenderer(t)

		w := f.retry(t, f.sid)
		require.Equal(t, http.StatusAccepted, w.Code, "%s", w.Body.String())
		frame := officeReceiveMedia(t, f.conn)
		require.NotNil(t, frame.Preview)
		require.Equal(t, "complete", frame.Preview.Outcome, "instrument: the real render succeeded")

		// A successful retry settles the original call's chat record (the
		// ruling follow-up) — pinned through the store, with the goroutine's
		// completion as the cleanup-safety side effect.
		require.Eventually(t, func() bool {
			_, call, found, err := f.api.agentLoop.GetSessionStore().LocateChatToolCall(f.sid, session.ToolCallID("retry-original-call"))
			if err != nil || !found {
				return false
			}
			group, _ := call.Result["preview"].(map[string]any)
			return fmt.Sprint(group["outcome"]) == "complete"
		}, 15*time.Second, 50*time.Millisecond,
			"the successful retry must settle the original record with the success outcome (S-27)")
	})

	t.Run("a file outside the Library is refused 403 preview_source_not_in_library", func(t *testing.T) {
		f := newOfficeRetryFixture(t)
		// An absolute path outside the work folder and every mount is not a
		// Library file (libraryRelForPreviewSource) — locate precedes every
		// renderer step, so no preview service is needed for this answer.
		f.record(t, filepath.Join(t.TempDir(), "outside-report.pdf"), content)

		w := f.retry(t, f.sid)
		require.Equal(t, http.StatusForbidden, w.Code, "%s", w.Body.String())
		require.Contains(t, w.Body.String(), "preview_source_not_in_library",
			"the not-a-Library-file refusal carries its code (S-27)")
	})

	t.Run("changed source bytes are refused 409 preview_source_changed", func(t *testing.T) {
		f := newOfficeRetryFixture(t)
		changed := append([]byte{}, content...)
		changed = append(changed, []byte(" appended after the preview was taken")...)
		f.seedLibraryFile(t, "report.pdf", content)
		f.record(t, "report.pdf", content) // digest of the ORIGINAL bytes
		f.seedLibraryFile(t, "report.pdf", changed)
		// The version check happens at the read, before the renderer step, so
		// any non-nil service reaches it (the nil-service 503 answers earlier).
		officePdfUseShared(t, officepreview.Service(t, false, false))

		w := f.retry(t, f.sid)
		require.Equal(t, http.StatusConflict, w.Code, "%s", w.Body.String())
		require.Contains(t, w.Body.String(), "preview_source_changed",
			"the source-version-changed refusal carries its code (S-27)")
	})

	t.Run("a renderer-less service is refused 503 preview_renderer_unavailable", func(t *testing.T) {
		f := newOfficeRetryFixture(t)
		f.seedLibraryFile(t, "report.pdf", content)
		f.record(t, "report.pdf", content) // bytes match — only the renderer is missing
		// A service with NO components registered: the renderer step finds it
		// not ready (and no real-program fixture is needed for that).
		svc := officepreview.Service(t, false, false)
		require.NotEqual(t, "ready", svc.ComponentStatus().Renderer,
			"instrument: the renderer component is absent in this fixture")
		previous := preview.Shared()
		preview.SetShared(svc)
		t.Cleanup(func() { preview.SetShared(previous) })

		w := f.retry(t, f.sid)
		require.Equal(t, http.StatusServiceUnavailable, w.Code, "%s", w.Body.String())
		require.Contains(t, w.Body.String(), "preview_renderer_unavailable",
			"the renderer-unavailable refusal carries its code (S-27)")
	})
}

// seedLibraryFile writes bytes at a Library path inside the fixture's
// workspace work folder (the retry route's Library source).
func (f *officeRetryFixture) seedLibraryFile(t *testing.T, rel string, data []byte) {
	t.Helper()
	full := filepath.Join(workDir(f.api, f.wsID), filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o700))
	require.NoError(t, os.WriteFile(full, data, 0o600))
}

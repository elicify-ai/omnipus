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
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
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

// ---------------------------------------------------------------------------
// Gate fix round — test-analysis finding F1: the read guard's two defenses
// are each pinned, on the shared helper both routes read through.

// TestLibrarySourceRead_GrownFileRefusedAtRead pins S-22/D-7 (FR-008's "stat
// check AND a LimitReader read guard"): a source that grows past
// preview.MaxInputBytes between the stat the caller relies on (the open) and
// the read is refused by the read guard. The two defenses are pinned
// separately: removing the LimitReader dies on the consumption witness (the
// whole grown file would leave the file); removing the length rejection dies
// on the error/payload assertions. The growth is the test's own sequential
// write between open and read — the S-22 window reached deterministically,
// no race needed.
func TestLibrarySourceRead_GrownFileRefusedAtRead(t *testing.T) {
	f := newOfficePdfFixture(t)
	f.seed(t, "growing.docx", officePdfData(t, "growth"))

	src, err := f.api.openLibrarySource(f.wsID, "growing.docx")
	require.NoError(t, err)
	defer src.close()
	require.LessOrEqual(t, src.info.Size(), int64(preview.MaxInputBytes),
		"instrument: the stat the caller relies on is within the limit — exactly the S-22/D-7 window")

	fh, err := os.OpenFile(src.hostPath, os.O_WRONLY|os.O_APPEND, 0o600)
	require.NoError(t, err)
	_, err = fh.Write(make([]byte, preview.MaxInputBytes))
	require.NoError(t, fh.Close())
	require.NoError(t, err)
	require.Greater(t, src.info.Size()+int64(preview.MaxInputBytes), int64(preview.MaxInputBytes),
		"instrument: the file now holds more than the limit")

	payload, err := src.readBounded()
	require.ErrorIs(t, err, errLibrarySourceTooLarge,
		"the read guard refuses a source that grew past the limit between stat and read — no torn over-limit conversion (S-22/D-7/FR-008)")
	require.Nil(t, payload,
		"no payload is accepted past the limit — removing the length rejection dies here")

	// Consumption witness: exactly MaxInputBytes+1 bytes left the file — the
	// LimitReader cap, not the whole grown file. Removing the LimitReader
	// (while keeping the length rejection) would read the entire grown file
	// and die on this witness.
	pos, err := src.file.Seek(0, io.SeekCurrent)
	require.NoError(t, err)
	require.Equal(t, int64(preview.MaxInputBytes+1), pos,
		"the read consumed exactly MaxInputBytes+1 bytes — the LimitReader capped the read of the grown file (FR-008)")
}

// TestLibrarySourceLocator_RetryOversizedSourceIs409 pins D-25/FR-028's retry
// half: the retry caller maps the shared read guard's too-large error to the
// CHANGED answer, not a size refusal and not a read failure — the recorded
// preview fit the limit, so a file grown past it is a changed file.
func TestLibrarySourceLocator_RetryOversizedSourceIs409(t *testing.T) {
	f := newOfficeRetryFixture(t)
	content := officepreview.PDF(1)
	f.seedLibraryFile(t, "report.pdf", content)
	f.record(t, "report.pdf", content) // the recorded version matches the ORIGINAL bytes
	// D-25: the source grows past the 50 MiB limit after the record.
	grown := append(append([]byte{}, content...), make([]byte, preview.MaxInputBytes)...)
	f.seedLibraryFile(t, "report.pdf", grown)
	// The shared read happens after the service/admission steps, so any
	// non-nil service reaches it (the parity suite's changed row's shape).
	officePdfUseShared(t, officepreview.Service(t, false, false))

	w := f.retry(t, f.sid)
	require.Equal(t, http.StatusConflict, w.Code, "%s", w.Body.String())
	var response generated.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response), "%s", w.Body.String())
	require.NotNil(t, response.Code)
	require.Equal(t, previewRetryCodeChanged, *response.Code,
		"the oversized source answers the CHANGED code through the shared read guard (D-25/FR-028)")
	require.NotEqual(t, http.StatusRequestEntityTooLarge, w.Code,
		"the retry route has no size refusal of its own — an oversized source is a changed source, not a 413")
}

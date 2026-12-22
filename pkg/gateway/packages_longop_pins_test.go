package gateway

// CA rulings 135/144: pin the options reached through the registered routes,
// never by using longOpRoutes as the expected result. The virtual clock lets
// the literal two-hour and ten-minute boundaries run without real-hour waits.

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

type pinRouteRecorder struct {
	*packageDeadlineRecorder
	reads  atomic.Int32
	writes atomic.Int32
}

func newPinRouteRecorder() *pinRouteRecorder {
	return &pinRouteRecorder{packageDeadlineRecorder: newPackageDeadlineRecorder()}
}

func (w *pinRouteRecorder) SetReadDeadline(time.Time) error {
	w.reads.Add(1)
	return nil
}

func (w *pinRouteRecorder) SetWriteDeadline(time.Time) error {
	w.writes.Add(1)
	return nil
}

// No packageCtx: its 30-second parent deadline would mask every route ceiling.
func pinRouteRequest(api *restAPI, path string, body io.Reader) *http.Request {
	r := httptest.NewRequest(http.MethodPost, path, body)
	r = r.WithContext(putConfigSnapshot(context.Background(), api.agentLoop.GetConfig()))
	r.Header.Set("Authorization", "Bearer "+packageTestBearer)
	r.Header.Set("Content-Type", "application/json")
	if path == "/api/v1/packages/import" {
		r.Header.Set("Content-Type", "application/octet-stream")
	}
	return r
}

// pinBodyReader delays the real request body, not the upload handler or its
// context checks. The next context-aware read observes the expired ceiling.
type pinBodyReader struct {
	source     io.Reader
	beforeRead func()
}

func (r *pinBodyReader) Read(p []byte) (int, error) {
	r.beforeRead()
	return r.source.Read(p)
}

// Delay exactly once after the route wrapper starts: at the request-body edge
// for upload, or the existing package clock edge for review/export. The first
// fresh-upload clock call is MarkReady, too late to probe body cancellation.
func pinClockBoundary(t *testing.T, api *restAPI, path string, body []byte, delay time.Duration, wantStatus int, rolling bool) {
	t.Helper()
	mux := packageRouteMux(t, api)
	w := newPinRouteRecorder()
	prev := packageT5.Now
	defer func() { packageT5.Now = prev }()
	delayed := false
	delayOnce := func() {
		if !delayed {
			delayed = true
			require.Positive(t, w.writes.Load(), "clock probe must run after the real route installs its write deadline")
			time.Sleep(delay)
			synctest.Wait() // settle the context timer also at the exact boundary
		}
	}
	var reader io.Reader = bytes.NewReader(body)
	if path == "/api/v1/packages/import" {
		reader = &pinBodyReader{source: reader, beforeRead: delayOnce}
	} else {
		packageT5.Now = func() time.Time {
			delayOnce()
			return time.Now()
		}
	}
	start := time.Now()
	mux.ServeHTTP(w, pinRouteRequest(api, path, reader))
	require.True(t, delayed, "the operation reached the delayed body/clock edge")
	require.Equal(t, delay, time.Since(start), "the virtual clock, not a short incoming deadline, drives this probe")
	require.Equal(t, rolling, w.reads.Load() > 0, "CA 144: only import upload installs a rolling read deadline")
	require.Equal(t, wantStatus, w.Code, "literal route ceiling boundary; body=%s", w.Body.String())
	if wantStatus == http.StatusInternalServerError {
		require.JSONEq(t, `{"error":"internal server error"}`, w.Body.String(), "expired context, not unsupported deadline setup")
	}
}

func TestPackageLongOpPinImportUploadTwoHoursRollingRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		delay  time.Duration
		status int
	}{
		{"one_nanosecond_before", 2*time.Hour - time.Nanosecond, http.StatusCreated},
		{"at_ceiling", 2 * time.Hour, http.StatusInternalServerError},
		{"one_nanosecond_after", 2*time.Hour + time.Nanosecond, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 1 << 40, nil }))
			raw := validMainPackage(t)
			synctest.Test(t, func(t *testing.T) {
				pinClockBoundary(t, api, "/api/v1/packages/import", raw, tc.delay, tc.status, true)
			})
		})
	}
}

func TestPackageLongOpPinReviewTenMinutesNoRollingRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		delay  time.Duration
		status int
	}{
		{"one_nanosecond_before", 10*time.Minute - time.Nanosecond, http.StatusCreated},
		{"at_ceiling", 10 * time.Minute, http.StatusInternalServerError},
		{"one_nanosecond_after", 10*time.Minute + time.Nanosecond, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			b1SeedMainWriter(t, api, specSourceID, "Writer")
			t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 1 << 40, nil }))
			synctest.Test(t, func(t *testing.T) {
				pinClockBoundary(t, api, "/api/v1/packages/export/plan", []byte(`{"scope":"agents","agent_ids":["`+specSourceID+`"]}`), tc.delay, tc.status, false)
			})
		})
	}
}

func TestPackageLongOpPinExportTwoHoursNoRollingRead(t *testing.T) {
	for _, tc := range []struct {
		name   string
		delay  time.Duration
		status int
	}{
		{"one_nanosecond_before", 2*time.Hour - time.Nanosecond, http.StatusOK},
		{"at_ceiling", 2 * time.Hour, http.StatusInternalServerError},
		{"one_nanosecond_after", 2*time.Hour + time.Nanosecond, http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := packageAPI(t)
			usePackageSeams(t)
			b1SeedMainWriter(t, api, specSourceID, "Writer")
			t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 1 << 40, nil }))
			synctest.Test(t, func(t *testing.T) {
				pinClockBoundary(t, api, "/api/v1/packages/export", []byte(`{"agent_ids":["`+specSourceID+`"]}`), tc.delay, tc.status, false)
			})
		})
	}
}

// Only the kind's store boundary observes the context. The production
// dispatcher, apply/undo loop and long-operation wrapper are not replaced.
type pinContextKind struct {
	baselineLoopKind
	writeDeadlines []time.Time
	undoDeadlines  []time.Time
}

func (k *pinContextKind) Write(ctx context.Context, h omnpkg.Host, it *omnpkg.JournalItem, p omnpkg.PayloadSource) error {
	d, _ := ctx.Deadline()
	k.writeDeadlines = append(k.writeDeadlines, d)
	return k.gwLoopKind.Write(ctx, h, it, p)
}

func (k *pinContextKind) Undo(ctx context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	d, _ := ctx.Deadline()
	k.undoDeadlines = append(k.undoDeadlines, d)
	return k.gwLoopKind.Undo(ctx, h, it)
}

func pinAppliedKind(t *testing.T, checkUndo bool) {
	t.Helper()
	base := newGWLoopKind(packagePhaseBeforeAgents)
	r := newLoopRun(t, base, false)
	kind := &pinContextKind{baselineLoopKind: baselineLoopKind{gwLoopKind: base}}
	packageT5.Kinds = []omnpkg.ItemKind{kind}
	mux := packageRouteMux(t, r.api)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		w := newPinRouteRecorder()
		mux.ServeHTTP(w, pinRouteRequest(r.api, "/api/v1/packages/import/"+r.id+"/apply", strings.NewReader(b2ApplyBody(t, r.ws))))
		require.Equal(t, http.StatusOK, w.Code, "real apply setup; body=%s", w.Body.String())
		if !checkUndo {
			require.Equal(t, []time.Time{start.Add(2 * time.Hour)}, kind.writeDeadlines, "CA 135/144: apply reaches the kind under the literal 2 h ceiling")
			require.Equal(t, int32(0), w.reads.Load(), "apply has no rolling read deadline")
			return
		}
		start = time.Now()
		w = newPinRouteRecorder()
		mux.ServeHTTP(w, pinRouteRequest(r.api, "/api/v1/packages/import/"+r.id+"/undo", nil))
		require.Equal(t, http.StatusOK, w.Code, "real person Undo; body=%s", w.Body.String())
		require.Equal(t, []time.Time{start.Add(2 * time.Hour)}, kind.undoDeadlines, "CA 135: undo reaches the kind under the literal 2 h ceiling")
		require.Equal(t, int32(0), w.reads.Load(), "undo has no rolling read deadline")
	})
}

func TestPackageLongOpPinApplyTwoHoursNoRollingRead(t *testing.T) {
	pinAppliedKind(t, false)
}

func TestPackageLongOpPinUndoTwoHoursNoRollingRead(t *testing.T) {
	pinAppliedKind(t, true)
}

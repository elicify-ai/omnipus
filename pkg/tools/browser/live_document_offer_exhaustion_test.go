package browser

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLiveDocumentOfferRefreshDoesNotRestartExhaustedPaint(t *testing.T) {
	const cause = "Chrome did not answer the paint for the page before the offer"
	logs := recordDocumentDiagnostics(t)
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		f.reg.mgr = f.mgr
		armDocumentEventQueue(t, f)
		var paintCalls atomic.Int32
		previous := f.lv.runCDP
		observeRecoveryPaint(f, func(ctx context.Context, paint documentPaintAction, timeout time.Duration) error {
			paintCalls.Add(1)
			if paint.loaderID == "before-offer" {
				return errors.New(cause)
			}
			return previous(ctx, timeout, paint)
		})
		go f.watch.processEvents()
		close(f.paint)
		enqueueRecoveryDocument(f, f.watch, "before-offer")
		synctest.Wait()
		<-time.After(2 * pagePicturePaintWindow)
		synctest.Wait()
		require.Equal(t, int32(2), paintCalls.Load(), "offer fixture needs both before-request paint rounds to fail first")
		require.True(t, documentChangeOpen(f.cs), "the exhausted page change must stay open")
		require.False(t, f.cs.FrameState().Ready)
		require.False(t, f.watch.failed.Load(), "exhausting both paint rounds is not watch overflow")
		matchesOldFailure := func(line string) bool { return strings.Contains(line, cause) || documentPaintTimedOut(line) }
		require.Equal(t, 2, countDocumentDiagnostics(t, logs, matchesOldFailure), "fixture must observe both failed rounds")

		// Use the measurement entry point the offer handler actually calls.
		// This test does not send an offer or simulate an attachment change.
		err := f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs)
		t.Logf("offer geometry refresh returned: %v", err)
		for range 2 {
			<-time.After(2 * pagePicturePaintWindow)
			synctest.Wait()
			require.Equal(t, int32(2), paintCalls.Load(), "measuring the same capture for an offer must not start a third paint round")
			require.Equal(t, 2, countDocumentDiagnostics(t, logs, matchesOldFailure), "offer measurement must not log another failed round")
			require.True(t, documentChangeOpen(f.cs), "offer measurement must not finish the exhausted page change")
			require.False(t, f.cs.FrameState().Ready, "offer measurement must not confirm an unchecked picture")
		}

		enqueueRecoveryDocument(f, f.watch, "actual-next-page")
		synctest.Wait()
		require.Equal(t, int32(3), paintCalls.Load(), "a real new navigation must reach a fresh paint on the same watch")
		confirmOneRecoveryPicture(t, f)
	})
}

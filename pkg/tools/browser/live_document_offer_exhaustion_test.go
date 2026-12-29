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

func newAttachedDocumentOfferFixture(t *testing.T) *documentEventFixture {
	t.Helper()
	f := newDocumentEventFixture(t)
	establishDocumentAttachmentFixture(t, f)
	attachToEstablishedDocumentView(t, f, "offer-viewer")
	require.Same(t, f.watch, currentDocumentWatch(f), "the seeded watch must be the one serving the attached viewer")
	f.lv.mu.Lock()
	active, viewers := f.lv.isActiveLocked(), len(f.lv.viewers)
	f.lv.mu.Unlock()
	require.True(t, active, "the attached view must be eligible to replace a stopped watch")
	require.Equal(t, 1, viewers, "an actual viewer must be attached")
	return f
}

func TestLiveDocumentOfferRefreshDoesNotRestartExhaustedPaint(t *testing.T) {
	const cause = "Chrome did not answer the paint for the page before the offer"
	logs := recordDocumentDiagnostics(t)
	synctest.Test(t, func(t *testing.T) {
		f := newAttachedDocumentOfferFixture(t)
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
		require.True(t, f.watch.ended(), "setup must distinguish exhausted paint from a healthy watch")
		matchesOldFailure := func(line string) bool { return strings.Contains(line, cause) || documentPaintTimedOut(line) }
		require.Equal(t, 2, countDocumentDiagnostics(t, logs, matchesOldFailure), "fixture must observe both failed rounds")

		// Use the same measurement entry point as the offer handler, twice
		// without detaching the viewer or changing its current page.
		for range 2 {
			require.NoError(t, f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs))
			<-time.After(2 * pagePicturePaintWindow)
			synctest.Wait()
			require.Same(t, f.watch, currentDocumentWatch(f), "offer measurement must not replace the exhausted watch")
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

func TestLiveDocumentOfferRefreshReplacesOverflowedWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newAttachedDocumentOfferFixture(t)
		overflowDocumentEventQueue(t, f)
		require.True(t, documentChangeOpen(f.cs), "overflow must leave an open page change before the offer")
		require.Same(t, f.watch, currentDocumentWatch(f), "the stopped watch must not renew itself")
		close(f.paint)
		require.NoError(t, f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs))
		synctest.Wait()
		next := currentDocumentWatch(f)
		require.NotNil(t, next, "the active view must regain page observation")
		require.NotSame(t, f.watch, next, "an offer must replace the overflowed watch")
		require.NoError(t, next.ctx.Err(), "the replacement watch must be live")
		require.True(t, f.watch.failed.Load(), "the old overflowed watch must remain stopped")
		f.lv.mu.Lock()
		_, attached := f.lv.viewers["offer-viewer"]
		f.lv.mu.Unlock()
		require.True(t, attached, "offer recovery must not replace the attachment")
	})
}

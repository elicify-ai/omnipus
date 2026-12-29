package browser

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLiveDocumentRetryWorksAsSoonAsSecondPaintFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		establishDocumentAttachmentFixture(t, f)
		detach := attachToEstablishedDocumentView(t, f, "retrying")
		attachToEstablishedDocumentView(t, f, "remaining")
		close(f.paint)
		failures := make(chan time.Time, 2)
		var attempts atomic.Int32
		previous := f.lv.runCDP
		observeRecoveryPaint(f, func(ctx context.Context, paint documentPaintAction, timeout time.Duration) error {
			if paint.loaderID == "awaiting-retry" && attempts.Add(1) <= 2 {
				failures <- time.Now()
				return errors.New("Chrome answered with a page paint error")
			}
			return previous(ctx, timeout, paint)
		})
		go f.watch.processEvents()
		start := time.Now()
		enqueueRecoveryDocument(f, f.watch, "awaiting-retry")
		synctest.Wait()
		if len(failures) == 1 {
			<-time.After(pagePicturePaintWindow)
			synctest.Wait()
		}
		require.Len(t, failures, 2, "fixture needs two early failed paint replies before Retry")
		<-failures
		secondFailure := <-failures
		require.Equal(t, int32(2), attempts.Load(), "no paint may begin before Retry once both rounds fail")
		require.Empty(t, documentRecaptures(f), "neither failed reply can request a picture")
		require.True(t, documentChangeOpen(f.cs), "the failed page must still be open for Retry")
		require.False(t, f.cs.FrameState().Ready)
		detach()
		f.lv.mu.Lock()
		_, remaining := f.lv.viewers["remaining"]
		f.lv.mu.Unlock()
		require.True(t, remaining, "the other viewer must still be attached when Retry joins")
		attachToEstablishedDocumentView(t, f, "retrying")
		synctest.Wait()
		require.Less(t, time.Since(start), 2*pagePicturePaintWindow, "the Retry must work before the second window could expire")
		require.Less(t, time.Since(secondFailure), pagePicturePaintWindow, "the test must not wait out the second window")
		requests := documentRecaptures(f)
		require.Len(t, requests, 1, "Retry with another viewer attached must request a picture as soon as the second round fails")
		confirmRetryAttachmentPicture(t, f, requests[0], f.before, 91)

		watch := currentDocumentWatch(f)
		require.NotNil(t, watch)
		before := f.cs.FrameState()
		enqueueRecoveryDocument(f, watch, "page-after-early-retry")
		synctest.Wait()
		requests = documentRecaptures(f)
		require.Len(t, requests, 2, "the successfully retried view must follow the next main-page change")
		confirmRetryAttachmentPicture(t, f, requests[1], before, 92)
	})
}

func TestLiveDocumentAttachingLeavesRunningSecondPaintAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		establishDocumentAttachmentFixture(t, f)
		attachToEstablishedDocumentView(t, f, "remaining")
		close(f.paint)
		checks := make(chan context.Context, 4)
		reply := make(chan struct{})
		release := sync.OnceFunc(func() { close(reply) })
		defer release()
		var attempts atomic.Int32
		previous := f.lv.runCDP
		observeRecoveryPaint(f, func(ctx context.Context, paint documentPaintAction, timeout time.Duration) error {
			first := attempts.Add(1) == 1
			select {
			case checks <- ctx:
			default:
				return errors.New("unexpected additional paint check while attached")
			}
			if first {
				return errors.New("Chrome answered the first paint with an error")
			}
			select {
			case <-reply:
				return previous(ctx, timeout, paint)
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		go f.watch.processEvents()
		enqueueRecoveryDocument(f, f.watch, "round-two-running")
		synctest.Wait()
		if len(checks) == 1 {
			<-time.After(pagePicturePaintWindow)
			synctest.Wait()
		}
		require.Len(t, checks, 2, "fixture needs a second paint reply held in flight before Attach")
		<-checks
		second := <-checks
		require.NoError(t, second.Err(), "the current round must still be running")
		require.True(t, documentChangeOpen(f.cs))
		before := f.cs.FrameState()
		attachToEstablishedDocumentView(t, f, "joining")
		synctest.Wait()
		require.Same(t, f.watch, currentDocumentWatch(f), "joining replaced the watch while its second paint was still running")
		require.NoError(t, second.Err(), "joining canceled the in-flight second paint")
		require.Equal(t, before, f.cs.FrameState(), "joining opened a competing page change")
		require.Empty(t, checks, "joining started another paint check")
		require.Empty(t, documentRecaptures(f), "joining requested an unchecked picture")
		// Release the exact blocked attempt, not a third retry.
		release()
		synctest.Wait()
		confirmOneRecoveryPicture(t, f)
		require.Empty(t, checks, "completing the second check opened another round")
	})
}

func confirmRetryAttachmentPicture(t *testing.T, f *documentEventFixture, request, before CaptureFrameState, timestamp uint32) {
	t.Helper()
	require.Greater(t, request.Generation, before.Generation)
	require.Equal(t, before.TargetID, request.TargetID)
	require.False(t, f.cs.FrameState().Ready, "requesting a picture did not confirm it")
	require.True(t, f.cs.CommitFrameBoundary(request.Generation, request.TargetID, timestamp), "the requested newest picture must be accepted")
	confirmed := f.cs.FrameState()
	require.True(t, confirmed.Ready)
	require.Equal(t, request.Generation, confirmed.Generation)
	require.False(t, documentChangeOpen(f.cs), "the confirmed picture must finish its page change")
}

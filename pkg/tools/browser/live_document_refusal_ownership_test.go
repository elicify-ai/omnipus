package browser

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"
)

func TestDocumentRefusalDoesNotRequestAnotherPictureDuringIngestReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const settle = 100 * time.Millisecond
		shrinkRecoveryTiming(t, settle, settle)
		f := newDocumentEventFixture(t)
		health := &healthRecorder{}
		f.cs.SetOnVideoHealth(health.observe)
		old, cancelOld := context.WithCancel(context.Background())
		defer cancelOld()
		attempts := make(chan CaptureFrameState, 12)
		refuse := make(chan struct{}, 1)
		defer close(refuse)
		_, oldEpoch, err := f.cs.BindIngestRecaptureContext(old, ignoreDocumentRefusalTestControl,
			func(_ context.Context, frame CaptureFrameState, _ func() bool) error {
				attempts <- frame
				<-refuse
				return errors.New("encoder disconnected before accepting the picture")
			}, func() {})
		require.NoError(t, err)
		startDocumentRefusalTestFrame(f, "next")
		close(f.paint)
		synctest.Wait()
		refused := nextDocumentRefusalTestFrame(t, attempts)
		require.Equal(t, f.cs.FrameState(), refused)

		cancelOld()
		f.cs.UnbindIngest(oldEpoch)
		refuse <- struct{}{}
		synctest.Wait()
		require.Empty(t, attempts, "the retired ingest must not receive another picture request")

		fresh, cancelFresh := context.WithCancel(context.Background())
		defer cancelFresh()
		_, newEpoch, err := f.cs.BindIngestRecaptureContext(fresh, ignoreDocumentRefusalTestControl,
			func(_ context.Context, frame CaptureFrameState, current func() bool) error {
				if !current() {
					return context.Canceled
				}
				attempts <- frame
				return nil
			}, func() {})
		require.NoError(t, err)
		require.Greater(t, newEpoch, oldEpoch)
		// Issue the normal binding-owned request. The gateway wire test separately
		// drives the production socket path that makes this call on connect.
		require.True(t, f.cs.RecaptureFrameContext(fresh, refused))
		require.Equal(t, refused, nextDocumentRefusalTestFrame(t, attempts))
		time.Sleep(2 * settle)
		synctest.Wait()
		require.Empty(t, attempts, "the new connection's request must not be joined by a document retry")
		require.True(t, f.cs.CommitFrameBoundary(refused.Generation, refused.TargetID, 99))
		time.Sleep(15 * time.Second)
		synctest.Wait()
		require.Empty(t, attempts, "confirmation must end any pending requests")
		require.Zero(t, health.count(VideoHealthUnrecoverable))
	})
}

func TestRefusedSupersededDocumentPictureDoesNotStartRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		shrinkRecoveryTiming(t, 100*time.Millisecond, 100*time.Millisecond)
		f := newDocumentEventFixture(t)
		health := &healthRecorder{}
		f.cs.SetOnVideoHealth(health.observe)
		attempts := make(chan CaptureFrameState, 12)
		refuse := make(chan struct{}, 1)
		defer close(refuse)
		var first atomic.Bool
		_, _, err := f.cs.BindIngestRecaptureContext(context.Background(), ignoreDocumentRefusalTestControl,
			func(_ context.Context, frame CaptureFrameState, current func() bool) error {
				if !current() {
					return context.Canceled
				}
				attempts <- frame
				if first.CompareAndSwap(false, true) {
					<-refuse // Return the older refusal only after a newer picture wins.
					return errors.New("encoder refused the superseded picture")
				}
				return nil
			}, func() {})
		require.NoError(t, err)
		startDocumentRefusalTestFrame(f, "first")
		close(f.paint)
		synctest.Wait()
		old := nextDocumentRefusalTestFrame(t, attempts)
		startDocumentRefusalTestFrame(f, "replacement")
		synctest.Wait()
		fresh := nextDocumentRefusalTestFrame(t, attempts)
		require.Greater(t, fresh.Generation, old.Generation)
		require.True(t, f.cs.CommitFrameBoundary(fresh.Generation, fresh.TargetID, 99))
		confirmed := f.cs.FrameState()
		refuse <- struct{}{}
		time.Sleep(15 * time.Second)
		synctest.Wait()
		require.Empty(t, attempts, "a refused superseded picture must not trigger any repeat")
		require.Equal(t, confirmed, f.cs.FrameState(), "the older refusal must not undo newer picture proof")
		require.Zero(t, health.count(VideoHealthRecovering))
		require.Zero(t, health.count(VideoHealthUnrecoverable))
	})
}

func ignoreDocumentRefusalTestControl(string, *string, int, int, int) error { return nil }

func startDocumentRefusalTestFrame(f *documentEventFixture, loader cdp.LoaderID) {
	f.watch.onEvent(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: loader})
	f.commit(loader)
}

func nextDocumentRefusalTestFrame(t *testing.T, attempts <-chan CaptureFrameState) CaptureFrameState {
	t.Helper()
	select {
	case frame := <-attempts:
		return frame
	default:
		t.Fatal("the measured document never reached the encoder request boundary")
		return CaptureFrameState{}
	}
}

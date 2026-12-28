package browser

// The page that films the tab can lose its connection for a moment and comes back
// by itself. Then it asks for the picture that is due. A page change that ends in
// that moment is not a failure; one whose picture never comes is.

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"
)

// encoderGap ends a page change while no encoder is connected, and gives what
// the open live view was told.
func encoderGap(t *testing.T) (*documentEventFixture, CaptureFrameState, chan string) {
	t.Helper()
	f := newDocumentEventFixture(t)
	statuses := make(chan string, 4)
	f.lv.statusSinks = map[string]StatusSink{"viewer": func(message string) { statuses <- message }}
	f.watch.ctx, f.watch.cancel = context.WithCancel(f.watch.ctx)
	t.Cleanup(f.watch.cancel)
	f.watch.onEvent(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: "first"})
	f.commit("first")
	<-f.paintEntered
	epoch, _ := f.cs.CurrentIngestBinding()
	f.cs.UnbindIngest(epoch)
	close(f.paint)
	synctest.Wait()
	due := f.cs.FrameState()
	require.Equal(t, 1000, due.Width, "premise: the new page was measured")
	require.Empty(t, f.commands, "premise: nobody could be asked for its picture")
	return f, due, statuses
}

// encoderReturns connects an encoder and asks for the due picture, as the
// gateway does for each new connection.
func encoderReturns(t *testing.T, f *documentEventFixture) {
	t.Helper()
	_, _, err := f.cs.BindIngestRecaptureContext(context.Background(),
		func(string, *string, int, int, int) error { return nil },
		func(context.Context, CaptureFrameState, func() bool) error { return nil }, func() {})
	require.NoError(t, err)
	require.True(t, f.cs.RecaptureFrameContext(context.Background(), f.cs.FrameState()))
}

func TestLiveDocumentEncoderGapIsNoFailureWhenThePictureComes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, due, statuses := encoderGap(t)
		require.Empty(t, statuses, "reported a failure although the encoder can still come back")
		time.Sleep(time.Second)
		encoderReturns(t, f)
		require.True(t, f.cs.CommitFrameBoundary(due.Generation, due.TargetID, 91))
		time.Sleep(2 * documentPaintTimeout)
		synctest.Wait()
		require.Empty(t, statuses, "reported a failure although the picture came")
	})
}

// The next connection can be there before anybody looks at why the picture was refused.
func TestLiveDocumentEncoderBackAtTheRefusalIsNoFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		statuses := make(chan string, 4)
		f.lv.statusSinks = map[string]StatusSink{"viewer": func(message string) { statuses <- message }}
		f.atSend = func() { encoderReturns(t, f) }
		f.watch.onEvent(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: "first"})
		f.commit("first")
		<-f.paintEntered
		lost, _ := f.cs.CurrentIngestBinding()
		close(f.paint)
		synctest.Wait()
		due := f.cs.FrameState()
		require.Len(t, f.commands, 1, "premise: the lost connection was asked")
		back, _ := f.cs.CurrentIngestBinding()
		require.Greater(t, back, lost, "premise: the next connection is there")
		require.Empty(t, statuses, "reported a failure although the next connection asked for the picture")
		require.True(t, f.cs.CommitFrameBoundary(due.Generation, due.TargetID, 91))
		time.Sleep(2 * documentPaintTimeout)
		synctest.Wait()
		require.Empty(t, statuses, "reported a failure although the picture came")
	})
}

func TestLiveDocumentEncoderGapReportsAPictureThatNeverComes(t *testing.T) {
	for name, returns := range map[string]bool{"encoder stays away": false, "encoder returns without a picture": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, _, statuses := encoderGap(t)
				if returns {
					time.Sleep(time.Second)
					encoderReturns(t, f)
				}
				time.Sleep(documentPaintTimeout + time.Second)
				synctest.Wait()
				require.Len(t, statuses, 1, "a missing picture must be reported once")
				require.Equal(t, liveDocumentRefreshFailureMessage, <-statuses)
				time.Sleep(2 * documentPaintTimeout)
				synctest.Wait()
				require.Empty(t, statuses, "reported the same missing picture again")
			})
		})
	}
}

// Only a capture that reconnects is waited for. Any other refusal is told at once.
func TestLiveDocumentRefusedPictureIsReportedAtOnceWhileConnected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		statuses := make(chan string, 4)
		f.lv.statusSinks = map[string]StatusSink{"viewer": func(message string) { statuses <- message }}
		_, _, err := f.cs.BindIngestRecaptureContext(context.Background(),
			func(string, *string, int, int, int) error { return nil },
			func(context.Context, CaptureFrameState, func() bool) error { return errors.New("refused") }, func() {})
		require.NoError(t, err)
		f.watch.onEvent(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: "first"})
		f.commit("first")
		<-f.paintEntered
		close(f.paint)
		synctest.Wait()
		require.Len(t, statuses, 1, "the refusal was held back")
		require.Equal(t, liveDocumentRefreshFailureMessage, <-statuses)
	})
}

// While the picture is awaited, something else can take its place.
func TestLiveDocumentEncoderGapIsSilentWhenThePictureIsNoLongerDue(t *testing.T) {
	newerPage := func(f *documentEventFixture) {
		f.watch.onEvent(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: "second"})
	}
	for _, tc := range []struct {
		name  string
		after time.Duration
		then  func(*documentEventFixture)
	}{
		{"a newer page loads", time.Second, newerPage},
		{"a newer page loads just before the end", documentPaintTimeout - 5*time.Millisecond, newerPage},
		{"the watch ends", time.Second, func(f *documentEventFixture) { f.watch.cancel() }},
		{"the capture stops", time.Second, func(f *documentEventFixture) { f.mgr.ClearCaptureSession(f.cs) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, _, statuses := encoderGap(t)
				time.Sleep(tc.after)
				tc.then(f)
				time.Sleep(2 * documentPaintTimeout)
				synctest.Wait()
				require.Empty(t, statuses, "reported a picture that nobody waits for any more")
			})
		})
	}
}

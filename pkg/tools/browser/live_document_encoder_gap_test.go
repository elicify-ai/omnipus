package browser

// The page that films the tab can lose its connection for a moment and comes back
// by itself. Then it asks for the picture that is due. A page change that ends in
// that moment is not a failure; one whose picture never comes is.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/page"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const documentRefreshDiagnostic = "live view document refresh failed"

// Match the native message field, not a string appearing in another record.
// Return the causes so a failed assertion also shows what was logged.
func documentRefreshFailureCauses(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var causes []string
	for line := range strings.SplitSeq(string(data), "\n") {
		if line == "" {
			continue
		}
		var entry struct {
			Message string `json:"message"`
			Cause   string `json:"error"`
		}
		require.NoError(t, json.Unmarshal([]byte(line), &entry), "native log record must be readable")
		if entry.Message == documentRefreshDiagnostic {
			causes = append(causes, entry.Cause)
		}
	}
	return causes
}

func observeAttachedDocumentText(t *testing.T, f *documentEventFixture) <-chan string {
	t.Helper()
	establishDocumentAttachmentFixture(t, f)
	// The hand-built viewport fixture omits the status registry that a
	// production LiveView initializes before attaching its first viewer.
	f.lv.statusSinks = make(map[string]StatusSink)
	statuses := make(chan string, 16)
	_, err := f.reg.AttachContext(context.Background(), testSessionID, "viewer", func(message string) { statuses <- message }, nil, nil)
	require.NoError(t, err, "the status recorder must belong to a real attached viewer")
	t.Cleanup(func() { f.reg.Detach(testSessionID, "viewer") })
	return statuses
}

// encoderGap ends a page change while no encoder is connected, and gives what
// the open live view was told.
func encoderGap(t *testing.T) (*documentEventFixture, CaptureFrameState, <-chan string) {
	t.Helper()
	f := newDocumentEventFixture(t)
	statuses := observeAttachedDocumentText(t, f)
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
	logs := recordDocumentDiagnostics(t)
	synctest.Test(t, func(t *testing.T) {
		f, due, statuses := encoderGap(t)
		assert.Empty(t, statuses, "reported a failure although the encoder can still come back")
		assert.Empty(t, documentRefreshFailureCauses(t, logs), "logged a failure while the capture could still reconnect")
		<-time.After(time.Second)
		encoderReturns(t, f)
		require.True(t, f.cs.CommitFrameBoundary(due.Generation, due.TargetID, 91))
		<-time.After(2 * pagePicturePaintWindow)
		synctest.Wait()
		assert.Empty(t, statuses, "reported a failure although the picture came")
		assert.Empty(t, documentRefreshFailureCauses(t, logs), "logged a document refresh failure although the picture came")
	})
}

// The next connection can be there before anybody looks at why the picture was refused.
func TestLiveDocumentEncoderBackAtTheRefusalIsNoFailure(t *testing.T) {
	logs := recordDocumentDiagnostics(t)
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		statuses := observeAttachedDocumentText(t, f)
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
		assert.Empty(t, statuses, "reported a failure although the next connection asked for the picture")
		assert.Empty(t, documentRefreshFailureCauses(t, logs), "logged a failure although the new connection asked for the picture")
		require.True(t, f.cs.CommitFrameBoundary(due.Generation, due.TargetID, 91))
		<-time.After(2 * pagePicturePaintWindow)
		synctest.Wait()
		assert.Empty(t, statuses, "reported a failure although the picture came")
		assert.Empty(t, documentRefreshFailureCauses(t, logs), "logged a document refresh failure although the picture came")
	})
}

func TestLiveDocumentEncoderGapLogsAPictureThatNeverComes(t *testing.T) {
	for name, returns := range map[string]bool{"encoder stays away": false, "encoder returns without a picture": true} {
		t.Run(name, func(t *testing.T) {
			logs := recordDocumentDiagnostics(t)
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				f, _, statuses := encoderGap(t)
				if returns {
					<-time.After(time.Second)
					encoderReturns(t, f)
				}
				<-time.After(time.Until(start.Add(pagePicturePaintWindow - time.Nanosecond)))
				synctest.Wait()
				assert.Empty(t, statuses, "reconnect sent viewer text before 15 s")
				assert.Empty(t, documentRefreshFailureCauses(t, logs), "reconnect logged the missing picture before 15 s")
				<-time.After(time.Nanosecond)
				synctest.Wait()
				assert.Empty(t, statuses, "a missing picture is not viewer text at 15 s")
				causes := documentRefreshFailureCauses(t, logs)
				if assert.Len(t, causes, 1, "the reconnect failure must be logged exactly once at 15 s") {
					assert.True(t, strings.HasSuffix(causes[0], "while the capture was reconnecting"), "wrong reconnect cause: %q", causes[0])
				}
				<-time.After(2 * pagePicturePaintWindow)
				synctest.Wait()
				assert.Empty(t, statuses, "a continuing missing picture is not viewer text")
				assert.Equal(t, causes, documentRefreshFailureCauses(t, logs), "logged the same missing picture again or belatedly")
			})
		})
	}
}

// Only a capture that reconnects is waited for. A connected refusal is logged at once.
func TestLiveDocumentRefusedPictureIsLoggedAtOnceWhileConnected(t *testing.T) {
	logs := recordDocumentDiagnostics(t)
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		statuses := observeAttachedDocumentText(t, f)
		_, _, err := f.cs.BindIngestRecaptureContext(context.Background(),
			func(string, *string, int, int, int) error { return nil },
			func(context.Context, CaptureFrameState, func() bool) error { return errors.New("refused") }, func() {})
		require.NoError(t, err)
		f.watch.onEvent(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: "first"})
		f.commit("first")
		<-f.paintEntered
		start := time.Now()
		close(f.paint)
		synctest.Wait()
		require.Equal(t, start, time.Now(), "no virtual time may elapse before the first refusal is logged")
		assert.Empty(t, statuses, "the connected refusal must not be sent as viewer text")
		causes := documentRefreshFailureCauses(t, logs)
		if assert.Len(t, causes, 1, "the connected refusal must be logged immediately and exactly once") {
			assert.Equal(t, "document recapture was not admitted", strings.TrimPrefix(causes[0], "browser live: "), "wrong connected refusal cause")
		}
		<-time.After(4 * pagePicturePaintWindow)
		synctest.Wait()
		assert.Empty(t, statuses, "the repeats must not send viewer text for the refusal")
		assert.Equal(t, causes, documentRefreshFailureCauses(t, logs), "repeats must not duplicate the original document diagnostic")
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
		{"a newer page loads just before the end", pagePicturePaintWindow - 5*time.Millisecond, newerPage},
		{"the watch ends", time.Second, func(f *documentEventFixture) { f.watch.cancel() }},
		{"the capture stops", time.Second, func(f *documentEventFixture) { f.mgr.ClearCaptureSession(f.cs) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := recordDocumentDiagnostics(t)
			synctest.Test(t, func(t *testing.T) {
				f, _, statuses := encoderGap(t)
				<-time.After(tc.after)
				tc.then(f)
				<-time.After(2 * pagePicturePaintWindow)
				synctest.Wait()
				assert.Empty(t, statuses, "reported a picture that nobody waits for any more")
				assert.Empty(t, documentRefreshFailureCauses(t, logs), "logged a document refresh failure for a picture that is no longer due")
			})
		})
	}
}

// phoneView sets the phone view, as the agent does before it opens a page.
func phoneView(f *documentEventFixture) *tools.ToolResult {
	phone := viewPresets["phone"]
	f.measuredW, f.measuredH, f.measuredScale = phone.width, phone.height, 1
	turn := parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID)
	return (&NavigateTool{}).applySetup(turn, f.mgr, testSessionID, f.lv.tabCtx, tabSetup{view: &viewRequest{view: phone}})
}

// The agent sets the phone view while no encoder is connected. The page has its
// new size then, so the call must not answer that no page was opened.
func TestLiveDocumentEncoderGapDoesNotRefuseTheView(t *testing.T) {
	f := newDocumentEventFixture(t)
	epoch, _ := f.cs.CurrentIngestBinding()
	f.cs.UnbindIngest(epoch)

	failure := phoneView(f)

	frame, phone := f.cs.FrameState(), viewPresets["phone"]
	require.Equal(t, phone.width, frame.Width, "premise: the page has the width of the phone")
	require.Equal(t, phone.height, frame.Height, "premise: the page has the height of the phone")
	if failure != nil {
		t.Fatalf("the view holds, but the call was refused: %s", failure.ForLLM)
	}
	encoderReturns(t, f)
}

// A connected encoder that refuses the picture is a failure of the call.
func TestLiveDocumentRefusedPictureRefusesTheViewWhileConnected(t *testing.T) {
	f := newDocumentEventFixture(t)
	_, _, err := f.cs.BindIngestRecaptureContext(context.Background(),
		func(string, *string, int, int, int) error { return nil },
		func(context.Context, CaptureFrameState, func() bool) error { return errors.New("refused") }, func() {})
	require.NoError(t, err)

	failure := phoneView(f)

	require.NotNil(t, failure, "the refusal was hidden")
	require.Contains(t, failure.ForLLM, "the view could not be set, so no page was opened: browser live: measured recapture was not admitted")
}

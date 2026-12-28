package browser

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

const pagePicturePaintWindow = 15 * time.Second
const obsoletePagePictureError = "The browser could not confirm the new page picture"

// Capture the real process-wide native sink; callers are serial. A unique
// control record ensures that checking for silence never uses a dead sink.
func recordDocumentDiagnostics(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "browser.log")
	previous := logger.GetLevel()
	logger.SetLevel(logger.INFO)
	t.Cleanup(func() { logger.DisableFileLogging(); logger.SetLevel(previous) })
	require.NoError(t, logger.EnableFileLogging(path))
	const control = "document diagnostic capture control"
	logger.WarnC("browser", control)
	require.Equal(t, 1, countDocumentDiagnostics(t, path, func(line string) bool { return strings.Contains(line, control) }))
	return path
}

func countDocumentDiagnostics(t *testing.T, path string, matches func(string) bool) int {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	n := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		if matches(line) {
			n++
		}
	}
	return n
}

func documentDiagnosticContains(cause string) func(string) bool {
	return func(line string) bool { return strings.Contains(line, cause) }
}

func documentPaintTimedOut(line string) bool {
	line = strings.ToLower(line)
	return strings.Contains(line, "deadline exceeded") ||
		(strings.Contains(line, "paint") || strings.Contains(line, "picture")) &&
			(strings.Contains(line, "in time") || strings.Contains(line, "timed out"))
}

func documentChangeOpen(cs *CaptureSession) bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	return cs.documentPendingLocked()
}

func documentRecaptures(f *documentEventFixture) []CaptureFrameState {
	f.viewportFrameFixture.mu.Lock()
	defer f.viewportFrameFixture.mu.Unlock()
	return slices.Clone(f.commands)
}

func startRecoveryDocument(f *documentEventFixture, loader cdp.LoaderID) {
	f.watch.onEvent(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: loader})
	f.commit(loader)
}

func confirmOneRecoveryPicture(t *testing.T, f *documentEventFixture) {
	t.Helper()
	requests := documentRecaptures(f)
	require.Len(t, requests, 1, "exactly one new picture must be requested after successful paint")
	request := requests[0]
	require.Equal(t, f.before.TargetID, request.TargetID)
	require.Greater(t, request.Generation, f.before.Generation)
	require.Equal(t, 1000, request.Width)
	require.Equal(t, 700, request.Height)
	require.Equal(t, 1.25, request.Scale)
	require.False(t, f.cs.FrameState().Ready, "requesting a picture did not yet confirm it")
	require.True(t, f.cs.CommitFrameBoundary(request.Generation, request.TargetID, 91), "the second round's picture must be acceptable")
	confirmed := f.cs.FrameState()
	require.True(t, confirmed.Ready)
	require.Equal(t, request.Generation, confirmed.Generation)
	require.Equal(t, request.TargetID, confirmed.TargetID)
	require.False(t, documentChangeOpen(f.cs), "confirming the picture must finish the page change")
}

func recordDocumentViewers(f *documentEventFixture) func(string) []string {
	var mu sync.Mutex
	messages := make(map[string][]string)
	f.lv.statusSinks = make(map[string]StatusSink)
	for _, viewer := range []string{"first-viewer", "second-viewer"} {
		f.lv.viewers[viewer] = struct{}{}
		f.lv.statusSinks[viewer] = func(message string) {
			mu.Lock()
			messages[viewer] = append(messages[viewer], message)
			mu.Unlock()
		}
	}
	return func(viewer string) []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(messages[viewer])
	}
}

func requireNoObsoleteDocumentStatus(t *testing.T, messages func(string) []string, text string) {
	t.Helper()
	for _, viewer := range []string{"first-viewer", "second-viewer"} {
		for _, message := range messages(viewer) {
			require.NotContains(t, message, text, "%s received a log-only failure", viewer)
		}
	}
}

func observeRecoveryPaint(f *documentEventFixture, invoke func(context.Context, documentPaintAction, time.Duration) error) {
	previous := f.lv.runCDP
	f.lv.runCDP = func(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			if paint, ok := action.(documentPaintAction); ok {
				if err := invoke(ctx, paint, timeout); err != nil {
					return err
				}
				continue
			}
			if err := previous(ctx, timeout, action); err != nil {
				return err
			}
		}
		return nil
	}
}

func TestLiveDocumentRetriesBeforeRequestFailureAndConfirmsPicture(t *testing.T) {
	const noAnswer = "Chrome did not answer the document paint check"
	for _, tc := range []struct {
		name   string
		fail   func(context.Context) error
		budget time.Duration
		cause  func(string) bool
	}{
		{"paint_deadline", func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }, pagePicturePaintWindow, documentPaintTimedOut},
		{"chrome_did_not_answer", func(context.Context) error { return errors.New(noAnswer) }, 0, documentDiagnosticContains(noAnswer)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := recordDocumentDiagnostics(t)
			synctest.Test(t, func(t *testing.T) {
				f := newDocumentEventFixture(t)
				statuses := recordDocumentViewers(f)
				previous := f.lv.runCDP
				paintCalls := make(chan cdp.LoaderID, 4)
				allowSecond := make(chan struct{})
				var once sync.Once
				finish := func() { once.Do(func() { close(allowSecond) }) }
				defer finish()
				var first sync.Once
				observeRecoveryPaint(f, func(ctx context.Context, paint documentPaintAction, timeout time.Duration) error {
					isFirst := false
					first.Do(func() { isFirst = true })
					paintCalls <- paint.loaderID
					if isFirst {
						return tc.fail(ctx)
					}
					select {
					case <-allowSecond:
						return previous(ctx, timeout, paint)
					case <-ctx.Done():
						return ctx.Err()
					}
				})
				close(f.paint)
				startRecoveryDocument(f, "recoverable-page")
				synctest.Wait()
				if tc.budget > 0 {
					<-time.After(tc.budget - time.Nanosecond)
					synctest.Wait()
					require.Len(t, paintCalls, 1, "retry started before the first paint deadline")
					require.Empty(t, documentRecaptures(f), "unpainted page requested a picture")
					<-time.After(time.Nanosecond)
					synctest.Wait()
				} else if len(paintCalls) == 1 {
					// An unanswered check may retry immediately or at the round deadline.
					<-time.After(pagePicturePaintWindow)
					synctest.Wait()
				}
				require.Len(t, paintCalls, 2, "before-request failure must start exactly one automatic second paint round")
				require.Equal(t, cdp.LoaderID("recoverable-page"), <-paintCalls)
				require.Equal(t, cdp.LoaderID("recoverable-page"), <-paintCalls)
				require.Empty(t, documentRecaptures(f), "neither failed nor waiting paint may request a picture")
				finish()
				synctest.Wait()
				confirmOneRecoveryPicture(t, f)
				require.Empty(t, paintCalls, "successful recovery started another paint round")
				requireNoObsoleteDocumentStatus(t, statuses, obsoletePagePictureError)
				require.Equal(t, 1, countDocumentDiagnostics(t, logs, tc.cause), "the failed round's actual cause must be logged once")
			})
		})
	}
}

func TestLiveDocumentRetriesWhenFreshTabHasNoSize(t *testing.T) {
	logs := recordDocumentDiagnostics(t)
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		statuses := recordDocumentViewers(f)
		opened, err := f.mgr.OpenTab(testSessionID)
		require.NoError(t, err)
		require.True(t, opened.Active)
		fresh, target, err := f.mgr.activeTargetSnapshot(testSessionID)
		require.NoError(t, err)
		require.NotEqual(t, f.before.TargetID, string(target), "setup must use a genuinely new tab")
		ctx, cancel := context.WithCancel(fresh)
		defer cancel()
		f.lv.tabCtx, f.watch.target, f.watch.ctx, f.watch.cancel = fresh, fresh, ctx, cancel
		f.before, err = f.cs.BeginFrameTransition(string(target), 0, 0, 1)
		require.NoError(t, err)
		close(f.paint)
		previous := f.lv.runCDP
		var measurements atomic.Int32
		f.lv.runCDP = func(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
			for _, action := range actions {
				if geometry, ok := action.(viewportFrameGeometryAction); ok {
					if measurements.Add(1) == 1 {
						*geometry.width, *geometry.height, *geometry.scale = 0, 0, 1
						continue
					}
				}
				if err := previous(ctx, timeout, action); err != nil {
					return err
				}
			}
			return nil
		}
		startRecoveryDocument(f, "new-tab-document")
		synctest.Wait()
		if measurements.Load() == 1 {
			// Use the original paint deadline only to give a deferred retry a chance.
			<-time.After(pagePicturePaintWindow)
			synctest.Wait()
		}
		require.Equal(t, int32(2), measurements.Load(), "a newly opened tab with no usable size must get exactly one automatic remeasurement")
		confirmOneRecoveryPicture(t, f)
		requireNoObsoleteDocumentStatus(t, statuses, obsoletePagePictureError)
		require.Equal(t, 1, countDocumentDiagnostics(t, logs, documentDiagnosticContains("invalid measured viewport")), "the missing size must reach the native log")
	})
}

func TestLiveDocumentStopsAutomaticPaintAfterTwoFailedRounds(t *testing.T) {
	const cause = "Chrome failed both document paint checks"
	logs := recordDocumentDiagnostics(t)
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		statuses := recordDocumentViewers(f)
		attempts := make(chan cdp.LoaderID, 4)
		observeRecoveryPaint(f, func(_ context.Context, paint documentPaintAction, _ time.Duration) error {
			select {
			case attempts <- paint.loaderID:
			default:
				t.Error("paint repeated after exhaustion")
			}
			return errors.New(cause)
		})
		startRecoveryDocument(f, "unpaintable")
		synctest.Wait()
		<-time.After(3 * pagePicturePaintWindow)
		synctest.Wait()
		require.Len(t, attempts, 2, "two failed before-request rounds must leave the page pending without a third round")
		require.Equal(t, cdp.LoaderID("unpaintable"), <-attempts)
		require.Equal(t, cdp.LoaderID("unpaintable"), <-attempts)
		require.Empty(t, documentRecaptures(f), "failed round requested a picture")
		require.True(t, documentChangeOpen(f.cs), "the stalled page change must stay open for Retry")
		require.False(t, f.cs.FrameState().Ready)
		requireNoObsoleteDocumentStatus(t, statuses, obsoletePagePictureError)
		require.Equal(t, 2, countDocumentDiagnostics(t, logs, documentDiagnosticContains(cause)), "the same cause must be recorded once for each failed round")
	})
}

type heldDocumentPaint struct {
	loader cdp.LoaderID
	ctx    context.Context
	answer chan error
}

func TestLiveDocumentLatePaintFailureCannotStopSecondRound(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, attempts, release := holdDocumentPaintAnswers(t)
		defer release()
		startRecoveryDocument(f, "recoverable")
		synctest.Wait()
		require.Len(t, attempts, 1, "the first paint must have reached Chrome")
		first := <-attempts
		<-time.After(pagePicturePaintWindow)
		synctest.Wait()
		require.Len(t, attempts, 1, "a timed-out paint must start the second round even while first Chrome answer is held")
		second := <-attempts
		require.Equal(t, first.loader, second.loader)
		first.answer <- errors.New("late reply from the expired paint")
		synctest.Wait()
		require.NoError(t, second.ctx.Err(), "first round's late failure canceled the current second round")
		require.True(t, documentChangeOpen(f.cs))
		require.Empty(t, documentRecaptures(f), "neither the late failure nor the unanswered second paint may request a picture")
		second.answer <- nil
		synctest.Wait()
		confirmOneRecoveryPicture(t, f)
		require.Empty(t, attempts, "late reply started a third round")
	})
}

func TestLiveDocumentNewNavigationRetiresBothOldPaintRounds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, attempts, release := holdDocumentPaintAnswers(t)
		defer release()
		startRecoveryDocument(f, "old-page")
		synctest.Wait()
		require.Len(t, attempts, 1, "the first old-page paint must have reached Chrome")
		first := <-attempts
		<-time.After(pagePicturePaintWindow)
		synctest.Wait()
		require.Len(t, attempts, 1, "the intervening navigation must meet an active second old-page round")
		second := <-attempts
		startRecoveryDocument(f, "replacement-page")
		synctest.Wait()
		require.Len(t, attempts, 1, "the real page change must start only its own paint")
		newest := <-attempts
		require.Equal(t, cdp.LoaderID("replacement-page"), newest.loader)
		require.Error(t, first.ctx.Err(), "new navigation left the original expired round active")
		require.Error(t, second.ctx.Err(), "new navigation left the old second round active")
		first.answer <- errors.New("first old-page reply")
		second.answer <- errors.New("second old-page reply")
		synctest.Wait()
		require.NoError(t, newest.ctx.Err(), "late errors from old page stopped the replacement paint")
		require.Empty(t, documentRecaptures(f))
		newest.answer <- nil
		synctest.Wait()
		confirmOneRecoveryPicture(t, f)
		require.Empty(t, attempts, "retired page restarted after the replacement was painted")
	})
}

func holdDocumentPaintAnswers(t *testing.T) (*documentEventFixture, <-chan heldDocumentPaint, func()) {
	t.Helper()
	f := newDocumentEventFixture(t)
	previous := f.lv.runCDP
	attempts := make(chan heldDocumentPaint, 8)
	release := make(chan struct{})
	close(f.paint)
	observeRecoveryPaint(f, func(ctx context.Context, paint documentPaintAction, timeout time.Duration) error {
		attempt := heldDocumentPaint{loader: paint.loaderID, ctx: ctx, answer: make(chan error, 1)}
		select {
		case attempts <- attempt:
		case <-release:
			return context.Canceled
		}
		// The Chrome answer is in flight even if the request context expires.
		select {
		case err := <-attempt.answer:
			if err != nil {
				return err
			}
			return previous(ctx, timeout, paint)
		case <-release:
			return context.Canceled
		}
	})
	return f, attempts, func() { close(release) }
}

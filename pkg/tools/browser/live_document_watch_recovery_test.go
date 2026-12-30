package browser

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const waitingPageEvents = 128
const obsoleteWatchOverflowError = "The browser could not keep up with page changes"

func armDocumentEventQueue(t *testing.T, f *documentEventFixture) {
	t.Helper()
	ctx, cancel := context.WithCancel(f.watch.ctx)
	f.watch.ctx, f.watch.cancel = ctx, cancel
	f.watch.events = make(chan liveDocumentEvent, waitingPageEvents)
	t.Cleanup(cancel)
}

func overflowDocumentEventQueue(t *testing.T, f *documentEventFixture) {
	t.Helper()
	// The worker has not been released to consume a queued event. All 128
	// accepted events are genuine main-frame navigation starts.
	for i := range waitingPageEvents {
		f.watch.enqueue(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: cdp.LoaderID(fmt.Sprintf("waiting-%d", i))})
	}
	require.Len(t, f.watch.events, waitingPageEvents, "setup must fill every waiting slot")
	require.False(t, f.watch.failed.Load(), "a full queue is not an overflow until the next arrival")
	f.watch.enqueue(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: "overflow"})
	synctest.Wait()
	require.True(t, f.watch.failed.Load(), "the next arrival must stop the saturated watch")
}

func TestLiveDocumentOverflowOpensPageChangeWithoutRenewingWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		armDocumentEventQueue(t, f)
		require.True(t, f.cs.FrameState().Ready)
		require.False(t, documentChangeOpen(f.cs))
		overflowDocumentEventQueue(t, f)
		assert.False(t, f.cs.FrameState().Ready, "after overflow the old picture must no longer count as confirmed")
		assert.True(t, documentChangeOpen(f.cs), "overflow must open a page change for the panel")
		<-time.After(3 * pagePicturePaintWindow)
		synctest.Wait()
		require.Same(t, f.watch, currentDocumentWatch(f), "the stopped watch renewed itself without Attach or an offer")
		f.watch.enqueue(&page.EventFrameNavigated{Frame: &cdp.Frame{ID: "main", LoaderID: "after-overflow"}})
		synctest.Wait()
		require.True(t, f.watch.failed.Load(), "a new event must not itself recover the stopped watcher")
		require.Empty(t, documentRecaptures(f), "a stopped watch cannot ask for another picture by itself")
	})
}

func TestLiveDocumentGiveUpOpensPageChangeBeforePublishingFailure(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		establishDocumentAttachmentFixture(t, f)
		attachToEstablishedDocumentView(t, f, "overflow-viewer")
		// The production target lookup checks Err while holding the manager
		// lock, before giveUp can open the change on the capture.
		f.mgr.mu.Lock()
		tab := f.mgr.sessions[testSessionID].active()
		original := tab.ctx
		held := &documentSampledContext{Context: original, sampled: make(chan struct{}), resume: make(chan struct{})}
		tab.ctx = held
		f.mgr.mu.Unlock()
		f.watch.target = held
		t.Cleanup(func() {
			f.mgr.mu.Lock()
			tab.ctx = original
			f.mgr.mu.Unlock()
		})

		// Overflow cancels only the watch before handing off to giveUp.
		// The separate overflow row exercises the actual full queue.
		f.watch.cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			f.watch.giveUp()
		}()
		resume := sync.OnceFunc(func() { close(held.resume) })
		defer func() { resume(); <-done }()
		select {
		case <-held.sampled:
		case <-done:
			t.Fatal("give-up returned before sampling the active target")
		case <-time.After(pagePicturePaintWindow):
			t.Fatal("give-up did not reach active target lookup")
		}
		require.False(t, f.watch.failed.Load(), "a replacement must not be allowed while give-up is held before opening the page change")
		require.False(t, documentChangeOpen(f.cs), "the held target lookup must precede the page change")
		require.Equal(t, f.before, f.cs.FrameState(), "the picture changed before give-up opened its page change")

		resume()
		<-done
		require.True(t, documentChangeOpen(f.cs), "give-up must leave an open page change")
		frame := f.cs.FrameState()
		require.Greater(t, frame.Generation, f.before.Generation)
		require.False(t, frame.Ready, "the previously confirmed picture is no longer current")
		require.True(t, f.watch.failed.Load(), "only after the page change is opened may the next attachment replace this watch")
	})
}

func TestLiveDocumentOverflowCauseStaysInLog(t *testing.T) {
	logs := recordDocumentDiagnostics(t)
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		armDocumentEventQueue(t, f)
		messages := recordDocumentViewers(f)
		overflowDocumentEventQueue(t, f)
		for _, viewer := range []string{"first-viewer", "second-viewer"} {
			assert.NotContains(t, strings.Join(messages(viewer), "\n"), obsoleteWatchOverflowError, "%s received the retired page-watch overflow status", viewer)
		}
		require.Equal(t, 1, countDocumentDiagnostics(t, logs, func(line string) bool {
			line = strings.ToLower(line)
			return strings.Contains(line, "keep up with page changes") ||
				(strings.Contains(line, "document") || strings.Contains(line, "page")) &&
					(strings.Contains(line, "overflow") || strings.Contains(line, "queue full"))
		}), "the overflow cause must be logged exactly once")
	})
}

func TestLiveDocumentIrrelevantEventsCannotExhaustPageWatch(t *testing.T) {
	for _, row := range []struct {
		name  string
		event func(int) any
	}{
		{"non_document_failures", func(i int) any {
			kinds := [...]network.ResourceType{network.ResourceTypeImage, network.ResourceTypeScript, network.ResourceTypeOther}
			return &network.EventLoadingFailed{RequestID: network.RequestID(fmt.Sprintf("asset-%d", i)), Type: kinds[i%len(kinds)], ErrorText: "net::ERR_BLOCKED_BY_CLIENT"}
		}},
		{"completed_child_frames", func(i int) any {
			return &page.EventFrameNavigated{Frame: &cdp.Frame{ID: cdp.FrameID(fmt.Sprintf("child-%d", i)), ParentID: "main", LoaderID: "child-document"}}
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := newDocumentEventFixture(t)
				armDocumentEventQueue(t, f)
				for i := range 2 * waitingPageEvents {
					f.watch.enqueue(row.event(i))
				}
				synctest.Wait()
				require.False(t, f.watch.failed.Load(), "irrelevant event flood must not make the main-page watch give up")
				require.Equal(t, f.before, f.cs.FrameState(), "irrelevant events changed the confirmed main picture")
				go f.watch.processEvents()
				close(f.paint)
				enqueueRecoveryDocument(f, f.watch, "after-asset-flood")
				synctest.Wait()
				confirmOneRecoveryPicture(t, f)
			})
		})
	}
}

func TestLiveDocumentFailedDocumentLoadStillReachesPageWatch(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		armDocumentEventQueue(t, f)
		go f.watch.processEvents()
		f.watch.enqueue(&network.EventRequestWillBeSent{FrameID: "main", LoaderID: "next", RequestID: "main-request", Type: network.ResourceTypeDocument})
		synctest.Wait()
		require.True(t, documentChangeOpen(f.cs), "setup did not track the main document request")
		require.Empty(t, documentRecaptures(f))
		f.watch.enqueue(&network.EventLoadingFailed{RequestID: "main-request", Type: network.ResourceTypeDocument, Canceled: true, ErrorText: "net::ERR_ABORTED"})
		synctest.Wait()
		select {
		case <-f.paintEntered:
		default:
			t.Fatal("the tracked Document failure must reach unchanged-page paint recovery")
		}
		close(f.paint)
		synctest.Wait()
		confirmOneRecoveryPicture(t, f)
	})
}

func enqueueRecoveryDocument(f *documentEventFixture, w *liveDocumentWatch, loader cdp.LoaderID) {
	f.mu.Lock()
	f.loader = loader
	f.mu.Unlock()
	w.enqueue(&page.EventFrameStartedNavigating{FrameID: "main", LoaderID: loader})
	w.enqueue(&page.EventFrameNavigated{Frame: &cdp.Frame{ID: "main", LoaderID: loader}})
}

func currentDocumentWatch(f *documentEventFixture) *liveDocumentWatch {
	f.lv.mu.Lock()
	defer f.lv.mu.Unlock()
	return f.lv.documentWatch
}

func attachToEstablishedDocumentView(t *testing.T, f *documentEventFixture, viewer string) func() {
	t.Helper()
	err := f.reg.AttachContext(context.Background(), testSessionID, viewer, nil, nil)
	require.NoError(t, err)
	detach := sync.OnceFunc(func() { f.reg.Detach(testSessionID, viewer) })
	t.Cleanup(detach)
	return detach
}

func establishDocumentAttachmentFixture(t *testing.T, f *documentEventFixture) {
	t.Helper()
	// The shared viewport fixture starts from a confirmed picture with a
	// seeded document watch. Give its existing epoch and real registry the
	// same cancellation and manager ownership that an attachment supplies.
	f.reg.mgr = f.mgr
	listen, stop := context.WithCancel(f.lv.tabCtx)
	f.lv.lastKnownActiveCtx, f.lv.listenCtx, f.lv.stopListen = f.lv.tabCtx, listen, stop
	t.Cleanup(stop)
	watch, cancel := context.WithCancel(listen)
	f.watch.ctx, f.watch.cancel = watch, cancel
	t.Cleanup(cancel)
	f.watch.events = make(chan liveDocumentEvent, waitingPageEvents)
}

func TestLiveDocumentHealthySecondAttachmentPreservesConfirmedPicture(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newDocumentEventFixture(t)
		establishDocumentAttachmentFixture(t, f)
		attachToEstablishedDocumentView(t, f, "owner")
		require.True(t, f.before.Ready)
		attachToEstablishedDocumentView(t, f, "observer")
		synctest.Wait()
		require.Same(t, f.watch, currentDocumentWatch(f), "a healthy second viewer replaced current page observation")
		require.Equal(t, f.before, f.cs.FrameState(), "joining must preserve the owner's exact confirmed picture")
		require.False(t, documentChangeOpen(f.cs), "joining a healthy view opened a page change")
		require.Empty(t, documentRecaptures(f), "joining a healthy view requested a picture")
	})
}

func TestLiveDocumentRetryAttachesAndFollowsPageAgain(t *testing.T) {
	for _, exhaustedBy := range []string{"overflow", "paint_rounds"} {
		for _, viewerRemains := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/other_viewer=%t", exhaustedBy, viewerRemains), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					f := newDocumentEventFixture(t)
					f.mgr.cfg.LiveViewEnabled, f.mgr.cfg.TakeControlEnabled = true, true
					establishDocumentAttachmentFixture(t, f)
					detach := attachToEstablishedDocumentView(t, f, "departing")
					if viewerRemains {
						attachToEstablishedDocumentView(t, f, "remaining")
					}
					close(f.paint)
					clicks := observeRetryMouseCommands(f)
					if exhaustedBy == "overflow" {
						overflowDocumentEventQueue(t, f)
					} else {
						go f.watch.processEvents()
						failRetryFixturePaintRounds(t, f)
					}
					detach()
					attachToEstablishedDocumentView(t, f, "replacement")
					synctest.Wait()
					watch := currentDocumentWatch(f)
					require.NotNil(t, watch, "Retry did not install page observation")
					original := f.cs.FrameState()
					requests := len(documentRecaptures(f))
					enqueueRecoveryDocument(f, watch, "post-retry-page")
					synctest.Wait()
					rows := documentRecaptures(f)
					require.Len(t, rows, requests+1, "after Retry the next main-page change must request its own picture")
					picture := rows[requests]
					require.Greater(t, picture.Generation, original.Generation)
					require.Equal(t, f.before.TargetID, picture.TargetID)
					require.True(t, f.cs.CommitFrameBoundary(picture.Generation, picture.TargetID, 111))
					require.True(t, f.cs.FrameState().Ready)
					require.False(t, documentChangeOpen(f.cs))
					for _, kind := range []string{"mouse_down", "mouse_up"} {
						require.NoError(t, f.reg.InputContext(context.Background(), testSessionID, "replacement", LiveInput{Kind: kind, X: 40, Y: 40, HasXY: true, Button: "left"}))
					}
					require.Len(t, clicks, 2, "the post-confirmation click did not reach Chrome as one press and release")
					press, release := <-clicks, <-clicks
					require.Equal(t, input.DispatchMouseEventTypeMousePressed, press.Type)
					require.Equal(t, input.DispatchMouseEventTypeMouseReleased, release.Type)
					require.Equal(t, [4]float64{40, 40, 40, 40}, [4]float64{press.X, press.Y, release.X, release.Y})
				})
			})
		}
	}
}

func failRetryFixturePaintRounds(t *testing.T, f *documentEventFixture) {
	t.Helper()
	var failedRounds atomic.Int32
	previous := f.lv.runCDP
	observeRecoveryPaint(f, func(ctx context.Context, paint documentPaintAction, timeout time.Duration) error {
		if paint.loaderID == "before-retry-page" && failedRounds.Load() < 2 {
			failedRounds.Add(1)
			return errors.New("Chrome paint reply unavailable before Retry")
		}
		return previous(ctx, timeout, paint)
	})
	startRecoveryDocument(f, "before-retry-page")
	synctest.Wait()
	<-time.After(2 * pagePicturePaintWindow)
	synctest.Wait()
	require.Equal(t, int32(2), failedRounds.Load(), "Retry must be exercised after both automatic paint rounds failed")
	require.True(t, documentChangeOpen(f.cs))
	require.False(t, f.watch.failed.Load(), "paint exhaustion is not a watch overflow")
}

func observeRetryMouseCommands(f *documentEventFixture) <-chan input.DispatchMouseEventParams {
	clicks := make(chan input.DispatchMouseEventParams, 4)
	previous := f.lv.runCDP
	f.lv.runCDP = func(ctx context.Context, timeout time.Duration, actions ...tabAction) error {
		for _, action := range actions {
			if p, ok := commandParams[input.DispatchMouseEventParams](action); ok {
				select {
				case clicks <- *p:
				default:
					return errors.New("too many post-retry mouse commands")
				}
				continue
			}
			if err := previous(ctx, timeout, action); err != nil {
				return err
			}
		}
		return nil
	}
	return clicks
}

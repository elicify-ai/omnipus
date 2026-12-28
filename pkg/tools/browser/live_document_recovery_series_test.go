package browser

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	documentAutomaticRepeats      = 3
	documentAcceptedRequestWindow = 12 * time.Second           // An accepted send must not be duplicated while its picture is in flight.
	documentRecoveryObservation   = 4 * pagePicturePaintWindow // Beyond the full 12+16+20 s repeat window.
)

var errDocumentRecoveryTestRefusal = errors.New("test encoder refused the requested picture")

type documentRecoveryEncoder struct {
	mu       sync.Mutex
	requests []CaptureFrameState
	pending  int
	peak     int
}

// bind replaces only the encoder transport. Record all admitted requests, even
// refused ones, before releasing the callback or committing a boundary.
func (e *documentRecoveryEncoder) bind(t *testing.T, cs *CaptureSession, ctx context.Context, reply func(int, context.Context) error) uint64 {
	t.Helper()
	_, epoch, err := cs.BindIngestRecaptureContext(ctx, ignoreDocumentRefusalTestControl,
		func(ctx context.Context, frame CaptureFrameState, current func() bool) error {
			if !current() {
				return context.Canceled
			}
			e.mu.Lock()
			e.requests = append(e.requests, frame)
			n := len(e.requests)
			e.pending++
			e.peak = max(e.peak, e.pending)
			e.mu.Unlock()
			defer func() {
				e.mu.Lock()
				e.pending--
				e.mu.Unlock()
			}()
			return reply(n, ctx)
		}, func() {})
	require.NoError(t, err)
	return epoch
}

func (e *documentRecoveryEncoder) snapshot() []CaptureFrameState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.requests)
}

func (e *documentRecoveryEncoder) inFlight() (pending, peak int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.pending, e.peak
}

func acceptDocumentRecoveryRequest(int, context.Context) error { return nil }
func refuseDocumentRecoveryRequest(int, context.Context) error { return errDocumentRecoveryTestRefusal }

func newAttachedDocumentRecovery(t *testing.T) (*documentEventFixture, *documentRecoveryEncoder, *healthRecorder) {
	t.Helper()
	f := newDocumentEventFixture(t)
	establishDocumentAttachmentFixture(t, f)
	attachToEstablishedDocumentView(t, f, "watching")
	f.cs.AddViewer("watching")
	close(f.paint)
	health := &healthRecorder{}
	f.cs.SetOnVideoHealth(health.observe)
	return f, &documentRecoveryEncoder{}, health
}

func advanceDocumentRecovery(d time.Duration) {
	<-time.After(d)
	synctest.Wait()
}

func requireDocumentTerminal(t *testing.T, h *healthRecorder, due CaptureFrameState) VideoHealthEvent {
	t.Helper()
	require.Equal(t, 1, h.count(VideoHealthUnrecoverable), "exactly one unrecoverable notice is due for the missing picture")
	terminal, ok := h.last(VideoHealthUnrecoverable)
	require.True(t, ok)
	require.Equal(t, due.CaptureID, terminal.Frame.CaptureID)
	require.Equal(t, due.Generation, terminal.Frame.Generation)
	require.Equal(t, due.TargetID, terminal.Frame.TargetID)
	require.False(t, terminal.Frame.Ready)
	return terminal
}

func requireDocumentRecoveryBoundary(t *testing.T, f *documentEventFixture, h *healthRecorder, due CaptureFrameState, timestamp uint32) {
	t.Helper()
	before := h.count(VideoHealthRecovered)
	start := time.Now()
	require.True(t, f.cs.CommitFrameBoundary(due.Generation, due.TargetID, timestamp), "the current picture's media boundary must be accepted")
	synctest.Wait()
	require.Equal(t, start, time.Now(), "the picture must be announced without advancing to a watchdog poll")
	require.Equal(t, before+1, h.count(VideoHealthRecovered), "the first confirmed boundary must immediately send one recovered notice")
	recovered, ok := h.last(VideoHealthRecovered)
	require.True(t, ok)
	want := due
	want.Ready, want.Timestamp = true, timestamp
	require.Equal(t, want, recovered.Frame, "recovered must carry the confirmed picture identity and its RTP timestamp")
	require.Contains(t, recovered.ViewerIDs, "watching", "the attached viewer must be addressed")
}

func requireDocumentRequests(t *testing.T, e *documentRecoveryEncoder, due CaptureFrameState, count int) {
	t.Helper()
	requests := e.snapshot()
	require.Len(t, requests, count, "unexpected number of encoder requests")
	for _, got := range requests {
		require.Equal(t, due, got, "recovery must repeat the exact measured picture")
	}
}

func TestDocumentRecoveryAfterReportedReconnect(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, encoder, health := newAttachedDocumentRecovery(t)
		old, cancel := context.WithCancel(context.Background())
		defer cancel()
		epoch := encoder.bind(t, f.cs, old, refuseDocumentRecoveryRequest)
		cancel()
		f.cs.UnbindIngest(epoch)
		startDocumentRefusalTestFrame(f, "waiting-for-capture")
		synctest.Wait()
		due := f.cs.FrameState()
		require.Greater(t, due.Generation, f.before.Generation)
		require.Positive(t, due.Width, "the absent encoder, not paint, prevents the picture")
		advanceDocumentRecovery(pagePicturePaintWindow - time.Nanosecond)
		assert.Zero(t, health.count(VideoHealthUnrecoverable), "reconnect may still provide the picture before 15 s")
		advanceDocumentRecovery(time.Nanosecond)
		assert.Equal(t, 1, health.count(VideoHealthUnrecoverable), "exactly one unrecoverable notice is due at 15 s")
		advanceDocumentRecovery(pagePicturePaintWindow)
		require.Empty(t, encoder.snapshot(), "the server must not ask a missing connection")
		if health.count(VideoHealthUnrecoverable) == 1 {
			requireDocumentTerminal(t, health, due)
		}
		recoveredBefore := health.count(VideoHealthRecovered)
		require.Zero(t, recoveredBefore, "nothing has proved a picture yet")
		reconnectAndConfirmDocument(t, f, encoder, health, due, epoch, 0, 101)
		assert.Equal(t, 1, health.count(VideoHealthUnrecoverable), "recovering after the deadline must not repeat the terminal notice")
	})
}

func reconnectAndConfirmDocument(t *testing.T, f *documentEventFixture, encoder *documentRecoveryEncoder, health *healthRecorder, due CaptureFrameState, oldEpoch uint64, prior int, timestamp uint32) {
	t.Helper()
	fresh, cancel := context.WithCancel(context.Background())
	defer cancel()
	epoch := encoder.bind(t, f.cs, fresh, acceptDocumentRecoveryRequest)
	require.Greater(t, epoch, oldEpoch, "this is a new ingest connection")
	// The gateway uses this same binding-owned request on encoder connection.
	require.True(t, f.cs.RecaptureFrameContext(fresh, f.cs.FrameState()), "the new connection must ask for the outstanding picture")
	requireDocumentRequests(t, encoder, due, prior+1)
	requireDocumentRecoveryBoundary(t, f, health, due, timestamp)
	advanceDocumentRecovery(documentRecoveryObservation)
	require.Len(t, encoder.snapshot(), prior+1, "a confirmed picture must not be re-requested")
}

func TestDocumentRecoveryAfterExhaustedRepeats(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, encoder, health := newAttachedDocumentRecovery(t)
		old, cancel := context.WithCancel(context.Background())
		defer cancel()
		epoch := encoder.bind(t, f.cs, old, acceptDocumentRecoveryRequest)
		due := exhaustDocumentRecoveryFromIngestLoss(t, f, encoder, health, "awaiting-new-connection")
		cancel()
		f.cs.UnbindIngest(epoch)
		reconnectAndConfirmDocument(t, f, encoder, health, due, epoch, 1+documentAutomaticRepeats, 102)
		require.Equal(t, 1, health.count(VideoHealthUnrecoverable), "the spent series must not publish another terminal state")
	})
}

// After the encoder accepted the request but then lost its feed, use the
// real loss input to reach the common repeat state independently of the
// refusal hand-off. This lets the boundary rows detect failures of recovery
// publication even on a baseline that does not start retries on refusal.
func startDocumentRecoveryFromIngestLoss(t *testing.T, f *documentEventFixture, encoder *documentRecoveryEncoder, loader cdp.LoaderID) CaptureFrameState {
	t.Helper()
	startDocumentRefusalTestFrame(f, loader)
	synctest.Wait()
	due := f.cs.FrameState()
	require.Greater(t, due.Generation, f.before.Generation)
	require.False(t, due.Ready, "an accepted request has not yet produced a picture")
	requireDocumentRequests(t, encoder, due, 1)
	f.cs.ReportCaptureFailure()
	synctest.Wait()
	// The accepted original is still on its way. Let its protection window
	// expire before driving the automatic repeat, not before reporting loss.
	advanceDocumentRecovery(documentAcceptedRequestWindow)
	return due
}

func exhaustDocumentRecoveryFromIngestLoss(t *testing.T, f *documentEventFixture, encoder *documentRecoveryEncoder, health *healthRecorder, loader cdp.LoaderID) CaptureFrameState {
	t.Helper()
	due := startDocumentRecoveryFromIngestLoss(t, f, encoder, loader)
	advanceDocumentRecovery(documentRecoveryObservation)
	requireDocumentRequests(t, encoder, due, 1+documentAutomaticRepeats)
	requireDocumentTerminal(t, health, due)
	return due
}

func TestDocumentRecoveryFindsLatePictureWithoutRetry(t *testing.T) {
	for _, tc := range []struct {
		name    string
		attempt int
		arrival time.Duration
	}{
		{"second_repeat", 2, 16 * time.Second}, // After the second starts (12 s into repeats).
		{"third_repeat", 3, 29 * time.Second},  // After the third starts (12 + 16 s into repeats).
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f, encoder, health := newAttachedDocumentRecovery(t)
				encoder.bind(t, f.cs, context.Background(), func(n int, _ context.Context) error {
					if n > 1 && n < 1+tc.attempt {
						return errDocumentRecoveryTestRefusal
					}
					return nil
				})
				due := startDocumentRecoveryFromIngestLoss(t, f, encoder, "late-but-automatic")
				advanceDocumentRecovery(tc.arrival)
				requireDocumentRequests(t, encoder, due, 1+tc.attempt)
				assert.Zero(t, health.count(VideoHealthUnrecoverable), "the 15 s paint deadline must not spend an in-progress encoder budget")
				priorRepeats := health.count(VideoHealthRecovering)
				publishDocumentFeedPacket(t, f.cs, due, 1)
				requireDocumentRecoveryBoundary(t, f, health, due, 103)
				// Run the watchdog's real capture-session progress entry on six
				// successive polls, beyond the entire old repeat series.
				for packet := uint64(2); packet <= 7; packet++ {
					advanceDocumentRecovery(10 * time.Second)
					publishDocumentFeedPacket(t, f.cs, due, packet)
					f.cs.RecordVideoProgress()
					synctest.Wait()
				}
				requireDocumentRequests(t, encoder, due, 1+tc.attempt)
				require.Equal(t, priorRepeats, health.count(VideoHealthRecovering), "watchdog progress must not restart the old series")
				require.Zero(t, health.count(VideoHealthUnrecoverable))
				require.Equal(t, 1, health.count(VideoHealthRecovered), "watchdog progress must not announce the same recovery again")
			})
		})
	}
}

// Supply a packet at the relay edge, with the same frame and binding as the
// first boundary. Later packets advance counters, not the boundary callback.
func publishDocumentFeedPacket(t *testing.T, cs *CaptureSession, due CaptureFrameState, serial uint64) {
	t.Helper()
	relay, ok := cs.relay.(*adapterRelay)
	require.True(t, ok, "the fixture must expose relay observations")
	epoch, token := cs.CurrentIngestBinding()
	require.Positive(t, token)
	receipt := webrtc.VideoReceipt{BindingToken: token, Generation: due.Generation, TargetID: due.TargetID, Serial: serial}
	relay.mu.Lock()
	relay.stats = webrtc.Stats{
		HasVideo: true, VideoGeneration: due.Generation, VideoTargetID: due.TargetID,
		VideoPackets: int64(serial), VideoReceivedPackets: int64(serial), VideoReceipt: receipt,
	}
	relay.mu.Unlock()
	require.True(t, cs.RecordIngestHeartbeat(epoch, &CaptureHealthObservation{
		CaptureGeneration: due.Generation, TargetID: due.TargetID, Generation: 1,
		TrackState: "live", PeerState: "connected", SampleTimestampMS: float64(time.Now().UnixMilli()),
		HasSourceFrames: true, SourceFrames: int64(serial), HasEncodedFrames: true, EncodedFrames: int64(serial),
		HasPacketsSent: true, PacketsSent: int64(serial),
	}), "the heartbeat must be from the active encoder")
	snapshot := cs.WatchdogSnapshot()
	require.True(t, snapshot.ReceiptCurrent, "each watchdog poll must have current packet proof")
	require.Equal(t, receipt, snapshot.VideoReceipt)
	require.Equal(t, due.Generation, snapshot.Health.CaptureGeneration, "the live sample must be admitted for this frame")
}

func TestDocumentRecoveryRetryJoinsRunningAttempt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, encoder, health := newAttachedDocumentRecovery(t)
		detach := attachToEstablishedDocumentView(t, f, "retrying")
		release := make(chan struct{})
		resume := sync.OnceFunc(func() { close(release) })
		defer resume()
		encoder.bind(t, f.cs, context.Background(), func(n int, ctx context.Context) error {
			switch n {
			case 1:
				return nil
			case 2:
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			default:
				return nil
			}
		})
		due := startDocumentRecoveryFromIngestLoss(t, f, encoder, "retry-during-repeat")
		requireDocumentRequests(t, encoder, due, 2)
		pending, peak := encoder.inFlight()
		require.Equal(t, 1, pending, "the real automatic send must still be held at the transport")
		require.Equal(t, 1, peak)
		detach()
		attachToEstablishedDocumentView(t, f, "retrying")
		require.NoError(t, f.reg.RefreshCaptureFrameContext(context.Background(), testSessionID, f.cs), "Retry should join the pending picture")
		synctest.Wait()
		assert.Equal(t, due, f.cs.FrameState(), "Retry must not replace the identity while that picture is coming")
		assert.Len(t, encoder.snapshot(), 2, "Retry stacked another request on the held automatic repeat")
		pending, peak = encoder.inFlight()
		assert.Equal(t, 1, pending, "Retry canceled the in-flight automatic repeat")
		assert.Equal(t, 1, peak, "Retry ran a second send alongside the held retry")
		resume()
		synctest.Wait()
		requireDocumentRecoveryBoundary(t, f, health, due, 104)
		advanceDocumentRecovery(documentRecoveryObservation)
		requireDocumentRequests(t, encoder, due, 2)
		require.Zero(t, health.count(VideoHealthUnrecoverable))
	})
}

func TestDocumentRecoveryRetiresOldPageAndRejectsLateBoundary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, encoder, health := newAttachedDocumentRecovery(t)
		encoder.bind(t, f.cs, context.Background(), acceptDocumentRecoveryRequest)
		old := startDocumentRecoveryFromIngestLoss(t, f, encoder, "retired-during-repeat")
		requireDocumentRequests(t, encoder, old, 2)
		startDocumentRefusalTestFrame(f, "replacement-during-repeat")
		synctest.Wait()
		due := f.cs.FrameState()
		require.Greater(t, due.Generation, old.Generation)
		require.Equal(t, []CaptureFrameState{old, old, due}, encoder.snapshot(), "the newer page must get its own measured picture request")
		f.cs.ReportCaptureFailure()
		synctest.Wait()
		advanceDocumentRecovery(documentAcceptedRequestWindow)
		require.Equal(t, []CaptureFrameState{old, old, due, due}, encoder.snapshot(), "the newer page must start its own series")
		assert.False(t, f.cs.CommitFrameBoundary(old.Generation, old.TargetID, 111), "a late boundary from the previous page must not be accepted")
		synctest.Wait()
		assert.Equal(t, due, f.cs.FrameState(), "the old boundary must not confirm or change the due picture")
		assert.Zero(t, health.count(VideoHealthRecovered), "a late old boundary must not announce recovery")
		advanceDocumentRecovery(16 * time.Second)
		require.Equal(t, []CaptureFrameState{old, old, due, due, due}, encoder.snapshot(), "only the newer page may continue its repeat after a late old boundary")
		requireDocumentRecoveryBoundary(t, f, health, due, 112)
		advanceDocumentRecovery(documentRecoveryObservation)
		require.Equal(t, []CaptureFrameState{old, old, due, due, due}, encoder.snapshot())
		require.Zero(t, health.count(VideoHealthUnrecoverable), "the superseded page may not publish a terminal failure")
	})
}

func TestDocumentRecoveryBudgetIsPerPage(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, encoder, health := newAttachedDocumentRecovery(t)
		encoder.bind(t, f.cs, context.Background(), refuseDocumentRecoveryRequest)
		var mu sync.Mutex
		var paintLoaders []cdp.LoaderID
		paints := func() []cdp.LoaderID {
			mu.Lock()
			defer mu.Unlock()
			return slices.Clone(paintLoaders)
		}
		previous := f.lv.runCDP
		observeRecoveryPaint(f, func(ctx context.Context, paint documentPaintAction, timeout time.Duration) error {
			mu.Lock()
			paintLoaders = append(paintLoaders, paint.loaderID)
			mu.Unlock()
			return previous(ctx, timeout, paint)
		})
		startDocumentRefusalTestFrame(f, "exhausted-page")
		synctest.Wait()
		old := f.cs.FrameState()
		require.Positive(t, old.Width, "paint and measurement must finish before the refusal")
		advanceDocumentRecovery(documentRecoveryObservation)
		assert.Len(t, encoder.snapshot(), 1+documentAutomaticRepeats, "one refused original plus exactly three repeats")
		advanceDocumentRecovery(documentRecoveryObservation)
		assert.Len(t, encoder.snapshot(), 1+documentAutomaticRepeats, "the first page must not get a fifth request")
		assert.Equal(t, 1, health.count(VideoHealthUnrecoverable), "exhaustion must emit one terminal notice")
		if health.count(VideoHealthUnrecoverable) == 1 {
			requireDocumentTerminal(t, health, old)
		}
		assert.Equal(t, []cdp.LoaderID{"exhausted-page"}, paints(), "a refused request must not also run a second page-paint round")
		startDocumentRefusalTestFrame(f, "new-budget-page")
		synctest.Wait()
		due := f.cs.FrameState()
		require.Greater(t, due.Generation, old.Generation)
		advanceDocumentRecovery(documentRecoveryObservation)
		requests := encoder.snapshot()
		require.Len(t, requests, 2*(1+documentAutomaticRepeats), "the next page must receive a fresh, complete budget")
		for i := range 1 + documentAutomaticRepeats {
			assert.Equal(t, old, requests[i])
			assert.Equal(t, due, requests[i+1+documentAutomaticRepeats])
		}
		require.Equal(t, 2, health.count(VideoHealthUnrecoverable), "each exhausted page must report exactly one terminal notice")
		terminal, ok := health.last(VideoHealthUnrecoverable)
		require.True(t, ok)
		require.Equal(t, due.Generation, terminal.Frame.Generation)
		require.Equal(t, due.TargetID, terminal.Frame.TargetID)
		require.Equal(t, []cdp.LoaderID{"exhausted-page", "new-budget-page"}, paints(), "one paint per page, independent of encoder response")
	})
}

func TestDocumentRecoveryFirstPictureRearmsIngestLoss(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f, encoder, health := newAttachedDocumentRecovery(t)
		encoder.bind(t, f.cs, context.Background(), acceptDocumentRecoveryRequest)
		due := startDocumentRecoveryFromIngestLoss(t, f, encoder, "picture-before-watchdog")
		requireDocumentRequests(t, encoder, due, 2)
		requireDocumentRecoveryBoundary(t, f, health, due, 113)
		assert.Equal(t, 1, health.count(VideoHealthRecovered), "the first picture must announce exactly one recovery")
		assert.Zero(t, health.count(VideoHealthUnrecoverable))
		afterFirst := health.count(VideoHealthRecovering)
		lostBefore := health.count(VideoHealthLost)
		// A second genuine loss immediately after this picture must start a new
		// episode, instead of inheriting the old timer or its spent attempt.
		f.cs.ReportCaptureFailure()
		synctest.Wait()
		require.Equal(t, lostBefore+1, health.count(VideoHealthLost), "the new loss immediately following recovery must be noticed")
		require.Equal(t, afterFirst+1, health.count(VideoHealthRecovering))
		newAttempt, ok := health.last(VideoHealthRecovering)
		require.True(t, ok)
		require.Equal(t, 1, newAttempt.Attempt, "new loss must not reuse the still-ticking previous budget")
		require.Equal(t, documentAutomaticRepeats, newAttempt.MaxAttempts)
		require.Len(t, encoder.snapshot(), 3)
		advanceDocumentRecovery(documentRecoveryObservation)
		require.Len(t, encoder.snapshot(), 2+documentAutomaticRepeats, "only the new episode may spend its complete fresh budget")
		require.Equal(t, 1, health.count(VideoHealthUnrecoverable), "only the second loss remained unrecovered")
		require.Equal(t, 1, health.count(VideoHealthRecovered), "the second loss did not produce another picture")
	})
}

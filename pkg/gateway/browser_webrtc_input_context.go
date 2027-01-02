package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

type webRTCInputRouteKey struct{}
type disabledMediaInputKey struct{}

type webRTCInputRoute struct {
	manager        *browser.BrowserManager
	panelSessionID string
	attachment     context.Context
	report         func(context.Context, string, error)
}

// withWebRTCInputRoute stores the original connection's immutable input route.
// The report callback must remain bound to that connection and recheck its
// own send admission; it must not resolve a replacement by viewer ID.
func withWebRTCInputRoute(parent context.Context, mgr *browser.BrowserManager, panelSessionID string, report func(context.Context, string, error)) (context.Context, error) {
	if parent == nil {
		return nil, fmt.Errorf("browser input route: missing attachment context")
	}
	if err := parent.Err(); err != nil {
		return nil, err
	}
	if mgr == nil || panelSessionID == "" {
		return nil, fmt.Errorf("browser input route: missing manager or panel session")
	}
	route := webRTCInputRoute{manager: mgr, panelSessionID: panelSessionID, attachment: parent, report: report}
	return context.WithValue(parent, webRTCInputRouteKey{}, route), nil
}

func newWebRTCContextInputSink(validateInbound bool, enqueued ...func() webrtc.InputQueueTiming) webrtc.ContextInputSink {
	return newWebRTCContextInputSinkWithSampling(validateInbound, nil, enqueued...)
}

func newWebRTCContextInputSinkWithSampling(validateInbound bool, sampling *browserInputTimingSampling, enqueued ...func() webrtc.InputQueueTiming) webrtc.ContextInputSink {
	return newWebRTCContextInputSinkWithDispatchSampling(validateInbound, sampling, func(ctx context.Context, mgr *browser.BrowserManager, panel, viewer string, in browser.LiveInput) error {
		return mgr.Live().InputContext(ctx, panel, viewer, in)
	}, enqueued...)
}

// The dispatch function is the existing browser-input module boundary. Route,
// validation and source ownership remain in this gateway adapter.
func newWebRTCContextInputSinkWithDispatch(validateInbound bool, dispatch func(context.Context, *browser.BrowserManager, string, string, browser.LiveInput) error, enqueued ...func() webrtc.InputQueueTiming) webrtc.ContextInputSink {
	return newWebRTCContextInputSinkWithDispatchSampling(validateInbound, nil, dispatch, enqueued...)
}

func newWebRTCContextInputSinkWithDispatchSampling(validateInbound bool, sampling *browserInputTimingSampling, dispatch func(context.Context, *browser.BrowserManager, string, string, browser.LiveInput) error, enqueued ...func() webrtc.InputQueueTiming) webrtc.ContextInputSink {
	timingEnabled := os.Getenv("OMNIPUS_BROWSER_INPUT_TIMING") == "1"
	if sampling == nil {
		sampling = &browserInputTimingSampling{}
	}
	// Five paths below discard an input frame before it reaches CDP, and four of
	// them used to be silent at the gateway's default `warn` level (three bare
	// returns plus a slog.Debug). A click could therefore arrive over a healthy
	// data channel and vanish with NO trace — which is exactly the shape of the
	// ui-browser shard's failures: peer connected, picture unchanged, log empty.
	// Investigating that from absence cost several rounds.
	//
	// dropOnce reports the FIRST occurrence of each reason per sink at Warn and
	// counts the rest, so the signal is bounded (at most one line per reason)
	// rather than one line per input event. Input is high-rate; an unbounded
	// log here would be its own defect.
	var dispatched atomic.Int64
	var dropMu sync.Mutex
	dropSeen := map[string]int{}
	dropOnce := func(reason, viewerID string, detail any) {
		dropMu.Lock()
		n := dropSeen[reason]
		dropSeen[reason] = n + 1
		dropMu.Unlock()
		if n == 0 {
			slog.Warn("browser-webrtc: input frame DROPPED before dispatch",
				"reason", reason, "viewer_id", viewerID, "detail", detail,
				"note", "first occurrence for this sink; further drops of this reason are counted, not logged")
		}
	}

	return func(ctx context.Context, viewerID string, raw []byte) {
		if ctx == nil || ctx.Err() != nil {
			dropOnce("source-context-done", viewerID, ctxErrString(ctx))
			if ctx != nil {
				webrtc.ReportInputCutOff(ctx, false)
			}
			return
		}
		if disabled, _ := ctx.Value(disabledMediaInputKey{}).(bool); disabled {
			dropOnce("media-input-disabled", viewerID, "disabledMediaInputKey set on the context")
			return
		}
		route, ok := ctx.Value(webRTCInputRouteKey{}).(webRTCInputRoute)
		if !ok || route.attachment == nil || route.attachment.Err() != nil {
			reason := "no-route-on-context"
			var detail any = "webRTCInputRouteKey absent"
			switch {
			case ok && route.attachment == nil:
				reason, detail = "route-without-attachment", "route present, attachment nil"
			case ok:
				reason, detail = "attachment-done", route.attachment.Err().Error()
			}
			dropOnce(reason, viewerID, detail)
			return
		}
		if validateInbound {
			if message, _ := ValidateInboundFrameJSON("BrowserInputFrame", raw); message != "" {
				dropOnce("schema-invalid", viewerID, message)
				return
			}
		}
		var frame generated.BrowserInputFrame
		if err := json.Unmarshal(raw, &frame); err != nil {
			slog.Warn("browser-webrtc: dropping malformed input data-channel frame", "viewer_id", viewerID, "error", err)
			return
		}
		var probe *browserInputTiming
		if timingEnabled {
			probe = startWebRTCInputProbe(sampling, frame, enqueued)
			defer probe.finish()
		}
		in := browserInputFrameToLiveInput(frame)
		if probe != nil {
			in.Timing = &browser.LiveInputTimingObserver{Observe: probe.mark, ObserveBudget: probe.observeBudget}
		}
		in.SourceContext = ctx
		in.Reached = new(bool)
		err := dispatch(ctx, route.manager, route.panelSessionID, viewerID, in)
		// POSITIVE signal. Every other line in this sink reports a FAILURE, so
		// "0 drops, 0 dispatch failures" is equally consistent with "everything
		// flowed" and "nothing ever arrived" — an ambiguity that cost a full
		// round on the ui-browser shard. One line on the first successful
		// dispatch per sink removes it; the rest are counted, not logged.
		if err == nil {
			if dispatched.Add(1) == 1 {
				slog.Warn("browser-webrtc: first input DISPATCHED to the browser",
					"viewer_id", viewerID, "kind", frame.Kind,
					"capture_width", frame.CaptureWidth, "capture_height", frame.CaptureHeight,
					"note", "first success for this sink; further dispatches are counted, not logged")
			}
		}
		if probe != nil {
			probe.outcome = browserTimingOutcome(err)
			if browser.IsBenignLiveInputError(err) {
				probe.benignReason = browserTimingBenignReason(err.Error())
			}
		}
		if browser.IsInputRateLimited(err) {
			webrtc.ReportInputRefusedForRate(ctx)
		}
		// One look at the source decides which message the person gets. The usual one
		// below also goes out when the source ends after it. The connection is looked at
		// before, because its end ends the source as well.
		connectionEnded := route.attachment.Err() != nil
		if ctx.Err() != nil {
			if err != nil && webrtc.CountsAsLostInput(frame.Kind) && !browser.IsBenignLiveInputError(err) &&
				webrtc.ReportInputCutOff(ctx, *in.Reached) && *in.Reached && route.report != nil {
				route.report(ctx, frame.Kind, errInputMayHaveArrived)
			}
			return
		}
		if err == nil || connectionEnded {
			return
		}
		if browser.IsBenignLiveInputError(err) {
			// Benign rejections were Debug-only — invisible at the gateway's
			// default warn level. Some of them (such as "viewer is not attached")
			// never self-correct while both sides keep their own beliefs, so a wedge
			// here reads as "input never arrived" with an empty log — the exact
			// signature of the ui-browser shard's failures. One Warn per reason
			// per sink keeps the signal bounded exactly like the paths above.
			dropOnce("benign-reject", viewerID, err.Error())
			return
		}
		slog.Warn("browser-webrtc: input dispatch failed", "viewer_id", viewerID, "error", err)
		if route.report != nil {
			route.report(ctx, frame.Kind, err)
		}
	}
}

// inputLostText is what the person reads when a new input connection took the place of one
// with input that hadn't gone out. The panel uses the same words for input lost on a
// connection that goes on.
const inputLostText = "The browser didn't respond. Your last clicks and keys were not carried out."

// errInputMayHaveArrived is what the person reads when a command of the panel, or the end
// of the connection, cut off an input that Chrome may have. A second click could do harm,
// so it never says that the first one was lost.
var errInputMayHaveArrived error = inputMayHaveArrivedError{}

type inputMayHaveArrivedError struct{}

func (inputMayHaveArrivedError) Error() string {
	return "Something changed on the page while you clicked or typed. Check whether it worked."
}

// startWebRTCInputProbe preserves the original queue timing and reliable sequence
// sampling before a browser input is dispatched.
func startWebRTCInputProbe(sampling *browserInputTimingSampling, frame generated.BrowserInputFrame, enqueued []func() webrtc.InputQueueTiming) *browserInputTiming {
	received := time.Now()
	var queued webrtc.InputQueueTiming
	if len(enqueued) > 0 {
		queued = enqueued[0]()
		if !queued.EnqueuedAt.IsZero() {
			received = queued.EnqueuedAt
		}
	}
	probe := sampling.begin(frame, received)
	// The merged wire frame keeps the first reliable sequence. The observer
	// alone supplies the complete range; it never changes input authorization.
	if probe != nil && queued.FirstReliableSeq == probe.reliableSeq && queued.LastReliableSeq >= queued.FirstReliableSeq && int64(queued.LastReliableSeq) <= maxBrowserCounter && queued.InputCount == queued.LastReliableSeq-queued.FirstReliableSeq+1 {
		probe.firstReliableSeq, probe.lastReliableSeq, probe.inputCount = queued.FirstReliableSeq, queued.LastReliableSeq, queued.InputCount
	}
	probe.mark("queue_started")
	return probe
}

// ctxErrString renders a context's error for the drop log without panicking on
// a nil context (the first drop reason explicitly covers ctx == nil).
func ctxErrString(ctx context.Context) string {
	if ctx == nil {
		return "nil context"
	}
	if err := ctx.Err(); err != nil {
		return err.Error()
	}
	return "no error"
}

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// browserDedicatedInput is attachment-local ownership, never a wire payload.
type browserDedicatedInput struct {
	mu                                   sync.Mutex
	closed                               bool
	epoch, offer, control, applied       int
	peer                                 *webrtc.DedicatedInputPeer
	cancel                               context.CancelFunc
	leaveTab                             context.CancelFunc // ends what still runs for the tab of the last tab command
	controlChanged                       chan struct{}
	failureLoggedEpoch                   int
	pauseLoggedEpoch, pauseLoggedControl int
}

func (s *browserConnState) dedicatedInput() *browserDedicatedInput {
	s.inputMu.Lock()
	defer s.inputMu.Unlock()
	return s.input
}
func (s *browserConnState) setDedicatedInput(enabled bool) {
	s.inputMu.Lock()
	old := s.input
	s.input = nil
	if enabled {
		s.input = &browserDedicatedInput{}
	}
	s.inputMu.Unlock()
	if old != nil {
		old.close()
	}
}
func (d *browserDedicatedInput) close() {
	d.mu.Lock()
	d.closed = true
	d.notifyControlChangedLocked()
	if d.cancel != nil {
		d.cancel()
	}
	peer := d.peer
	d.mu.Unlock()
	if peer != nil {
		peer.Close()
	}
}

func (d *browserDedicatedInput) current(epoch, offer int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return !d.closed && d.epoch == epoch && d.offer == offer
}

// Diagnostic labels are fixed; transport errors and browser payloads never
// become log fields. One current-epoch failure is recorded even if its source
// has already been canceled and cannot receive the WebSocket notification.
func dedicatedFailureLogReason(reason string) string {
	switch reason {
	case "reliable input queue expired":
		return "queue_expired"
	case "reliable input queue full":
		return "queue_full"
	case "input connection closed", "input data channel closed", "input data channel failed":
		return "connection_closed"
	case "input channels did not open", "input channels not ready":
		return "channels_not_ready"
	case webrtc.InputClientOutdated:
		return "client_outdated"
	case "invalid input data channel", "invalid input message", "invalid input payload", "invalid input identity", "invalid hover payload", "invalid reliable payload", "invalid reliable sequence", "invalid gesture barrier":
		return "invalid_input"
	case "Input negotiation failed. Retry input.":
		return "negotiation_failed"
	default:
		return "other"
	}
}

// inputsDroppedReason reports whether reason names waiting inputs that were
// dropped. The panel learns of those on the input channel, and the connection
// goes on; here they are only logged.
func inputsDroppedReason(reason string) bool {
	return reason == "reliable input queue expired" || reason == "reliable input queue full"
}

// stateSender keeps fatal peer failures connection-wide. A report about one
// control supplies its immutable number and is fenced again before delivery.
func (d *browserDedicatedInput) stateSender(wc *browserWSConn, request browserAttachmentRequest, viewer string, f generated.BrowserInputOfferFrame, source context.Context, failedControl ...int) func(string) {
	return func(reason string) {
		d.mu.Lock()
		control := d.control
		if len(failedControl) > 0 {
			control = failedControl[0]
		}
		valid := !d.closed && d.epoch == f.InputEpoch && d.offer == f.OfferId && (len(failedControl) == 0 || d.control == control)
		if !valid {
			d.mu.Unlock()
			return
		}
		logFailure := reason != "ready" && !d.closed && d.epoch == f.InputEpoch && d.offer == f.OfferId && d.failureLoggedEpoch != f.InputEpoch
		if len(failedControl) > 0 {
			logFailure = reason != "ready" && (d.pauseLoggedEpoch != f.InputEpoch || d.pauseLoggedControl != control)
			if logFailure {
				d.pauseLoggedEpoch, d.pauseLoggedControl = f.InputEpoch, control
			}
		} else if logFailure {
			d.failureLoggedEpoch = f.InputEpoch
		}
		d.mu.Unlock()
		if logFailure {
			slog.Warn("browser dedicated input failed", "input_epoch", f.InputEpoch, "offer_id", f.OfferId, "control_epoch", control, "reason", dedicatedFailureLogReason(reason))
		}
		if inputsDroppedReason(reason) {
			return
		}
		stateName := "failed"
		var detail *string
		if reason == "ready" {
			stateName = "ready"
		} else {
			detail = &reason
		}
		wc.sendCriticalScopedGen(generated.BrowserInputStateFrame{Type: "browser_input_state", SessionId: f.SessionId, InputEpoch: f.InputEpoch, OfferId: f.OfferId, ControlEpoch: control, State: stateName, Reason: detail}, dropContext(f.SessionId, viewer, "input-state"), request.ctx, func() bool {
			d.mu.Lock()
			defer d.mu.Unlock()
			return !d.closed && d.epoch == f.InputEpoch && d.offer == f.OfferId && (len(failedControl) == 0 || d.control == control) && (reason != "ready" || source.Err() == nil)
		})
	}
}

func (h *BrowserWSHandler) dispatchDedicatedInputOffer(wc *browserWSConn, state *browserConnState, viewer string, data []byte, cfg *config.Config) {
	d := state.dedicatedInput()
	request := state.attachmentRequest()
	if d == nil || request.ctx == nil {
		wc.sendCriticalGen(errorStatus("dedicated input requires a dedicated attachment"), dropContext("", viewer, "input-offer-mode"))
		return
	}
	var f generated.BrowserInputOfferFrame
	if message, _ := ValidateInboundFrameJSON("BrowserInputOfferFrame", data); message != "" {
		wc.sendCriticalScopedGen(errorStatus("invalid dedicated input offer"), dropContext("", viewer, "input-offer-invalid"), request.ctx, nil)
		return
	}
	if err := json.Unmarshal(data, &f); err != nil {
		return
	}
	d.mu.Lock()
	if d.closed || f.InputEpoch <= d.epoch || f.OfferId <= d.offer || f.ControlEpoch != d.control || d.applied != d.control {
		d.mu.Unlock()
		wc.sendCriticalScopedGen(generated.BrowserInputStateFrame{Type: "browser_input_state", SessionId: f.SessionId, InputEpoch: f.InputEpoch, OfferId: f.OfferId, ControlEpoch: f.ControlEpoch, State: "failed", Reason: strPtr("Input offer is stale or control is pending. Retry input.")}, dropContext(f.SessionId, viewer, "input-offer-stale"), request.ctx, nil)
		return
	}
	old, endOld := d.peer, d.cancel
	source, cancel := context.WithCancel(request.ctx)
	d.epoch, d.offer, d.cancel = f.InputEpoch, f.OfferId, cancel
	d.mu.Unlock()
	if old != nil {
		old.Close() // first: its running input is to know that this cut it off
	}
	if endOld != nil {
		endOld()
	}
	h.activeConns.Add(1)
	go func() {
		defer h.activeConns.Done()
		ctx, stop := context.WithTimeout(source, 30*time.Second)
		defer stop()
		current := func() bool { return source.Err() == nil && d.current(f.InputEpoch, f.OfferId) }
		sampling := &browserInputTimingSampling{}
		flushFailure := func(reason string) {
			if h.inputTimingEnabled && d.current(f.InputEpoch, f.OfferId) {
				sampling.failure(reason, time.Now(), func(args ...any) { slog.Info("browser input timing", args...) })
			}
		}
		stateSender := d.stateSender(wc, request, viewer, f, source)
		sendState := func(reason string) {
			if reason != "ready" {
				flushFailure(reason)
			}
			stateSender(reason)
		}
		if old != nil {
			select {
			case <-old.Closed():
			case <-ctx.Done():
				sendState("Input replacement cleanup timed out.")
				return
			}
		}
		a, err := state.awaitAttachment(ctx, request)
		if err != nil {
			return
		}
		mgr, outcome := h.agentLoop.BrowserManagerForAgent(ctx, f.AgentId, h.sessionWorkspaceID(f.SessionId))
		if outcome != agent.BrowserResolveOK || mgr != a.mgr || a.sessionID != f.SessionId {
			sendState("Input offer does not match the attached browser.")
			cancel()
			return
		}
		if old != nil {
			tellLostInput(wc, a, viewer, old)
			if releaseErr := mgr.Live().ReleaseInputSourceContext(ctx, a.panelSessionID, old.RetiredSource()); releaseErr != nil {
				sendState("Previous input release failed. Retry input.")
				cancel()
				return
			}
		}
		var queueTiming webrtc.InputQueueTiming
		sink := newWebRTCContextInputSinkWithDispatchSampling(true, sampling, func(ctx context.Context, mgr *browser.BrowserManager, panel, viewer string, in browser.LiveInput) error {
			in.ReceivedAt = queueTiming.EnqueuedAt
			return h.sendPersonInput(ctx, mgr, panel, viewer, in)
		}, func() webrtc.InputQueueTiming { return queueTiming })
		// The source of the input may have ended, so only the panel itself still has to be there.
		route, err := withWebRTCInputRoute(source, mgr, a.panelSessionID, func(_ context.Context, kind string, err error) {
			if errors.Is(err, errInputMayHaveArrived) {
				wc.sendCriticalScopedGen(operationErrorStatus(a.sessionID, err.Error()), dropContext(a.sessionID, viewer, "dedicated-input-cut-off"), a.ctx, nil)
				return
			}
			message := fmt.Sprintf("browser input failed: %s", err)
			if !state.shouldSendInputFailure(a, kind, message, time.Now()) {
				return // the same message has just been shown
			}
			wc.sendCriticalScopedGen(operationErrorStatus(a.sessionID, message), dropContext(a.sessionID, viewer, "dedicated-input-error"), a.ctx, nil)
		})
		if err != nil {
			cancel()
			return
		}
		peer, err := d.installPeer(ctx, f.InputEpoch, f.OfferId, func(control int) (*webrtc.DedicatedInputPeer, error) {
			h.mediaLifecycleMu.RLock()
			defer h.mediaLifecycleMu.RUnlock()
			h.mediaConnMu.Lock()
			closed := h.mediaClosed
			h.mediaConnMu.Unlock()
			if closed {
				return nil, errors.New("browser transport is closed")
			}
			return webrtc.NewDedicatedInputPeer(route, webrtc.Config{StunServer: cfg.Tools.Browser.WebRTCStunServer, MediaUDPMux: h.sharedMediaUDPMux(cfg), MediaTCPMux: h.sharedMediaTCPMux(cfg), PublicIPs: resolveWebRTCPublicIPs(cfg)}, f.InputEpoch, control, func(origin context.Context, in generated.BrowserInputFrame) {
				raw, marshalErr := json.Marshal(in)
				if marshalErr == nil {
					sink(origin, viewer, raw)
				}
			}, func(raw []byte) error {
				message, _ := ValidateInboundFrameJSON("BrowserInputFrame", raw)
				if message != "" {
					return errors.New(message)
				}
				return nil
			}, sendState), nil
		})
		if err != nil {
			sendState(err.Error())
			cancel()
			return
		}
		peer.SetActiveDispatchBudget(browser.InteractiveInputDispatchBudget)
		peer.SetHeldRelease(func(release, retired context.Context) error {
			return mgr.Live().ReleaseInputSourceContext(release, a.panelSessionID, retired)
		})
		peer.SetDropObserver(func(control int, reason string, _ time.Duration) {
			flushFailure(reason)
			d.stateSender(wc, request, viewer, f, source, control)(reason)
		})
		peer.SetQueueTimingObserver(func(_ generated.BrowserInputFrame, timing webrtc.InputQueueTiming) { queueTiming = timing })
		defer func() { peer.Close(); <-peer.Closed() }()
		answer, err := peer.Answer(ctx, f.Sdp)
		if err != nil {
			sendState("Input negotiation failed. Retry input.")
			peer.Close()
			return
		}
		if !wc.sendCriticalScopedGen(generated.BrowserInputAnswerFrame{Type: "browser_input_answer", SessionId: f.SessionId, InputEpoch: f.InputEpoch, OfferId: f.OfferId, ControlEpoch: f.ControlEpoch, Sdp: answer}, dropContext(f.SessionId, viewer, "input-answer"), request.ctx, current) {
			peer.Close()
		}
		stop()
		// Keep shutdown accounting until this peer releases borrowed transports.
		<-peer.Closed()
	}()
}

// Dedicated control admission advances the epoch on socket arrival. The serial
// job then joins old input before applying the command; it never blocks reads.
func (h *BrowserWSHandler) dispatchDedicatedControl(wc *browserWSConn, state *browserConnState, viewer string, data []byte, typ string) {
	d := state.dedicatedInput()
	if d == nil {
		return
	}
	request := state.attachmentRequest()
	if request.ctx == nil {
		return
	}
	var f generated.BrowserInputFrame
	if err := json.Unmarshal(data, &f); err != nil {
		return
	}
	d.mu.Lock()
	observedEpoch := d.epoch
	d.mu.Unlock()
	fail := func(reason string) {
		d.mu.Lock()
		if d.closed || d.epoch != observedEpoch {
			d.mu.Unlock()
			return
		}
		epoch, offer, control := d.epoch, d.offer, d.control
		peer := d.peer
		stop := d.cancel
		d.mu.Unlock()
		if peer != nil {
			peer.Close() // first, as when another connection replaces it
		}
		if stop != nil {
			stop()
		}
		session := state.commandAttachment().sessionID
		current := func() bool { d.mu.Lock(); defer d.mu.Unlock(); return !d.closed && d.epoch == observedEpoch }
		acknowledge := epoch == 0 || offer == 0
		// A control refusal must remain distinguishable from transport loss
		// after the client closes its input peer. Echo the failed request's
		// identity, never a newer control; malformed counters stay bounded.
		if f.ControlEpoch != nil && *f.ControlEpoch >= 0 && int64(*f.ControlEpoch) <= maxBrowserCounter {
			control = *f.ControlEpoch
			acknowledge = true
		}
		if acknowledge {
			wc.sendCriticalScopedGen(generated.BrowserInputControlAckFrame{Type: "browser_input_control_ack", SessionId: session, InputEpoch: epoch, ControlEpoch: control, Ok: false, Reason: &reason}, dropContext(session, viewer, "input-control-failed"), request.ctx, current)
		} else {
			wc.sendCriticalScopedGen(generated.BrowserInputStateFrame{Type: "browser_input_state", SessionId: session, InputEpoch: epoch, OfferId: offer, ControlEpoch: control, State: "failed", Reason: &reason}, dropContext(session, viewer, "input-control-failed"), request.ctx, current)
		}
	}
	schema := wsFrameSchemaName(typ)
	if message, _ := ValidateInboundFrameJSON(schema, data); message != "" {
		fail("Invalid browser control message.")
		return
	}
	if typ == "browser_input" && !inputKindIsDiscrete(f.Kind) {
		fail("This attachment accepts gestures only on its dedicated input connection.")
		return
	}
	d.mu.Lock()
	if d.closed || f.InputEpoch == nil || f.ControlEpoch == nil || *f.InputEpoch != d.epoch || *f.ControlEpoch != d.control+1 {
		d.mu.Unlock()
		fail("Browser control identity is stale. Reconnect input.")
		return
	}
	epoch, next := d.epoch, *f.ControlEpoch
	d.control = next
	tab := d.nextTabLocked(request.ctx, typ)
	peer := d.peer
	var source context.Context
	var done <-chan struct{}
	var err error
	var retired *webrtc.DedicatedInputPeer
	if peer != nil {
		source, done, err = peer.PauseControl(next)
		if err != nil {
			// An admitted replacement may still be joining the canceled old
			// peer. Its retirement belongs to this control too; never cancel
			// the new offer merely because the old queue cannot pause again.
			retiredSource := peer.RetiredSource()
			if retiredSource.Err() != nil {
				retired = peer
				peer.Close()
				source, done, err = retiredSource, peer.Closed(), nil
				peer = nil
			}
		}
	}
	d.mu.Unlock()
	if err != nil {
		fail(err.Error())
		return
	}
	// Only schema-valid, current-epoch administrative controls may interrupt
	// a viewport. Gestures never gain this privilege or its longer budget.
	viewport := typ == "browser_viewport"
	supersedesViewport := viewport || typ == "browser_tab_action" || (typ == "browser_input" && inputKindIsDiscrete(f.Kind))
	if typ == "browser_control" {
		var control generated.BrowserControlFrame
		if json.Unmarshal(data, &control) == nil && control.Action == "release" {
			supersedesViewport = true
		}
	}
	job := browserCommand{viewport: viewport, supersedesViewport: supersedesViewport, navigation: inputKindIsDiscrete(f.Kind), run: func(parent context.Context) {
		failJob := func(reason string) {
			d.failControlUnlessSuperseded(parent, request.ctx, epoch, next, reason, fail)
		}
		if viewport {
			defer func() {
				if d.superseded(parent, request.ctx, epoch, next) {
					keepOvertakenSize(state.commandAttachment(), viewer, data)
				}
			}()
		}
		a, err := state.awaitAttachment(parent, request)
		if err != nil {
			failJob("Browser attachment was not ready. Retry input.")
			return
		}
		ctx, cancel := a.bindContext(parent)
		defer cancel()
		ack := generated.BrowserInputControlAckFrame{Type: "browser_input_control_ack", SessionId: a.sessionID, InputEpoch: epoch, ControlEpoch: next, Ok: false}
		reply := func() {
			wc.sendCriticalScopedGen(ack, dropContext(a.sessionID, viewer, "input-control-ack"), a.ctx, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return !d.closed && d.epoch == epoch })
		}
		// The answer says whether input works. A command that the next one has overtaken
		// did nothing wrong, and the next one gives the input free.
		refuse := func(answer, reason string, cause error) {
			if d.superseded(parent, request.ctx, epoch, next) {
				ack.Ok = true
				reply()
				return
			}
			if a.ctx.Err() == nil {
				slog.Warn("browser-ws: a command did not end well", "command", typ, "reason", reason, "error", browserLogValue(cause.Error()), "viewer_id", browserLogValue(viewer))
			}
			ack.Reason = strPtr(answer)
			reply()
			failJob(reason)
		}
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				refuse("Input retirement timed out.", "Input retirement timed out.", ctx.Err())
				return
			}
		}
		tellLostInput(wc, a, viewer, retired)
		if source != nil {
			if err = a.mgr.Live().ReleaseInputSourceContext(ctx, a.panelSessionID, source); err != nil {
				refuse(err.Error(), "Input release failed.", err)
				return
			}
		}
		if retired != nil {
			d.mu.Lock()
			if d.peer == retired {
				d.peer = nil
			}
			d.mu.Unlock()
		}
		ok := runBrowserInputControl(ctx, func(operation context.Context) {
			h.runDedicatedControl(operation, wc, state, a, viewer, data, typ)
		})
		if !ok {
			err = ctx.Err()
			if err == nil {
				err = errors.New("the browser did not carry it out")
			}
		}
		shown := true
		if ok {
			shown = notePicture(ctx, a, viewer, typ, &ack)
		}
		d.mu.Lock()
		if d.closed || d.epoch != epoch {
			d.mu.Unlock()
			return
		}
		if ok {
			if d.control == next && peer != nil {
				err = peer.ResumeControl(next)
				ok = err == nil
			}
			if ok {
				d.applied = next
				d.notifyControlChangedLocked()
			}
		}
		d.mu.Unlock()
		if !ok {
			refuse("Browser control failed. Retry input.", "Browser control failed. Retry input.", err)
			return
		}
		ack.Ok = true
		reply()
		if !shown { // The tab is open and input works. The command may have used up its time.
			h.activeConns.Add(1)
			go h.retryTabPicture(tab, a, viewer)
		}
	}, onDiscard: func() { fail("Browser control was canceled. Retry input.") }}
	if !state.commands.submit(&h.activeConns, job) {
		fail("Browser control queue is full. Retry input.")
	}
}

// runDedicatedControl hands a command of the panel to the handler of its type.
func (h *BrowserWSHandler) runDedicatedControl(ctx context.Context, wc *browserWSConn, state *browserConnState, a browserAttachmentSnapshot, viewer string, data []byte, typ string) {
	switch typ {
	case "browser_input":
		h.handleInputContext(ctx, wc, state, a, viewer, data)
	case "browser_control":
		h.handleControlContext(ctx, wc, state, a, viewer, data)
	case "browser_tab_action":
		h.handleTabActionContext(ctx, wc, state, a, viewer, data)
	case "browser_viewport":
		h.handleViewportContext(ctx, wc, state, a, viewer, data)
	}
}

// notePicture writes into the answer to a command which picture belongs to it. After a tab
// command it asks for the picture of the new tab first, and reports whether that worked.
func notePicture(ctx context.Context, a browserAttachmentSnapshot, viewer, typ string, ack *generated.BrowserInputControlAckFrame) (shown bool) {
	shown = true
	cs := a.mgr.CaptureSessionForPanel(a.panelSessionID)
	if cs == nil {
		return shown
	}
	if typ == "browser_tab_action" {
		shown = refreshTabPicture(ctx, a, cs, viewer)
	}
	if frame := cs.FrameState(); frame.CaptureID != "" {
		generation := int(frame.Generation)
		ack.CaptureId = &frame.CaptureID
		ack.CaptureGeneration = &generation
	}
	return shown
}

// A newer navigation cancels the active command through the serial queue.
// That older cancellation must not retire the peer needed by its successor.
// Deadlines, actual refusals, and cancellation of the latest command still fail.
func (d *browserDedicatedInput) failControlUnlessSuperseded(operation, attachment context.Context, epoch, control int, reason string, fail func(string)) {
	if !d.superseded(operation, attachment, epoch, control) {
		fail(reason)
	}
}

// superseded reports whether a newer command of the same connection ended this one.
func (d *browserDedicatedInput) superseded(operation, attachment context.Context, epoch, control int) bool {
	if operation.Err() != context.Canceled || attachment.Err() != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return !d.closed && d.epoch == epoch && d.control > control
}

// tellLostInput says once that a connection took input with it when it ended. A command or
// the next connection can be the first to meet it there. It must be Closed; nil is none.
func tellLostInput(wc *browserWSConn, a browserAttachmentSnapshot, viewer string, ended *webrtc.DedicatedInputPeer) {
	if ended != nil && ended.TakeLostInput() {
		wc.sendCriticalScopedGen(operationErrorStatus(a.sessionID, inputLostText), dropContext(a.sessionID, viewer, "dedicated-input-lost"), a.ctx, nil)
	}
}

// nextTabLocked returns the context of a tab command. It ends with the next tab command,
// also with one that still waits, or with the attachment. Other commands get parent.
func (d *browserDedicatedInput) nextTabLocked(parent context.Context, typ string) context.Context {
	if typ != "browser_tab_action" {
		return parent
	}
	if d.leaveTab != nil {
		d.leaveTab()
	}
	parent, d.leaveTab = context.WithCancel(parent)
	return parent
}

// retryTabPicture asks once more for the picture of a tab that opened without one. The next
// command doesn't wait for it. tab ends as soon as another tab command has come.
func (h *BrowserWSHandler) retryTabPicture(tab context.Context, a browserAttachmentSnapshot, viewer string) {
	defer h.activeConns.Done()
	tab, leave := a.bindContext(tab)
	defer leave()
	again, stop := context.WithTimeout(tab, tabPictureLimit)
	defer stop()
	refreshTabPicture(again, a, a.mgr.CaptureSessionForPanel(a.panelSessionID), viewer)
}

// tabPictureLimit is how long the second attempt at the picture of a tab may take.
const tabPictureLimit = 2 * time.Second

// refreshTabPicture asks for the picture of the tab that a command has shown. A failure
// says nothing about the command, so it only goes into the log.
func refreshTabPicture(ctx context.Context, a browserAttachmentSnapshot, cs *browser.CaptureSession, viewer string) bool {
	err := a.mgr.Live().RefreshCaptureFrameContext(ctx, a.panelSessionID, cs)
	if err != nil {
		slog.Warn("browser-ws: no new picture after a tab command", "error", browserLogValue(err.Error()), "viewer_id", browserLogValue(viewer))
	}
	return err == nil
}

// keepOvertakenSize leaves the size of an overtaken command to the tab that opens next.
func keepOvertakenSize(a browserAttachmentSnapshot, viewer string, data []byte) {
	var frame generated.BrowserViewportFrame
	if a.mgr == nil || json.Unmarshal(data, &frame) != nil {
		return
	}
	a.mgr.Live().KeepViewerSize(a.panelSessionID, viewer, frame.Width, frame.Height, viewportScale(frame))
}

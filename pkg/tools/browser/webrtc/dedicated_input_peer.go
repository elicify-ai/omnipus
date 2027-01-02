package webrtc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	pion "github.com/pion/webrtc/v4"
)

var dedicatedPreparation ingestPreparationPool

// DedicatedInputPeer owns a data-only connection. Its channel/source lifetime is
// independent of media capture. Closed joins dispatch and native cleanup, so replacement can
// bound retiring resources without blocking the signaling reader.
type DedicatedInputPeer struct {
	ctx             context.Context
	cancel          context.CancelFunc
	queue           *dedicatedInputQueue
	validate        func([]byte) error
	state           func(string)
	cfg             Config
	mu              sync.Mutex
	channels        map[string]*pion.DataChannel
	opened          map[string]bool
	failed          bool
	answered        bool
	setupTimer      *time.Timer
	nativeMu        sync.Mutex
	pc              *pion.PeerConnection
	closeOnce       sync.Once
	nativeCloseOnce sync.Once
	closed          chan struct{}
	inbound         atomic.Int64 // inbound data-channel messages seen (diagnostic)
	inboundDropped  atomic.Int64 // inbound messages dropped because ctx was done
}

func NewDedicatedInputPeer(parent context.Context, cfg Config, epoch, control int, sink func(context.Context, generated.BrowserInputFrame), validate func([]byte) error, state func(string)) *DedicatedInputPeer {
	ctx, cancel := context.WithCancel(parent)
	p := &DedicatedInputPeer{ctx: ctx, cancel: cancel, cfg: cfg, validate: validate, state: state, channels: make(map[string]*pion.DataChannel), opened: make(map[string]bool), closed: make(chan struct{})}
	p.queue = newDedicatedInputQueue(ctx, epoch, control, sink, p.fail)
	p.queue.mu.Lock()
	p.queue.send = p.sendReport
	p.queue.mu.Unlock()
	context.AfterFunc(ctx, p.Close)
	return p
}
func (p *DedicatedInputPeer) Closed() <-chan struct{} { return p.closed }

// TakeLostInput reports, only once, whether the connection ended with an input that didn't
// reach the browser and that nobody has heard of. It is known once Closed is.
func (p *DedicatedInputPeer) TakeLostInput() bool {
	p.queue.mu.Lock()
	defer p.queue.mu.Unlock()
	lost := p.queue.lost
	p.queue.lost = false
	return lost
}

// RetiredSource returns the canceled input source after Close. Callers join
// Closed and drain this source's held input before admitting a replacement.
func (p *DedicatedInputPeer) RetiredSource() context.Context {
	p.queue.mu.Lock()
	defer p.queue.mu.Unlock()
	return p.queue.ctx
}
func (p *DedicatedInputPeer) Close() {
	p.closeOnce.Do(func() {
		p.queue.close() // first: the running input is to know that the connection cut it off
		p.cancel()
		p.mu.Lock()
		if p.setupTimer != nil {
			p.setupTimer.Stop()
		}
		p.mu.Unlock()
		go p.closeNative()
	})
}
func (p *DedicatedInputPeer) closeNative() {
	p.nativeCloseOnce.Do(func() {
		// Preparation can fail before the outer Answer caller invokes Close.
		// Cancel dispatch here as well before joining its worker.
		p.cancel()
		p.queue.close()
		p.nativeMu.Lock()
		if p.pc != nil {
			if err := p.pc.Close(); err != nil {
				slog.Warn("browser input peer cleanup failed", "error", err)
			}
		}
		p.nativeMu.Unlock()
		p.queue.mu.Lock()
		done := p.queue.done
		p.queue.mu.Unlock()
		<-done
		close(p.closed)
	})
}
func (p *DedicatedInputPeer) fail(reason string) {
	p.mu.Lock()
	if p.failed || p.ctx.Err() != nil {
		p.mu.Unlock()
		return
	}
	p.failed = true
	p.mu.Unlock()
	p.Close()
	if p.state != nil {
		p.state(reason)
	}
}

// SetHeldRelease supplies the release of everything a dropped input source
// still holds. It gets that source, already canceled, and no later input runs
// before it returned nil. Install before Answer.
func (p *DedicatedInputPeer) SetHeldRelease(release func(ctx, retired context.Context) error) {
	p.queue.mu.Lock()
	defer p.queue.mu.Unlock()
	p.queue.releaseHeld = release
}

// SetDropObserver reports why inputs were dropped and how long the oldest one
// had waited. The panel learns of the drop on the input channel; this is for
// the server log. It runs without internal locks, possibly on a timer.
func (p *DedicatedInputPeer) SetDropObserver(observer func(control int, reason string, waited time.Duration)) {
	p.queue.mu.Lock()
	defer p.queue.mu.Unlock()
	p.queue.observeDrop = observer
}

type inputOutcomeKey struct{}

// inputOutcome is what the sink says about the input it was given.
type inputOutcome struct{ refused, unclear atomic.Bool }

// ReportInputRefusedForRate tells the input connection that the input being
// dispatched with ctx was refused because too many came at once. It then counts
// as dropped instead of finished.
func ReportInputRefusedForRate(ctx context.Context) {
	if outcome, ok := ctx.Value(inputOutcomeKey{}).(*inputOutcome); ok {
		outcome.refused.Store(true)
	}
}

// errInputCutOff is the cause of a source that ended with a control command or with its
// connection. A source that ended at the time limit has another one.
var errInputCutOff = errors.New("input cut off")

// ReportInputCutOff tells the input connection what became of an input whose source ctx
// has ended: whether it may have reached the browser. It does nothing and returns false
// unless a control command or the end of the connection cut the input off.
func ReportInputCutOff(ctx context.Context, mayHaveArrived bool) bool {
	if !errors.Is(context.Cause(ctx), errInputCutOff) {
		return false
	}
	if outcome, ok := ctx.Value(inputOutcomeKey{}).(*inputOutcome); ok && mayHaveArrived {
		outcome.unclear.Store(true)
	} else if ok {
		outcome.refused.Store(true)
	}
	return true
}

// sendReport puts one report on the ordered channel of this connection.
func (p *DedicatedInputPeer) sendReport(report inputReport) error {
	var packet []byte
	var err error
	if report.finished {
		packet, err = EncodeInputFinished(generated.BrowserInputFinishedFrame{Type: "browser_input_finished", InputEpoch: p.queue.peer, ControlEpoch: report.control, FinishedThroughSeq: report.seq})
	} else {
		packet, err = EncodeInputDropped(generated.BrowserInputDroppedFrame{Type: "browser_input_dropped", InputEpoch: p.queue.peer, ControlEpoch: report.control, ThroughSeq: report.seq, LostUnstarted: report.lost})
	}
	if err != nil {
		return err
	}
	p.mu.Lock()
	channel := p.channels["input-reliable"]
	p.mu.Unlock()
	if p.ctx.Err() != nil {
		// Not a failure: this connection has ended, so nobody waits for the
		// report. A failed send on an open connection is returned below.
		return nil //nolint:nilerr // The end of the connection is no send error.
	}
	if channel == nil {
		return errors.New("ordered input channel missing")
	}
	return channel.Send(packet)
}

// SetActiveDispatchBudget supplies the browser's existing per-input bound.
func (p *DedicatedInputPeer) SetActiveDispatchBudget(budget time.Duration) {
	p.queue.setActiveDispatchBudget(budget)
}

// SetQueueTimingObserver observes admission time immediately before serial
// dispatch without changing the input source context or the wire frame.
func (p *DedicatedInputPeer) SetQueueTimingObserver(observer func(generated.BrowserInputFrame, InputQueueTiming)) {
	p.queue.setTimingObserver(observer)
}

func (p *DedicatedInputPeer) PauseControl(next int) (context.Context, <-chan struct{}, error) {
	return p.queue.pause(next)
}
func (p *DedicatedInputPeer) ResumeControl(next int) error { return p.queue.resume(next) }
func (p *DedicatedInputPeer) Answer(caller context.Context, sdp string) (string, error) {
	p.mu.Lock()
	if p.answered || p.ctx.Err() != nil {
		p.mu.Unlock()
		return "", errors.New("input peer already negotiated or closed")
	}
	p.answered = true
	p.mu.Unlock()
	// The only budget on this negotiation is the caller's own context (30s
	// from browser_dedicated_input.go's dispatchDedicatedInputOffer), matching
	// the ingest/viewer legs (ingest.go::handleIngestOfferOnce takes
	// admission.ctx uncapped). gatherTimeout applies only inside answerNative,
	// to decide whether to proceed with a partial answer, never to fail the
	// negotiation outright.
	ctx, cancel := context.WithCancel(caller)
	defer cancel()
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	if p.ctx.Err() != nil {
		cancel()
	}
	answer, err := dedicatedPreparation.runWithCleanup(ctx, func() (string, func(), error) {
		answer, err := p.answerNative(ctx, sdp)
		if err != nil {
			return "", p.closeNative, err
		}
		return answer, nil, nil
	})
	if err != nil {
		p.Close()
	}
	return answer, err
}
func (p *DedicatedInputPeer) answerNative(ctx context.Context, sdp string) (string, error) {
	p.nativeMu.Lock()
	defer p.nativeMu.Unlock()
	// Warn, not Info: the gateway's default log level is "warn"
	// (pkg/config/defaults.go's LogLevel), so Info would be invisible in every
	// default deployment. Volume is bounded — one-shot per negotiation (offer
	// summary, one line per candidate, state transitions).
	logf := func(format string, args ...any) {
		slog.Warn(fmt.Sprintf("browser dedicated input: "+format, args...))
	}
	prefix := fmt.Sprintf("[input-%d]", p.queue.peer)
	diag := newICEDiag(prefix, "input", logf)
	// Logged unconditionally, before any outcome is known: distinguishes
	// "offer never arrived" from "offer arrived and was rejected here" when
	// reading gateway.log alone.
	diag.noteRemoteOffer(sdp)
	if err := ctx.Err(); err != nil {
		logf("%s caller canceled before negotiation started: %v", prefix, err)
		return "", err
	}
	if err := p.ctx.Err(); err != nil {
		logf("%s peer canceled before negotiation started: %v", prefix, err)
		return "", err
	}
	// A dedicated offer must contain only an application section.
	applications := 0
	for _, line := range strings.Split(sdp, "\n") {
		if strings.HasPrefix(line, "m=") {
			if !strings.HasPrefix(line, "m=application ") {
				logf("%s rejected: offer is not data-only", prefix)
				return "", errors.New("input offer must be data-only")
			}
			applications++
		}
	}
	if applications != 1 {
		logf("%s rejected: offer has %d application section(s), want exactly 1", prefix, applications)
		return "", errors.New("input offer must have one application section")
	}
	session := NewSession(p.cfg, nil, logf)
	pc, err := session.buildPeerConnection(session.apiViewer, true)
	if err != nil {
		logf("%s buildPeerConnection failed: %v", prefix, err)
		return "", err
	}
	p.pc = pc
	own := newOwnAddress()
	pc.OnICECandidate(func(candidate *pion.ICECandidate) {
		diag.noteLocalCandidate(candidate)
		own.note(candidate)
	})
	pc.OnICEGatheringStateChange(diag.noteGatheringState)
	pc.OnICEConnectionStateChange(func(state pion.ICEConnectionState) {
		logf("%s ICE connection state -> %s", prefix, state.String())
		diag.noteICEState(state, pc)
	})
	pc.OnDataChannel(p.bindChannel)
	pc.OnConnectionStateChange(func(state pion.PeerConnectionState) {
		switch state {
		case pion.PeerConnectionStateFailed, pion.PeerConnectionStateDisconnected, pion.PeerConnectionStateClosed:
			p.fail("input connection closed")
		}
	})
	if err = pc.SetRemoteDescription(pion.SessionDescription{Type: pion.SDPTypeOffer, SDP: sdp}); err != nil {
		logf("%s SetRemoteDescription failed: %v", prefix, err)
		return "", fmt.Errorf("input offer: %w", err)
	}
	gathered := pion.GatheringCompletePromise(pc)
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		logf("%s CreateAnswer failed: %v", prefix, err)
		return "", err
	}
	if err = pc.SetLocalDescription(answer); err != nil {
		logf("%s SetLocalDescription failed: %v", prefix, err)
		return "", err
	}
	// Wait for ICE gathering to finish, but no longer than firstAddressWait
	// after the first own address, and never longer than gatherTimeout — after
	// that, proceed with whatever candidates are in hand rather than failing
	// the whole negotiation outright. See waitForGatherOrFirstAddress's doc
	// comment for the full rationale and the sibling behavior this mirrors.
	if err := waitForGatherOrFirstAddress(ctx, p.ctx, gathered, own.found, gatherTimeout, prefix, logf); err != nil {
		return "", err
	}
	local := pc.LocalDescription()
	if local == nil {
		return "", errors.New("input answer unavailable")
	}
	// Channels may fail to arrive even after SDP succeeds. Bound that setup too;
	// this timer is never an operation deadline on an accepted input source.
	p.mu.Lock()
	p.setupTimer = time.AfterFunc(gatherTimeout, func() {
		p.mu.Lock()
		ready := len(p.opened) == 2
		p.mu.Unlock()
		if !ready {
			p.fail("input channels did not open")
		}
	})
	if p.ctx.Err() != nil || len(p.opened) == 2 {
		p.setupTimer.Stop()
	}
	p.mu.Unlock()
	return local.SDP, nil
}

// waitForGatherOrProceed waits for ICE gathering to finish, up to timeout,
// then proceeds with the candidates already gathered, as the ingest leg does
// (ingest.go::handleIngestOfferOnce). A slow gather yields a partial answer;
// caller cancellation or peer close still fails immediately.
func waitForGatherOrProceed(ctx, peerCtx context.Context, gathered <-chan struct{}, timeout time.Duration, prefix string, logf func(string, ...any)) error {
	return waitForGatherOrFirstAddress(ctx, peerCtx, gathered, nil, timeout, prefix, logf)
}

// waitForGatherOrFirstAddress is waitForGatherOrProceed with the rule of the
// viewer leg (viewer_candidate.go) added: once first reports the server's
// first own address, the answer waits at most firstAddressWait longer. An
// address server that cannot be reached, or whose name lookup hangs, then
// costs that wait and not pion's own 5s or the whole timeout.
func waitForGatherOrFirstAddress(
	ctx, peerCtx context.Context, gathered, first <-chan struct{}, timeout time.Duration,
	prefix string, logf func(string, ...any),
) error {
	start := time.Now()
	switch waitForAnswerAddresses(ctx, peerCtx, gathered, first, timeout) {
	case answerCallerEnded:
		logf("%s caller canceled while gathering: %v", prefix, ctx.Err())
		return ctx.Err()
	case answerPeerEnded:
		logf("%s peer closed while gathering: %v", prefix, peerCtx.Err())
		return peerCtx.Err()
	case answerSearchOver:
		logf("%s gathering complete in %dms, sending answer", prefix, time.Since(start).Milliseconds())
	case answerFirstAddressWaitOver:
		logf("%s gathering still running %s after the first own address, sending answer with the addresses found so far",
			prefix, firstAddressWait)
	case answerSearchLimit:
		logf("%s WARNING: gathering did not complete within %s, sending partial answer", prefix, timeout)
	}
	return nil
}

func (p *DedicatedInputPeer) bindChannel(dc *pion.DataChannel) {
	hover := dc.Label() == "input-hover"
	valid := inputChannelShapeValid(dc)
	p.mu.Lock()
	if !valid || p.channels[dc.Label()] != nil || p.ctx.Err() != nil {
		duplicate := p.channels[dc.Label()] != nil
		ctxErr := p.ctx.Err()
		p.mu.Unlock()
		// Say WHICH predicate rejected the channel. This branch surfaces to the
		// operator as "Could not negotiate the input connection", and until now
		// it named nothing — so a peer whose ICE connects fine, and whose input
		// then silently never arrives, gave the investigator no way to tell a
		// label mismatch from a protocol mismatch from a duplicate. That
		// ambiguity cost several rounds on the ui-browser shard.
		logRejectedInputChannel(dc, duplicate, ctxErr)
		if dc.Protocol() == inputBinaryRetiredProtocol {
			p.fail(InputClientOutdated)
			return
		}
		p.fail("invalid input data channel")
		return
	}
	dedicatedInputLogf("input data channel accepted: label=%q protocol=%q ordered=%t", dc.Label(), dc.Protocol(), dc.Ordered())
	p.channels[dc.Label()] = dc
	p.mu.Unlock()
	dc.OnOpen(func() {
		p.mu.Lock()
		if p.ctx.Err() != nil {
			p.mu.Unlock()
			return
		}
		p.opened[dc.Label()] = true
		ready := len(p.opened) == 2
		if ready && p.setupTimer != nil {
			p.setupTimer.Stop()
		}
		p.mu.Unlock()
		if ready && p.state != nil {
			p.state("ready")
		}
	})
	dc.OnClose(func() { p.fail("input data channel closed") })
	dc.OnError(func(error) { p.fail("input data channel failed") })
	dc.OnMessage(func(message pion.DataChannelMessage) {
		p.handleInputMessage(dc, hover, message)
	})
}

// handleInputMessage validates and submits one inbound binary input frame.
// Reached from bindChannel's OnMessage callback; receives the channel and its
// hover flag as parameters because the closure captured them at bind time.
//
// First inbound message per channel is reported, and a context-cancelled
// drop is reported too. Every OTHER rejection below calls p.fail() and
// reaches the operator; this one returned silently, so a peer whose
// context had already been cancelled swallowed every input byte with no
// trace anywhere. From outside that is identical to "the SPA never sent"
// — and the two have opposite fixes. The ui-browser shard spent several
// investigations unable to tell them apart.
func (p *DedicatedInputPeer) handleInputMessage(dc *pion.DataChannel, hover bool, message pion.DataChannelMessage) {
	if n := p.inbound.Add(1); n == 1 {
		dedicatedInputLogf("first inbound input message on %q (%d bytes, string=%t)", dc.Label(), len(message.Data), message.IsString)
	}
	if err := p.ctx.Err(); err != nil {
		if p.inboundDropped.Add(1) == 1 {
			dedicatedInputLogf("input message DROPPED on %q: peer context already done (%v) — further drops counted, not logged", dc.Label(), err)
		}
		return
	}
	p.mu.Lock()
	ready := len(p.opened) == 2
	p.mu.Unlock()
	if !ready {
		p.fail("input channels not ready")
		return
	}
	if message.IsString || len(message.Data) > inputBinaryMaxBytes {
		p.fail("invalid input message")
		return
	}
	frame, err := DecodeInputPacket(message.Data)
	if err != nil {
		p.fail("invalid input payload")
		return
	}
	if frame.TabId == "" {
		frame.TabId = NoTabID
	}
	if p.validate != nil {
		raw, err := json.Marshal(frame)
		if err != nil {
			p.fail("invalid input payload")
			return
		}
		if err := p.validate(raw); err != nil {
			p.fail("invalid input payload")
			return
		}
	}
	if frame.Type != "browser_input" {
		p.fail("invalid input payload")
		return
	}
	if pointerInputIncomplete(frame) {
		dedicatedInputLogf("pointer input refused: kind=%s has no position or picture size", frame.Kind)
		p.queue.submitRefused(hover, frame)
		return
	}
	p.queue.submit(hover, frame)
}

// pointerInputIncomplete reports whether a pointer input does not say where on
// the picture it was made.
func pointerInputIncomplete(frame generated.BrowserInputFrame) bool {
	switch frame.Kind {
	case "mouse_move", "mouse_down", "mouse_up", "wheel":
		return frame.X == nil || frame.Y == nil || frame.CaptureWidth == nil || frame.CaptureHeight == nil
	default:
		return false
	}
}

// dedicatedInputLogf mirrors the peer's existing Warn-level logging shape (see
// the logf closure built in Answer). bindChannel is reached from pion's
// OnDataChannel callback, which has no access to that closure, and the gateway
// filters below Warn — so Info here would be invisible, which is the exact trap
// the ICE diagnostics fell into.
func dedicatedInputLogf(format string, args ...any) {
	slog.Warn(fmt.Sprintf("browser dedicated input: "+format, args...))
}

// logRejectedInputChannel reports every attribute bindChannel checked next to
// what was expected. Extracted from bindChannel so the diagnostic's branches do
// not count against that function's complexity budget — the reporting is
// incidental to the decision, and the budget should measure the decision.
func logRejectedInputChannel(dc *pion.DataChannel, duplicate bool, ctxErr error) {
	retx := "nil"
	if v := dc.MaxRetransmits(); v != nil {
		retx = fmt.Sprintf("%d", *v)
	}
	life := "nil"
	if v := dc.MaxPacketLifeTime(); v != nil {
		life = fmt.Sprintf("%d", *v)
	}
	dedicatedInputLogf("input data channel REJECTED: label=%q protocol=%q negotiated=%t ordered=%t max_retransmits=%s max_packet_lifetime=%s duplicate=%t ctx_err=%v (want label input-reliable|input-hover, protocol %q, negotiated=false, lifetime=nil; reliable: ordered=true retransmits=nil; hover: ordered=false retransmits=0)",
		dc.Label(), dc.Protocol(), dc.Negotiated(), dc.Ordered(), retx, life, duplicate, ctxErr, InputBinaryProtocol)
}

// inputChannelShapeValid answers the one question bindChannel needs: does this
// data channel have the shape the input protocol requires? Extracted so the
// predicate's branches are budgeted where the decision lives, not inside the
// bind path that also handles locking, duplicate detection and failure
// reporting. Reliable is ordered with no retransmit cap; hover is unordered
// with a zero cap; both carry the binary protocol, are not negotiated, and set
// no packet lifetime.
func inputChannelShapeValid(dc *pion.DataChannel) bool {
	hover := dc.Label() == "input-hover"
	if dc.Label() != "input-reliable" && !hover {
		return false
	}
	if dc.Protocol() != InputBinaryProtocol || dc.Negotiated() || dc.MaxPacketLifeTime() != nil {
		return false
	}
	if hover {
		return !dc.Ordered() && dc.MaxRetransmits() != nil && *dc.MaxRetransmits() == 0
	}
	return dc.Ordered() && dc.MaxRetransmits() == nil
}

package webrtc

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/pion/rtcp"
	"github.com/pion/webrtc/v4"
)

// ViewerHandle identifies the SPECIFIC viewer PeerConnection one
// HandleViewerOfferHandle call created, so a caller can later undo ONLY that
// exact attempt via CloseViewerIfCurrent -- safe even if a NEWER
// HandleViewerOffer[Handle] call for the SAME viewerID has since replaced it
// (e.g. two browser_webrtc_offer frames in flight at once for one
// connection: a superseded/failed offer's own cleanup running after a newer,
// already-committed offer for the same viewerID has taken over -- see
// CloseViewerIfCurrent's doc comment for the incident this closes). Opaque:
// callers must not inspect or compare its fields.
//
// HandleViewerOfferHandle/CloseViewerIfCurrent both declare this as `any`
// (not *ViewerHandle) at their signature boundary. That began as a build-tag
// requirement — pkg/tools/browser's viewerOfferHandler interface had to name
// the method signature in a file that also compiled under `-tags lite`, where
// this type did not exist — and ADR-067 §10 step 14 has since retired that
// variant. The `any` is kept because the interface is still an OPTIONAL
// capability satisfied by narrower test fakes that have no ViewerHandle of
// their own. Callers still get a concrete *ViewerHandle back dynamically;
// treat the `any` as opaque and pass it straight to CloseViewerIfCurrent
// rather than inspecting it.
type ViewerHandle struct {
	viewerID string
	pc       *webrtc.PeerConnection
}

// HandleViewerOffer is the signaling entry point for a VIEWER leg: an
// external browser (or, in tests, a fake Pion "viewer") creates a recvonly
// PeerConnection for video/audio and POSTs its offer here, keyed by
// viewerID (caller-assigned, e.g. the browser WS connection ID). Non-trickle:
// this call blocks until ICE gathering completes, or firstAddressWait after
// the server's first own address, and returns one answer SDP.
//
// The relay waits for the shared video track to exist (the encoder may not
// have connected yet) before answering; the sound track is
// always part of the answer, fed or not (see newAudioTrack). The viewer's
// own "input" data channel (label "input") is wired to the Session's
// InputSink via OnDataChannel, since the viewer is the offering side.
//
// If viewerID collides with an already-attached viewer (e.g. a reconnect
// that races the old connection's teardown), the old PeerConnection is
// closed and replaced -- same pattern as ingest replacement.
//
// This is a thin wrapper around HandleViewerOfferHandle that discards the
// handle, kept with this EXACT 2-return signature because it implements
// RelaySession (capture_session.go), which the package's test fakes must
// also keep satisfying unchanged. A caller that needs supersede-safe
// cleanup (CaptureSession) calls HandleViewerOfferHandle directly instead,
// via the optional-capability pattern (capture_session.go's
// viewerOfferHandler) rather than widening RelaySession itself.
func (s *Session) HandleViewerOffer(viewerID string, sdpOffer string) (answer string, err error) {
	answer, _, err = s.HandleViewerOfferHandle(viewerID, sdpOffer)
	return answer, err
}

// HandleViewerOfferHandle behaves exactly like HandleViewerOffer (identical
// contract -- see its doc comment) but additionally returns an opaque handle
// (dynamically a *ViewerHandle -- see its doc comment for why this method
// declares `any` rather than the concrete type) identifying the resulting
// viewer PeerConnection, valid from the moment this attempt registers itself
// in s.viewers (see the registration point below) even on a LATER failure in
// this same call (SetRemoteDescription/CreateAnswer/SetLocalDescription) --
// exactly the window a supersede-safe caller needs covered, since a
// concurrent newer offer for the same viewerID could replace this attempt's
// registration before this call even returns. A true nil interface before
// that registration point (empty viewerID/SDP, no ingest video track yet,
// closed session, PC/track-add failures) -- nothing exists yet for a caller
// to protect.
func (s *Session) HandleViewerOfferHandle(viewerID string, sdpOffer string) (answer string, handle any, err error) {
	return s.HandleViewerOfferHandleContext(context.Background(), viewerID, sdpOffer)
}

// HandleViewerOfferHandleContext retains the original attachment lifetime for
// this peer. Returning an answer does not end that lifetime.
func (s *Session) HandleViewerOfferHandleContext(parent context.Context, viewerID string, sdpOffer string) (answer string, handle any, err error) {
	return s.handleViewerOfferHandle(parent, parent, nil, viewerID, sdpOffer)
}

func (s *Session) handleViewerOfferHandle(ctx, parent context.Context, request *viewerRequestAdmission, viewerID, sdpOffer string) (answer string, handle any, err error) {
	if parent == nil {
		return "", nil, fmt.Errorf("webrtc: viewer offer: nil attachment context")
	}
	if parentErr := parent.Err(); parentErr != nil {
		return "", nil, fmt.Errorf("webrtc: viewer offer: %w", parentErr)
	}
	if viewerID == "" {
		return "", nil, fmt.Errorf("webrtc: viewer offer: empty viewerID")
	}
	if sdpOffer == "" {
		return "", nil, fmt.Errorf("webrtc: viewer offer: empty SDP")
	}

	id := s.nextConnID()
	prefix := fmt.Sprintf("[viewer-%d/%s]", id, viewerID)
	s.logf("%s offer received (%d bytes SDP)", prefix, len(sdpOffer))

	videoTrack, audioTrack, ok := s.waitForTracksContext(ctx, waitForTracksTimeout)
	if requestErr := context.Cause(ctx); requestErr != nil {
		return "", nil, fmt.Errorf("webrtc: viewer offer: %w", requestErr)
	}
	if !ok {
		// %w wraps ErrNoIngestVideoTrack (ingest.go) so the gateway
		// (browser_webrtc.go) can classify this SPECIFIC failure mode via
		// errors.Is, separately from every other HandleViewerOffer error —
		// see ErrNoIngestVideoTrack's doc comment. Message text is unchanged
		// from before this fix (still "no ingest video track after waiting
		// <N>s") so existing log-scraping/greps keep matching.
		return "", nil, fmt.Errorf(
			"webrtc: viewer %s: %w after waiting %s",
			prefix, ErrNoIngestVideoTrack, waitForTracksTimeout,
		)
	}

	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return "", nil, fmt.Errorf("webrtc: session closed")
	}

	var published atomic.Pointer[ViewerHandle]
	var prepared *viewerPreparedCandidate
	err = s.viewerPreparations.run(ctx, func() error {
		var prepareErr error
		prepared, prepareErr = s.prepareViewerCandidate(ctx, parent, request, prefix, viewerID, sdpOffer, videoTrack, audioTrack, &published)
		return prepareErr
	}, func() {
		if prepared != nil {
			s.retireViewerCandidate(prepared.vc)
		}
	})
	// A canceled caller synchronizes with the short publication lock: either
	// no attempt was installed, or its exact cleanup handle is already visible.
	s.viewersMu.Lock()
	if h := published.Load(); h != nil {
		handle = h
	}
	s.viewersMu.Unlock()
	if err != nil {
		return "", handle, err
	}
	if request != nil {
		if err = s.installViewerCandidate(ctx, request, prefix, prepared.vc, nil); err != nil {
			s.retireViewerCandidate(prepared.vc)
			return "", nil, err
		}
		handle = prepared.vc.handle
	}
	if err := context.Cause(ctx); err != nil {
		s.retireViewerCandidate(prepared.vc)
		return "", handle, err
	}
	if request != nil && !s.IsViewerCurrent(handle) {
		s.retireViewerCandidate(prepared.vc)
		return "", handle, errStaleViewerRequest
	}
	s.logf("%s answer sent to viewer", prefix)
	s.pliBurstForNewViewer(prefix)
	return prepared.answer, handle, nil
}

// disconnectGracePeriod bounds how long a viewer PeerConnection may sit in
// the Disconnected state -- a transient, often-recoverable ICE blip (e.g. a
// brief Wi-Fi drop) that Pion's own ICE agent can recover from on its own
// without ever reaching Failed -- before this package gives up on it.
// Fix-wave CRIT design decision: Disconnected must NOT be evicted
// immediately like Failed/Closed (that would cost a full session/encoder
// re-negotiation for every momentary network hiccup), but it also must not
// be tracked forever: if the state hasn't recovered to Connected within this
// window, treat it the same as an outright failure. A var (not const) purely
// as a test seam, mirroring captureGracePeriod's established pattern in the
// sibling pkg/tools/browser package.
// Raised 10s -> 30s (2026-07-30 UAT, Batam->Fly over VPN on iPad Safari).
// The relay must never evict a viewer the CLIENT is still trying to recover:
// src/lib/browserWebRTC.ts tolerates an ICE 'disconnected' for
// DEFAULT_DISCONNECTED_GRACE_MS (raised to 15s in the same fix) before it
// gives up, so anything below that here makes the server the first to quit
// and guarantees the client's recovery attempt lands on an already-evicted
// registration. 30s leaves clear headroom above the client's 15s.
var disconnectGracePeriod = 30 * time.Second

// scheduleDisconnectEviction arms a one-shot timer for a viewer
// PeerConnection that just entered the Disconnected state (see
// disconnectGracePeriod's doc comment for the design rationale). When the
// timer fires it re-checks pc's CURRENT state: if the connection has
// recovered to Connected in the meantime, this is a no-op and the viewer is
// left alone; otherwise (still Disconnected, or it worsened) it is evicted
// and closed exactly like a Failed/Closed connection via removeViewer.
// Multiple Disconnected callbacks for the same pc (Pion can re-fire) simply
// arm multiple redundant, harmless timers -- removeViewer's own
// cur.pc==pc registry check makes eviction idempotent.
func (s *Session) scheduleDisconnectEviction(viewerID string, pc *webrtc.PeerConnection) {
	time.AfterFunc(disconnectGracePeriod, func() {
		if pc.ConnectionState() == webrtc.PeerConnectionStateConnected {
			return
		}
		s.removeViewer(viewerID, pc)
	})
}

// stopViewerConn cancels input and stops each sender/data channel directly.
// Queue cancellation does not depend on Pion delivering an OnClose event;
// explicit sender stops unblock RTCP reads even on a degraded transport.
// Callers also close the whole peer. A nil connection or absent channel is
// safe, and transport shutdown errors remain visible through the session log.
func (s *Session) stopViewerConn(vc *viewerConn) {
	vc.cancelInput()
	if vc == nil {
		return
	}
	for _, snd := range vc.senders {
		if err := snd.Stop(); err != nil {
			s.logf("webrtc: stopViewerConn: RTP sender stop failed: %v", err)
		}
	}
	if vc.dc != nil {
		if err := vc.dc.Close(); err != nil {
			s.logf("webrtc: stopViewerConn: data channel close failed: %v", err)
		}
	}
}

// removeViewer drops viewerID from the registry, but only if the entry still
// points at pc -- guards against a stale close callback firing after the
// viewer has already been replaced (HandleViewerOffer reconnect) or removed
// (CloseViewer). Also closes pc asynchronously (fix-wave CRIT: this
// previously only deleted the map entry, leaking the PeerConnection itself
// plus its two drainViewerRTCP goroutines, its runInputQueue goroutine
// (inputdc.go), and its UDP sockets on every ICE-terminal-state transition
// -- see OnConnectionStateChange's call sites above). Close is idempotent
// (Pion tolerates redundant calls), matching the same close-guarded-by-
// registry-membership pattern HandleViewerOffer's same-viewerID replacement
// already uses (:79-83 above).
//
// CI-confirmed fix-wave: calls stopViewerConn SYNCHRONOUSLY (before spawning
// the async pc.Close() below) so drainViewerRTCP/runInputQueue are given an
// explicit, code-owned termination signal immediately, rather than depending
// solely on pc.Close()'s own (correct, but asynchronous and multi-hop)
// cascade to reach the same result eventually -- see stopViewerConn's doc
// comment for the CI incident (TestSessionViewerICEDisconnect_
// ClientVanishesWithoutSignaling_ServerEvictsAndClosesPC timing out waiting
// for both goroutines to exit under real network conditions) this closes.
//
// Fix-wave: notifies onViewerRemoved (SetOnViewerRemoved's doc comment) on
// every ACTUAL eviction (stillCurrent), AFTER s.viewersMu is released and
// with no other Session-internal lock held -- so the callback is free to
// call back into this Session (e.g. Stats()) without risking a self-deadlock.
// This is the sole call site for that notification: both the terminal
// ICE/PeerConnection-state path (OnConnectionStateChange, above) and the
// unrecovered-disconnect-grace-period path (scheduleDisconnectEviction,
// below) funnel through here, and CloseViewerIfCurrent (an external caller's
// identity-checked close) delegates to this exact function too, so it gets
// the same notification for free.
func (s *Session) removeViewer(viewerID string, pc *webrtc.PeerConnection) {
	s.viewersMu.Lock()
	cur, exists := s.viewers[viewerID]
	stillCurrent := exists && cur.pc == pc
	var handle *ViewerHandle
	if stillCurrent {
		cur.cancelInput()
		handle = cur.handle
		delete(s.viewers, viewerID)
	}
	count := len(s.viewers)
	s.viewersMu.Unlock()
	if !stillCurrent {
		return
	}
	s.logf("[viewer/%s] disconnected, count now %d", viewerID, count)
	s.stopViewerConn(cur)
	go func() {
		if cerr := pc.Close(); cerr != nil {
			s.logf("[viewer/%s] removeViewer: close failed: %v", viewerID, cerr)
		}
	}()
	// handle is the exact *ViewerHandle instance minted for cur at
	// registration time (viewerConn.handle, set once in
	// HandleViewerOfferHandle and never mutated) -- passed through verbatim
	// so a caller (CaptureSession.removeViewerByRelayHandle) can recognize
	// its own registration by equality, not just by viewerID (GAP 2
	// fix-wave finding).
	s.notifyViewerRemoved(viewerID, handle)
}

// CloseViewerIfCurrent undoes the specific viewer attempt handle identifies
// -- closing and evicting its PeerConnection -- but ONLY if it is STILL the
// currently-registered connection for its viewerID, i.e. no newer
// HandleViewerOffer[Handle] call for the SAME viewerID has replaced it in the
// meantime. A safe no-op if handle is nil, was never obtained from
// HandleViewerOfferHandle (e.g. a nil interface, or one of the wrong
// dynamic type), or is already superseded/removed.
//
// handle is declared `any` (dynamically a *ViewerHandle) for the same
// build-tag-neutral-interface reason ViewerHandle's own doc comment
// explains -- treat it as opaque and pass through whatever
// HandleViewerOfferHandle returned, never construct one directly.
//
// This closes the exact gap CloseViewer(viewerID string) alone cannot: that
// method closes WHATEVER is currently registered for viewerID, trusting the
// caller that it is still theirs -- unsafe once two HandleViewerOffer(Handle)
// calls for the same viewerID can be in flight at once. Concretely: a
// superseded or ultimately-failed offer's own cleanup (pkg/gateway/
// browser_webrtc.go's handleWebRTCOffer, on the "offer failed" and "offer
// superseded before commit" branches) used to run plain
// CloseViewer(viewerID) + CaptureSession.RemoveViewer(viewerID) -- both keyed
// ONLY by viewerID -- which, if that cleanup happened to run AFTER a NEWER,
// already-committed offer for the same viewerID had replaced the registry
// entry, would close and evict the WINNING, actively-viewed connection
// instead of the losing one.
//
// Delegates to removeViewer -- the SAME identity-checked (cur.pc == pc)
// delete-and-async-close this package already uses for a relay-side ICE
// eviction -- so a still-current close here ALSO fires the onViewerRemoved
// notification exactly as an ICE failure would (see removeViewer's doc
// comment): a caller doesn't need any separate viewerID-keyed bookkeeping
// call alongside this one.
func (s *Session) CloseViewerIfCurrent(handle any) {
	h, ok := handle.(*ViewerHandle)
	if !ok || h == nil {
		return
	}
	s.removeViewer(h.viewerID, h.pc)
}

// CloseViewer closes and removes the viewer connection for viewerID, if any.
// Safe to call for an unknown/already-gone viewerID (no-op).
func (s *Session) CloseViewer(viewerID string) {
	s.viewersMu.Lock()
	vc, exists := s.viewers[viewerID]
	if exists {
		vc.cancelInput()
		delete(s.viewers, viewerID)
	}
	s.viewersMu.Unlock()
	if !exists {
		return
	}
	// Explicit, synchronous termination of vc's RTPSenders/input-queue --
	// see stopViewerConn's doc comment for why this package does not rely
	// solely on the pc.Close() call below to unblock
	// drainViewerRTCP/runInputQueue.
	s.stopViewerConn(vc)
	if err := vc.pc.Close(); err != nil {
		s.logf("[viewer/%s] CloseViewer: close failed: %v", viewerID, err)
	}
}

// drainViewerRTCP reads RTCP on one viewer's outgoing RTPSender (video or
// audio) so its buffer never blocks -- standard Pion requirement for any
// sender not otherwise inspected -- AND, unlike the plain discard this
// replaced, inspects every packet for a PictureLossIndication or
// FullIntraRequest: the browser's own decoder generates these on packet
// loss to ask for a fresh keyframe. Before this fix that feedback dead-ended
// here (the fix-wave's CRIT finding: "video froze while audio kept
// playing" -- exactly what happens when a viewer loses a keyframe reference
// and never gets a new one to resync). It is forwarded to the ingest
// connection via forwardPLIThrottled, throttled ACROSS ALL viewers combined
// so a storm of loss reports from several viewers can't force the encoder
// into a constant-keyframe death spiral.
func (s *Session) drainViewerRTCP(prefix string, sender *webrtc.RTPSender) {
	buf := make([]byte, 1500)
	for {
		n, _, err := sender.Read(buf)
		if err != nil {
			return
		}
		pkts, unmarshalErr := rtcp.Unmarshal(buf[:n])
		if unmarshalErr != nil {
			continue
		}
		for _, pkt := range pkts {
			switch p := pkt.(type) {
			case *rtcp.PictureLossIndication, *rtcp.FullIntraRequest:
				s.forwardPLIThrottled(prefix)
			case *rtcp.ReceiverReport:
				// ADR-069 Finding 2: this is the only place the gateway ever
				// learns what the VIEWER's link is actually doing. It used to
				// be dropped on the floor, so the encoder congestion-
				// controlled against the loopback ingest hop instead. Take the
				// WORST block in the report: one bad receiver is congestion.
				var worst float64
				for _, rb := range p.Reports {
					if f := normalizeFractionLost(rb.FractionLost); f > worst {
						worst = f
					}
				}
				s.noteViewerLoss(worst, time.Now())
			}
		}
	}
}

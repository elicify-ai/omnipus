package gateway

import (
	"context"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// browserWebRTCOfferRequest is an immutable server-dispatched operation; the
// attachment lifetime remains separate from its temporary negotiation context.
type browserWebRTCOfferRequest struct {
	epoch      uint64
	attachment browserAttachmentRequest
	admitted   time.Time // when the offer was accepted, before its handler started
	ctx        context.Context
	cancel     context.CancelFunc
}

func (s *browserConnState) webRTCOfferRequest(epoch uint64) (*browserWebRTCOfferRequest, bool) {
	s.webrtcMu.Lock()
	defer s.webrtcMu.Unlock()
	r := s.webrtcRequest
	if epoch == 0 || r == nil || r.epoch != epoch || r.ctx.Err() != nil {
		return nil, false
	}
	return r, true
}

func (s *browserConnState) finishWebRTCOffer(epoch uint64) {
	s.webrtcMu.Lock()
	defer s.webrtcMu.Unlock()
	if r := s.webrtcRequest; r != nil && r.epoch == epoch {
		r.cancel()
		s.webrtcRequest = nil
	}
}

// This check also remains useful after temporary negotiation has finished:
// queued answers and input errors retain the original attachment and epoch.
func (s *browserConnState) webRTCRequestOriginCurrent(r *browserWebRTCOfferRequest) bool {
	if r == nil || r.attachment.ctx == nil {
		return false
	}
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	s.webrtcMu.Lock()
	defer s.webrtcMu.Unlock()
	return s.attachmentCtx == r.attachment.ctx && r.attachment.ctx.Err() == nil && s.webrtcEpoch == r.epoch
}

// webRTCOfferDiscardReportable reports whether the panel still wants to hear
// that this offer was discarded: its attachment stands, and the offer was not
// withdrawn by a detach. A newer offer does not silence the report.
func (s *browserConnState) webRTCOfferDiscardReportable(r *browserWebRTCOfferRequest) bool {
	if r == nil || r.attachment.ctx == nil {
		return false
	}
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	s.webrtcMu.Lock()
	defer s.webrtcMu.Unlock()
	return s.attachmentCtx == r.attachment.ctx && r.attachment.ctx.Err() == nil &&
		(s.webrtcEpoch == r.epoch || s.webrtcRequest != nil)
}

// reportDiscardedWebRTCOffer runs deferred when an offer ends. answered is read
// then, not when the call is deferred.
func (s *browserConnState) reportDiscardedWebRTCOffer(
	wc *browserWSConn, r *browserWebRTCOfferRequest, viewerID, sessID string, offerID *int, answered *bool,
) {
	if *answered {
		return
	}
	reason := "offer_superseded"
	wc.sendCriticalScopedGen(generated.BrowserWebRTCStateFrame{
		Type: string(generated.WsFrameTypeBrowserWebrtcState), SessionId: &sessID, Available: true, Reason: &reason, OfferId: offerID,
	}, dropContext(sessID, viewerID, "webrtc-state:"+reason), r.attachment.ctx, func() bool { return s.webRTCOfferDiscardReportable(r) })
}

func captureRunning(cs *browser.CaptureSession) bool {
	select {
	case <-cs.Done():
		return false
	default:
		return true
	}
}

// sameMeasuredFrame reports whether current is still the confirmed picture and
// has a measured size.
func sameMeasuredFrame(current, confirmed browser.CaptureFrameState) bool {
	return current.CaptureID == confirmed.CaptureID && current.Generation == confirmed.Generation && current.Width > 0 && current.Height > 0
}

// newerConfirmedFrame returns the picture an answer names. The connection is
// the same for every page, so a page change while the answer was prepared does
// not make it worthless: an offer that named no picture is answered for the
// current one (live view recovery spec, Q10), once that picture has its
// measured size. The wait for that size ends webrtc.ViewerAnswerLimit after
// since, the moment the offer was accepted: a slow capture start uses up the
// same time. The limit is for the waiting only: a newer picture that is already
// measured is used even when the time is used up. The end of the negotiation
// always counts, because the panel then no longer wants this answer.
//
// In every other case the result is confirmed as it was given: the offer named
// its picture, nothing changed, or no newer picture was confirmed in time. The
// check of the current picture that follows in the caller then refuses an
// answer that is out of date, and the panel is told offer_superseded.
func newerConfirmedFrame(
	negotiation context.Context, cs *browser.CaptureSession, confirmed browser.CaptureFrameState, named bool, since time.Time,
) browser.CaptureFrameState {
	if named || sameMeasuredFrame(cs.FrameState(), confirmed) {
		return confirmed
	}
	ctx, cancel := context.WithDeadline(negotiation, since.Add(webrtc.ViewerAnswerLimit))
	defer cancel()
	newer, err := cs.WaitConfirmedFrame(ctx, "", 0)
	if err != nil {
		// WaitConfirmedFrame looks at its deadline before it looks at the picture.
		newer = cs.FrameState()
	}
	// Never name the old picture as the newer one, nor one without a size.
	if negotiation.Err() != nil || newer.Width <= 0 || newer.Height <= 0 || sameMeasuredFrame(newer, confirmed) {
		return confirmed
	}
	return newer
}

func (s *browserConnState) commitWebRTCAttachmentForRequest(r *browserWebRTCOfferRequest, att *webrtcAttachment) bool {
	if r == nil || att == nil || r.attachment.ctx == nil {
		return false
	}
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	s.webrtcMu.Lock()
	defer s.webrtcMu.Unlock()
	if s.attachmentPending || s.attachmentCtx != r.attachment.ctx || r.attachment.ctx.Err() != nil ||
		s.webrtcEpoch != r.epoch || s.webrtcRequest != r || r.ctx.Err() != nil {
		return false
	}
	s.webrtc = att
	return true
}

func (s *browserConnState) webRTCAttachmentCurrent(r *browserWebRTCOfferRequest, att *webrtcAttachment) bool {
	if r == nil || att == nil || r.attachment.ctx == nil {
		return false
	}
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	s.webrtcMu.Lock()
	defer s.webrtcMu.Unlock()
	return !s.attachmentPending && s.attachmentCtx == r.attachment.ctx && r.attachment.ctx.Err() == nil &&
		s.webrtcEpoch == r.epoch && s.webrtc == att
}

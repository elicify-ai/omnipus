package browser

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/tools/browser/webrtc"
)

// historyIngestHandler models the loopback encoder-facing gateway for the
// real Chrome history tests. Unlike reproIngestServer, it keeps an obsolete
// offer on the same socket and requests the current frame, like serveBoundIngest.
func historyIngestHandler(cs *CaptureSession, logf func(string, ...any), onRecapture func(CaptureFrameState)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			logf("history ingest upgrade: %v", err)
			return
		}
		closeSocket := func() { _ = conn.Close() }
		defer closeSocket()
		conn.SetReadLimit(256 * 1024)
		var hello generated.BrowserCaptureHelloFrame
		if deadlineErr := conn.SetReadDeadline(time.Now().Add(historyChromeWait)); deadlineErr != nil {
			logf("history ingest hello deadline: %v", deadlineErr)
			return
		}
		if readErr := conn.ReadJSON(&hello); readErr != nil {
			logf("history ingest hello: %v", readErr)
			return
		}
		if hello.Type != "browser_capture_hello" || !cs.ValidateToken(hello.Token) {
			logf("history ingest refused the hello")
			return
		}
		cs.RecordExtVersion(hello.ExtVersion)

		writer := &historyIngestWriter{conn: conn, onRecapture: onRecapture}
		prior, epoch, err := cs.BindIngestRecaptureContext(r.Context(), writer.control, writer.recapture, closeSocket)
		if err != nil {
			logf("history ingest binding: %v", err)
			return
		}
		defer cs.UnbindIngest(epoch)
		if prior != nil {
			prior()
		}
		cs.RecaptureFrameContext(r.Context(), cs.FrameState())
		serveHistoryOffers(r.Context(), cs, epoch, writer, logf)
	}
}

type historyIngestWriter struct {
	conn        *websocket.Conn
	mu          sync.Mutex
	onRecapture func(CaptureFrameState)
}

func (w *historyIngestWriter) write(ctx context.Context, payload any, current func() bool) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if current != nil && !current() {
		return context.Canceled
	}
	if err := w.conn.SetWriteDeadline(time.Now().Add(historyChromeWait)); err != nil {
		return err
	}
	return w.conn.WriteJSON(payload)
}

func (w *historyIngestWriter) control(action string, reason *string, _, _, bitrate int) error {
	frame := generated.BrowserCaptureControlFrame{Type: "browser_capture_control", Action: action, Reason: reason}
	if bitrate > 0 {
		frame.MaxBitrate = &bitrate
	}
	return w.write(context.Background(), frame, nil)
}

func (w *historyIngestWriter) recapture(ctx context.Context, f CaptureFrameState, current func() bool) error {
	generation := int(f.Generation)
	err := w.write(ctx, generated.BrowserCaptureControlFrame{
		Type: "browser_capture_control", Action: "recapture", CaptureGeneration: &generation,
		TargetId: &f.TargetID, ExpectedWidth: &f.Width, ExpectedHeight: &f.Height, CaptureScale: &f.Scale,
	}, current)
	if err == nil {
		w.onRecapture(f)
	}
	return err
}

func serveHistoryOffers(ctx context.Context, cs *CaptureSession, epoch uint64, w *historyIngestWriter, logf func(string, ...any)) {
	for {
		if err := w.conn.SetReadDeadline(time.Now().Add(historyChromeWait)); err != nil {
			logf("history ingest read deadline: %v", err)
			return
		}
		_, raw, err := w.conn.ReadMessage()
		if err != nil {
			return // normal when capture stops and closes the encoder connection
		}
		var control generated.BrowserCaptureControlFrame
		if err := json.Unmarshal(raw, &control); err != nil {
			logf("history ingest invalid frame: %v", err)
			return
		}
		switch control.Type {
		case "browser_capture_control":
			if control.Action == "ping" {
				cs.RecordPing()
			}
		case "browser_capture_offer":
			var offer generated.BrowserCaptureOfferFrame
			if err := json.Unmarshal(raw, &offer); err != nil || offer.OfferId == nil || *offer.OfferId <= 0 ||
				offer.CaptureGeneration == nil || *offer.CaptureGeneration <= 0 || offer.TargetId == nil || *offer.TargetId == "" {
				logf("history ingest invalid offer identity: %v", err)
				return
			}
			sdp, err := cs.HandleIngestOfferForBinding(ctx, epoch, uint64(*offer.OfferId), offer.Sdp, uint64(*offer.CaptureGeneration), *offer.TargetId)
			if errors.Is(err, webrtc.ErrStaleIngestOffer) {
				cs.RecaptureFrameContext(ctx, cs.FrameState())
				continue
			}
			if err != nil {
				logf("history ingest offer failed: %v", err)
				return
			}
			if err := w.write(ctx, generated.BrowserCaptureAnswerFrame{
				Type: "browser_capture_answer", Sdp: sdp, OfferId: offer.OfferId,
				CaptureGeneration: offer.CaptureGeneration, TargetId: offer.TargetId,
			}, nil); err != nil {
				logf("history ingest answer failed: %v", err)
				return
			}
		}
	}
}

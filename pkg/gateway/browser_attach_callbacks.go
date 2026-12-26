package gateway

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// Callbacks retain the original attachment lifetime even after AttachContext
// returns. Tab snapshots coalesce without waiting for a slow transport.
func browserAttachCallbacks(wc *browserWSConn, attachment context.Context, sessionID, viewerID string) (browser.StatusSink, browser.ControlSink, browser.TabsSink) {
	status := func(message string) {
		sent := wc.sendCriticalScopedGen(sessionErrorStatus(sessionID, message), dropContext(sessionID, viewerID, "status-death"), attachment, nil)
		// #1302: the family's off sentence is TERMINAL for this attachment —
		// the same refusal a fresh connection gets, delivered through the
		// sink the attached panel is already on. The close is scheduled
		// behind the frame so the explanation is on the wire first; the
		// panel then shows the off notice and its Retry makes a fresh
		// connection instead of reusing a retired attachment. Every other
		// status message keeps the existing non-terminal behaviour.
		// The close is queued only when the notice itself was admitted, and
		// it carries the notice's own attachment scope: a superseded
		// attachment must neither speak nor close over a replacement's
		// connection.
		if sent && message == browser.ErrBrowsingDisabled.Error() {
			wc.enqueueCloseAfterWriteFor(attachment)
		}
	}
	control := func(other bool) {
		wc.sendCriticalScopedGen(generated.BrowserStatusFrame{
			Type:              string(generated.WsFrameTypeBrowserStatus),
			State:             "idle",
			SessionId:         &sessionID,
			ControlledByOther: &other,
			ControlOnly:       boolPtr(true),
		}, dropContext(sessionID, viewerID, "control-broadcast"), attachment, nil)
	}
	tabs := func(tabs []browser.Tab, active int) {
		wc.sendLatestGen(browserLatestTabs, generated.BrowserTabsFrame{
			Type:        string(generated.WsFrameTypeBrowserTabs),
			SessionId:   &sessionID,
			ActiveIndex: active,
			Tabs:        tabsToBrowserTabsWire(tabs),
		}, attachment)
	}
	return status, control, tabs
}

func (h *BrowserWSHandler) announceWebRTCAvailabilityContext(ctx context.Context, wc *browserWSConn, mgr *browser.BrowserManager, sessionID, viewerID string, cfg *config.Config) {
	reason := webrtcUnavailableReason(cfg, mgr)
	frame := generated.BrowserWebRTCStateFrame{
		Type:      string(generated.WsFrameTypeBrowserWebrtcState),
		Available: reason == "",
		SessionId: &sessionID,
	}
	if reason != "" {
		frame.Reason = &reason
	} else {
		frame.IceServers = h.iceServersForViewer(cfg, viewerID)
	}
	wc.sendCriticalScopedGen(frame, dropContext(sessionID, viewerID, "webrtc-state:"+reason), ctx, nil)
}

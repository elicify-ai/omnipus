package gateway

// browser_person_input.go: the audit log says who used the browser through the panel.

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
)

// browserPanelPerson is the person behind one connection of the panel, and what the
// audit log already says about them.
type browserPanelPerson struct {
	user string
	// acted says that they used the browser, denied that they were refused once.
	acted, denied atomic.Bool
}

// sendPersonInput gives the browser what a person did in the panel.
func (h *BrowserWSHandler) sendPersonInput(ctx context.Context, mgr *browser.BrowserManager, tabSet, viewerID string, in browser.LiveInput) error {
	if in.Reached == nil {
		in.Reached = new(bool)
	}
	err := mgr.Live().InputContext(ctx, tabSet, viewerID, in)
	switch in.Kind {
	case "mouse_move", "mouse_up", "key_up":
	default:
		if *in.Reached {
			h.auditPersonInput(viewerID, tabSet, false)
		} else if errors.Is(err, browser.ErrWatchOnly) {
			h.auditPersonInput(viewerID, tabSet, true)
		}
	}
	return err
}

// auditPersonInput writes one record at the first thing the person of a connection
// does, once it has reached the browser, and one at the first that is refused because
// people may only watch. It names the tab set of that act and nothing of what they did.
// A record that could not be written is tried again at their next act.
func (h *BrowserWSHandler) auditPersonInput(viewerID, tabSet string, refused bool) {
	known, _ := h.panelPeople.Load(viewerID)
	person, ok := known.(*browserPanelPerson)
	if !ok {
		return
	}
	fields := map[string]any{"user": person.user, "tab_set": tabSet}
	recorded, severity := &person.acted, audit.SeverityInfo
	if refused {
		recorded, severity = &person.denied, audit.SeverityWarn
		fields["reason"] = "watch_only"
	}
	if recorded.CompareAndSwap(false, true) &&
		!audit.Emit(context.Background(), h.agentLoop.AuditLogger(), audit.EventBrowserPersonInput, severity, fields) {
		recorded.Store(false)
	}
}

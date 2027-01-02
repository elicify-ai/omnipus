package browser

// owed_release.go: a key, a button or a finger that is still down when the page
// opens a dialog. The browser throws an input away that is sent while the dialog is
// open. So the tab remembers what has to come up, and it is sent when somebody has
// answered the dialog.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/chromedp/cdproto"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// owedReleases are the events that a tab has not got yet.
type owedReleases struct {
	tab context.Context // lives as long as the tab

	mu     sync.Mutex // guards what follows
	events []lastEvent
	sent   chan struct{}      // closed when the sending ends, nil while nobody sends
	leave  context.CancelFunc // ends the command that is on its way
}

// owedByTab holds the owedReleases of the tabs, by *chromedp.Target.
var owedByTab sync.Map

// oweReleases remembers events for the tab. They are sent when the dialog closes,
// whoever answered it, and at the latest by the next call that works on the tab.
func oweReleases(tab context.Context, events []lastEvent) {
	at := chromedp.FromContext(tab)
	o := &owedReleases{tab: tab}
	known, _ := owedByTab.LoadOrStore(at.Target, o)
	if before, ok := known.(*owedReleases); ok && before != o {
		o = before
	} else {
		listenTab(tab, o.event)
		context.AfterFunc(tab, func() { owedByTab.Delete(at.Target) })
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.events = append(o.events, events...)
}

func (o *owedReleases) event(ev any) {
	switch e := ev.(type) {
	case *page.EventJavascriptDialogClosed:
		go o.send(o.tab)
	case *page.EventFrameNavigated:
		if e.Frame != nil && e.Frame.ParentID == "" { // nothing is down in the new page
			o.mu.Lock()
			o.events = nil
			if o.leave != nil {
				o.leave()
			}
			o.mu.Unlock()
		}
	}
}

// sendOwedReleases sends what the tab of call has not got yet. It waits for that no
// longer than call.
func sendOwedReleases(call context.Context) {
	if at := chromedp.FromContext(call); at != nil {
		known, _ := owedByTab.Load(at.Target)
		if o, ok := known.(*owedReleases); ok {
			o.send(call)
		}
	}
}

// send has the events sent and waits a moment for it. The sending itself goes on
// for as long as the tab lives: Chrome confirms a release late when the page is
// busy, and one that is sent a second time could count twice.
func (o *owedReleases) send(ctx context.Context) {
	o.mu.Lock()
	owes := len(o.events) > 0
	o.mu.Unlock()
	if !owes {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, letGoTimeout)
	defer cancel()
	var dialog atomic.Bool
	listenTab(ctx, func(ev any) {
		if _, ok := ev.(*page.EventJavascriptDialogOpening); ok {
			dialog.Store(true)
			cancel()
		}
	})
	select {
	case <-o.start():
	case <-ctx.Done():
		if !dialog.Load() && o.tab.Err() == nil {
			logger.WarnCF("browser", "Letting go after a dialog is not confirmed yet. The next call waits for it again", nil)
		}
	}
}

// start starts the sending, unless it is under way. The channel closes at its end.
func (o *owedReleases) start() <-chan struct{} {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.sent == nil {
		o.sent = make(chan struct{})
		go o.sendAll()
	}
	return o.sent
}

// sendAll sends the events in their order, each once. An event is owed until Chrome
// has answered it or the page is gone.
func (o *owedReleases) sendAll() {
	var err error
	for {
		o.mu.Lock()
		if len(o.events) == 0 || err != nil || o.tab.Err() != nil {
			close(o.sent)
			o.sent, o.leave = nil, nil
			o.mu.Unlock()
			return
		}
		e := o.events[0]
		ctx, leave := context.WithCancel(o.tab)
		o.leave = leave
		o.mu.Unlock()

		err = o.sendOne(ctx, e)

		o.mu.Lock()
		switch {
		case ctx.Err() != nil: // the tab has gone to another page, or it is closed
			err = nil
		case err == nil:
			o.events = o.events[1:]
		default:
			logger.WarnCF("browser", "Letting go after a dialog failed. The next call tries again", map[string]any{"error": err.Error()})
		}
		o.mu.Unlock()
		leave()
	}
}

// sendOne sends e and waits for Chrome's answer. An error means that e was not sent.
func (o *owedReleases) sendOne(ctx context.Context, e lastEvent) error {
	to, detach, err := o.session(ctx, e.to)
	defer detach()
	if err == nil {
		// Behind a dialog the page doesn't answer. It answers only when it has come
		// to the end of what it was doing, and that can open the next dialog.
		err = evaluateScript("0", nil).Do(ctx, to)
	}
	if errors.Is(err, errFrameGone) || isPageGone(err) {
		return nil // with the page, everything that was pressed in it is gone too
	}
	if err != nil {
		return err
	}
	ctx, arrived := context.WithCancel(ctx)
	defer arrived()
	listenTab(ctx, func(ev any) {
		if _, ok := ev.(*page.EventJavascriptDialogOpening); ok {
			arrived() // it opened the dialog
		}
	})
	err = e.event.Do(ctx, to)
	if err != nil && ctx.Err() == nil && !isPageGone(err) && !isFingerUp(err) {
		// Chrome's own answer. It would be the same again.
		logger.WarnCF("browser", "Letting go after a dialog failed", map[string]any{"error": err.Error()})
	}
	return nil
}

var errFrameGone = errors.New("the embedded page is gone")

// session returns the session that gets the events for the page to. An embedded
// page is attached only until the end of the turn, so it is attached again.
func (o *owedReleases) session(ctx context.Context, to *chromedp.Target) (cdp.Session, func(), error) {
	at := chromedp.FromContext(o.tab)
	if to.TargetID == at.Target.TargetID {
		return at.Target, func() {}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, letGoTimeout)
	defer cancel()
	infos, err := chromedp.Targets(ctx)
	if err != nil {
		return nil, func() {}, err
	}
	for _, info := range infos {
		if info.TargetID != to.TargetID {
			continue
		}
		frame, detach, err := attachFrame(o.tab, ctx, cdp.FrameID(to.TargetID))
		if err != nil {
			return nil, func() {}, err
		}
		return chromedp.FromContext(frame).Target, detach, nil
	}
	return nil, func() {}, errFrameGone
}

// isFingerUp reports that the browser had no finger to lift: a tap was complete when
// its dialog opened.
func isFingerUp(err error) bool {
	var e *cdproto.Error
	return errors.As(err, &e) && strings.HasPrefix(e.Message, "Must send a TouchStart first")
}

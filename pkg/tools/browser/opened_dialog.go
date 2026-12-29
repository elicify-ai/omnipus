package browser

// opened_dialog.go: an input that makes the page open a dialog (alert, confirm,
// prompt, or the question whether to leave the page). The page answers nothing
// until somebody answers the dialog. So the tool ends at once: the input is
// done, and the result names the dialog.

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/page"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// dialogOpenedError is the reason why a wait for the page ended.
type dialogOpenedError struct{ dialog PendingDialog }

func (e *dialogOpenedError) Error() string { return "the page opened " + e.dialog.Summary() }

// dialogWatch notices a dialog that opens in a tab while a tool works there.
type dialogWatch struct {
	ctx    context.Context // ends when a dialog opens, or with the tool call
	tab    context.Context // lives as long as the tab
	newTab *atomic.Value   // the address of the last tab that the page opened, a string
	change *pageChange     // the page change of the tool call, nil without one
}

// watchForDialog starts to watch the tab of c. stop ends it.
func watchForDialog(c tabCall) (w dialogWatch, stop func()) {
	ctx, end := context.WithCancelCause(c.call)
	newTab := &atomic.Value{}
	listenTab(ctx, func(ev any) {
		switch e := ev.(type) {
		case *page.EventJavascriptDialogOpening:
			end(&dialogOpenedError{PendingDialog{Type: string(e.Type), Message: e.Message}})
		case *page.EventWindowOpen:
			newTab.Store(e.URL)
		}
	})
	return dialogWatch{ctx, c.tab, newTab, c.change}, func() { end(nil) }
}

// openedTab returns the address of the last tab that the page opened, "" without
// one.
func (w dialogWatch) openedTab() string {
	address, _ := w.newTab.Load().(string)
	return address
}

// until returns a context that also ends when a dialog opens.
func (w dialogWatch) until(ctx context.Context) context.Context {
	ctx, cancel := context.WithCancel(ctx)
	context.AfterFunc(w.ctx, cancel)
	return ctx
}

// settle waits until a page change that the input began is over. A button sends
// its form only after the browser has answered the click, in the next step of the page.
// One question to the page later the change is announced. It reports whether the page
// answered that question.
func (w dialogWatch) settle(c tabCall) (answered bool) {
	limit, cancel := context.WithTimeout(w.until(c.call), settleQuestionTimeout)
	defer cancel()
	// Without an answer the page is on its way out, and settle waits for the next, or it
	// is busy.
	err := runTab(limit, evaluateScript("0", nil))
	c.settle()
	return err == nil
}

// settleQuestionTimeout is how long the page may take for that question.
const settleQuestionTimeout = 2 * time.Second

// opened returns the dialog that has opened, nil without one.
func (w dialogWatch) opened() *PendingDialog {
	var o *dialogOpenedError
	if errors.As(context.Cause(w.ctx), &o) {
		return &o.dialog
	}
	return nil
}

// conclude ends an action. When a dialog opened, err only says that the page
// didn't answer any more. pressed says that the input itself went out: then the
// call is done. Before that, a held key opened the dialog and nothing was done.
// missing names a part that did not go out, "" for none.
func (w dialogWatch) conclude(tool string, pressed bool, missing string, result map[string]any, err error) error {
	dialog := w.opened()
	switch {
	case dialog == nil:
		return err
	case !pressed:
		return dialogBlockedError(tool, dialog)
	}
	delete(result, "person_check") // it could only say that the page didn't answer
	result["dialog"] = openedDialogNote(dialog) + missing
	if missing != "" {
		delete(result, "success")
		result["finished"] = false
	}
	return nil
}

// errHalfDone marks a result that is no error, although the call has not done
// everything: a dialog came before that, or a person has to answer a check first. A
// run of steps stops there.
var errHalfDone = errors.New("the call ended before everything was done")

// endedByDialog makes the result of a click or drag, marked when a dialog cut it
// short.
func endedByDialog(result map[string]any) *tools.ToolResult {
	ended := jsonResult(result)
	if result["finished"] == false {
		ended.Err = errHalfDone
	}
	return ended
}

// openedDialogNote tells the agent what an input has opened. It never says to
// repeat the call.
func openedDialogNote(dialog *PendingDialog) string {
	return "The page opened " + dialog.Summary() + ". The tab is blocked until you answer it with browser_handle_dialog."
}

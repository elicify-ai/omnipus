package browser

// login_approval.go: browser_type waits for a person when the run of a task
// wants to type a login that nobody approved for this task.

import (
	"context"
	"errors"
	"time"
)

// loginApproved asks a person when a login that is not approved stopped ff. It
// reports whether the fields that are left can be tried again. The tab stays
// open meanwhile, and other turns can use it: the write lease is not held.
func (t *TypeTool) loginApproved(ctx context.Context, scope turnScope, ff *formFill, args map[string]any) bool {
	var refused *loginNotApprovedError
	if !errors.As(ff.stopped, &refused) {
		return false
	}
	approver, ok := t.res.(LoginApprover)
	if !ok {
		return false
	}
	ask := refused.ask
	ask.Args = args

	waiting, done := context.WithCancel(ctx)
	defer done()
	go func(tab context.Context) {
		next := time.NewTicker(signInLookInterval)
		defer next.Stop()
		for {
			select {
			case <-waiting.Done():
				return
			case <-next.C:
				scope.mgr.keepTabInUse(tab)
			}
		}
	}(ff.c.tab)
	return approver.AskLoginApproval(ctx, ask)
}

// tryAgain prepares ff for another round after a person's answer.
func (ff *formFill) tryAgain() {
	ff.again, ff.stopped = true, nil
	for _, f := range ff.fields {
		if f.state == fieldFailed {
			f.state, f.err = fieldNotTried, nil
		}
	}
}

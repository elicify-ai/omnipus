package browser

// turn_end.go — what a turn opened in the browser goes when the turn ends.
//
// A tool that opens something for this turn only (a tab of its own, a phone
// view, imitated answers, a recording, a running download) hands in how to undo
// it, right after it opened it. The agent loop calls EndTurn once per turn, on
// every way out: an answer, a Stop, an error. A manager that is shut down before
// that undoes what is still open itself.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// The person's next message waits for EndTurn, so a browser that stopped
// answering may delay it only this long. A browser that is gone costs no time:
// its commands fail at once.
const (
	// turnEndTimeout bounds the whole of EndTurn.
	turnEndTimeout = 15 * time.Second
	// turnEndTabsReserve is the part of it that is kept for closing the turn's
	// own tabs, however long the steps before took.
	turnEndTabsReserve = 5 * time.Second
	// turnEndStepTimeout bounds one step, so that one that hangs leaves time for
	// the others.
	turnEndStepTimeout = 5 * time.Second
	// turnEndStepGrace is for a step that heeds its limit, to come back with what
	// it could not do. One that is still running after it goes on by itself.
	turnEndStepGrace = 500 * time.Millisecond
)

// errNoTurn is the error for something that needs a turn, in a call that belongs
// to none.
var errNoTurn = errors.New("browser: this call belongs to no running turn")

// turnEnds holds the undo steps of the running turns. The zero value is ready.
type turnEnds struct {
	mu     sync.Mutex
	byTurn map[string][]*turnEndStep
}

type turnEndStep struct {
	what string
	undo func(ctx context.Context) error
}

// atTurnEnd registers undo for the turn that ctx belongs to. The steps of a
// turn run in reverse order: what was opened last goes first.
//
// what names the opened thing in the log. undo gets a context with a time limit
// that is independent of the turn, and must return when that context ends. When
// the turn's time is used up it starts with an ended context, so that work
// without the browser, such as closing a file, is still done. The tab or the
// browser may be gone by then; undo reports that as success.
//
// The returned release drops the step, for something that was closed before the
// turn ended. It may be called more than once.
//
// On an error the turn is over, or there is none. undo has then already run,
// and the caller must not go on as if the thing were open.
func (m *BrowserManager) atTurnEnd(
	ctx context.Context, what string, undo func(ctx context.Context) error,
) (release func(), err error) {
	turnID := tools.ToolTurnID(ctx)
	step := &turnEndStep{what: what, undo: undo}

	m.turnEnds.mu.Lock()
	// A call that outlives its turn (a Stop while a tab opens) has a canceled
	// context. Checked under the lock: either EndTurn still finds the step, or
	// it runs here.
	err = ctx.Err()
	if turnID == "" {
		err = errNoTurn
	}
	if err == nil {
		if m.turnEnds.byTurn == nil {
			m.turnEnds.byTurn = make(map[string][]*turnEndStep)
		}
		m.turnEnds.byTurn[turnID] = append(m.turnEnds.byTurn[turnID], step)
	}
	m.turnEnds.mu.Unlock()

	if err != nil {
		return func() {}, errors.Join(err, step.run(context.Background(), context.Background()))
	}
	return func() { m.turnEnds.drop(turnID, step) }, nil
}

// EndTurn undoes everything the turn registered with atTurnEnd, then closes the
// turn's own tabs, and returns when that is done or turnEndTimeout is over. The
// next turn finds the browser as if this one had opened nothing. What could not
// be undone is logged and does not stop the rest. A second call does nothing.
//
// By the time of the call, every tool call of the turn must have returned or
// had its context canceled.
func (m *BrowserManager) EndTurn(turnID string) {
	m.turnEnds.mu.Lock()
	steps := m.turnEnds.byTurn[turnID]
	delete(m.turnEnds.byTurn, turnID)
	m.turnEnds.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), turnEndTimeout)
	defer cancel()
	stepsCtx, cancelSteps := context.WithTimeout(ctx, turnEndTimeout-turnEndTabsReserve)
	defer cancelSteps()

	undoSteps(turnID, steps, stepsCtx, ctx)
	logNotUndone(turnID, "own tabs", m.CloseTurnTabs(ctx, turnID))
}

// turnGoesOnKey marks the context of steps that run before their turn has ended.
type turnGoesOnKey struct{}

// turnGoesOn reports whether a step runs because the browser is shut down under a
// turn that is still running. The agent is still there to be told then.
func turnGoesOn(ctx context.Context) bool { return ctx.Value(turnGoesOnKey{}) != nil }

// endOpenTurns undoes what the running turns have open, because their own end does
// not come to a manager that was replaced or switched off. A turn that ends later
// finds nothing left here. Turns don't wait for each other.
func (m *BrowserManager) endOpenTurns() {
	m.turnEnds.mu.Lock()
	open := m.turnEnds.byTurn
	m.turnEnds.byTurn = nil
	m.turnEnds.mu.Unlock()

	ctx, cancel := context.WithTimeout(
		context.WithValue(context.Background(), turnGoesOnKey{}, true), turnEndTimeout-turnEndTabsReserve)
	defer cancel()
	var wg sync.WaitGroup
	for turnID, steps := range open {
		wg.Go(func() { undoSteps(turnID, steps, ctx, ctx) })
	}
	wg.Wait()
}

// undoSteps runs the steps of one turn, the last one first.
func undoSteps(turnID string, steps []*turnEndStep, stepsCtx, all context.Context) {
	for _, step := range slices.Backward(steps) {
		logNotUndone(turnID, step.what, step.run(stepsCtx, all))
	}
}

// run undoes the step and returns when that is done or its time is over. Some
// steps outlast their limit: a recording still writes its files then. Such a step
// goes on without anybody waiting for it, and the error says so. all is the time
// of the whole end of the turn.
func (s *turnEndStep) run(parent, all context.Context) error {
	ctx, cancel := context.WithTimeout(parent, turnEndStepTimeout)
	done := make(chan error, 1)
	go func() {
		defer cancel()
		done <- s.undo(ctx)
	}()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	select {
	case err := <-done:
		return err
	case <-time.After(turnEndStepGrace):
	case <-all.Done():
	}
	return fmt.Errorf("it is not finished and goes on by itself: %w", ctx.Err())
}

func logNotUndone(turnID, what string, err error) {
	if err == nil {
		return
	}
	logger.WarnCF("browser", "Could not undo what a turn opened in the browser", map[string]any{
		"what":    what,
		"turn_id": turnID,
		"error":   err.Error(),
	})
}

func (t *turnEnds) drop(turnID string, step *turnEndStep) {
	t.mu.Lock()
	defer t.mu.Unlock()
	steps := slices.DeleteFunc(t.byTurn[turnID], func(s *turnEndStep) bool { return s == step })
	if len(steps) == 0 {
		delete(t.byTurn, turnID)
		return
	}
	t.byTurn[turnID] = steps
}

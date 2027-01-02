package browser

import (
	"context"
	"time"
)

// SessionContext permits cold creation within the caller's operation lifetime.
// Every browser tool uses it, so a Stop also ends a call that waits for the
// browser to start.
// Queued tab commands join startup only after admission; accepted targets retain
// their own lifetime after this call returns.
func (m *BrowserManager) SessionContext(caller context.Context, sessionID string) (context.Context, error) {
	release, err := m.acquireTabCommand(caller, sessionID)
	if err != nil {
		return nil, err
	}
	defer release()
	front, _, noTab := m.activeTargetSnapshot(sessionID)
	now := time.Now().UnixNano() // before the tab is read: a switch after this counts as later
	alive := noTab == nil && front.Err() == nil
	var tab context.Context
	if alive && inSharedTabs(caller, sessionID) {
		own, refused := m.chatTab(caller, sessionID)
		if refused != nil {
			return nil, refused
		}
		tab = own.ctx
		m.keepTabInUse(tab)
	} else {
		tab, err = m.sessionUnderGate(caller, sessionID)
	}
	call, _ := caller.Value(currentCallKey{}).(*browserCall)
	// The tab looked at is the one the action gets. In one that opens only now nobody was.
	if err == nil && noTab == nil && call != nil && writeClassBrowserTools[call.tool] && m.unseenTab(caller, sessionID, tab) {
		return nil, m.errUnseenTab(sessionID)
	}
	if err == nil && call != nil {
		m.agentsComeTo(sessionID, tab)
		if !alive {
			m.chatOpened(caller, sessionID, tab, now)
		}
		m.beginsIn(caller, sessionID, lastLook{tab, now})
		call.look, call.personActs = lastLook{tab, now}, m.personInputOf(tab).acts.Load()
		m.useTab(caller, sessionID, tab)
	}
	return tab, err
}

// The caller already owns the tab-command gate. Both legacy and contextual
// Session calls inherit its retirement without reacquiring admission.
func (m *BrowserManager) sessionUnderGate(caller context.Context, sessionID string) (context.Context, error) {
	ctx, stop, err := m.startupContextUnderGate(caller, sessionID)
	if err != nil {
		return nil, err
	}
	defer stop()
	return m.sessionWithContext(ctx, sessionID)
}

func (m *BrowserManager) startupContextUnderGate(caller context.Context, sessionID string) (context.Context, func(), error) {
	m.mu.Lock()
	gate := m.tabCommands[sessionID]
	// Session resolution and tab opening need this lifetime; mouse/key admission does not
	// allocate an unused cancellation context for every interactive command.
	if gate.lifetime == nil && !gate.retired {
		gate.lifetime, gate.stop = context.WithCancelCause(context.Background())
	}
	lifetime := gate.lifetime
	if gate.retired {
		m.mu.Unlock()
		return nil, nil, errBrowserSessionChanged
	}
	opened := func() {}
	if tab := m.sessions[sessionID].active(); tab == nil || tab.ctx == nil || tab.ctx.Err() != nil {
		// Before Chrome starts, so that everybody who chooses a tab set meanwhile sees it.
		opened = m.markOpeningLocked(sessionID)
	}
	m.mu.Unlock()
	ctx, stop := sessionStartupContext(caller, lifetime)
	return ctx, func() { stop(); opened() }, nil
}

func sessionStartupContext(caller, lifetime context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(caller)
	stop := context.AfterFunc(lifetime, func() { cancel(context.Cause(lifetime)) })
	if err := context.Cause(lifetime); err != nil {
		cancel(err)
	}
	return &sessionStartupRequest{Context: ctx, caller: caller, lifetime: lifetime}, func() { stop(); cancel(context.Canceled) }
}

// Err reads the original gate directly: AfterFunc delivery can lag retirement.
// Done still provides the normal wakeup, and accepted targets never retain this
// operation context as their parent.
type sessionStartupRequest struct {
	context.Context
	caller   context.Context
	lifetime context.Context
}

func (c *sessionStartupRequest) Err() error {
	if err := c.caller.Err(); err != nil {
		return err
	}
	if c.lifetime.Err() != nil {
		return context.Canceled
	}
	return c.Context.Err()
}
func sessionStartupError(ctx context.Context) error {
	if c, ok := ctx.(*sessionStartupRequest); ok {
		if err := context.Cause(c.caller); err != nil {
			return err
		}
		if err := context.Cause(c.lifetime); err != nil {
			return err
		}
	}
	return context.Cause(ctx)
}

func runFirstAttachContext(ctx context.Context, fn func() error, timeout time.Duration) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- fn() }()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err := <-done:
		if callerErr := context.Cause(ctx); callerErr != nil {
			return callerErr
		}
		return err
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-timer.C:
		return &tabOpenTimeoutError{after: timeout, phase: "attach"}
	}
}

// bootstrapBrowserCtxContext links cancellation only until the new browser
// context is accepted. Its returned cleanup owns the temporary parent scope.
func (m *BrowserManager) bootstrapBrowserCtxContext(caller, parent context.Context) (context.Context, context.CancelFunc, error) {
	if err := sessionStartupError(caller); err != nil {
		return nil, nil, err
	}
	// Fake tab factories have no allocator; production always has a parent.
	if parent == nil {
		parent = context.Background()
	}
	scope, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(caller, cancel)
	ctx, release, err := m.bootstrapBrowserCtx(scope)
	stop()
	if callerErr := sessionStartupError(caller); callerErr != nil {
		err = callerErr
	}
	if err != nil {
		cancel()
		if release != nil {
			release()
		}
		return nil, nil, err
	}
	return ctx, func() { cancel(); release() }, nil
}

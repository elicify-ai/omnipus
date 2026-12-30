package gateway

import (
	"fmt"
	"os"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/agent"
)

// This obstructs a real filesystem append, not the transcript implementation.
// The synchronous EventBus tap restores the path at the existing save-error
// event, before deferred finalization can try another write. The gateway's real
// hub tap is still called exactly once for every event by the test wrapper.
type iterationNoticeFault struct {
	mu                   sync.Mutex
	path, backup, scope  string
	confirm              func() error
	arming               bool
	armed, restored      bool
	probeErr, setupErr   error
	saveErrors           int
	errorTurn, errorText string
}

func (f *iterationNoticeFault) observe(event agent.Event) {
	if event.Meta.SessionKey != f.scope {
		return
	}
	if event.Kind == agent.EventKindToolExecEnd && event.Meta.Iteration == 2 {
		f.armOnce()
	}
	payload, isSaveError := event.Payload.(agent.ErrorPayload)
	if event.Kind != agent.EventKindError || !isSaveError || payload.Stage != "session_save" {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.armed {
		return
	}
	f.saveErrors++
	f.errorTurn, f.errorText = event.Meta.TurnID, payload.Message
	if !f.restored {
		f.restoreLocked()
	}
}

// armOnce proves the earlier admitted cut is confirmed (f.confirm) before the
// transcript path is replaced, so the obstruction fails the next append rather
// than an already-admitted cut. The confirmation runs outside f.mu: its save
// error event must be able to reach observe without deadlocking.
func (f *iterationNoticeFault) armOnce() {
	f.mu.Lock()
	if f.armed || f.arming {
		f.mu.Unlock()
		return
	}
	f.arming = true
	f.mu.Unlock()
	var confirmErr error
	if f.confirm != nil {
		confirmErr = f.confirm()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if confirmErr != nil {
		f.setupErr = confirmErr
		return
	}
	if err := os.Rename(f.path, f.backup); err != nil {
		f.setupErr = err
		return
	}
	if err := os.Mkdir(f.path, 0o700); err != nil {
		f.setupErr = err
		return
	}
	f.armed = true
	file, err := os.OpenFile(f.path, os.O_WRONLY|os.O_APPEND, 0o600)
	if file != nil {
		if closeErr := file.Close(); closeErr != nil {
			f.setupErr = closeErr
		}
	}
	f.probeErr = err
	if err == nil {
		f.setupErr = fmt.Errorf("filesystem append obstruction did not fail")
	}
}

func (f *iterationNoticeFault) restoreLocked() {
	if !f.armed || f.restored {
		return
	}
	if err := os.Remove(f.path); err != nil {
		f.setupErr = err
		return
	}
	if err := os.Rename(f.backup, f.path); err != nil {
		f.setupErr = err
		return
	}
	f.restored = true
}

func (f *iterationNoticeFault) restore() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.restoreLocked()
	return f.setupErr
}

type iterationNoticeFaultSnapshot struct {
	armed, restored      bool
	probeErr, setupErr   error
	saveErrors           int
	errorTurn, errorText string
}

func (f *iterationNoticeFault) snapshot() iterationNoticeFaultSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return iterationNoticeFaultSnapshot{
		armed: f.armed, restored: f.restored, probeErr: f.probeErr, setupErr: f.setupErr,
		saveErrors: f.saveErrors, errorTurn: f.errorTurn, errorText: f.errorText,
	}
}

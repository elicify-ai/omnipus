package agent

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	toolSaveTerminalOpen uint32 = iota
	toolSaveTerminalStreamed
	toolSaveTerminalExpired
)

// ordinaryToolSaveTerminal is owned by a single admitted browser turn. The
// publisher is bound before provider work, independent of how it streams.
type ordinaryToolSaveTerminal struct {
	owner   atomic.Uint32
	publish atomic.Pointer[func(messageID, goalID string)]
	// The scheduler alone writes admitted outcomes in order. A hard cut
	// prevents new claims, so no later outcome can replace the observed save.
	appendState atomic.Pointer[session.ToolCallAppendState]
}

func (t *ordinaryToolSaveTerminal) observeAppend() *session.ToolCallAppendState {
	if t == nil || t.publish.Load() == nil {
		return nil
	}
	state := &session.ToolCallAppendState{}
	t.appendState.Store(state)
	return state
}

// expiredOrdinarySave checks the existing hard-cut deadline against the
// actual in-flight interval, including when cut and save wake out of order.
func (c *startedToolCut) expiredOrdinarySave(ts *turnState) bool {
	if !c.ordinaryStop {
		return false
	}
	deadline, _ := c.ctx.Deadline()
	return !time.Now().Before(deadline) && ts.toolSaveTerminal.appendState.Load().PendingAt(deadline)
}

func (ts *turnState) publishToolSaveDeadline() {
	t := ts.toolSaveTerminal
	if publish := t.publish.Load(); publish != nil && t.owner.CompareAndSwap(toolSaveTerminalOpen, toolSaveTerminalExpired) {
		(*publish)(ts.getCurrentMessageID(), ts.goalID)
	}
}

func ordinaryReplyExpired(ctx context.Context, channel, chatID, sessionID, turnID string) bool {
	entry := ordinaryExecutionFromContext(ctx)
	if turnID == "" || entry == nil || entry.replyTurn == nil {
		return false
	}
	ts := entry.replyTurn
	return ts.turnID == turnID && ts.channel == channel && ts.chatID == chatID && ts.transcriptSessionID == sessionID &&
		ts.toolSaveTerminal != nil && ts.toolSaveTerminal.owner.Load() == toolSaveTerminalExpired
}

type ordinaryToolSaveFinalizeKey struct{}

// OrdinaryToolSaveFinalizeClaim gives an exact webchat finalizer its side of
// the shared claim. Claim only after all durable and audience preparation.
// A normal non-streaming reply never takes this claim.
func OrdinaryToolSaveFinalizeClaim(ctx context.Context, sessionID, turnID string) func() bool {
	if ctx == nil {
		return nil
	}
	ts, _ := ctx.Value(ordinaryToolSaveFinalizeKey{}).(*turnState)
	if ts == nil || ts.toolSaveTerminal == nil || ts.toolSaveTerminal.publish.Load() == nil ||
		turnID == "" || ts.turnID != turnID || ts.transcriptSessionID != sessionID {
		return nil
	}
	return func() bool {
		return ts.toolSaveTerminal.owner.CompareAndSwap(toolSaveTerminalOpen, toolSaveTerminalStreamed)
	}
}

// BindOrdinaryToolSaveDeadline is called by the synchronous session hub tap for
// the already-authorized ordinary browser turn, before it starts a provider or
// a save. The bound publisher must only enqueue frames for that exact audience.
func (p TurnStartPayload) BindOrdinaryToolSaveDeadline(bind func(savedInputID string) func(messageID, goalID string)) {
	if p.ordinaryToolSaveTerminal == nil {
		return
	}
	if publish := bind(p.ordinarySavedInputID); publish != nil {
		p.ordinaryToolSaveTerminal.publish.CompareAndSwap(nil, &publish)
	}
}

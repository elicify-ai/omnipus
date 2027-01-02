package agent

import (
	"context"
	"sync/atomic"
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
	publish atomic.Pointer[func(messageID, goalID string, showError bool)]
}

// publishToolSaveDeadline ends the old turn for the chat. showError is false
// when the chat already has the save error.
func (ts *turnState) publishToolSaveDeadline(showError bool) {
	t := ts.toolSaveTerminal
	if publish := t.publish.Load(); publish != nil && t.owner.CompareAndSwap(toolSaveTerminalOpen, toolSaveTerminalExpired) {
		(*publish)(ts.getCurrentMessageID(), ts.goalID, showError)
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
// An answer that did not stream takes the same claim where it is published
// (claimOrdinaryReplyEnd).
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
func (p TurnStartPayload) BindOrdinaryToolSaveDeadline(bind func(savedInputID string) func(messageID, goalID string, showError bool)) {
	if p.ordinaryToolSaveTerminal == nil {
		return
	}
	if publish := bind(p.ordinarySavedInputID); publish != nil {
		p.ordinaryToolSaveTerminal.publish.CompareAndSwap(nil, &publish)
	}
}

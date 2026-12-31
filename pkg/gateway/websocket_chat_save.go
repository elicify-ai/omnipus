package gateway

import (
	"context"
	"errors"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// A producer binds the canonical destination, not the routing identity.
// An independent streamer without a producer owns its own save boundary.
type streamChatSaveBoundary struct {
	store   *session.UnifiedStore
	owner   string
	earlier bool
	wait    func() error
}

func (s *wsStreamer) SetChatSaveBoundary(store *session.UnifiedStore, owner string, earlier bool, wait func() error) {
	s.statsMu.Lock()
	s.chatSaveBoundary = streamChatSaveBoundary{store: store, owner: owner, earlier: earlier, wait: wait}
	s.statsMu.Unlock()
}

func (wsf *wsStreamerFinalize) chatSaveWriteContext(ctx context.Context) context.Context {
	b := wsf.chatSaveBoundary
	if b.wait == nil || (!b.earlier && b.store == wsf.s.agentStore && b.owner == wsf.s.sessionID) {
		return session.WithTurnWaitsLater(ctx)
	}
	return ctx
}

func (wsf *wsStreamerFinalize) confirmChatSave(persistErr error) (result, notice error) {
	b := wsf.chatSaveBoundary
	var cutErr error
	switch {
	case b.wait != nil:
		cutErr = b.wait()
	case wsf.s.agentStore != nil && wsf.s.sessionID != "":
		cutErr = wsf.s.agentStore.WaitSaved(context.Background(), wsf.s.sessionID)
	}
	result = errors.Join(persistErr, cutErr)
	wsf.persistFailed = result != nil
	// An earlier turn.end already reported this same refusal. A new strict
	// failure after a successful earlier cut still needs its own notice.
	// The caller publishes it only after winning the live completion claim.
	if !b.earlier || cutErr == nil {
		notice = result
	}
	return result, notice
}

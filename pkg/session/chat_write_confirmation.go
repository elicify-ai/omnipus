package session

import (
	"context"
	"sync/atomic"
	"time"
)

type chatWriteConfirmationKey struct{}

// ChatWriteConfirmation observes the confirmation of one admitted write. It
// neither makes the write strict nor sets a fence that splits a save batch.
// A zero value is ready to track one write and must not be copied after use.
type ChatWriteConfirmation struct {
	admitted atomic.Bool
	result   atomic.Pointer[chatWriteConfirmationResult]
}

type chatWriteConfirmationResult struct {
	at  time.Time
	err error
}

// WithChatWriteConfirmation binds confirmation observation to one write. The
// write's existing context still controls whether the writer itself waits.
func WithChatWriteConfirmation(ctx context.Context, c *ChatWriteConfirmation) context.Context {
	return context.WithValue(ctx, chatWriteConfirmationKey{}, c)
}

// Admitted reports whether this write joined a save cut.
func (c *ChatWriteConfirmation) Admitted() bool { return c.admitted.Load() }

// Result returns a zero time while confirmation is pending or the write never
// joined a cut. A nonzero time means success or a reported refusal, not merely
// that the archive record became readable.
func (c *ChatWriteConfirmation) Result() (time.Time, error) {
	if result := c.result.Load(); result != nil {
		return result.at, result.err
	}
	return time.Time{}, nil
}

func (s *pendingChatSave) trackConfirmation(c *ChatWriteConfirmation, cut uint64) {
	if c == nil {
		return
	}
	if s.confirmations == nil {
		s.confirmations = make(map[*ChatWriteConfirmation]uint64)
	}
	s.confirmations[c] = cut
	c.admitted.Store(true)
}

// finishConfirmations runs under chatSaver.mu. Publish only through the saved
// prefix, or refuse every outstanding observation when the chat latches.
func (s *pendingChatSave) finishConfirmations(at time.Time, err error) {
	if len(s.confirmations) == 0 {
		return
	}
	result := &chatWriteConfirmationResult{at: at, err: err}
	for c, cut := range s.confirmations {
		if err != nil || cut <= s.confirmed {
			c.result.Store(result)
			delete(s.confirmations, c)
		}
	}
}

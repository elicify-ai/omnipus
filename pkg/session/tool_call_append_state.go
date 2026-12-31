package session

import (
	"sync/atomic"
	"time"
)

// ToolCallAppendState observes one validated, addressed canonical append. It
// grants no write rights; its zero value has not started an append.
type ToolCallAppendState struct {
	started  atomic.Pointer[time.Time]
	finished atomic.Pointer[time.Time]
}

func (s *ToolCallAppendState) begin() {
	if s != nil {
		now := time.Now()
		s.started.Store(&now)
	}
}

func (s *ToolCallAppendState) finish() {
	if s != nil {
		now := time.Now()
		s.finished.Store(&now)
	}
}

// PendingAt reports whether the append had actually started and had not yet
// returned at the deadline. The caller supplies the deadline, not the timer's wake time.
func (s *ToolCallAppendState) PendingAt(deadline time.Time) bool {
	if s == nil {
		return false
	}
	start := s.started.Load()
	if start == nil || start.After(deadline) {
		return false
	}
	end := s.finished.Load()
	return end == nil || end.After(deadline)
}

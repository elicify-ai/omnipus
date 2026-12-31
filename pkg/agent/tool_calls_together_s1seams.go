//go:build s1seams

package agent

import "sync/atomic"

type toolCallsTestMode struct {
	serialToolCalls atomic.Bool
}

// SetToolCallsSerialForTest runs replies through the inline dispatcher so the
// same inputs can exercise the serial control.
func (al *AgentLoop) SetToolCallsSerialForTest(serial bool) {
	al.serialToolCalls.Store(serial)
}

func (al *AgentLoop) forceSerialToolCalls() bool { return al.serialToolCalls.Load() }

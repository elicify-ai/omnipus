package gateway

import (
	"context"
	"encoding/json"
	"log/slog"
	"time"
)

// browserOutboundFrame retains source ownership until the single writer admits
// the transport write. A nil source is reserved for connection-wide messages.
// current must perform only a brief check of the originally captured state,
// without I/O or queue sends.
type browserOutboundFrame struct { // not-wire-format: local envelope of encoded bytes, cancellation and admission callback; only data is written.
	data    []byte
	source  context.Context
	current func() bool

	// closeAfterWrite marks the terminal envelope of a connection: the single
	// writer writes a WebSocket close right after it, so an explanation
	// enqueued ahead of it (the #1302 off notice) is guaranteed to be on the
	// wire before the socket goes away. Enqueue-and-close alone would drop
	// the explanation.
	closeAfterWrite bool
}

func (c *browserWSConn) canSendSource(source context.Context) bool {
	select {
	case <-c.doneCh:
		return false
	default:
	}
	return source == nil || source.Err() == nil
}

func (c *browserWSConn) canSendFrame(frame browserOutboundFrame) bool {
	if !c.canSendSource(frame.source) {
		return false
	}
	if frame.current != nil && !frame.current() {
		return false
	}
	// A current-state check may wait for its state lock while this attachment
	// or connection retires. It must not authorize that retired source.
	return c.canSendSource(frame.source)
}

func (c *browserWSConn) enqueueCritical(frame browserOutboundFrame, dropCtx string) bool {
	if !c.canSendFrame(frame) {
		return false
	}
	var canceled <-chan struct{}
	if frame.source != nil {
		canceled = frame.source.Done()
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	select {
	case c.sendCh <- frame:
		// Cancellation can race available capacity. The writer retains the same
		// envelope and checks it again, so such a queued frame cannot gain a new scope.
		return c.canSendFrame(frame)
	case <-canceled:
	case <-c.doneCh:
	case <-timer.C:
		slog.Warn("browser-ws: send channel full, dropping critical frame", "context", dropCtx)
	}
	return false
}

// enqueueCloseAfterWriteFor schedules the single writer to end this connection
// with a WebSocket close once everything already queued — the explanation
// ahead of it — has been written (#1302: the off notice must reach the
// wire before the socket goes away; enqueue-and-close alone would drop it).
// The closer carries the same source scope as the notice it belongs to: the
// writer's admission check drops it once that attachment is replaced or
// cancelled, so an obsolete attachment can never end a newer attachment's
// connection.
// Returns false when the connection or the source scope is already gone.
func (c *browserWSConn) enqueueCloseAfterWriteFor(source context.Context) bool {
	return c.enqueueCritical(browserOutboundFrame{closeAfterWrite: true, data: []byte{}, source: source},
		"close-after-off-notice")
}

func (c *browserWSConn) sendCriticalScopedGen(frame any, dropCtx string, source context.Context, current func() bool) bool {
	pending := browserOutboundFrame{source: source, current: current}
	if source == nil || !c.canSendFrame(pending) {
		return false
	}
	data, err := json.Marshal(frame)
	if err != nil {
		slog.Error("browser-ws: marshal scoped frame failed", "error", err)
		return false
	}
	pending.data = data
	return c.enqueueCritical(pending, dropCtx)
}

func (c *browserWSConn) sendLatestScopedGen(kind browserLatestKind, frame any, source context.Context, current func() bool) bool {
	if kind >= browserLatestKindCount {
		slog.Error("browser-ws: unknown latest-state kind", "kind", kind)
		return false
	}
	pending := browserOutboundFrame{source: source, current: current}
	if source == nil || !c.canSendFrame(pending) {
		return false
	}
	data, err := json.Marshal(frame)
	if err != nil {
		slog.Error("browser-ws: marshal latest state failed", "error", err)
		return false
	}
	pending.data = data
	c.latestMu.Lock()
	defer c.latestMu.Unlock()
	// An old callback may have waited behind the newer state's enqueue.
	if !c.canSendFrame(pending) {
		return false
	}
	c.latestSlots[kind] = pending
	c.notifyLatestLocked()
	return true
}

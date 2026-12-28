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

	// closeAfterWrite marks the last message of a connection (the #1302 off
	// notice): the single writer writes data and then a WebSocket close, with
	// nothing in between. A separate envelope for the close would let the
	// writer pick another waiting message first.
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

// sendFinalScopedGen sends the last message of a connection: the writer writes
// frame and then the WebSocket close (#1302, the off notice). Message and close
// are one envelope, so no other waiting message can go out between them. It
// carries the attachment's source scope: once that attachment is replaced or
// cancelled, it can neither speak on nor close the newer attachment's
// connection. If the message cannot be queued while its scope still applies
// (the queue stayed full), the connection is closed without it: the peer must
// not keep a socket that has nothing left to say.
func (c *browserWSConn) sendFinalScopedGen(frame any, dropCtx string, source context.Context) {
	queued := c.enqueueScopedGen(frame, dropCtx, browserOutboundFrame{source: source, closeAfterWrite: true})
	if !queued && source != nil && c.canSendSource(source) {
		slog.Warn("browser-ws: last message not queued, closing the connection", "context", dropCtx)
		c.close()
	}
}

func (c *browserWSConn) sendCriticalScopedGen(frame any, dropCtx string, source context.Context, current func() bool) bool {
	return c.enqueueScopedGen(frame, dropCtx, browserOutboundFrame{source: source, current: current})
}

// enqueueScopedGen marshals frame into pending and queues it, unless its source
// scope is missing or already gone.
func (c *browserWSConn) enqueueScopedGen(frame any, dropCtx string, pending browserOutboundFrame) bool {
	if pending.source == nil || !c.canSendFrame(pending) {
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

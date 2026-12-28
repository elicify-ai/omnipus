package images

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"time"
)

// stopPollInterval is how often a request that still waits for its connection
// asks whether Stop was accepted.
const stopPollInterval = 50 * time.Millisecond

// errStopFirst ends the body of a request that lost against Stop.
var errStopFirst = errors.New("stopped before the request was sent")

const (
	sendUndecided int32 = iota
	sendStarted         // the transport has asked for the body: the request is under way
	sendRefused         // Stop was accepted first: the body is never given out
)

// sendGate is the body of the one request. It decides once whether the request
// goes out or an accepted Stop came first (FR-16). The transport asks for the
// body after the connection is made, so a Stop during encoding, dialing or the
// TLS handshake is still seen. HTTP/1 sends the head together with the first
// part of the body; HTTP/2 can have sent the head alone, and then resets the
// stream. In both, a refused body never leaves, so the provider has no
// complete request. A request whose body was asked for before Stop is under
// way and runs until the caller's ctx ends (FR-37).
type sendGate struct {
	body   io.Reader
	stop   func() bool        // reports whether Stop was accepted
	cancel context.CancelFunc // ends the request's own context
	state  atomic.Int32
}

// Read implements io.Reader for the transport.
func (g *sendGate) Read(p []byte) (int, error) {
	if g.state.Load() != sendStarted &&
		(g.stoppedFirst() || !g.state.CompareAndSwap(sendUndecided, sendStarted)) {
		return 0, errStopFirst
	}
	return g.body.Read(p)
}

// Close implements io.Closer. The body is memory: there is nothing to close.
func (g *sendGate) Close() error { return nil }

// stoppedFirst reports whether Stop came before the body was asked for. When
// that is found out here, it also ends the connection attempt.
func (g *sendGate) stoppedFirst() bool {
	if g.state.Load() == sendUndecided && g.stop() && g.state.CompareAndSwap(sendUndecided, sendRefused) {
		g.cancel()
	}
	return g.state.Load() == sendRefused
}

// watch ends a waiting connection attempt soon after Stop. It returns when the
// request is under way or refused, or when ctx ends.
func (g *sendGate) watch(ctx context.Context) {
	ticker := time.NewTicker(stopPollInterval)
	defer ticker.Stop()
	for g.state.Load() == sendUndecided {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			g.stoppedFirst()
		}
	}
}

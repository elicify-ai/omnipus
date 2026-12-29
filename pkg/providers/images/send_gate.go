package images

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sync/atomic"
	"time"
)

// stopPollInterval is how often a request that still waits for its connection
// asks whether Stop was accepted.
const stopPollInterval = 50 * time.Millisecond

// errStopFirst ends every write of a request that lost against Stop.
var errStopFirst = errors.New("stopped before the request was sent")

const (
	sendUndecided int32 = iota
	sendStarted         // the request was admitted: it goes out whole
	sendRefused         // Stop was accepted first: nothing of the request is written
)

// sendGate decides once whether the one request goes out or an accepted Stop
// came first (FR-16). The decision is made when the connection is ready and
// before the transport writes a byte of the request, so a Stop during
// encoding, dialing or the TLS handshake is still seen. An admitted request is
// under way and runs until the caller's ctx ends (FR-37).
type sendGate struct {
	stop   func() bool             // reports whether Stop was accepted
	admit  func(start func()) bool // see WithSendAdmission
	cancel context.CancelFunc      // ends the request's own context
	state  atomic.Int32
}

// decide admits the request or refuses it. The first decision stays.
func (g *sendGate) decide() {
	if !g.admit(func() { g.state.CompareAndSwap(sendUndecided, sendStarted) }) {
		g.refuse()
	}
}

func (g *sendGate) refuse() {
	if g.state.CompareAndSwap(sendUndecided, sendRefused) {
		g.cancel()
	}
}

func (g *sendGate) refused() bool { return g.state.Load() == sendRefused }

// stoppedFirst reports whether Stop came before the request was admitted. When
// that is found out here, it also ends the connection attempt.
func (g *sendGate) stoppedFirst() bool {
	if g.state.Load() == sendUndecided && g.stop() {
		g.refuse()
	}
	return g.refused()
}

// watch ends a waiting connection attempt soon after Stop. It returns when the
// request is admitted or refused, or when ctx ends.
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

// guard makes every connection of t fail its writes once the request is
// refused. Ending the request's context is not enough: the HTTP/1 transport
// does not look at it between taking a connection and writing the request.
func (g *sendGate) guard(t *http.Transport) {
	dial := t.DialContext
	if dial == nil {
		dial = (&net.Dialer{}).DialContext // what the transport does itself
	}
	t.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		return &gatedConn{Conn: conn, gate: g}, nil
	}
}

// gatedConn is a connection that writes nothing once its request is refused.
type gatedConn struct {
	net.Conn
	gate *sendGate
}

// Write implements io.Writer.
func (c *gatedConn) Write(p []byte) (int, error) {
	if c.gate.refused() {
		return 0, errStopFirst
	}
	return c.Conn.Write(p)
}

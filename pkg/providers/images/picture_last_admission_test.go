package images

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/net/http2"
)

// FR-16: a Stop that wins the final admission must not expose even a request
// prefix. An HTTP handler alone can't detect an incomplete request on the wire.
func TestPictureStopAtLastAdmissionWritesZeroRequestBytes(t *testing.T) {
	for _, protocol := range []string{"HTTP1", "HTTP2"} {
		t.Run(protocol, func(t *testing.T) {
			testLastPictureAdmission(t, protocol == "HTTP2")
		})
	}
}

func testLastPictureAdmission(t *testing.T, h2 bool) {
	t.Helper()
	fixtureCtx := laneCWithGuard(t)
	listener, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	deadline := time.Now().Add(laneCGuard)
	require.NoError(t, listener.SetDeadline(deadline))

	var serverTLS *tls.Config
	scheme := "http://"
	if h2 {
		// Use httptest's trusted fixture certificate on our byte-counting peer.
		cert := httptest.NewTLSServer(http.NotFoundHandler())
		t.Cleanup(cert.Close)
		trustPictureTLSServers(t, cert)
		serverTLS = cert.TLS.Clone()
		serverTLS.NextProtos = []string{http2.NextProtoTLS}
		scheme = "https://"
	}
	wire := make(chan lastAdmissionRead, 1)
	go func() { wire <- readLastAdmissionPeer(listener, serverTLS, deadline) }()

	writeDone := make(chan struct{})
	if !h2 {
		orderLastAdmissionHTTP1Close(t, fixtureCtx, writeDone)
	}
	outer, hardCut := context.WithCancel(fixtureCtx)
	defer hardCut()
	var accepted atomic.Bool
	var admissions atomic.Int32
	ctx := WithStopAccepted(outer, accepted.Load)
	ctx = WithSendAdmission(ctx, func(_ func()) bool {
		admissions.Add(1)
		accepted.Store(true) // The connection is ready; Stop wins before start.
		return false
	})
	ready := make(chan httptrace.GotConnInfo, 1)
	var wrote sync.Once
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		// The caller's trace runs first and has refused the request by now.
		GotConn: func(info httptrace.GotConnInfo) {
			select {
			case ready <- info:
			default:
			}
		},
		WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Do(func() { close(writeDone) }) },
	})

	probe := laneCProbes[0]
	caller := laneCCaller(t, laneCConnection(probe.provider, 1024), scheme+listener.Addr().String(), laneCGuard)
	type completion struct {
		result Result
		err    error
	}
	done := make(chan completion, 1)
	go func() {
		result, err := caller.Create(ctx, laneCRequest(probe))
		done <- completion{result, err}
	}()

	var conn httptrace.GotConnInfo
	select {
	case conn = <-ready:
	case early := <-done:
		t.Fatalf("caller exited before final admission: %v", early.err)
	case <-fixtureCtx.Done():
		t.Fatal("transport never reached final admission")
	}
	require.False(t, conn.Reused, "test requires a fresh connection")
	require.EqualValues(t, 1, admissions.Load(), "Stop was accepted only at final admission")
	require.NoError(t, outer.Err(), "the hard cut did not cause the admission refusal")
	hardCut()
	select {
	case out := <-done:
		require.ErrorIs(t, out.err, context.Canceled)
		require.Equal(t, Result{}, out.result)
	case <-fixtureCtx.Done():
		t.Fatal("caller did not finish after Stop")
	}
	if h2 {
		// The transport has returned from a canceled request on its fresh h2
		// connection. End connection-level traffic so the peer can drain to EOF.
		conn.Conn.Close()
	} else {
		select {
		case <-writeDone:
		default:
			t.Fatal("HTTP/1 did not reach the queued request write")
		}
	}
	select {
	case seen := <-wire:
		require.NoError(t, seen.err, "the peer must drain to EOF, not time out")
		require.Zero(t, seen.bytes, "provider received request bytes after Stop won final admission")
	case <-fixtureCtx.Done():
		t.Fatal("peer did not finish counting bytes")
	}
}

// Let HTTP/1's already queued write run before physically closing the socket.
// This selects the schedule where canceling context alone cannot prevent a
// write. The actual TCP Write is unchanged and the server measures its effect.
func orderLastAdmissionHTTP1Close(t *testing.T, ctx context.Context, writeDone <-chan struct{}) {
	t.Helper()
	original := http.DefaultTransport
	transport, ok := original.(*http.Transport)
	if !ok {
		t.Fatalf("default HTTP transport has type %T, want *http.Transport", original)
	}
	base := transport.Clone()
	base.Proxy = nil
	// The request line exceeds one byte, so WroteRequest happens after the
	// first socket-write attempt, not while all bytes are still buffered.
	base.WriteBufferSize = 1
	base.DialContext = func(dialCtx context.Context, network, addr string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(dialCtx, network, addr)
		if err != nil {
			return nil, err
		}
		return &lastAdmissionCloseOrder{Conn: conn, writeDone: writeDone, deadline: ctx}, nil
	}
	http.DefaultTransport = base
	t.Cleanup(func() {
		http.DefaultTransport = original
		base.CloseIdleConnections()
	})
}

type lastAdmissionCloseOrder struct {
	net.Conn
	writeDone <-chan struct{}
	deadline  context.Context
}

func (c *lastAdmissionCloseOrder) Close() error {
	select {
	case <-c.writeDone:
	case <-c.deadline.Done():
	}
	return c.Conn.Close()
}

type lastAdmissionRead struct {
	bytes int64
	err   error
}

func readLastAdmissionPeer(listener *net.TCPListener, serverTLS *tls.Config, deadline time.Time) lastAdmissionRead {
	conn, err := listener.AcceptTCP()
	if err != nil {
		return lastAdmissionRead{err: err}
	}
	defer conn.Close()
	if err := conn.SetDeadline(deadline); err != nil {
		return lastAdmissionRead{err: err}
	}
	if serverTLS == nil {
		n, err := io.Copy(io.Discard, conn)
		return lastAdmissionRead{n, err}
	}
	peer := tls.Server(conn, serverTLS)
	if err := peer.Handshake(); err != nil {
		return lastAdmissionRead{err: err}
	}
	if got := peer.ConnectionState().NegotiatedProtocol; got != http2.NextProtoTLS {
		return lastAdmissionRead{err: fmt.Errorf("TLS negotiated %q, want h2", got)}
	}
	preface := make([]byte, len(http2.ClientPreface))
	if _, err := io.ReadFull(peer, preface); err != nil {
		return lastAdmissionRead{err: err}
	}
	if string(preface) != http2.ClientPreface {
		return lastAdmissionRead{err: errors.New("the peer did not receive the HTTP/2 preface")}
	}
	// Stream 0 and the preface belong to the connection, not the request.
	// Include each request stream's 9-byte frame header and any payload bytes.
	var total int64
	for {
		header, err := http2.ReadFrameHeader(peer)
		if errors.Is(err, io.EOF) {
			return lastAdmissionRead{bytes: total}
		}
		if err != nil {
			return lastAdmissionRead{total, err}
		}
		n, err := io.CopyN(io.Discard, peer, int64(header.Length))
		if header.StreamID != 0 {
			total += 9 + n
		}
		if err != nil {
			return lastAdmissionRead{total, err}
		}
	}
}

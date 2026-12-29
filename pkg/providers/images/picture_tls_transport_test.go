package images

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"image/color"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The caller still creates and owns its real transport. Trust only the
// loopback test certificate through the existing default-transport setup.
// These tests and their subtests must remain serial.
func trustPictureTLSServers(t *testing.T, servers ...*httptest.Server) {
	t.Helper()
	original := http.DefaultTransport
	base, ok := original.(*http.Transport)
	require.True(t, ok, "fixture requires the usual default transport")
	transport := base.Clone()
	roots := x509.NewCertPool()
	for _, server := range servers {
		roots.AddCert(server.Certificate())
	}
	transport.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	transport.Proxy = nil // The only destinations are these local fixtures.
	http.DefaultTransport = transport
	t.Cleanup(func() {
		http.DefaultTransport = original
		transport.CloseIdleConnections()
	})
}

// FR-36/FR-37: over HTTP/1.1 and HTTP/2, Stop at TLS handshake completion
// sends no headers or body. Stop after the provider sees the headers still
// allows one complete request and its reply during grace. These cases do not
// exercise Stop between the internal check and claim.
func TestPictureStopOrdersFirstWireWriteHTTP1AndHTTP2(t *testing.T) {
	for _, protocol := range []struct {
		name, alpn string
		major      int
	}{{"HTTP1", "http/1.1", 1}, {"HTTP2", "h2", 2}} {
		t.Run(protocol.name, func(t *testing.T) {
			for _, order := range []struct {
				name      string
				stopFirst bool
			}{{"Stop before connection ready", true}, {"request starts before Stop", false}} {
				t.Run(order.name, func(t *testing.T) {
					testPictureTLSStopOrder(t, protocol.alpn, protocol.major, order.stopFirst)
				})
			}
		})
	}
}

func testPictureTLSStopOrder(t *testing.T, alpn string, major int, stopFirst bool) {
	t.Helper()
	p := laneCProbes[0]
	picture := laneCPNG(t, 1, 1, color.Black)
	answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
	req := laneCRequest(p)
	var accepted atomic.Bool
	var starts, complete, handshakes atomic.Int32
	ctx, cancel := context.WithCancel(laneCWithGuard(t))
	defer cancel()
	accept := func() {
		if accepted.CompareAndSwap(false, true) {
			// FR-37: acceptance and the hard cancellation are separate.
			hardCut := time.AfterFunc(3*time.Second, cancel)
			t.Cleanup(func() { hardCut.Stop() })
		}
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		starts.Add(1) // Observe headers before reading a single body byte.
		assert.Equal(t, major, r.ProtoMajor, "provider request negotiated the intended protocol")
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, p.createPath, r.URL.Path)
		if !stopFirst {
			accept() // The request is already observable; hold the answer until after Stop.
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			if !stopFirst {
				t.Errorf("admitted request lost its body after Stop: %v", err)
			}
			return
		}
		var fields map[string]any
		if !assert.NoError(t, json.Unmarshal(data, &fields), "provider received a complete JSON document") {
			return
		}
		complete.Add(1)
		assert.Equal(t, req.Prompt, fields["prompt"])
		assert.Equal(t, req.Model, fields["model"])
		if !stopFirst {
			laneCWrite(t, w, answer)
		}
	}))
	server.EnableHTTP2 = major == 2
	server.StartTLS()
	t.Cleanup(server.Close)
	trustPictureTLSServers(t, server)
	ctx = WithStopAccepted(ctx, accepted.Load)
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{TLSHandshakeDone: func(state tls.ConnectionState, err error) {
		if !assert.NoError(t, err, "the fixture must complete a trusted TLS handshake") {
			return
		}
		assert.Equal(t, alpn, state.NegotiatedProtocol)
		handshakes.Add(1)
		if stopFirst {
			accept() // The TLS callback returns before the transport hands out the connection.
		}
	}})
	got, err := laneCCaller(t, laneCConnection(p.provider, int64(len(picture))), server.URL, laneCGuard).Create(ctx, req)
	server.Close()
	assert.EqualValues(t, 1, handshakes.Load(), "exactly one connection reached TLS readiness")
	assert.True(t, accepted.Load(), "the selected boundary accepted Stop")
	if stopFirst {
		assert.Zero(t, starts.Load(), "Stop-first must send no headers")
		assert.Zero(t, complete.Load(), "Stop-first must send no complete request")
		assert.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, Result{}, got, "an unsent request has no image or usage")
		return
	}
	assert.EqualValues(t, 1, starts.Load(), "one admitted request start")
	assert.EqualValues(t, 1, complete.Load(), "one complete request despite Stop")
	require.NoError(t, ctx.Err(), "the reply arrived within the admitted request's grace")
	laneCResult(t, got, err, picture, [3]*int{&p.createTokens[0], &p.createTokens[1], &p.createTokens[2]})
}

type pictureTLSConnKey struct{}

// S-19/T-16: TestLaneC2310NetworkFaultsNeverRetryOrRedirect already exercises
// the HTTP/1 faults and redirects. This checks the same counts over real HTTP/2.
func TestPictureHTTP2FaultsNeverResend(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		failure FailureCase
		kind    FailureKind
	}{
		{"redirect 307", http.StatusTemporaryRedirect, CaseProviderError, "other"},
		{"redirect 308", http.StatusPermanentRedirect, CaseProviderError, "other"},
		{"cut before response", 0, CaseDropped, "connection_dropped"},
		{"cut during response", 0, CaseDropped, "connection_dropped"},
		{"timeout", 0, CaseTimeout, "connection_dropped"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var source, target atomic.Int32
			destination := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				target.Add(1)
				assert.Equal(t, 2, r.ProtoMajor)
				assert.Equal(t, "/redirect-target", r.URL.Path)
				w.WriteHeader(http.StatusNoContent)
			}))
			destination.EnableHTTP2 = true
			destination.StartTLS()
			t.Cleanup(destination.Close)
			control, err := http.NewRequestWithContext(laneCWithGuard(t), http.MethodGet, destination.URL+"/redirect-target", nil)
			require.NoError(t, err)
			resp, err := destination.Client().Do(control)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, http.StatusNoContent, resp.StatusCode)
			require.EqualValues(t, 1, target.Swap(0), "control reaches the exact redirect target")

			p := laneCProbes[0]
			origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				source.Add(1)
				assert.Equal(t, 2, r.ProtoMajor)
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, p.createPath, r.URL.Path)
				assert.Empty(t, r.Header.Values("Idempotency-Key"))
				laneCDrain(t, r)
				switch tc.name {
				case "cut before response", "cut during response":
					cutPictureTLSConnection(t, w, r, tc.name == "cut during response")
				case "timeout":
					laneCHoldResponse(t, r)
				default:
					w.Header().Set("Location", destination.URL+"/redirect-target")
					w.WriteHeader(tc.status)
					laneCWrite(t, w, []byte(`{"error":{"message":"unclassified fixture failure"}}`))
				}
			}))
			origin.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
				return context.WithValue(ctx, pictureTLSConnKey{}, conn)
			}
			origin.EnableHTTP2 = true
			origin.StartTLS()
			t.Cleanup(origin.Close)
			trustPictureTLSServers(t, origin, destination)
			limit := laneCGuard
			if tc.name == "timeout" {
				limit = time.Second // Inject a short limit; the provider never sends an answer.
			}
			got, err := laneCCaller(t, laneCConnection(p.provider, 1024), origin.URL, limit).Create(laneCWithGuard(t), laneCRequest(p))
			origin.Close()
			destination.Close()
			assert.EqualValues(t, 1, source.Load(), "no source resend after the fault")
			assert.Zero(t, target.Load(), "no request to the redirect destination")
			assert.Equal(t, tc.status, laneCFailure(t, got, err, tc.failure, tc.kind).Status)
		})
	}
}

func cutPictureTLSConnection(t *testing.T, w http.ResponseWriter, r *http.Request, duringBody bool) {
	t.Helper()
	if duringBody {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
		laneCWrite(t, w, []byte(`{"data":[`))
		assert.NoError(t, http.NewResponseController(w).Flush(), "flush incomplete response before cutting TCP")
	}
	conn, ok := r.Context().Value(pictureTLSConnKey{}).(net.Conn)
	if assert.True(t, ok, "fixture must own the real HTTP/2 connection") {
		assert.NoError(t, conn.Close(), "cut the provider connection, not just its response stream")
	}
}

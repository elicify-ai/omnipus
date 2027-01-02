package images

import (
	"context"
	"image/color"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FR-16/37: admission wins even if Stop arrives before the first request bytes.
func TestPictureAdmissionBeforeBytesKeepsStopGrace(t *testing.T) {
	for _, tc := range []struct {
		name  string
		major int
	}{{"HTTP1", 1}, {"HTTP2", 2}} {
		t.Run(tc.name, func(t *testing.T) { testPictureAdmissionBeforeBytes(t, tc.major) })
	}
}

func testPictureAdmissionBeforeBytes(t *testing.T, major int) {
	t.Helper()
	p := laneCProbes[0]
	picture := laneCPNG(t, 1, 1, color.Black)
	answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
	var requests, admissions, headers atomic.Int32
	req := laneCRequest(p)
	peer := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, major, r.ProtoMajor, "actual direct provider protocol")
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, p.createPath, r.URL.Path)
		fields := laneCReadObject(t, r)
		assert.Equal(t, req.Prompt, fields["prompt"])
		laneCWrite(t, w, answer)
	}))
	peer.EnableHTTP2 = major == 2
	peer.StartTLS()
	t.Cleanup(peer.Close)
	trustPictureTLSServers(t, peer)
	outer, hardCut := context.WithCancel(laneCWithGuard(t))
	defer hardCut()
	var stopped atomic.Bool
	admitted, release := make(chan struct{}), make(chan struct{})
	ctx := WithStopAccepted(outer, stopped.Load)
	ctx = WithSendAdmission(ctx, func(start func()) bool {
		if admissions.Add(1) != 1 || stopped.Load() {
			return false
		}
		start()
		close(admitted)
		// GotConn cannot let the writer proceed until this callback returns.
		select {
		case <-release:
			return true
		case <-outer.Done():
			return false
		}
	})
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteHeaders: func() { headers.Add(1) }})
	c := laneCCaller(t, laneCConnection(p.provider, int64(len(picture))), peer.URL, laneCGuard)
	type completion struct {
		result Result
		err    error
	}
	done := make(chan completion, 1)
	go func() { result, err := c.Create(ctx, req); done <- completion{result, err} }()
	select {
	case <-admitted:
	case out := <-done:
		t.Fatalf("fixture: request exited before admission: %v", out.err)
	case <-outer.Done():
		t.Fatal("fixture: request never reached admission")
	}
	require.Zero(t, headers.Load(), "Stop must precede writing request headers")
	require.Zero(t, requests.Load(), "provider must not have a request when Stop is accepted")
	stopped.Store(true)
	timer := time.AfterFunc(3*time.Second, hardCut) // FR-37: Stop's separate hard-cut deadline.
	defer timer.Stop()
	close(release)
	select {
	case out := <-done:
		require.NoError(t, out.err, "the already admitted request must return its picture during Stop grace")
		laneCResult(t, out.result, nil, picture, [3]*int{&p.createTokens[0], &p.createTokens[1], &p.createTokens[2]})
	case <-outer.Done():
		t.Fatal("the already admitted request must return its picture during Stop grace")
	}
	require.EqualValues(t, 1, requests.Load(), "one complete request despite Stop")
	require.EqualValues(t, 1, admissions.Load(), "no second attempt to admit the same picture")
}

// FR-14: the server consumes the whole POST before resetting only that stream.
func TestPictureHTTP2StreamResetDoesNotResend(t *testing.T) {
	p := laneCProbes[0]
	req := laneCRequest(p)
	var requests atomic.Int32
	peer := httptest.NewUnstartedServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		assert.Equal(t, 2, r.ProtoMajor, "the reset must be on a direct HTTP/2 stream")
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, p.createPath, r.URL.Path)
		assert.Equal(t, req.Prompt, laneCReadObject(t, r)["prompt"], "reset occurs after decoding the complete picture POST")
		// net/http emits RST_STREAM on HTTP/2 for an aborted handler.
		panic(http.ErrAbortHandler)
	}))
	peer.EnableHTTP2 = true
	peer.StartTLS()
	t.Cleanup(peer.Close)
	trustPictureTLSServers(t, peer)
	got, err := laneCCaller(t, laneCConnection(p.provider, 1024), peer.URL, laneCGuard).Create(laneCWithGuard(t), req)
	require.EqualValues(t, 1, requests.Load(), "an HTTP/2 stream reset must not cause a second picture POST")
	failure := laneCFailure(t, got, err, CaseDropped, "connection_dropped")
	require.Contains(t, failure.ProviderTextForLog(), "INTERNAL_ERROR", "the observed failure is the stream reset, not a closed connection")
}

// FR-16: the configured HTTP proxy is real, and both sides count actual POSTs.
func TestPictureStopBeforeSendDoesNotReachConfiguredProxy(t *testing.T) {
	for _, mode := range []string{"proceed", "stop"} {
		t.Run(mode, func(t *testing.T) { testPictureProxyBeforeSend(t, mode == "stop") })
	}
}

func testPictureProxyBeforeSend(t *testing.T, stop bool) {
	t.Helper()
	p := laneCProbes[0]
	req := laneCRequest(p)
	picture := laneCPNG(t, 1, 1, color.Black)
	answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
	var proxyPOSTs, upstreamPOSTs, admissions atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamPOSTs.Add(1)
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, p.createPath, r.URL.Path)
		assert.Equal(t, req.Prompt, laneCReadObject(t, r)["prompt"])
		laneCWrite(t, w, answer)
	}))
	t.Cleanup(origin.Close)
	target, err := url.Parse(origin.URL)
	require.NoError(t, err)
	forward := httputil.NewSingleHostReverseProxy(target)
	direct := &http.Transport{}
	forward.Transport = direct
	t.Cleanup(direct.CloseIdleConnections)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Host != target.Host || r.URL.Path != p.createPath {
			t.Errorf("unexpected proxy request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		proxyPOSTs.Add(1)
		forward.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	var accepted atomic.Bool
	outer, hardCut := context.WithCancel(laneCWithGuard(t))
	defer hardCut()
	ctx := WithStopAccepted(outer, accepted.Load)
	ctx = WithSendAdmission(ctx, func(start func()) bool {
		admissions.Add(1)
		if stop {
			accepted.Store(true)
			return false
		}
		start()
		return true
	})
	// Start the hard deadline only after reaching the intended, pre-write edge.
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotConn: func(httptrace.GotConnInfo) {
		if stop {
			timer := time.AfterFunc(3*time.Second, hardCut)
			t.Cleanup(func() { timer.Stop() })
		}
	}})
	conn := laneCConnection(p.provider, int64(len(picture)))
	conn.Proxy = proxy.URL
	got, err := laneCCaller(t, conn, origin.URL, laneCGuard).Create(ctx, req)
	require.EqualValues(t, 1, admissions.Load(), "configured proxy connection reached pre-write admission")
	if stop {
		require.Equal(t, [2]int32{0, 0}, [2]int32{proxyPOSTs.Load(), upstreamPOSTs.Load()},
			"pre-send Stop must send zero picture POSTs to the configured proxy and upstream")
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, Result{}, got)
		return
	}
	require.Equal(t, [2]int32{1, 1}, [2]int32{proxyPOSTs.Load(), upstreamPOSTs.Load()}, "control reaches both fixture endpoints")
	laneCResult(t, got, err, picture, [3]*int{&p.createTokens[0], &p.createTokens[1], &p.createTokens[2]})
}

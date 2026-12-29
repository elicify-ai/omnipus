package images

import (
	"context"
	"errors"
	"fmt"
	"image/color"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func laneCFailure(t *testing.T, got Result, err error, wantCase FailureCase, wantKind FailureKind) *Error {
	t.Helper()
	if got.Data != nil || got.Usage != (Usage{}) {
		t.Errorf("refused response retained %d image bytes or token data, want zero Result", len(got.Data))
	}
	e, ok := errors.AsType[*Error](err)
	if !ok || e == nil || reflect.TypeOf(err) != reflect.TypeFor[*Error]() {
		t.Fatalf("Create error = %T %v, want *Error with case %s", err, err, wantCase)
	}
	if e.Case != wantCase || e.Kind() != wantKind {
		t.Errorf("Create failure = %q/%q, want %q/%q", e.Case, e.Kind(), wantCase, wantKind)
	}
	return e
}

func laneCRespond(t *testing.T, status int, body []byte) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		laneCDrain(t, r)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		laneCWrite(t, w, body)
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func laneCTarget(t *testing.T) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	srv, count := laneCRespond(t, http.StatusOK, []byte(`{"control":true}`))
	req, err := http.NewRequestWithContext(laneCWithGuard(t), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatalf("make direct target control: %v", err)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("reach direct target control: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Errorf("close direct target control: %v", err)
	}
	if resp.StatusCode != 200 || count.Swap(0) != 1 {
		t.Fatalf("direct target control: status %d, want 200 and exactly one request", resp.StatusCode)
	}
	return srv, count
}

// T-16 / S-19: count POSTs and targets at real servers for each separate fault.
// OpenRouter documents HTTP 429 as rate limiting; the generic 500 fixture
// provides no more specific reason.
func TestLaneC2310NetworkFaultsNeverRetryOrRedirect(t *testing.T) {
	p := laneCProbes[0]
	for _, tc := range []struct {
		name    string
		status  int
		failure FailureCase
		kind    FailureKind
	}{
		{"drop before headers", 0, CaseDropped, "connection_dropped"},
		{"cut off body", 0, CaseDropped, "connection_dropped"},
		{"timeout", 0, CaseTimeout, "connection_dropped"},
		{"OpenRouter rate limit 429", 429, CaseTooManyRequests, "other"},
		{"server 500", 500, CaseProviderError, "other"},
		{"redirect 307", 307, CaseProviderError, "other"},
		{"redirect 308", 308, CaseProviderError, "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target, redirected := laneCTarget(t)
			var source atomic.Int32
			origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				source.Add(1)
				if r.Method != http.MethodPost || len(r.Header.Values("Idempotency-Key")) != 0 {
					t.Errorf("origin request = %s with idempotency header %v, want POST and absent header", r.Method, r.Header.Values("Idempotency-Key"))
				}
				laneCDrain(t, r)
				switch tc.name {
				case "drop before headers":
					laneCDrop(t, w, "")
				case "cut off body":
					laneCDrop(t, w, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n{\"data\":[")
				case "timeout":
					laneCHoldResponse(t, r)
				default:
					if tc.status == 307 || tc.status == 308 {
						w.Header().Set("Location", target.URL+"/must-not-follow")
					}
					w.WriteHeader(tc.status)
					laneCWrite(t, w, []byte(`{"error":{"message":"unclassified fixture failure"}}`))
				}
			}))
			t.Cleanup(origin.Close)
			limit := laneCGuard
			if tc.name == "timeout" {
				limit = time.Second // Inject a short limit; fixture holds the bytes by event, not stopwatch.
			}
			got, err := laneCCaller(t, laneCConnection(p.provider, 1024), origin.URL, limit).Create(laneCWithGuard(t), laneCRequest(p))
			if atSource, atTarget := source.Load(), redirected.Load(); atSource != 1 || atTarget != 0 {
				t.Errorf("request counts source/target = %d/%d, want 1/0", atSource, atTarget)
			}
			e := laneCFailure(t, got, err, tc.failure, tc.kind)
			if tc.status != 0 && e.Status != tc.status {
				t.Errorf("HTTP failure status = %d, want %d", e.Status, tc.status)
			}
		})
	}
}

func laneCDrop(t *testing.T, w http.ResponseWriter, partial string) {
	t.Helper()
	conn, rw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		t.Errorf("hijack fixture connection: %v", err)
		return
	}
	if partial != "" {
		if _, err := rw.WriteString(partial); err != nil {
			t.Errorf("write partial response: %v", err)
		}
		if err := rw.Flush(); err != nil {
			t.Errorf("flush partial response: %v", err)
		}
	}
	if err := conn.Close(); err != nil {
		t.Errorf("drop fixture connection: %v", err)
	}
}

func laneCHoldResponse(t *testing.T, r *http.Request) {
	t.Helper()
	select {
	case <-r.Context().Done():
	case <-time.After(laneCGuard + time.Second):
		t.Error("fixture guard fired; Caller never closed the stalled HTTP request")
	}
}

type laneCConnIdentity struct{}

// T-16: a normal keep-alive-capable server labels accepted connections.
// The two requests must not arrive on the same connection.
func TestLaneC2310SequentialCallsUseDistinctTCPConnections(t *testing.T) {
	p := laneCProbes[0]
	picture := laneCPNG(t, 1, 1, color.Black)
	answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
	var ids atomic.Int32
	requests := make(chan int32, 3) // A third request is a failure, not a blocking send.
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		laneCDrain(t, r)
		id, _ := r.Context().Value(laneCConnIdentity{}).(int32)
		select {
		case requests <- id:
		default:
			t.Error("unexpected extra request during two sequential calls")
		}
		laneCWrite(t, w, answer)
	}))
	srv.Config.ConnContext = func(ctx context.Context, _ net.Conn) context.Context {
		return context.WithValue(ctx, laneCConnIdentity{}, ids.Add(1))
	}
	srv.Start()
	t.Cleanup(srv.Close)
	caller := laneCCaller(t, laneCConnection(p.provider, int64(len(picture))), srv.URL, laneCGuard)
	for range 2 {
		got, err := caller.Create(laneCWithGuard(t), laneCRequest(p))
		laneCResult(t, got, err, picture, [3]*int{&p.createTokens[0], &p.createTokens[1], &p.createTokens[2]})
	}
	if len(requests) != 2 {
		t.Fatalf("requests on successful calls = %d, want 2", len(requests))
	}
	a, b := <-requests, <-requests
	if a == 0 || b == 0 || a == b {
		t.Errorf("accepted connections = %d and %d, want two different real connections", a, b)
	}
}

// T-14, Caller boundary: a backup key on the Connection must not get used
// for a failed ChatGPT call. Actual selection of the OpenAI key is outside C.
func TestLaneC2310FailedChatGPTDoesNotSendBackupKey(t *testing.T) {
	p := laneCProbes[1]
	target, redirected := laneCTarget(t)
	var source atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		source.Add(1)
		laneCWireAuth(t, p, r)
		laneCDrain(t, r)
		w.Header().Set("Location", target.URL+"/backup")
		w.WriteHeader(500)
		laneCWrite(t, w, []byte(`{"error":{"message":"request refused without stated reason"}}`))
	}))
	t.Cleanup(srv.Close)
	c := laneCConnection(p.provider, 1024)
	c.APIKey = laneCKey
	got, err := laneCCaller(t, c, srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
	if atSource, atTarget := source.Load(), redirected.Load(); atSource != 1 || atTarget != 0 {
		t.Errorf("ChatGPT/backup server requests = %d/%d, want 1/0", atSource, atTarget)
	}
	laneCFailure(t, got, err, CaseProviderError, "other")
}

// T-17: when no socket can be opened, Not reached wins over a general
// connection failure (D7 and Error lines).
func TestLaneC2310UnopenedConnectionIsNotReached(t *testing.T) {
	p := laneCProbes[0]
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the closed origin received a request")
	}))
	srv.Close()
	got, err := laneCCaller(t, laneCConnection(p.provider, 1024), srv.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
	if e := laneCFailure(t, got, err, CaseNotReached, "connection_dropped"); e.Status != 0 {
		t.Errorf("status for unopened connection = %d, want 0", e.Status)
	}
}

// T-17: literal production duration, stalls before headers and in the body,
// plus a prompt valid response as an instrument control.
func TestLaneC2310OwnLimitCoversHeadersAndBodyButIsNotStop(t *testing.T) {
	if requestTimeLimit != 660*time.Second {
		t.Errorf("production limit = %v, want 660s", requestTimeLimit)
	}
	p := laneCProbes[0]
	picture := laneCPNG(t, 1, 1, color.Black)
	for _, stage := range []string{"first byte", "body", "quick"} {
		t.Run(stage, func(t *testing.T) {
			answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
			var partialFlushed atomic.Bool
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				laneCDrain(t, r)
				if stage == "quick" {
					laneCWrite(t, w, answer)
					return
				}
				if stage == "body" {
					laneCPartial(t, w, answer)
					partialFlushed.Store(true)
				}
				laneCHoldResponse(t, r)
			}))
			t.Cleanup(srv.Close)
			c := laneCConnection(p.provider, int64(len(picture)))
			ctx := laneCWithGuard(t)
			var firstByte atomic.Bool
			ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: func() { firstByte.Store(true) }})
			got, err := laneCCaller(t, c, srv.URL, time.Second).Create(ctx, laneCRequest(p))
			if stage == "quick" {
				laneCResult(t, got, err, picture, [3]*int{&p.createTokens[0], &p.createTokens[1], &p.createTokens[2]})
				return
			}
			if errors.Is(err, context.Canceled) || ctx.Err() != nil {
				t.Errorf("own timeout error = %v, outer context = %v; want non-Stop with outer context still live", err, ctx.Err())
			}
			if stage == "body" && (!partialFlushed.Load() || !firstByte.Load()) {
				t.Error("body case did not prove headers had arrived before the timeout")
			}
			laneCFailure(t, got, err, CaseTimeout, "connection_dropped")
		})
	}
}

func laneCPartial(t *testing.T, w http.ResponseWriter, answer []byte) {
	t.Helper()
	w.Header().Set("Content-Length", fmt.Sprint(len(answer)))
	laneCWrite(t, w, answer[:len(answer)-1])
	if err := http.NewResponseController(w).Flush(); err != nil {
		t.Errorf("flush all but the last byte: %v", err)
	}
}

// T-17/S-20: cancel from the client's after-headers observation and require the
// HTTP connection to end without a final byte. Server cancellation is evidence,
// not an elapsed-time comparison against the 660 s product default.
func TestLaneC2310StopDuringReadClosesRequestWithoutPicture(t *testing.T) {
	p := laneCProbes[0]
	picture := laneCPNG(t, 1, 1, color.Black)
	answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
	closed := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		laneCDrain(t, r)
		laneCPartial(t, w, answer)
		select {
		case <-r.Context().Done():
			close(closed)
		case <-time.After(laneCGuard + time.Second):
			t.Error("server did not see Stop close the connection")
		}
	}))
	t.Cleanup(srv.Close)
	outer := laneCWithGuard(t)
	ctx, cancel := context.WithCancel(outer)
	defer cancel()
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{GotFirstResponseByte: cancel})
	got, err := laneCCaller(t, laneCConnection(p.provider, int64(len(picture))), srv.URL, 660*time.Second).Create(ctx, laneCRequest(p))
	if !errors.Is(err, context.Canceled) || outer.Err() != nil || got.Data != nil || got.Usage != (Usage{}) {
		t.Errorf("Stop result = %d bytes, usage %v, error %v (outer %v); want no picture/tokens and context.Canceled before guard", len(got.Data), got.Usage, err, outer.Err())
	}
	select {
	case <-closed:
	case <-outer.Done():
		t.Fatal("Stop did not close the real in-flight connection")
	}
}

// S-21 / FR-37: HTTP/1 hands the socket back to the idle pool only after
// reading the complete nonempty response. Cancel synchronously in that hook,
// before the last read unwinds to the Caller, not after a server-side flush.
func TestLaneC2310StopAtCompleteBodyEOFStillReturnsPicture(t *testing.T) {
	p := laneCProbes[0]
	picture := laneCPNG(t, 1, 1, color.Black)
	answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		laneCDrain(t, r)
		w.Header().Set("Content-Length", fmt.Sprint(len(answer)))
		laneCWrite(t, w, answer)
	}))
	t.Cleanup(srv.Close)
	outer := laneCWithGuard(t)
	ctx, cancel := context.WithCancel(outer)
	defer cancel()
	var completed atomic.Int32
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{PutIdleConn: func(err error) {
		if err == nil {
			completed.Add(1)
			cancel()
		}
	}})
	got, err := laneCCaller(t, laneCConnection(p.provider, int64(len(picture))), srv.URL, laneCGuard).Create(ctx, laneCRequest(p))
	if n := completed.Load(); n != 1 || ctx.Err() != context.Canceled || outer.Err() != nil {
		t.Fatalf("complete-body hook count=%d, call context=%v, guard=%v; want one EOF observation that canceled the call before the guard", n, ctx.Err(), outer.Err())
	}
	laneCResult(t, got, err, picture, [3]*int{&p.createTokens[0], &p.createTokens[1], &p.createTokens[2]})
}

// T-18: the error is the Recheck callback's exact value, after one refresh;
// revocation must not reach either the old or the newly chosen address.
func TestLaneC2310RecheckVetoReturnsSameErrorWithoutSending(t *testing.T) {
	p := laneCProbes[1]
	for _, failure := range []FailureCase{CaseProviderRemoved, CaseSignedOut, CaseOwnAddress} {
		t.Run(string(failure), func(t *testing.T) {
			old, nOld := laneCRespond(t, 500, nil)
			_, nNew := laneCTarget(t)
			veto := NewError(failure, 0, "")
			var order []string
			c := laneCConnection(p.provider, 1024)
			c.SignIn = func() (string, string, error) {
				order = append(order, "signin")
				return laneCToken, laneCAccount, nil
			}
			c.Recheck = func() error { order = append(order, "recheck"); return veto }
			got, err := laneCCaller(t, c, old.URL, laneCGuard).Create(laneCWithGuard(t), laneCRequest(p))
			if err != veto || got.Data != nil || got.Usage != (Usage{}) { //nolint:errorlint // FR-16 requires the exact error, not an errors.Is match through a wrapper.
				t.Errorf("got %d bytes, usage %v and error %p/%v, want no result and identical veto %p", len(got.Data), got.Usage, err, err, veto)
			}
			if !reflect.DeepEqual(order, []string{"signin", "recheck"}) {
				t.Errorf("callback order = %v, want [signin recheck]", order)
			}
			if a, b := nOld.Load(), nNew.Load(); a != 0 || b != 0 {
				t.Errorf("old/new requests = %d/%d, want 0/0", a, b)
			}
		})
	}
}

// T-18: Stop occurs while refresh has not returned, but Recheck still runs
// first. The same fixture's live control sends once with that one token read.
func TestLaneC2310RefreshPrecedesRecheckAndStopCheck(t *testing.T) {
	p := laneCProbes[1]
	picture := laneCPNG(t, 1, 1, color.Black)
	answer := laneCRecordedAnswer(t, p, picture, p.createTokens)
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprintf("stop=%t", stop), func(t *testing.T) {
			var seen atomic.Int32
			var step atomic.Int32
			ctx, cancel := context.WithCancel(laneCWithGuard(t))
			defer cancel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				seen.Add(1)
				if step.Load() != 2 {
					t.Errorf("HTTP reached before Recheck: step %d, want 2", step.Load())
				}
				laneCWireAuth(t, p, r)
				laneCWrite(t, w, answer)
			}))
			t.Cleanup(srv.Close)
			c := laneCConnection(p.provider, int64(len(picture)))
			c.SignIn = func() (string, string, error) {
				if !step.CompareAndSwap(0, 1) {
					t.Errorf("refresh was repeated or out of order: step %d", step.Load())
				}
				if stop {
					cancel()
				} else {
					// Outlast the injected one-second send limit. Success proves
					// time spent obtaining a token does not use that budget.
					time.Sleep(1100 * time.Millisecond)
				}
				return laneCToken, laneCAccount, nil
			}
			c.Recheck = func() error {
				if !step.CompareAndSwap(1, 2) {
					t.Errorf("Recheck was repeated or out of order: step %d", step.Load())
				}
				return nil
			}
			got, err := laneCCaller(t, c, srv.URL, time.Second).Create(ctx, laneCRequest(p))
			if step.Load() != 2 {
				t.Errorf("callback progress = %d, want exactly one refresh then Recheck", step.Load())
			}
			if stop {
				if seen.Load() != 0 || !errors.Is(err, context.Canceled) || got.Data != nil || got.Usage != (Usage{}) {
					t.Errorf("Stop during refresh: %d requests, %d bytes, usage %v, %v; want no request/result and context.Canceled", seen.Load(), len(got.Data), got.Usage, err)
				}
				return
			}
			if seen.Load() != 1 {
				t.Errorf("allowed requests = %d, want 1", seen.Load())
			}
			laneCResult(t, got, err, picture, [3]*int{&p.createTokens[0], &p.createTokens[1], &p.createTokens[2]})
		})
	}
}

// T-18, settled constructor rules. A key is not a substitute for SignIn,
// nor is SignIn a substitute for a key row's APIKey.
func TestLaneC2310ConstructorRefusesUnprovenOrIncompleteConnections(t *testing.T) {
	for _, tc := range []struct {
		name string
		c    Connection
	}{
		{"unknown row", laneCConnection("not-a-provider-row", 1)},
		{"known provider without an image row", laneCConnection("anthropic", 1)},
		{"no Recheck", Connection{Provider: "openrouter", APIKey: laneCKey, MaxPictureBytes: 1}},
		{"no key", Connection{Provider: "openrouter", MaxPictureBytes: 1, Recheck: func() error { return nil }, SignIn: laneCConnection("openai-chatgpt", 1).SignIn}},
		{"no sign-in", Connection{Provider: "openai-chatgpt", APIKey: laneCKey, MaxPictureBytes: 1, Recheck: func() error { return nil }}},
		{"zero size cap", laneCConnection("openrouter", 0)},
		{"negative size cap", laneCConnection("openrouter", -1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if caller, err := NewCaller(tc.c); caller != nil || err == nil {
				t.Errorf("NewCaller(%s) = %T, %v, want only a refusal", tc.c.Provider, caller, err)
			}
		})
	}
	for _, provider := range []string{"openrouter", "openai-chatgpt", "minimax-coding-plan", "openai", "google", "minimax"} {
		if caller, err := NewCaller(laneCConnection(provider, 1)); caller == nil || err != nil {
			t.Errorf("NewCaller(%s, one-byte cap) = %T, %v, want a caller", provider, caller, err)
		}
	}
}

func TestLaneC2310ConnectionFormattingShowsOnlyProvider(t *testing.T) {
	const provider = "openai-chatgpt"
	c := laneCConnection(provider, 1024)
	c.APIKey, c.Proxy = laneCKey, "http://made-up-proxy-user:made-up-proxy-password@localhost:12345"
	if got := c.String(); got != provider {
		t.Errorf("Connection.String() = %q, want only %q", got, provider)
	}
	if got := c.GoString(); got != provider {
		t.Errorf("Connection.GoString() = %q, want only %q", got, provider)
	}
}

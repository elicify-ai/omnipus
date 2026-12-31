package gateway

// A slow reader that keeps reading is bounded by the route ceiling, and a
// subsequent real export can acquire the package-operation slot.

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// bodyWrite is one response-body write through the real transport edge,
// with the write deadline that was in effect and the fake-clock time the
// write started and returned.
type bodyWrite struct {
	deadline time.Time
	started  time.Time
	at       time.Time
	n        int
	err      error
}

// A real deadline-enforcing, unbuffered transport edge. net.Pipe supplies
// backpressure without depending on kernel TCP buffer sizes. Only the HTTP
// header sink is a recorder; every body byte must be read by the client.
type ceilingBodyWriter struct {
	*httptest.ResponseRecorder
	conn    net.Conn
	mu      sync.Mutex
	entered bool
	entry   time.Time
	pending time.Time
	writes  []bodyWrite
	headers chan struct{}
}

func (w *ceilingBodyWriter) SetWriteDeadline(d time.Time) error {
	w.mu.Lock()
	if !w.entered {
		w.entered = true
		w.entry = time.Now()
	} else {
		w.pending = d
	}
	w.mu.Unlock()
	return w.conn.SetWriteDeadline(d)
}

func (w *ceilingBodyWriter) SetReadDeadline(d time.Time) error {
	return w.conn.SetReadDeadline(d)
}

func (w *ceilingBodyWriter) WriteHeader(status int) {
	w.ResponseRecorder.WriteHeader(status)
	close(w.headers)
}

func (w *ceilingBodyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	deadline := w.pending
	w.mu.Unlock()
	started := time.Now()
	n, err := w.conn.Write(p)
	at := time.Now()
	w.mu.Lock()
	w.writes = append(w.writes, bodyWrite{deadline: deadline, started: started, at: at, n: n, err: err})
	w.mu.Unlock()
	return n, err
}

func (w *ceilingBodyWriter) recorded() (time.Time, []bodyWrite) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.entry, append([]bodyWrite(nil), w.writes...)
}

func TestPackageLongOpBodyCeilingCutsSlowReaderAndFreesSlot(t *testing.T) {
	// Arm these only at the two probes. The process slot predates the bubble,
	// so a waiter on it can't advance the bubble's own timers.
	slotProbe := newSlowDownloadWatchdog(t, 250*time.Millisecond)
	exportProbe := newSlowDownloadWatchdog(t, 5*time.Second)
	// The bubble's controlled clock advances only when every goroutine is
	// durably blocked. Every check below is therefore made at an exact fake
	// instant and does not depend on when the machine schedules the test.
	synctest.Test(t, func(t *testing.T) {
		api := packageAPI(t)
		usePackageSeams(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 1 << 40, nil }))
		// Printable, deterministic high-entropy text remains a valid agent prompt.
		// 1 MiB is the existing agent-file limit; enough compressed bytes require
		// many writes, so this is not merely one stalled write hitting its window.
		var prompt strings.Builder
		for i := 0; prompt.Len() < 1<<20; i++ {
			prompt.WriteString(sha256hex([]byte(strconv.Itoa(i))))
		}
		require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "agents", specSourceID, "SOUL.md"), []byte(prompt.String()), 0o600))

		// Shorten the existing export route entry; no production seam or
		// test-only getter is added.
		const ceiling = 2 * time.Second
		old := longOpRoutes[longOpExport]
		longOpRoutes[longOpExport] = longOpOptions{Ceiling: ceiling}
		t.Cleanup(func() { longOpRoutes[longOpExport] = old })
		shortLongOp(t, time.Second, 250*time.Millisecond)
		mux := packageRouteMux(t, api)
		server, client := net.Pipe()
		w := &ceilingBodyWriter{ResponseRecorder: httptest.NewRecorder(), conn: server, headers: make(chan struct{})}
		// The lower edge of the ceiling bracket: a time taken before the
		// handler starts the context.WithTimeout wrapper. On the controlled
		// clock the wrapper reads the same instant.
		routeStart := time.Now()
		done := make(chan struct{})
		go func() {
			defer close(done)
			defer server.Close()
			mux.ServeHTTP(w, pinRouteRequest(api, "/api/v1/packages/export", strings.NewReader(`{"agent_ids":["`+specSourceID+`"]}`)))
		}()
		var received, reads atomic.Int64
		clientDone := make(chan struct{})
		go func() {
			defer close(clientDone)
			ticker := time.NewTicker(300 * time.Millisecond) // moving, below the 1 s write window
			defer ticker.Stop()
			buf := make([]byte, 32<<10)
			for range ticker.C {
				n, err := client.Read(buf)
				received.Add(int64(n))
				if err != nil {
					return
				}
				if n > 0 {
					reads.Add(1)
				}
			}
		}()
		defer func() {
			_ = client.Close() // unwind even on a failing assertion
			_ = server.Close()
			<-done
			<-clientDone
		}()
		select {
		case <-w.headers:
		case <-time.After(packageCallTimeout):
			t.Fatal("fixture: real export never reached its body")
		}
		require.Equal(t, http.StatusOK, w.Code, "fixture: collection and packing succeed before the slow reader; body=%s", w.Body.String())
		total, err := strconv.ParseInt(w.Header().Get("Content-Length"), 10, 64)
		require.NoError(t, err)
		require.Greater(t, total, int64(8*(32<<10)), "fixture: the body needs more than eight paced client reads")

		entry, _ := w.recorded()
		// The upper edge of the ceiling bracket: the handler's first write
		// deadline is the first statement of the wrapper, one clock read before
		// context.WithTimeout asks for the parent deadline.
		lower := routeStart.Add(ceiling)
		upper := entry.Add(ceiling)
		require.True(t, lower.Equal(upper), "fixture: the controlled clock moved between the start probe and the wrapper entry: lower=%v upper=%v", lower, upper)

		before := time.Until(entry.Add(ceiling - time.Millisecond))
		require.Positive(t, before, "fixture: body began before the route ceiling")
		synctest.Sleep(before)
		select {
		case <-done:
			t.Fatal("handler ended before the route ceiling; the ceiling must be the cutoff, not a shorter limit")
		default:
		}
		require.GreaterOrEqual(t, reads.Load(), int64(2), "fixture: the paced client has taken several body reads, not stalled")
		require.Positive(t, received.Load(), "fixture: client has genuinely read body bytes, not stalled")
		requireSlotHeldDuringExportBody(t, slotProbe)

		// Claim 1: no body write deadline lies after the upper edge of the
		// ceiling bracket.
		_, writes := w.recorded()
		require.NotEmpty(t, writes, "fixture: at least one body write was attempted")
		for i, bw := range writes {
			require.False(t, bw.deadline.After(upper), "body write %d set a write deadline %v past the route ceiling edge %v; the write window must never extend past the limit", i, bw.deadline.Sub(entry), upper.Sub(entry))
		}

		// Claim 5: the handler ends by itself as soon as the ceiling is reached,
		// while the first client is still connected.
		remaining := time.Until(entry.Add(ceiling))
		if remaining > 0 {
			synctest.Sleep(remaining)
		}
		select {
		case <-done:
		default:
			t.Fatal("a continuously moving export body must end at the route ceiling, not keep renewing its write window")
		}
		select {
		case <-clientDone:
			t.Fatal("fixture: the first client ended before the ceiling check; it must stay connected")
		default:
		}

		_, writes = w.recorded()
		require.NotEmpty(t, writes)
		for i, bw := range writes {
			require.False(t, bw.deadline.After(upper), "body write %d set a write deadline %v past the route ceiling edge %v", i, bw.deadline.Sub(entry), upper.Sub(entry))
		}
		last := writes[len(writes)-1]
		// Claim 2: the last body write deadline lies inside the bracket
		// [routeStart+ceiling, entry+ceiling], so the route limit set it and
		// not the 1 s write window (which would be last.started+1s).
		require.False(t, last.deadline.Before(lower), "the last body write deadline %v is before the route ceiling lower edge %v", last.deadline.Sub(entry), lower.Sub(entry))
		require.False(t, last.deadline.After(upper), "the last body write deadline %v is after the route ceiling upper edge %v", last.deadline.Sub(entry), upper.Sub(entry))
		// Claim 3: the last body write failed with the deadline error, observed
		// at or after that deadline, so it was not cut before the limit.
		require.True(t, last.started.Before(last.deadline), "the last body write started at %v, not before its deadline %v", last.started.Sub(entry), last.deadline.Sub(entry))
		require.ErrorIs(t, last.err, os.ErrDeadlineExceeded, "the last body write failed because its write deadline passed, not for another reason: %v", last.err)
		require.False(t, last.at.Before(last.deadline), "the last body write ended at %v before its deadline %v", last.at.Sub(entry), last.deadline.Sub(entry))
		for i, bw := range writes[:len(writes)-1] {
			require.NoError(t, bw.err, "body write %d failed before the route limit: %v", i, bw.err)
		}
		// Claim 4: the reader kept moving until the cut, and less than the whole
		// body arrived. The 300 ms ticker is below the 1 s write window, and
		// the body needs more than eight full reads.
		require.GreaterOrEqual(t, reads.Load(), int64(2), "the moving reader must have taken several reads before the cut")
		require.Less(t, received.Load(), total, "ceiling cutoff truncates this deliberately slow transfer")

		// Keep the first transport alive until AFTER this probe: closing it first
		// would artificially free the slot and manufacture a passing slot check.
		requireSecondExport(t, api, mux, exportProbe)
		select {
		case <-clientDone:
			t.Error("fixture: the first client ended before the slot check; it must stay connected")
		default:
		}
		// Claim 7: the deferred joins wait for the handler and client goroutines,
		// and synctest.Test fails the test if any bubble goroutine outlives it.
	})
}

// newSlowDownloadWatchdog is created outside synctest so it can wake a
// probe even when the bubble clock is frozen by a slot waiter.
func newSlowDownloadWatchdog(t *testing.T, limit time.Duration) func() <-chan struct{} {
	t.Helper()
	armed, expired := make(chan struct{}), make(chan struct{})
	stop, joined := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(joined)
		select {
		case <-armed:
		case <-stop:
			return
		}
		timer := time.NewTimer(limit)
		defer timer.Stop()
		select {
		case <-timer.C:
			close(expired)
		case <-stop:
		}
	}()
	t.Cleanup(func() {
		close(stop)
		<-joined
	})
	return func() <-chan struct{} {
		close(armed)
		return expired
	}
}

func requireSlotHeldDuringExportBody(t *testing.T, watchdog func() <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	checked := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		close(started)
		release, err := omnpkg.AcquirePackageOp(ctx)
		if release != nil {
			release()
		}
		checked <- err
	}()
	<-started
	select {
	case err := <-checked:
		t.Fatalf("the package slot must stay held while the first export body is in flight; contender returned %v", err)
	case <-watchdog():
		cancel()
		require.ErrorIs(t, <-checked, context.Canceled, "the package slot must stay held while the first export body is in flight")
	}
}

func requireSecondExport(t *testing.T, api *restAPI, mux http.Handler, watchdog func() <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := pinRouteRequest(api, "/api/v1/packages/export", strings.NewReader(`{"agent_ids":["`+specSourceID+`"]}`)).WithContext(
		putConfigSnapshot(ctx, api.agentLoop.GetConfig()))
	next := newPackageDeadlineRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		mux.ServeHTTP(next, r)
	}()
	select {
	case <-done:
	case <-watchdog():
		cancel()
		<-done // The real slot acquisition must end with the request.
		t.Fatal("a second export did not take the released package slot within 5 s while the first client remained open")
	}
	assert.Equal(t, http.StatusOK, next.Code, "a second export takes the released package slot while the first client remains open; body=%s", next.Body.String())
	if next.Code == http.StatusOK {
		_, _, readErr := omnpkg.ReadPackage(bytesReader(next.Body.Bytes()))
		assert.NoError(t, readErr, "the second export is complete, not only a successful header")
	}
}

type heartbeatDeadlineRecorder struct {
	*packageDeadlineRecorder
	calls atomic.Int64
}

func (w *heartbeatDeadlineRecorder) SetWriteDeadline(time.Time) error {
	w.calls.Add(1)
	return nil
}

func TestLongOpBodyStopsHeartbeatBeforeFirstWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const beat = 250 * time.Millisecond
		shortLongOp(t, time.Second, beat)
		w := &heartbeatDeadlineRecorder{packageDeadlineRecorder: newPackageDeadlineRecorder()}
		h := withLongOp(longOpOptions{Ceiling: 5 * time.Second}, func(rw http.ResponseWriter, r *http.Request) {
			synctest.Sleep(2 * beat)
			require.Greater(t, w.calls.Load(), int64(1), "fixture: a real heartbeat renewed the initial deadline")
			body := longOpBody(rw, r)
			before := w.calls.Load()
			synctest.Sleep(3 * beat)
			require.Equal(t, before, w.calls.Load(), "heartbeat must stop before the first body write, not after it")
			require.Empty(t, w.Body.String(), "the body has not been written yet")
			_, err := io.WriteString(body, "export body")
			require.NoError(t, err)
			require.Equal(t, before+1, w.calls.Load(), "the first write sets its own deadline")
		})
		h(w, httptest.NewRequest(http.MethodGet, "/download", nil))
		require.Equal(t, "export body", w.Body.String())
	})
}

// Use only the Reader interface at the package decoder boundary.
func bytesReader(b []byte) io.Reader { return strings.NewReader(string(b)) }

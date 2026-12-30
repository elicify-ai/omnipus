package gateway

// CA F1 acceptance: a moving slow reader is bounded by the existing route
// ceiling, and a subsequent real export can acquire the package-operation slot.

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
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A real deadline-enforcing, unbuffered transport edge. net.Pipe supplies
// backpressure without depending on kernel TCP buffer sizes. Only the HTTP
// header sink is a recorder; every body byte must be read by the client.
type ceilingBodyWriter struct {
	*httptest.ResponseRecorder
	conn    net.Conn
	headers chan struct{}
	cut     chan error
}

func (w *ceilingBodyWriter) SetWriteDeadline(d time.Time) error {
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
	n, err := w.conn.Write(p)
	if err != nil {
		w.cut <- err
	}
	return n, err
}

func TestPackageLongOpBodyCeilingCutsSlowReaderAndFreesSlot(t *testing.T) {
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

	// The CA explicitly permits shortening this existing table entry. No new
	// production seam, changed ceiling constant or test-only getter is needed.
	const ceiling = 2 * time.Second
	old := longOpRoutes[longOpExport]
	longOpRoutes[longOpExport] = longOpOptions{Ceiling: ceiling}
	t.Cleanup(func() { longOpRoutes[longOpExport] = old })
	shortLongOp(t, time.Second, 250*time.Millisecond)
	mux := packageRouteMux(t, api)

	// The process-wide slot's channel is outside the bubble. Waiting on it
	// does not advance virtual time, so probe it with a real-clock deadline.
	probeSlot := make(chan struct{})
	slotResult := make(chan error)
	go func() {
		defer close(slotResult)
		if _, ok := <-probeSlot; !ok {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		release, err := omnpkg.AcquirePackageOp(ctx)
		if err == nil {
			release()
		}
		slotResult <- err
	}()
	defer func() {
		close(probeSlot)
		<-slotResult // join the probe even if an earlier assertion fails
	}()
	synctest.Test(t, func(t *testing.T) {
		checkPackageBodyCeiling(t, api, mux, ceiling, func() error {
			probeSlot <- struct{}{}
			return <-slotResult
		})
	})
}

func checkPackageBodyCeiling(t *testing.T, api *restAPI, mux *http.ServeMux, ceiling time.Duration, probeSlot func() error) {
	t.Helper()
	server, client := net.Pipe()
	w := &ceilingBodyWriter{
		ResponseRecorder: httptest.NewRecorder(), conn: server,
		headers: make(chan struct{}), cut: make(chan error, 1),
	}
	done := make(chan struct{})
	handlerReturned := make(chan struct{})
	started := time.Now()
	go func() {
		defer close(done)
		defer server.Close()
		mux.ServeHTTP(w, pinRouteRequest(api, "/api/v1/packages/export", strings.NewReader(`{"agent_ids":["`+specSourceID+`"]}`)))
		close(handlerReturned)
	}()
	var received atomic.Int64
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
		}
	}()
	defer func() {
		_ = client.Close() // unwind even on a failing cutoff assertion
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
	// The virtual clock advances only while the goroutines are blocked. The
	// pipe must still be moving before the ceiling, then its pending write
	// must time out at the ceiling. Handler cleanup is a separate observation.
	before := time.Until(started.Add(ceiling - time.Nanosecond))
	require.Positive(t, before, "fixture: body began before the route ceiling")
	time.Sleep(before)
	synctest.Wait()
	select {
	case err := <-w.cut:
		t.Fatalf("moving slow reader was cut before the route ceiling: %v", err)
	case <-handlerReturned:
		t.Fatal("moving slow reader was cut before the route ceiling")
	default:
	}
	require.Positive(t, received.Load(), "fixture: client has genuinely read body bytes, not stalled")

	time.Sleep(2 * time.Nanosecond) // just past the ceiling, before the next paced read
	synctest.Wait()
	select {
	case err := <-w.cut:
		require.ErrorIs(t, err, os.ErrDeadlineExceeded, "the route ceiling times out the pending pipe write")
	default:
		t.Fatal("CA F1: a continuously moving export body must stop at the route ceiling, not keep renewing its write window")
	}
	assert.Less(t, received.Load(), total, "ceiling cutoff truncates this deliberately slow transfer")
	select {
	case <-handlerReturned:
	default:
		t.Fatal("the export handler did not finish at the body cutoff")
	}

	// Keep the first transport alive until AFTER both checks: closing it
	// first would artificially free the slot and manufacture a pass.
	require.NoError(t, probeSlot(), "CA F1: the first export must release the package-operation slot before the second export")

	// 5 s is a test-setup limit only (CA ruling 207): the export itself takes
	// 334-358 ms under -race, so 400 ms failed on a shared CI runner. The 2 s
	// ceiling, the cutoff check and the slot checks are unchanged.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r := pinRouteRequest(api, "/api/v1/packages/export", strings.NewReader(`{"agent_ids":["`+specSourceID+`"]}`)).WithContext(
		putConfigSnapshot(ctx, api.agentLoop.GetConfig()))
	next := newPackageDeadlineRecorder()
	mux.ServeHTTP(next, r)
	assert.Equal(t, http.StatusOK, next.Code, "CA F1: a second export takes the released package slot while the first client remains open; body=%s", next.Body.String())
	if next.Code == http.StatusOK {
		_, _, readErr := omnpkg.ReadPackage(bytesReader(next.Body.Bytes()))
		assert.NoError(t, readErr, "the second export is complete, not only a successful header")
	}
}

// Use only the Reader interface at the package decoder boundary.
func bytesReader(b []byte) io.Reader { return strings.NewReader(string(b)) }

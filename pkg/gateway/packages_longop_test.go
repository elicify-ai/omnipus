package gateway

// packages_longop_test.go — the long-operation deadlines of epic #1094 large
// files (spec-large-files-jobs.md DLJ-9, LJ-37): processing keeps the
// connection under a write deadline renewed by a heartbeat, past the server's
// own write timeout; a ceiling ends the operation; a connection without
// deadline support is a 500 with a log line; the download body gets a write
// deadline per write and no heartbeat; the upload transfer gets a rolling
// read deadline. Real net/http servers wherever the deadline is the point.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// shortLongOp shrinks the window and heartbeat for one test.
func shortLongOp(t *testing.T, window, beat time.Duration) {
	t.Helper()
	w, b := longOpWindow, longOpBeat
	longOpWindow, longOpBeat = window, beat
	t.Cleanup(func() { longOpWindow, longOpBeat = w, b })
}

// timeoutServer is a real server with the given read and write timeouts
// (the gateway's server has 30 s each, pkg/channels/manager.go).
func timeoutServer(t *testing.T, read, write time.Duration, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	srv.Config.ReadTimeout = read
	srv.Config.WriteTimeout = write
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func getBody(srv *httptest.Server) (string, error) {
	resp, err := srv.Client().Get(srv.URL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func TestLongOpSpecNumbers(t *testing.T) {
	require.Equal(t, 60*time.Second, longOpWindow, "DLJ-9: now + 60 s")
	require.Equal(t, 15*time.Second, longOpBeat, "DLJ-9: renewed every 15 s")
	require.Equal(t, 2*time.Hour, longOpCeilingUpload, "DLJ-9: upload check and extraction 2 h")
	require.Equal(t, 2*time.Hour, longOpCeilingApply, "DLJ-9: apply 2 h")
	require.Equal(t, 2*time.Hour, longOpCeilingExport, "DLJ-9: export collect + pack 2 h")
	require.Equal(t, 10*time.Minute, longOpCeilingReview, "DLJ-9: review 10 min")
}

func TestLongOpHeartbeatOutlastsServerWriteTimeout(t *testing.T) {
	shortLongOp(t, 400*time.Millisecond, 100*time.Millisecond)
	slow := func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(900 * time.Millisecond) // past the server timeout and past one window
		_, _ = io.WriteString(w, "built")
	}

	t.Run("control: without the long operation the server drops the answer", func(t *testing.T) {
		srv := timeoutServer(t, 5*time.Second, 200*time.Millisecond, http.HandlerFunc(slow))
		body, err := getBody(srv)
		require.False(t, err == nil && body == "built", "the server's write timeout must bite without a long operation")
	})

	t.Run("with the long operation the answer arrives", func(t *testing.T) {
		srv := timeoutServer(t, 5*time.Second, 200*time.Millisecond,
			withLongOp(longOpOptions{Ceiling: 10 * time.Second}, slow))
		body, err := getBody(srv)
		require.NoError(t, err)
		require.Equal(t, "built", body, "the heartbeat keeps renewing the write deadline while the build runs")
	})
}

func TestLongOpCeilingEndsTheOperation(t *testing.T) {
	shortLongOp(t, time.Second, 100*time.Millisecond)
	var got error
	var waited time.Duration
	h := withLongOp(longOpOptions{Ceiling: 150 * time.Millisecond}, func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		select {
		case <-r.Context().Done():
			got = r.Context().Err()
		case <-time.After(3 * time.Second):
		}
		waited = time.Since(start)
		w.WriteHeader(http.StatusInternalServerError)
	})
	srv := timeoutServer(t, 5*time.Second, 5*time.Second, h)
	_, _ = getBody(srv)
	require.ErrorIs(t, got, context.DeadlineExceeded, "past the ceiling the operation's context ends")
	require.Less(t, waited, 2*time.Second)
}

// deadlineRecorder is a ResponseWriter whose connection supports write
// deadlines and records every one set.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	mu        sync.Mutex
	deadlines []time.Time
	at        []time.Time
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deadlines = append(d.deadlines, t)
	d.at = append(d.at, time.Now())
	return nil
}

func (d *deadlineRecorder) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.deadlines)
}

// last is the latest deadline and when it was set; zero times when none was
// set yet (the caller's require on count fails first).
func (d *deadlineRecorder) last() (deadline, at time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.deadlines) == 0 {
		return time.Time{}, time.Time{}
	}
	return d.deadlines[len(d.deadlines)-1], d.at[len(d.at)-1]
}

func TestLongOpHeartbeatEndsWithTheHandler(t *testing.T) {
	beat := 50 * time.Millisecond
	shortLongOp(t, 500*time.Millisecond, beat)
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	h := withLongOp(longOpOptions{Ceiling: 10 * time.Second}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict) // an early refusal: no body writer was asked for
	})
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/packages/export/plan/p/file", nil))
	require.Equal(t, 1, rec.count(), "the entry deadline only")
	time.Sleep(6 * beat)
	require.Equal(t, 1, rec.count(), "the heartbeat stops when the handler returns, even without a body")
}

func TestLongOpDeadlinesAndBodyWriter(t *testing.T) {
	window, beat := 500*time.Millisecond, 50*time.Millisecond
	shortLongOp(t, window, beat)
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	var atEntry, beforeBody, afterBodyWait, afterWrite int
	h := withLongOp(longOpOptions{Ceiling: 10 * time.Second}, func(w http.ResponseWriter, r *http.Request) {
		atEntry = rec.count()
		require.Positive(t, atEntry, "the write deadline is set before the handler runs")
		d, at := rec.last()
		require.InDelta(t, float64(window), float64(d.Sub(at)), float64(20*time.Millisecond), "the first deadline is the window ahead")
		time.Sleep(6 * beat)
		beforeBody = rec.count()
		body := longOpBody(w, r)
		time.Sleep(6 * beat)
		afterBodyWait = rec.count()
		_, err := io.WriteString(body, "bytes")
		require.NoError(t, err)
		afterWrite = rec.count()
		d, at = rec.last()
		require.InDelta(t, float64(window), float64(d.Sub(at)), float64(20*time.Millisecond), "a body write gets the window")
	})
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/packages/export/plan/p/file", nil))
	require.Equal(t, 1, atEntry, "the write deadline is set before the handler runs")
	require.GreaterOrEqual(t, beforeBody, 3, "the heartbeat renews the deadline while the operation runs")
	require.LessOrEqual(t, afterBodyWait-beforeBody, 1, "the body writer stops the heartbeat (one tick may race the stop)")
	require.Equal(t, afterBodyWait+1, afterWrite, "each body write sets the deadline once")
	require.Equal(t, "bytes", rec.Body.String())
	done := rec.count()
	time.Sleep(6 * beat)
	require.Equal(t, done, rec.count(), "no heartbeat after the handler returned")
}

// logCapture collects slog records for one test.
type logCapture struct {
	mu      sync.Mutex
	records []slog.Record
}

func (h *logCapture) Enabled(context.Context, slog.Level) bool { return true }
func (h *logCapture) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.records = append(h.records, r.Clone())
	return nil
}
func (h *logCapture) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *logCapture) WithGroup(string) slog.Handler      { return h }

func TestLongOpUnsupportedConnectionIs500(t *testing.T) {
	logs := &logCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(logs))
	t.Cleanup(func() { slog.SetDefault(prev) })
	called := false
	h := withLongOp(longOpOptions{Ceiling: time.Minute}, func(http.ResponseWriter, *http.Request) { called = true })
	rec := httptest.NewRecorder() // no SetWriteDeadline: http.ErrNotSupported
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/packages/export/plan/p/file", nil))
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.False(t, called, "the operation does not start without its deadline")
	logs.mu.Lock()
	defer logs.mu.Unlock()
	found := false
	for _, r := range logs.records {
		if r.Level == slog.LevelError && strings.Contains(r.Message, "deadline") {
			found = true
		}
	}
	require.True(t, found, "a log line says the deadline could not be set")
}

// slowBody sends n chunks of size bytes, pausing gap before each.
func slowBody(n, size int, gap time.Duration) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		for i := 0; i < n; i++ {
			time.Sleep(gap)
			if _, err := pw.Write([]byte(strings.Repeat("x", size))); err != nil {
				return
			}
		}
		_ = pw.Close()
	}()
	return pr
}

func TestLongOpRollingReadDeadline(t *testing.T) {
	shortLongOp(t, 300*time.Millisecond, 100*time.Millisecond)
	read := func(w http.ResponseWriter, r *http.Request) {
		n, err := io.Copy(io.Discard, r.Body)
		if err != nil {
			http.Error(w, "read failed", http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintf(w, "%d", n)
	}
	post := func(srv *httptest.Server, body io.Reader) (string, error) {
		resp, err := srv.Client().Post(srv.URL, "application/octet-stream", body)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			return string(b), errors.New(resp.Status)
		}
		return string(b), err
	}

	t.Run("control: the server read timeout bites a slow upload", func(t *testing.T) {
		srv := timeoutServer(t, 200*time.Millisecond, 5*time.Second, http.HandlerFunc(read))
		got, err := post(srv, slowBody(6, 100, 150*time.Millisecond))
		require.False(t, err == nil && got == "600", "without the rolling deadline the 200 ms read timeout must end the upload")
	})

	t.Run("a body that keeps moving is read whole", func(t *testing.T) {
		srv := timeoutServer(t, 200*time.Millisecond, 5*time.Second,
			withLongOp(longOpOptions{Ceiling: 10 * time.Second, RollingRead: true}, read))
		got, err := post(srv, slowBody(6, 100, 150*time.Millisecond))
		require.NoError(t, err)
		require.Equal(t, "600", got, "every read that moved bytes renews the read deadline")
	})

	t.Run("a body that stops moving fails after the window", func(t *testing.T) {
		srv := timeoutServer(t, 200*time.Millisecond, 5*time.Second,
			withLongOp(longOpOptions{Ceiling: 10 * time.Second, RollingRead: true}, read))
		_, err := post(srv, io.MultiReader(strings.NewReader("abc"), slowBody(1, 100, 900*time.Millisecond)))
		require.Error(t, err, "a stall longer than the window ends the upload")
	})
}

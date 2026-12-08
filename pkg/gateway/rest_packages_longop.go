// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// rest_packages_longop.go: long-operation deadlines for the package routes
// (epic #1094 large files, spec-large-files-jobs.md DLJ-9, LJ-37). Generic:
// it names no kind. Every long route is wrapped through withLongOpRoute,
// which reads its options from the longOpRoutes table.
//
// The gateway server's ReadTimeout and WriteTimeout are 30 seconds
// (pkg/channels/manager.go::SetupHTTPServer). An upload of a large bundle, a
// review of a large selection, an apply, and an export that builds the
// bundle before its first byte all take longer. Each phase gets its own
// deadline:
//
//   - processing: at handler entry the write deadline is set to now +
//     longOpWindow and a heartbeat renews it every longOpBeat while the
//     phase runs, up to the phase's ceiling;
//   - upload transfer (RollingRead): the read deadline is now + longOpWindow
//     after every read that moved bytes, so a stalled sender is cut off and
//     a moving one never is;
//   - download body (longOpBody): the heartbeat stops and every write gets
//     the window, never past the route ceiling, so a reader that stops
//     reading is cut off, and one that reads slowly ends at the ceiling.
//
// A connection whose deadlines cannot be set (http.ErrNotSupported) is
// answered 500 with a log line before the operation starts.

package gateway

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"
)

// The window and heartbeat of DLJ-9. Variables only so tests can shrink
// them; production never changes them.
var (
	longOpWindow = 60 * time.Second
	longOpBeat   = 15 * time.Second
)

// Phase ceilings (DLJ-9): past its ceiling an operation's context ends and
// the operation stops and cleans up as a failure.
const (
	longOpCeilingUpload = 2 * time.Hour    // upload check and extraction
	longOpCeilingApply  = 2 * time.Hour    // apply
	longOpCeilingExport = 2 * time.Hour    // export collect and pack, before the first byte
	longOpCeilingReview = 10 * time.Minute // review
)

// longOpOptions configures one long route.
type longOpOptions struct {
	// Ceiling bounds the whole operation (one of the longOpCeiling* values).
	Ceiling time.Duration
	// RollingRead puts the request body under the rolling read deadline
	// (the upload transfer).
	RollingRead bool
}

// longOpRoute names one long package route (LJ-37).
type longOpRoute int

const (
	longOpImportUpload longOpRoute = iota // POST /packages/import
	longOpApply                           // POST /packages/import/{id}/apply
	longOpUndo                            // POST /packages/import/{id}/undo
	longOpReview                          // POST /packages/export/plan
	longOpExport                          // POST /packages/export and GET /packages/export/plan/{id}/file
	longOpReplan                          // POST /packages/import/{id}/preview (the replan)
)

// longOpRoutes is the one table every long package route is wrapped from
// (CA rulings 135 and 144): the route's ceiling and whether its body is an
// upload under the rolling read deadline. Undo is as large as its apply.
// The replan plans the staged bundle and writes nothing, as the export
// review does, so it takes the review ceiling.
var longOpRoutes = map[longOpRoute]longOpOptions{
	longOpImportUpload: {Ceiling: longOpCeilingUpload, RollingRead: true},
	longOpApply:        {Ceiling: longOpCeilingApply},
	longOpUndo:         {Ceiling: longOpCeilingApply},
	longOpReview:       {Ceiling: longOpCeilingReview},
	longOpExport:       {Ceiling: longOpCeilingExport},
	longOpReplan:       {Ceiling: longOpCeilingReview},
}

// withLongOpRoute runs next as the long operation of route, as the table
// says.
func withLongOpRoute(route longOpRoute, next http.HandlerFunc) http.HandlerFunc {
	return withLongOp(longOpRoutes[route], next)
}

// longOpUnsupportedMsg answers a connection whose deadlines cannot be set.
const longOpUnsupportedMsg = "The server cannot keep this connection open long enough for this operation."

type longOpKey struct{}

// longOpState is the heartbeat of one request.
type longOpState struct {
	rc       *http.ResponseController
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
}

// stopHeartbeat stops the heartbeat and waits until it no longer touches the
// connection. Safe to call more than once.
func (s *longOpState) stopHeartbeat() {
	s.stopOnce.Do(func() { close(s.stop) })
	<-s.done
}

// heartbeat renews the write deadline every longOpBeat until stopped. A
// renewal that fails is logged once and ends the heartbeat: the deadline
// already set still holds, and the operation fails at it rather than
// running unbounded.
func (s *longOpState) heartbeat(path string) {
	defer close(s.done)
	t := time.NewTicker(longOpBeat)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			if err := s.rc.SetWriteDeadline(time.Now().Add(longOpWindow)); err != nil {
				slog.Warn("packages: long operation could not renew its write deadline",
					"path", path, "error", err)
				return
			}
		}
	}
}

// withLongOp runs next as a long operation under o (DLJ-9).
func withLongOp(o longOpOptions, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		path := redactRequestPath(r.URL.Path)
		rc := http.NewResponseController(w)
		if err := rc.SetWriteDeadline(time.Now().Add(longOpWindow)); err != nil {
			slog.Error("packages: long operation refused: the connection's write deadline cannot be set",
				"path", path, "error", err)
			jsonErr(w, http.StatusInternalServerError, longOpUnsupportedMsg)
			return
		}
		if o.RollingRead {
			if err := rc.SetReadDeadline(time.Now().Add(longOpWindow)); err != nil {
				slog.Error("packages: long operation refused: the connection's read deadline cannot be set",
					"path", path, "error", err)
				jsonErr(w, http.StatusInternalServerError, longOpUnsupportedMsg)
				return
			}
			r.Body = &longOpReader{r: r.Body, rc: rc}
		}
		ctx, cancel := context.WithTimeout(r.Context(), o.Ceiling)
		defer cancel()
		st := &longOpState{rc: rc, stop: make(chan struct{}), done: make(chan struct{})}
		go st.heartbeat(path)
		defer st.stopHeartbeat()
		next(w, r.WithContext(context.WithValue(ctx, longOpKey{}, st)))
	}
}

// longOpBody returns the writer for r's response body (DLJ-9 download
// body): it stops the heartbeat of r's long operation, and every write
// first sets the write deadline longOpWindow ahead, never past the end of
// r's context (the route ceiling), so a reader that keeps reading slowly
// is still cut off at the ceiling and the operation's slot is freed. Outside
// withLongOp it returns w.
func longOpBody(w http.ResponseWriter, r *http.Request) io.Writer {
	st, ok := r.Context().Value(longOpKey{}).(*longOpState)
	if !ok {
		return w
	}
	st.stopHeartbeat()
	return &longOpWriter{w: w, rc: st.rc, ctx: r.Context()}
}

// longOpWriter gives every write the window, bounded by ctx's deadline; a
// write after ctx ended fails with ctx's error.
type longOpWriter struct {
	w   io.Writer
	rc  *http.ResponseController
	ctx context.Context
}

func (lw *longOpWriter) Write(p []byte) (int, error) {
	if err := lw.ctx.Err(); err != nil {
		return 0, err
	}
	deadline := time.Now().Add(longOpWindow)
	if end, ok := lw.ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	if err := lw.rc.SetWriteDeadline(deadline); err != nil {
		return 0, err
	}
	return lw.w.Write(p)
}

// longOpReader renews the read deadline after every read that moved bytes.
type longOpReader struct {
	r  io.ReadCloser
	rc *http.ResponseController
}

func (lr *longOpReader) Read(p []byte) (int, error) {
	n, err := lr.r.Read(p)
	if n > 0 {
		if derr := lr.rc.SetReadDeadline(time.Now().Add(longOpWindow)); derr != nil && err == nil {
			err = derr
		}
	}
	return n, err
}

func (lr *longOpReader) Close() error { return lr.r.Close() }

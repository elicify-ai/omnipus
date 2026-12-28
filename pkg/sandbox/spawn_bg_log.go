// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// backgroundLogName is the file a background child's output goes to, in the
// folder the child runs in.
const backgroundLogName = ".dev-server.log"

// errChildLogNotOrdinary: what stands at the log's name is not an ordinary
// file with a single name.
var errChildLogNotOrdinary = errors.New("not an ordinary file with a single name")

// childLogBase says where the walk to the log's folder dir starts: at root
// (with its own links resolved) when dir lies in it, with dir's path below it;
// otherwise at dir itself.
func childLogBase(root, dir string) (base, rel string) {
	if root != "" {
		if realRoot, err := filepath.EvalSymlinks(root); err == nil {
			if below, relErr := filepath.Rel(realRoot, dir); relErr == nil && filepath.IsLocal(below) {
				return realRoot, below
			}
		}
	}
	return dir, "."
}

// BackgroundLog is the open log file of a background child: the handle
// SpawnBackgroundChildWithLog opened once before the start (openChildLog) and
// gave to the child as its output, and the file's size at that moment. What
// the child wrote is read back through this same handle, never through the
// log's path, so what stands at the path later does not matter. A nil
// *BackgroundLog is valid: there is no log, the child's output is discarded.
type BackgroundLog struct {
	f    *os.File
	from int64
}

// newBackgroundLog takes over f, the handle openChildLog returned.
func newBackgroundLog(f *os.File) (*BackgroundLog, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return &BackgroundLog{f: f, from: info.Size()}, nil
}

// Tail returns the end of what was written to the log since the child was
// started, at most limit bytes. It reads an ordinary file at a known position,
// so it does not wait for a writer. ok is false when there is no log to read
// back (it could not be opened as an ordinary file), or the read failed.
func (l *BackgroundLog) Tail(limit int64) (out []byte, ok bool) {
	if l == nil || l.f == nil {
		return nil, false
	}
	info, err := l.f.Stat()
	if err != nil {
		return nil, false
	}
	if limit <= 0 || info.Size() <= l.from {
		return nil, true
	}
	start := l.from
	if info.Size()-start > limit {
		start = info.Size() - limit
	}
	buf := make([]byte, info.Size()-start)
	n, err := l.f.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false
	}
	return buf[:n], true
}

// Close releases the handle. Safe on nil and more than once. The child keeps
// its own copy of the handle, so its output is not affected.
func (l *BackgroundLog) Close() {
	if l == nil || l.f == nil {
		return
	}
	_ = l.f.Close() // the child's copy carries the output; nothing is lost here
	l.f = nil
}

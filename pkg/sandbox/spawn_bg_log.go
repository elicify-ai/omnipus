// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
)

// backgroundLogName is the file a background child's output goes to, in the
// folder the child runs in.
const backgroundLogName = ".dev-server.log"

// errChildLogNotOrdinary: what stands at the log's name is not an ordinary
// file with a single name.
var errChildLogNotOrdinary = errors.New("not an ordinary file with a single name")

// errChildLogNoRoot: no root was named for the log's folder, or the folder
// does not lie in the root that was named.
var errChildLogNoRoot = errors.New("the folder lies in no named root")

// childLogBase says where the walk to the log's folder dir starts: at root as
// it was named, with dir's path below root's resolved place. root is the
// allowed folder that contains dir; it can be dir itself, and it can be the
// name of a folder the caller holds open (its entry under /proc/self/fd), which
// is then opened as that folder. There is no base when root is empty or dir
// does not lie in it: the log is then not opened.
func childLogBase(root, dir string) (base, rel string, err error) {
	if root == "" {
		return "", "", errChildLogNoRoot
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", "", err
	}
	below, err := filepath.Rel(realRoot, dir)
	if err != nil || !filepath.IsLocal(below) {
		return "", "", errChildLogNoRoot
	}
	return root, below, nil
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
	// The child's copy carries the output, so nothing is lost here; a handle
	// that stays open is worth a line for whoever looks after the install.
	if err := l.f.Close(); err != nil {
		slog.Debug("spawn_bg: closing the dev-server log handle failed", "error", err)
	}
	l.f = nil
}

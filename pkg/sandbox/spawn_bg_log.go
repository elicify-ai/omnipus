// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

import (
	"errors"
	"io"
	"os"
)

// BackgroundLog reads back what a background child wrote to its log file. It
// holds a reading handle on the file SpawnBackgroundChildWithLog opened for
// the child, taken from that open handle before the child started, and the
// file's size at that moment. It never opens the log by its path, so what
// stands at the path later does not matter. A nil *BackgroundLog is valid: it
// has nothing to read back.
type BackgroundLog struct {
	f    *os.File
	from int64
}

// Tail returns the end of what was written to the log since the child was
// started, at most limit bytes. It reads an ordinary file at a known position,
// so it does not wait for a writer. ok is false when the log can't be read
// back: there is no handle (the log is not an ordinary file with a single
// name, or this platform can't get a reading handle from the open one), or the
// read failed.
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

// Close releases the handle. Safe on nil and more than once.
func (l *BackgroundLog) Close() {
	if l == nil || l.f == nil {
		return
	}
	_ = l.f.Close() // a reading handle: nothing is lost when closing fails
	l.f = nil
}

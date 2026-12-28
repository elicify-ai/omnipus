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
	"sync"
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

// backgroundLogKeep is how much of a start's own output file is kept in the
// folder's log when the start is over: its end, at most this many bytes.
const backgroundLogKeep = 1 << 20

// BackgroundLog is the open output of one background child, for the caller
// that reads it back: the file the child writes to, opened before the start
// and handed to the child as its output. What the child wrote is read back
// through this same handle, never through a path, so what stands at the log's
// path later does not matter, and it holds only this child's words.
//
// Which file that is, startChildLog decides: the folder's log (from is then
// its size at the start), or a file of this start's own without a name (folder
// is then the folder's log, which gets the end of the own file at Close). A
// nil *BackgroundLog is valid: there is no log, the child's output is
// discarded.
type BackgroundLog struct {
	f    *os.File // what is read back; nil when the output can't be told apart
	from int64

	folder  *os.File // the folder's log, when the child does not write to it alone
	release func()   // ends this start's claim on the folder's log
}

// childLogsInUse lists the folder logs that a running child writes to whose
// caller reads its output back. Such a child has the log to itself: a start
// that finds its folder's log listed here writes to a file of its own, so two
// starts in one folder never read each other's output.
var childLogsInUse struct {
	mu    sync.Mutex
	files []os.FileInfo
}

// claimChildLog lists the opened log file info belongs to in childLogsInUse.
// ok is false when a running child already has it; release ends the claim.
func claimChildLog(info os.FileInfo) (release func(), ok bool) {
	u := &childLogsInUse
	u.mu.Lock()
	defer u.mu.Unlock()
	for _, other := range u.files {
		if os.SameFile(other, info) {
			return nil, false
		}
	}
	u.files = append(u.files, info)
	return func() {
		u.mu.Lock()
		defer u.mu.Unlock()
		for i, other := range u.files {
			if other == info {
				u.files = append(u.files[:i], u.files[i+1:]...)
				return
			}
		}
	}, true
}

// startChildLog decides where a child writes whose caller reads the output
// back. f is the folder's log as openChildLog returned it; root and dir are
// what it was opened with. It returns the child's BackgroundLog and the file
// the child gets as its output.
//
//   - No other running child has the folder's log: the child writes to it and
//     keeps it to itself until the BackgroundLog is closed.
//   - Another one has it: the child writes to a file of its own that has no
//     name in any folder (openChildOutput). It disappears by itself when the
//     child has ended and the BackgroundLog is closed; Close first copies its
//     end to the folder's log, so nothing is left behind and nothing piles up.
//   - No own file can be made: the child writes to the folder's log, and its
//     output is not read back, because it could not be told apart.
func startChildLog(f *os.File, root, dir string) (*BackgroundLog, io.Writer) {
	info, err := f.Stat()
	if err != nil {
		slog.Warn("spawn_bg: dev-server log file could not be read — output will be discarded",
			"path", filepath.Join(dir, backgroundLogName), "error", err)
		// Nothing was written through it.
		if closeErr := f.Close(); closeErr != nil {
			_ = closeErr
		}
		return nil, nil
	}
	if release, ok := claimChildLog(info); ok {
		return &BackgroundLog{f: f, from: info.Size(), release: release}, f
	}
	own, err := openChildOutput(root, dir)
	if err != nil {
		slog.Warn("spawn_bg: another dev server writes to this folder's log and no separate output file could be made — "+
			"this start's output is not read back",
			"path", filepath.Join(dir, backgroundLogName), "error", err)
		return &BackgroundLog{folder: f}, f
	}
	return &BackgroundLog{f: own, folder: f}, own
}

// Tail returns the end of what the child wrote, at most limit bytes. It reads
// an ordinary file at a known position, so it does not wait for a writer. ok
// is false when there is nothing to read back from (no log could be opened as
// an ordinary file, or the output can't be told apart), or the read failed.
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

// Close releases the handles; call it when the child has ended. Safe on nil
// and more than once. When the child wrote to a file of its own, the end of
// that file is first copied to the folder's log (at most backgroundLogKeep
// bytes). The child keeps its own copy of its output handle, so its output is
// not affected.
func (l *BackgroundLog) Close() {
	if l == nil {
		return
	}
	if l.f != nil && l.folder != nil {
		if err := l.keepOwnOutput(); err != nil {
			// Nobody is left to hand this to: the start's result has its own
			// copy of the output's end, only the folder's log misses it.
			slog.Warn("spawn_bg: a dev server's output could not be copied to the folder's log", "error", err)
		}
	}
	for _, f := range []*os.File{l.f, l.folder} {
		if f == nil {
			continue
		}
		// The child's copy carries the output, so nothing is lost here; a
		// handle that stays open is worth a line for whoever looks after
		// the install.
		if err := f.Close(); err != nil {
			slog.Debug("spawn_bg: closing a dev-server log handle failed", "error", err)
		}
	}
	l.f, l.folder = nil, nil
	if l.release != nil {
		l.release()
		l.release = nil
	}
}

// keepOwnOutput appends the end of the start's own output file to the
// folder's log.
func (l *BackgroundLog) keepOwnOutput() error {
	info, err := l.f.Stat()
	if err != nil {
		return err
	}
	start := max(info.Size()-backgroundLogKeep, 0)
	buf := make([]byte, info.Size()-start)
	n, err := l.f.ReadAt(buf, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if start > 0 {
		buf = append([]byte("[earlier output of this dev server is not kept]\n"), buf[:n]...)
		n = len(buf)
	}
	_, err = l.folder.Write(buf[:n])
	return err
}

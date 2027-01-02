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
	"slices"
	"sync"
)

// backgroundLogName is the file a background child's output goes to, in the
// folder the child runs in.
const backgroundLogName = ".dev-server.log"

// errChildLogNotOrdinary means the log name was observed to be a directory,
// link, or other non-regular file, not just unavailable for an unknown reason.
var errChildLogNotOrdinary = errors.New("not an ordinary file")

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

// backgroundLogKeep is how much output of starts that had a file of their own
// is kept for the folder's log: the end, at most this many bytes.
const backgroundLogKeep = 1 << 20

// BackgroundLogIssue describes why a start discarded its output, separately
// from the reader. A zero value carries no specific reason.
type BackgroundLogIssue uint8

const (
	backgroundLogIssueUnspecified BackgroundLogIssue = iota
	// BackgroundLogNotOrdinary means the log name was not an ordinary file.
	BackgroundLogNotOrdinary
	// BackgroundLogFolderInUse means another start owns the folder's log
	// and no separate output file could be made.
	BackgroundLogFolderInUse
)

// BackgroundLog is the open output of one background child, for the caller
// that reads it back: the file the child writes to, opened before the start
// and handed to the child as its output. What the child wrote is read back
// through this same handle, never through a path, so what stands at the log's
// path later does not matter, and it holds only this child's words.
//
// Which file that is, startChildLog decides: the folder's log (claim is then
// set, and from is the log's size at the claim), or a file of this start's own
// without a name (folder is then the folder's log, which gets the end of the
// own file later). A nil *BackgroundLog means the child's output is discarded.
// A non-nil reader has a file from creation until Close releases it.
type BackgroundLog struct {
	f    *os.File // what is read back
	from int64

	claim  *childLogClaim // this start's claim on the folder's log
	folder *os.File       // the folder's log, when another start has it
}

// childLogClaim is one start's claim on its folder's log: until it ends, only
// this start's child writes there. later is the output of other starts in the
// folder that ended meanwhile. It goes to the log when the claim ends, so it
// never comes between the words the claim's owner reads back.
type childLogClaim struct {
	info  os.FileInfo
	later keptOutput
}

// childLogClaims lists the claims on folder logs. mu also covers every write
// this process makes to a folder's log itself, so such a write never lands
// between another start's claim and the size it reads from.
var childLogClaims struct {
	mu   sync.Mutex
	list []*childLogClaim
}

// childLogClaimOf returns the claim on the log f, or nil when there is none.
// The caller holds childLogClaims.mu.
func childLogClaimOf(f *os.File) (*childLogClaim, os.FileInfo, error) {
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	for _, c := range childLogClaims.list {
		if os.SameFile(c.info, info) {
			return c, info, nil
		}
	}
	return nil, info, nil
}

// claimChildLog claims the opened folder log f. from is its size at the claim:
// what the child writes comes after it. claim is nil when another start has it.
func claimChildLog(f *os.File) (claim *childLogClaim, from int64, err error) {
	childLogClaims.mu.Lock()
	defer childLogClaims.mu.Unlock()
	other, info, err := childLogClaimOf(f)
	if err != nil || other != nil {
		return nil, 0, err
	}
	claim = &childLogClaim{info: info}
	childLogClaims.list = append(childLogClaims.list, claim)
	return claim, info.Size(), nil
}

// end gives the claim back and writes the output that waited for it to the
// log f.
func (c *childLogClaim) end(f *os.File) error {
	childLogClaims.mu.Lock()
	defer childLogClaims.mu.Unlock()
	childLogClaims.list = slices.DeleteFunc(childLogClaims.list, func(o *childLogClaim) bool { return o == c })
	return c.later.writeTo(f)
}

// keepInFolderLog puts out into the folder log f: at once when no start has a
// claim on it, otherwise when that claim ends.
func keepInFolderLog(f *os.File, out keptOutput) error {
	childLogClaims.mu.Lock()
	defer childLogClaims.mu.Unlock()
	claim, _, err := childLogClaimOf(f)
	if err != nil {
		return err
	}
	if claim != nil {
		claim.later.add(out)
		return nil
	}
	return out.writeTo(f)
}

// keptOutput is the end of some output, at most backgroundLogKeep bytes.
type keptOutput struct {
	end []byte
	cut bool // something before end is not kept
}

func (k *keptOutput) add(o keptOutput) {
	k.end = append(k.end, o.end...)
	k.cut = k.cut || o.cut
	if over := len(k.end) - backgroundLogKeep; over > 0 {
		k.end = slices.Clone(k.end[over:])
		k.cut = true
	}
}

func (k *keptOutput) writeTo(f *os.File) error {
	if k.cut {
		if _, err := f.WriteString("[earlier output of a dev server is not kept]\n"); err != nil {
			return err
		}
	}
	_, err := f.Write(k.end)
	return err
}

// startChildLog decides where a child writes whose caller reads the output
// back. f is the folder's log as openChildLog returned it; root and dir are
// what it was opened with. It returns the child's open BackgroundLog, or nil
// and the reason (if known) when the output is discarded.
//
//   - No other running child has the folder's log: the child writes to it and
//     keeps it to itself until the BackgroundLog is closed.
//   - Another one has it: the child writes to a file of its own that has no
//     name in any folder (openChildOutput). It disappears by itself when the
//     child has ended and the BackgroundLog is closed; its end goes to the
//     folder's log as soon as no start has a claim on that, so nothing is left
//     behind and nothing piles up.
//   - No own file can be made: the output is discarded. In the folder's log it
//     would come between the other child's words.
func startChildLog(f *os.File, root, dir string) (*BackgroundLog, BackgroundLogIssue) {
	claim, from, err := claimChildLog(f)
	if err != nil {
		slog.Warn("spawn_bg: dev-server log file could not be read — output will be discarded",
			"path", filepath.Join(dir, backgroundLogName), "error", err)
		closeUnusedLog(f)
		return nil, backgroundLogIssueUnspecified
	}
	if claim != nil {
		return &BackgroundLog{f: f, from: from, claim: claim}, backgroundLogIssueUnspecified
	}
	own, err := openChildOutput(root, dir)
	if err != nil {
		slog.Warn("spawn_bg: another dev server writes to this folder's log and no separate output file could be made — "+
			"output will be discarded",
			"path", filepath.Join(dir, backgroundLogName), "error", err)
		closeUnusedLog(f)
		return nil, BackgroundLogFolderInUse
	}
	return &BackgroundLog{f: own, folder: f}, backgroundLogIssueUnspecified
}

// closeUnusedLog closes a log nothing was written through.
func closeUnusedLog(f *os.File) {
	if err := f.Close(); err != nil {
		_ = err // no data is lost, and the caller has its own result
	}
}

// Tail returns the end of what the child wrote, at most limit bytes. It reads
// an ordinary file at a known position, so it does not wait for a writer. ok
// is false when there is nothing to read back from (no log could be opened as
// an ordinary file, or the output is not kept), or the read failed.
func (l *BackgroundLog) Tail(limit int64) (out []byte, ok bool) {
	if l == nil || l.f == nil {
		return nil, false
	}
	if limit <= 0 {
		return nil, true
	}
	out, _, err := readEnd(l.f, l.from, limit)
	return out, err == nil
}

// readEnd reads the end of f after from, at most limit bytes. cut says that
// there was more.
func readEnd(f *os.File, from, limit int64) (out []byte, cut bool, err error) {
	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	size := info.Size() - from
	if size <= 0 {
		return nil, false, nil
	}
	buf := make([]byte, min(size, limit))
	n, err := f.ReadAt(buf, info.Size()-int64(len(buf)))
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, false, err
	}
	return buf[:n], size > limit, nil
}

// Close releases the handles; call it when the child has ended. Safe on nil
// and more than once. The end of a start's own file (at most backgroundLogKeep
// bytes) goes to the folder's log, at once or when the start that has a claim
// on the log is closed. The child keeps its own copy of its output handle, so
// its output is not affected.
func (l *BackgroundLog) Close() {
	if l == nil || l.f == nil {
		return
	}
	var err error
	switch {
	case l.claim != nil:
		err = l.claim.end(l.f)
	case l.folder != nil:
		var out keptOutput
		if out.end, out.cut, err = readEnd(l.f, 0, backgroundLogKeep); err == nil {
			err = keepInFolderLog(l.folder, out)
		}
	}
	if err != nil {
		// Nobody is left to hand this to: the start's result has its own
		// copy of the output's end, only the folder's log misses it.
		slog.Warn("spawn_bg: a dev server's output could not be copied to the folder's log", "error", err)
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
	l.f, l.folder, l.claim = nil, nil, nil
}

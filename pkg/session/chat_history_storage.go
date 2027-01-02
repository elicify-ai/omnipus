package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const historyFormatMarker = "omnipus-chat-history-index/1\n"

type historyAnchor struct { // not-wire-format: private durable coverage proof.
	Stream string        `json:"stream"`
	Record historyRecord `json:"record"`
	Offset int64         `json:"offset,omitempty"`
	Length int64         `json:"length,omitempty"`
	Digest string        `json:"digest,omitempty"`
}
type historyCheckpoint struct { // not-wire-format: private derived root, not SPA persistence.
	FormatVersion       int              `json:"format_version"`
	SessionID           string           `json:"session_id"`
	Generation          string           `json:"generation"`
	RetentionGeneration string           `json:"retention_generation"`
	File                string           `json:"file"`
	Root                int64            `json:"root"`
	MutationEnd         int64            `json:"mutation_end"`
	Rank                uint64           `json:"rank"`
	ArchiveEnds         map[string]int64 `json:"archive_ends"`
	DispositionEnd      int64            `json:"disposition_end"`
	CurrentKey          string           `json:"current_key"`
	Anchor              *historyAnchor   `json:"anchor,omitempty"`
	Facts               []string         `json:"facts,omitempty"`
}
type historyRecord struct { // not-wire-format: location and references only, never content.
	Position HistoryPosition `json:"position"`
	Rank     uint64          `json:"rank"`
	Address  ArchiveAddress  `json:"address"`
	Length   int64           `json:"length"`
	Digest   string          `json:"digest"`
	Eligible bool            `json:"eligible,omitempty"`
	Clear    bool            `json:"clear,omitempty"`
	Role     string          `json:"role,omitempty"`
	Turn     string          `json:"turn,omitempty"`
	Calls    []string        `json:"calls,omitempty"`
	Targets  []uint64        `json:"targets,omitempty"`
	Span     string          `json:"span,omitempty"`
	SpanKind string          `json:"span_kind,omitempty"`
}
type historyDispositionRef struct { // not-wire-format: bounded sidecar reference.
	Offset int64  `json:"offset"`
	Length int64  `json:"length"`
	Digest string `json:"digest"`
}
type historyDuplicateRef struct { // not-wire-format: canonical duplicate lookup.
	Rank  uint64 `json:"rank"`
	Count int    `json:"count"`
}
type historySpanRef struct { // not-wire-format: actual persisted span fact references.
	// Preserve the v1 codec's original field names explicitly.
	Start   uint64 `json:"Start"`
	State   uint64 `json:"State"`
	Message uint64 `json:"Message"`
	End     uint64 `json:"End"`
	HasRun  *bool  `json:"HasRun"`
}

// Release wakes the publisher after the owner is available. A worker that
// skips a busy owner leaves the work queued and never polls the lock.
type chatHistoryOwnerLock struct {
	sync.Mutex
	wake func()
}

func (m *chatHistoryOwnerLock) Unlock() {
	m.Mutex.Unlock()
	if m.wake != nil {
		m.wake()
	}
}

type chatHistoryOwner struct {
	mu           chatHistoryOwnerLock
	failure      error
	coldOverflow atomic.Bool // a later live append does not make a known cold gap live
	refsMu       sync.Mutex
	refs         map[string]int
	retired      map[string]bool
	// loggedReason/loggedCause are the reason and the cause of the failure
	// already logged for this owner, so one failure episode logs once.
	loggedReason, loggedCause string
	// heal is the demand self-heal attempt state (chat_history_heal.go).
	heal chatHistoryHealState
}

// logFailure logs the owner's derived-index failure once per failure episode:
// the session id, the public reason and the cause. It never logs record
// content and never changes what the owner holds.
func (o *chatHistoryOwner) logFailure(sessionID string) {
	failure := o.failure
	if failure == nil {
		// The owner is healthy again: the next failure episode logs again.
		o.loggedReason, o.loggedCause = "", ""
		return
	}
	reason := historyFailureReason(failure)
	cause := historyFailureCause(failure)
	if reason == o.loggedReason && cause == o.loggedCause {
		return
	}
	o.loggedReason, o.loggedCause = reason, cause
	slog.Warn("chat history: derived index unavailable", "session_id", sessionID, "reason", reason, "cause", cause)
}

func (us *UnifiedStore) historyOwner(id string) *chatHistoryOwner {
	us.historyMu.Lock()
	defer us.historyMu.Unlock()
	if us.historyOwners == nil {
		us.historyOwners = map[string]*chatHistoryOwner{}
	}
	o := us.historyOwners[id]
	if o == nil {
		o = &chatHistoryOwner{mu: chatHistoryOwnerLock{wake: us.saver.signal}, refs: map[string]int{}, retired: map[string]bool{}}
		us.historyOwners[id] = o
	}
	return o
}
func historyRankKey(prefix string, rank uint64) string { return fmt.Sprintf("%s%020d", prefix, rank) }
func historyIDKey(prefix, id string) string            { return prefix + historyDigest([]byte(id)) }
func historyAddressKey(a ArchiveAddress) string {
	return historyIDKey("a/", a.PartitionKey+"\x00"+strconv.FormatInt(a.ByteOffset, 10)+"\x00"+a.EntryID)
}
func historyIndexPath(dir string) string    { return filepath.Join(dir, ChatHistoryIndexDirectory) }
func historyNewGeneration() (string, error) { return newArchivePayloadID() }
func historyLoadCheckpoint(ctx context.Context, dir, sid string) (historyCheckpoint, error) {
	var cp historyCheckpoint
	marker, err := os.ReadFile(filepath.Join(historyIndexPath(dir), "FORMAT"))
	historyIndexBytes(ctx, int64(len(marker)))
	if err != nil {
		reason := "storage_error"
		if errors.Is(err, os.ErrNotExist) {
			reason = "index_missing"
		}
		return cp, historyUnavailable(reason, err)
	}
	if string(marker) != historyFormatMarker {
		return cp, historyUnavailable("index_inconsistent", errors.New("incompatible index marker"))
	}
	b, err := os.ReadFile(filepath.Join(historyIndexPath(dir), "checkpoint.json"))
	historyIndexBytes(ctx, int64(len(b)))
	if err != nil {
		reason := "storage_error"
		if errors.Is(err, os.ErrNotExist) {
			reason = "index_missing"
		}
		return cp, historyUnavailable(reason, err)
	}
	// Root is mandatory. Missing/null must not inherit the valid empty-tree
	// sentinel zero when decoding this private checkpoint.
	cp.Root = -1
	if err = json.Unmarshal(b, &cp); err != nil {
		return cp, historyUnavailable("index_inconsistent", err)
	}
	if cp.FormatVersion != 1 || cp.SessionID != sid || cp.Generation == "" || cp.RetentionGeneration == "" || cp.ArchiveEnds == nil || cp.Root < 0 || cp.Root == 0 && cp.Rank != 0 || cp.MutationEnd < 0 || cp.File == "" || filepath.Base(cp.File) != cp.File || cp.File == "." || cp.File == ".." {
		return cp, historyUnavailable("index_inconsistent", errors.New("invalid checkpoint"))
	}
	return cp, nil
}
func historyOpenTree(ctx context.Context, dir string, cp historyCheckpoint, write bool) (*chatHistoryIndexTree, error) {
	flags := os.O_RDONLY
	if write {
		flags = os.O_RDWR
	}
	f, err := os.OpenFile(filepath.Join(historyIndexPath(dir), "generations", cp.File), flags, 0o600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	if info.Size() < cp.MutationEnd {
		f.Close()
		return nil, errors.New("history published index truncated")
	}
	t := &chatHistoryIndexTree{ctx: ctx, file: f, end: cp.MutationEnd, root: cp.Root, sid: cp.SessionID, readOnly: !write}
	if cp.Root != 0 {
		if _, err = t.node(cp.Root); err != nil {
			f.Close()
			return nil, err
		}
	}
	return t, nil
}
func historyCreateTree(ctx context.Context, dir, sid string) (*chatHistoryIndexTree, historyCheckpoint, error) {
	var cp historyCheckpoint
	gen, err := historyNewGeneration()
	if err != nil {
		return nil, cp, err
	}
	root := historyIndexPath(dir)
	for _, name := range []string{"generations", "staging"} {
		if err = os.MkdirAll(filepath.Join(root, name), 0o700); err != nil {
			return nil, cp, err
		}
	}
	path := filepath.Join(root, "generations", gen+".chi")
	if err = historyPageWrite(ctx, path, nil); err != nil {
		return nil, cp, err
	}
	if err = historyPageSyncDirectory(ctx, root); err != nil {
		return nil, cp, err
	}
	if err = historyPageSyncDirectory(ctx, dir); err != nil {
		return nil, cp, err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return nil, cp, err
	}
	cp = historyCheckpoint{FormatVersion: 1, SessionID: sid, Generation: gen, RetentionGeneration: gen, File: gen + ".chi", ArchiveEnds: map[string]int64{}}
	return &chatHistoryIndexTree{ctx: ctx, file: f, sid: sid}, cp, nil
}
func historyCheckpointBytes(cp historyCheckpoint) ([]byte, error) { return json.Marshal(cp) }
func historyPersistCheckpoint(ctx context.Context, dir string, cp historyCheckpoint) error {
	b, err := historyCheckpointBytes(cp)
	if err != nil {
		return err
	}
	path := filepath.Join(historyIndexPath(dir), "checkpoint.json")
	if runtime := runtimePageSave(ctx); runtime != nil {
		if runtime.saver.hook.Load() != nil {
			return historyPageWrite(ctx, path, b)
		}
		return runtime.checkConfirmation(runtime.hooks.checkpoint(path, b, 0o600))
	}
	return chatHistoryWriteCheckpoint(path, b, 0o600)
}

// One checksummed transaction footer freezes all candidate roots and covered
// ends. A complete unpublished transaction is reused, never applied twice.
func historyPublish(dir string, t *chatHistoryIndexTree, cp *historyCheckpoint, operation string, items int) error {
	gen, err := historyNewGeneration()
	if err != nil {
		return err
	}
	cp.Generation = gen
	cp.Root = t.root
	e := chatHistoryPublicationEvent{SessionID: cp.SessionID, Operation: operation, Item: items, IndexGeneration: gen}
	if err = t.flushNodes(); err != nil {
		return err
	}
	// The footer's end is its own final encoded end; JSON decimal width can grow.
	cp.MutationEnd = t.end
	var b []byte
	for i := 0; i < 8; i++ {
		b, err = historyEncodeFrame(historyFrame{Commit: cp})
		if err != nil {
			return err
		}
		end := t.end + int64(len(b))
		if end == cp.MutationEnd {
			break
		}
		cp.MutationEnd = end
	}
	b, err = historyEncodeFrame(historyFrame{Commit: cp})
	if err != nil {
		return err
	}
	if cp.MutationEnd != t.end+int64(len(b)) {
		return errors.New("unstable history transaction footer")
	}
	if n, writeErr := t.file.WriteAt(b, t.end); writeErr != nil {
		return writeErr
	} else if n != len(b) {
		return io.ErrShortWrite
	}
	e.Point = "mutation_written"
	if err = historyPagePublication(t.ctx, e); err != nil {
		return err
	}
	if err = historyPageSync(t.ctx, t.file); err != nil {
		return err
	}
	e.Point = "mutation_synced"
	if err = historyPagePublication(t.ctx, e); err != nil {
		return err
	}
	return historyPublishRoot(dir, t, *cp, e)
}
func historyPublishRoot(dir string, t *chatHistoryIndexTree, cp historyCheckpoint, e chatHistoryPublicationEvent) error {
	runtime := runtimePageSave(t.ctx)
	rebuild := e.Operation == "repair" && runtime != nil
	if rebuild {
		runtime.yieldRebuildConfirmation()
	}
	for _, point := range []string{"lookups_staged", "generation_verified", "before_checkpoint_publish"} {
		e.Point = point
		if err := historyPagePublication(t.ctx, e); err != nil {
			return err
		}
	}
	if cp.Root != 0 {
		if _, err := t.node(cp.Root); err != nil {
			return err
		}
	}
	if rebuild {
		if err := reserveRebuildPublication(t.ctx); err != nil {
			return err
		}
	}
	if err := historyPersistCheckpoint(t.ctx, dir, cp); err != nil {
		return err
	}
	for _, point := range []string{"checkpoint_published", "root_installed"} {
		e.Point = point
		if err := historyPagePublication(t.ctx, e); err != nil {
			return err
		}
	}
	return nil
}
func historyDecodeArchive(b []byte) (ArchiveRecord, error) {
	var r ArchiveRecord
	if len(b) == 0 || b[len(b)-1] != '\n' {
		return r, historyBuildFailure("corrupt_archive", errors.New("unframed canonical history record"))
	}
	if err := json.Unmarshal(b[:len(b)-1], &r); err != nil {
		return r, historyBuildFailure("corrupt_archive", err)
	}
	return r, historyValidateArchive(r)
}

// historyValidateArchive is the read-side shape check shared by the full and
// the streamed display read.
func historyValidateArchive(r ArchiveRecord) error {
	if r.ViewMembership != ViewMembershipChat && r.ViewMembership != ViewMembershipModel && r.ViewMembership != ViewMembershipBoth {
		return historyBuildFailure("unconverted", errors.New("unsupported archive membership"))
	}
	if err := r.validateToolCallEffect(); err != nil {
		return historyBuildFailure("invalid_reference", err)
	}
	return nil
}
func historyRetained(cp historyCheckpoint) []string {
	out := make([]string, 0, len(cp.ArchiveEnds))
	for k := range cp.ArchiveEnds {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (o *chatHistoryOwner) retain(path string) func() error {
	o.refsMu.Lock()
	o.refs[path]++
	o.refsMu.Unlock()
	released := false
	var releaseErr error
	return func() error {
		o.refsMu.Lock()
		defer o.refsMu.Unlock()
		if released {
			return releaseErr
		}
		released = true
		o.refs[path]--
		if o.refs[path] == 0 {
			delete(o.refs, path)
			releaseErr = o.removeRetiredLocked(path)
		}
		return releaseErr
	}
}

// removeRetiredLocked keeps failed cleanup pending. The caller holds refsMu;
// neither this path nor a reader release waits for owner.mu/session shards.
// A Windows sharing violation (another process, such as a virus scanner,
// holds the file) is not a failure: the file stays pending and the next
// reconcile or reader release retries it (package rule: genuine Windows
// sharing-busy is not proof of anything).
func (o *chatHistoryOwner) removeRetiredLocked(path string) error {
	if !o.retired[path] || o.refs[path] > 0 {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		if isArchiveSharingBusy(err) {
			return nil
		}
		return err
	}
	delete(o.retired, path)
	return nil
}

// retryRetired retries only the already remembered pending removals (no
// directory discovery, no checkpoint). It is bounded local file I/O, so a
// cancelled read still runs it: a real cleanup failure must outrank the
// cancellation (spec "Combined read/retirement failure precedence", B69).
func (o *chatHistoryOwner) retryRetired() error {
	o.refsMu.Lock()
	defer o.refsMu.Unlock()
	var retirementErr error
	for path := range o.retired {
		if err := o.removeRetiredLocked(path); err != nil {
			retirementErr = errors.Join(retirementErr, err)
		}
	}
	return retirementErr
}

// historyRetirementError marks a failure to remove old index generation
// files: cleanup after a published checkpoint, not a failed publication.
// Error and Unwrap expose the OS error unchanged.
type historyRetirementError struct{ err error }

func (e *historyRetirementError) Error() string { return e.err.Error() }
func (e *historyRetirementError) Unwrap() error { return e.err }

func (o *chatHistoryOwner) retire(dir, keep string) error {
	if err := o.retireFiles(dir, keep); err != nil {
		return &historyRetirementError{err: err}
	}
	return nil
}

func (o *chatHistoryOwner) retireFiles(dir, keep string) error {
	o.refsMu.Lock()
	defer o.refsMu.Unlock()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	// Discover obsolete files after restart as well as remembered failures.
	// Never retire the current published generation.
	delete(o.retired, filepath.Join(dir, keep))
	for _, e := range entries {
		if e.Name() != keep && !e.IsDir() {
			o.retired[filepath.Join(dir, e.Name())] = true
		}
	}
	var retirementErr error
	for path := range o.retired {
		if err := o.removeRetiredLocked(path); err != nil {
			retirementErr = errors.Join(retirementErr, err)
		}
	}
	return retirementErr
}

// validateIndexTail never trims framed damage or any canonical bytes. Only the
// incomplete unpublished final transaction can be redone from the known root.
// With discard false it only checks for damage and never truncates: the
// discard itself runs only after the canonical 64-fact bound was enforced.
func historyValidateIndexTail(t *chatHistoryIndexTree, cp historyCheckpoint, discard bool) (historyCheckpoint, bool, error) {
	info, err := t.file.Stat()
	if err != nil {
		return historyCheckpoint{}, false, err
	}
	off := cp.MutationEnd
	var saved historyCheckpoint
	found := false
	for off < info.Size() {
		frame, next, readErr := t.readFrame(off, info.Size())
		if errors.Is(readErr, io.ErrUnexpectedEOF) {
			// An incomplete tail is discarded only when proveTornFrame finds no
			// proof that it cannot be a cut-off write. Its checks use plain JSON
			// rules, not the writer's exact record shape, so some damage that
			// still looks like a valid start is discarded and redone; damage
			// the checks do rule out refuses (#1523).
			if tornErr := t.proveTornFrame(off, info.Size()); tornErr != nil {
				return historyCheckpoint{}, false, tornErr
			}
			if !discard {
				return historyCheckpoint{}, false, nil
			}
			return historyCheckpoint{}, false, historyDiscardUnpublishedTail(t, cp)
		}
		if readErr != nil {
			return historyCheckpoint{}, false, readErr
		}
		if frame.Node != nil && (frame.Node.Key == "" || frame.Node.Left < 0 || frame.Node.Right < 0 || frame.Node.Left >= off+1 || frame.Node.Right >= off+1) {
			return historyCheckpoint{}, false, errors.New("invalid unpublished history node")
		}
		if frame.Commit != nil {
			saved = *frame.Commit
			found = true
			if saved.MutationEnd != next || saved.SessionID != cp.SessionID || saved.File != cp.File {
				return historyCheckpoint{}, false, errors.New("invalid unpublished history checkpoint")
			}
		}
		off = next
	}
	if info.Size() > cp.MutationEnd && !found {
		// Every complete frame beyond the published boundary was checked and
		// none committed. Canonical mutation counting has already enforced64;
		// tree-node count is not a substitute for that unique-fact bound.
		if !discard {
			return historyCheckpoint{}, false, nil
		}
		return historyCheckpoint{}, false, historyDiscardUnpublishedTail(t, cp)
	}
	return saved, found, nil
}

func historyDiscardUnpublishedTail(t *chatHistoryIndexTree, cp historyCheckpoint) error {
	ev := chatHistoryPublicationEvent{SessionID: cp.SessionID, Operation: "reconcile", Point: "before_torn_tail_trim"}
	if err := historyPagePublication(t.ctx, ev); err != nil {
		return err
	}
	if err := t.file.Truncate(cp.MutationEnd); err != nil {
		return err
	}
	if err := historyPageSync(t.ctx, t.file); err != nil {
		return err
	}
	ev.Point = "torn_tail_trimmed"
	return historyPagePublication(t.ctx, ev)
}

func historyCloneCheckpoint(cp historyCheckpoint) historyCheckpoint {
	out := cp
	out.ArchiveEnds = make(map[string]int64, len(cp.ArchiveEnds))
	for k, v := range cp.ArchiveEnds {
		out.ArchiveEnds[k] = v
	}
	out.Facts = nil
	return out
}
func historySameCoverage(a, b historyCheckpoint) bool {
	if a.SessionID != b.SessionID || a.CurrentKey != b.CurrentKey || a.DispositionEnd != b.DispositionEnd || len(a.ArchiveEnds) != len(b.ArchiveEnds) {
		return false
	}
	for k, v := range a.ArchiveEnds {
		if w, ok := b.ArchiveEnds[k]; !ok || v != w {
			return false
		}
	}
	return true
}

// FORMAT is a checked, durable baseline marker, never an inferred zero root.
func historyWriteFormat(ctx context.Context, dir string) error {
	return historyPageWrite(ctx, filepath.Join(historyIndexPath(dir), "FORMAT"), []byte(historyFormatMarker))
}
func historyTokenRank(t *chatHistoryIndexTree, p HistoryPosition) (uint64, error) {
	if rank, ok := t.positions[p]; ok {
		return rank, nil
	}
	var rank uint64
	ok, err := t.get("p/"+string(p), &rank)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, ErrHistoryPositionNotFound
	}
	return rank, nil
}
func historyReadRecordMeta(t *chatHistoryIndexTree, rank uint64) (historyRecord, bool, error) {
	var r historyRecord
	ok, err := t.get(historyRankKey("r/", rank), &r)
	return r, ok, err
}
func historyPrefix(n historyNode, prefix string) bool { return strings.HasPrefix(n.Key, prefix) }

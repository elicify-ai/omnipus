package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type historyCapturedStream struct {
	key, path string
	end       int64
	// emptyKnown marks an earlier day partition the checkpoint does not know
	// that is EMPTY (0 bytes). It holds no record address, so it cannot
	// re-point one: it is known-and-empty, the rule the offline builder
	// applies (PrepareChatHistoryIndex records every stream end, empty ones
	// included).
	emptyKnown bool
}
type historyMutation struct {
	record         *ArchiveRecord
	address        ArchiveAddress
	bytes          []byte
	disposition    *InputDisposition
	dispositionRef historyDispositionRef
	expired        string
	// empty is a known-empty earlier partition: a catalog fact with no
	// canonical content, whose end (0) the checkpoint records.
	empty string
}

func filepathJoinDisposition(dir string) string { return filepath.Join(dir, inputDispositionFileName) }
func historyCaptureStreams(dir string, cp historyCheckpoint) ([]historyCapturedStream, int64, []string, string, error) {
	mark, err := os.ReadFile(filepath.Join(dir, archiveDayMarkFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil, "", err
	}
	current := strings.TrimSpace(string(mark))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, 0, nil, "", err
	}
	actual := map[string]historyCapturedStream{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || (!transcriptDayPattern.MatchString(name) && name != archiveCurrentFile) {
			continue
		}
		info, statErr := e.Info()
		if statErr != nil {
			return nil, 0, nil, "", statErr
		}
		key := strings.TrimSuffix(name, ".jsonl")
		if name == archiveCurrentFile {
			key = current
			if key == "" {
				if info.Size() != 0 {
					return nil, 0, nil, "", historyBuildFailure("unconverted", errors.New("unmarked nonempty archive"))
				}
				continue
			}
		}
		actual[key] = historyCapturedStream{key: key, path: filepath.Join(dir, name), end: info.Size()}
	}
	var expired []string
	for key, end := range cp.ArchiveEnds {
		s, ok := actual[key]
		if !ok {
			if key == current || key == cp.CurrentKey && current == "" {
				return nil, 0, nil, "", errors.New("current archive disappeared")
			}
			expired = append(expired, key)
			continue
		}
		if s.end < end {
			return nil, 0, nil, "", errors.New("canonical archive truncated")
		}
	}
	streams := make([]historyCapturedStream, 0, len(actual))
	for key, s := range actual {
		end, known := cp.ArchiveEnds[key]
		if end == 0 && cp.CurrentKey != "" && key < cp.CurrentKey {
			// A past day with no recorded addresses cannot start receiving rows.
			// The checkpoint's current day is excluded: it can still grow.
			if s.end != 0 {
				return nil, 0, nil, "", errors.New("archive catalog repointed")
			}
			// Only an uncatalogued empty day needs an empty coverage fact.
			s.emptyKnown = !known
		}
		streams = append(streams, s)
	}
	sort.Slice(streams, func(i, j int) bool { return streams[i].key < streams[j].key })
	sort.Strings(expired)
	dispEnd := int64(0)
	info, err := os.Stat(filepathJoinDisposition(dir))
	if err == nil {
		dispEnd = info.Size()
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil, "", err
	}
	if dispEnd < cp.DispositionEnd {
		return nil, 0, nil, "", errors.New("disposition stream truncated")
	}
	return streams, dispEnd, expired, current, nil
}
func historyReadSuffix(ctx context.Context, s historyCapturedStream, offset int64, sid, stream, purpose string) (b []byte, err error) {
	f, err := historyOpenReadSource(ctx, s.path, s.key)
	if err != nil {
		return nil, err
	}
	addr := ArchiveAddress{PartitionKey: s.key, ByteOffset: offset}
	e := chatHistoryReadEvent{SessionID: sid, Scope: "recovery", Purpose: purpose, Stream: stream, Address: &addr, Offset: offset, Phase: "record_opened"}
	defer func() {
		err = errors.Join(err, f.Close())
		e.Phase = "record_closed"
		e.Bytes = 0
		if hook := historyPageReadHook(ctx); hook != nil {
			err = errors.Join(err, hook(ctx, e))
		}
	}()
	if err = historyReadEvent(ctx, e); err != nil {
		return nil, err
	}
	read := int64(0)
	var readErr error
	for offset+int64(len(b)) < s.end && len(b) <= archiveRecordBound {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		nbytes := min(int64(4096), s.end-offset-int64(len(b)))
		chunk := make([]byte, nbytes)
		n, e := f.ReadAt(chunk, offset+int64(len(b)))
		read += int64(n)
		chunk = chunk[:n]
		if i := bytes.IndexByte(chunk, '\n'); i >= 0 {
			b = append(b, chunk[:i+1]...)
			break
		}
		b = append(b, chunk...)
		if e != nil {
			readErr = e
			break
		}
	}
	if stream == "archive" {
		var rec ArchiveRecord
		if json.Unmarshal(b, &rec) == nil {
			addr.EntryID = rec.ID
		}
	}
	e.Phase = "record_read"
	e.Bytes = read
	if m := historyMetrics(ctx); m != nil {
		if stream == "archive" {
			m.RecoveryArchiveRecords++
			m.RecoveryArchiveBytes += read
		} else {
			m.DispositionRecordsRead++
			m.DispositionBytesRead += read
		}
		if purpose == "overflow" {
			m.RecoveryOverflowRecords++
		}
	}
	if hookErr := historyReadEvent(ctx, e); hookErr != nil {
		return b, hookErr
	}
	if readErr != nil {
		return b, readErr
	}
	if len(b) == 0 || b[len(b)-1] != '\n' || len(b) > archiveRecordBound+1 {
		return b, historyBuildFailure("corrupt_archive", errors.New("invalid canonical suffix framing"))
	}
	return b, nil
}
func historyValidateAnchor(ctx context.Context, dir string, cp historyCheckpoint, expired []string) error {
	if cp.Anchor == nil {
		return nil
	}
	a := cp.Anchor
	if a.Stream == "archive" {
		for _, key := range expired {
			if key == a.Record.Address.PartitionKey {
				return nil
			}
		}
		_, err := historyReadArchive(ctx, dir, a.Record, ChatHistoryReadCut{sessionID: cp.SessionID, generation: cp.Generation, retentionGeneration: cp.RetentionGeneration}, "recovery", "anchor")
		return err
	}
	b, err := historyReadBytes(ctx, filepathJoinDisposition(dir), a.Offset, a.Length, chatHistoryReadEvent{SessionID: cp.SessionID, Scope: "recovery", Purpose: "anchor", Stream: "disposition"})
	if err != nil {
		return err
	}
	if historyDigest(b) != a.Digest {
		return errors.New("disposition anchor changed")
	}
	return nil
}
func historyCollectMutations(ctx context.Context, dir string, cp historyCheckpoint, streams []historyCapturedStream, dispEnd int64, expired []string) ([]historyMutation, chatHistoryReconcileResult, error) {
	var result chatHistoryReconcileResult
	var empty []historyMutation
	items := make([]historyMutation, 0, chatHistoryRecoveryMaxItems+1)
	add := func(m historyMutation) bool {
		items = append(items, m)
		result.ObservedItems = len(items)
		if metric := historyMetrics(ctx); metric != nil {
			metric.RecoveryItems++
		}
		return len(items) > chatHistoryRecoveryMaxItems
	}
	for _, key := range expired {
		if add(historyMutation{expired: key}) {
			return items, result, historyUnavailable("catchup_limit", nil)
		}
	}
	purpose := func() string {
		if len(items) == chatHistoryRecoveryMaxItems {
			return "overflow"
		}
		return "suffix"
	}
	err := historyWalkSuffix(ctx, dir, cp, streams, dispEnd, purpose, func(m historyMutation) error {
		if m.empty != "" {
			// Catalog-only facts do not spend the canonical catch-up allowance.
			empty = append(empty, m)
		} else if add(m) {
			return historyUnavailable("catchup_limit", nil)
		}
		return nil
	})
	if err != nil {
		if len(items) > chatHistoryRecoveryMaxItems {
			return items, result, err
		}
		return nil, result, err
	}
	items = append(items, empty...)
	result.ObservedItems = len(items)
	return items, result, nil
}

// historyWalkSuffix visits fixed source ends in reducer order. A caller may
// stop early, but cannot move the ends or need to re-read the next chunk's
// first record. Catalog-only empty partitions come last.
func historyWalkSuffix(ctx context.Context, dir string, cp historyCheckpoint, streams []historyCapturedStream, dispEnd int64, purpose func() string, visit func(historyMutation) error) error {
	for _, s := range streams {
		if s.emptyKnown {
			continue
		}
		for off := cp.ArchiveEnds[s.key]; off < s.end; {
			b, err := historyReadSuffix(ctx, s, off, cp.SessionID, "archive", purpose())
			if err != nil {
				return err
			}
			rec, err := historyDecodeArchive(b)
			if err != nil {
				return err
			}
			a := ArchiveAddress{PartitionKey: s.key, ByteOffset: off, EntryID: rec.ID}
			if err := visit(historyMutation{record: &rec, address: a, bytes: b}); err != nil {
				return err
			}
			off += int64(len(b))
		}
	}
	stream := historyCapturedStream{path: filepathJoinDisposition(dir), end: dispEnd}
	for off := cp.DispositionEnd; off < dispEnd; {
		b, err := historyReadSuffix(ctx, stream, off, cp.SessionID, "disposition", purpose())
		if err != nil {
			return err
		}
		var rec InputDisposition
		if err = json.Unmarshal(b, &rec); err != nil {
			return err
		}
		ref := historyDispositionRef{Offset: off, Length: int64(len(b)), Digest: historyDigest(b)}
		if err := visit(historyMutation{disposition: &rec, dispositionRef: ref}); err != nil {
			return err
		}
		off += int64(len(b))
	}
	for _, s := range streams {
		if s.emptyKnown {
			if err := visit(historyMutation{empty: s.key}); err != nil {
				return err
			}
		}
	}
	return nil
}
func historyApplyMutations(t *chatHistoryIndexTree, cp *historyCheckpoint, items []historyMutation) error {
	for _, m := range items {
		if err := t.ctx.Err(); err != nil {
			return err
		}
		switch {
		case m.record != nil:
			if err := historyReduceArchive(t, cp, m.address, m.bytes, *m.record); err != nil {
				return err
			}
			if !t.readOnly {
				cp.Facts = append(cp.Facts, historyAddressKey(m.address))
			}
		case m.disposition != nil:
			if err := historyReduceDisposition(t, cp, m.dispositionRef, *m.disposition); err != nil {
				return err
			}
			if !t.readOnly {
				cp.Facts = append(cp.Facts, historyRankKey("disposition/", uint64(m.dispositionRef.Offset)))
			}
		case m.expired != "":
			delete(cp.ArchiveEnds, m.expired)
			if !t.readOnly {
				cp.Facts = append(cp.Facts, "expired/"+m.expired)
			}
		case m.empty != "":
			// A known-empty earlier partition carries no record address. The
			// checkpoint records its end (0), exactly as the offline builder
			// records every stream end.
			cp.ArchiveEnds[m.empty] = 0
			if !t.readOnly {
				cp.Facts = append(cp.Facts, "empty/"+m.empty)
			}
		}
	}
	return nil
}

func (us *UnifiedStore) reconcileHistoryOwned(ctx context.Context, sid string) (chatHistoryReconcileResult, error) {
	result := chatHistoryReconcileResult{}
	dir := filepath.Join(us.baseDir, sid)
	cp, err := historyLoadCheckpoint(ctx, dir, sid)
	if err != nil {
		return result, err
	}
	a, err := us.openArchiveForUse(sid)
	if err != nil {
		return result, err
	}
	h := us.lockSession(sid)
	catalog := cp
	if runtime := runtimePageSave(ctx); runtime != nil {
		us.saver.mu.Lock()
		unsafe := runtime.state.accepted != runtime.state.confirmed || runtime.state.failure != nil
		// Confirmed live work can arrive even after demand reserved a cold
		// read. Do not collect it as cold lag or wait for its publication.
		liveQueue := runtime.readDemand && runtime.state.page != nil
		if catalog.CurrentKey == "" {
			catalog.CurrentKey = runtime.state.firstDay
		}
		us.saver.mu.Unlock()
		if unsafe || liveQueue {
			h.Unlock()
			if runtime.background {
				// A canonical write was admitted after reservation. Leave the
				// queue intact and let the worker confirm it before retrying.
				result.more = true
				return result, nil
			}
			return us.readPublishedPageRoot(ctx, sid)
		}
	}
	a.mu.Lock()
	streams, dispEnd, expired, current, captureErr := historyCaptureStreams(dir, catalog)
	a.mu.Unlock()
	h.Unlock()
	if captureErr != nil {
		return result, historyUnavailable("index_inconsistent", captureErr)
	}
	if err = historyValidateAnchor(ctx, dir, cp, expired); err != nil {
		return result, historyUnavailable("index_inconsistent", err)
	}
	// Derived-index damage is checked BEFORE the bounded collection, so a
	// damaged index is refused as index_inconsistent whatever the lag; only a
	// pure catchup_limit may trigger the demand self-heal. This first pass
	// never trims: a torn or uncommitted unpublished tail is still discarded
	// below, only once the canonical 64-fact bound has been enforced.
	t, err := historyOpenTree(ctx, dir, cp, true)
	if err != nil {
		return result, historyUnavailable("index_inconsistent", err)
	}
	// The published generation's handle. The expiry path closes it as soon as
	// compaction has read it, before that file is retired: Windows refuses
	// to remove a file this process still holds open.
	published := t.file
	defer func() {
		if published != nil {
			// As before this change, a close error here is not returned:
			// published writes through this handle (tail trim, publish)
			// were synced first, and an unpublished tail is discarded by
			// the next reconcile, so the close cannot lose published data.
			_ = published.Close()
		}
	}()
	if _, _, err = historyValidateIndexTail(t, cp, false); err != nil {
		return result, historyUnavailable("index_inconsistent", err)
	}
	owner := us.historyOwner(sid)
	items, result, err := historyCollectMutations(ctx, dir, cp, streams, dispEnd, expired)
	if len(items) > chatHistoryRecoveryMaxItems && historyFailureReason(err) == "catchup_limit" {
		if runtime := runtimePageSave(ctx); runtime != nil && runtime.background && !owner.coldOverflow.Load() {
			// The extra fact proves live work needs another step. A known
			// cold gap stays bounded even if a new live append queues work.
			items = items[:chatHistoryRecoveryMaxItems]
			expired = expired[:min(len(expired), len(items))]
			result.more, err = true, nil
		} else {
			owner.coldOverflow.Store(true)
		}
	}
	if err != nil {
		if errors.Is(err, ErrChatHistoryUnavailable) || ctx.Err() != nil {
			return result, err
		}
		return result, historyUnavailable("index_inconsistent", err)
	}
	if runtime := runtimePageSave(ctx); runtime != nil && !runtime.reservePublication() {
		// A newer cut has started confirming. Keep serving the published
		// root; a later live step can consume this fixed suffix with it.
		return us.readPublishedPageRoot(ctx, sid)
	}
	saved, hasSaved, err := historyValidateIndexTail(t, cp, true)
	if err != nil {
		return result, historyUnavailable("index_inconsistent", err)
	}
	result.IndexGeneration = cp.Generation
	result.RetentionGeneration = cp.RetentionGeneration
	// Zero new source mutations must still retry deferred retirement failures.
	if err = us.historyOwner(sid).retire(filepath.Join(historyIndexPath(dir), "generations"), cp.File); err != nil {
		return result, historyUnavailable("storage_error", err)
	}
	if len(items) == 0 {
		owner.coldOverflow.Store(false)
		return result, nil
	}
	candidate := historyCloneCheckpoint(cp)
	if !result.more {
		candidate.CurrentKey = current
	}
	// The reducers advance archive and disposition coverage only through the
	// facts in this cut. In particular, a partial cut must not skip a day.
	if len(expired) > 0 {
		t, candidate, err = us.historyCompact(ctx, dir, t, candidate, expired)
		if err != nil {
			return result, historyUnavailable("index_inconsistent", err)
		}
		defer t.file.Close()
		closeErr := published.Close()
		published = nil
		if closeErr != nil {
			return result, historyUnavailable("storage_error", closeErr)
		}
	}
	reuseOnly := false
	if hasSaved && len(expired) == 0 {
		var remaining []historyMutation
		remaining, err = historyReuseSaved(t, cp, saved, items)
		if err != nil {
			return result, historyUnavailable("index_inconsistent", err)
		}
		candidate = saved
		reuseOnly = len(remaining) == 0
		if !reuseOnly {
			candidate = historyCloneCheckpoint(saved)
			if err = historyApplyMutations(t, &candidate, remaining); err != nil {
				return result, historyUnavailable("index_inconsistent", err)
			}
		}
	} else {
		if err = historyApplyMutations(t, &candidate, items); err != nil {
			return result, historyUnavailable("index_inconsistent", err)
		}
	}
	latest, err := historyLoadCheckpoint(ctx, dir, sid)
	if err != nil {
		return result, err
	}
	if latest.Generation != cp.Generation {
		return result, historyUnavailable("index_inconsistent", errors.New("history root changed during reconciliation"))
	}
	operation := "reconcile"
	if runtime := runtimePageSave(ctx); runtime != nil && runtime.background {
		operation = "append"
	}
	if len(expired) > 0 {
		operation = "retention"
	}
	if reuseOnly {
		if err = historyPageSync(ctx, t.file); err == nil {
			err = historyPublishRoot(dir, t, candidate, chatHistoryPublicationEvent{SessionID: sid, Operation: operation, IndexGeneration: candidate.Generation, Item: len(items)})
		}
	} else {
		err = historyPublish(dir, t, &candidate, operation, len(items))
	}
	if err != nil {
		return result, historyUnavailable("storage_error", err)
	}
	for _, m := range items {
		switch {
		case m.record != nil:
			result.ArchiveRecords++
		case m.disposition != nil:
			result.DispositionRecords++
		case m.expired != "":
			result.ExpiredPartitions++
		}
	}
	result.AppliedItems = len(items)
	result.Published = true
	if !result.more {
		owner.coldOverflow.Store(false)
	}
	result.IndexGeneration = candidate.Generation
	result.RetentionGeneration = candidate.RetentionGeneration
	if len(expired) > 0 {
		h = us.lockSession(sid)
		retireErr := us.historyOwner(sid).retire(filepath.Join(historyIndexPath(dir), "generations"), candidate.File)
		h.Unlock()
		if retireErr != nil {
			return result, historyUnavailable("storage_error", retireErr)
		}
	}
	return result, nil
}

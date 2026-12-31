package session

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sort"
)

func historyNormalizeOptions(o ChatHistoryPageOptions) (ChatHistoryPageOptions, error) {
	if o.Limit == 0 {
		o.Limit = DefaultChatHistoryLimit
	}
	if o.MinRows == 0 {
		o.MinRows = DefaultChatHistoryMinRows
	}
	if o.SoftByteBudget == 0 {
		o.SoftByteBudget = DefaultChatHistorySoftByteBudget
	}
	if o.Limit < 20 || o.Limit > 100 || o.MinRows < 1 || o.MinRows > o.Limit || o.SoftByteBudget < 1 {
		return o, ErrInvalidHistoryPageRange
	}
	for _, p := range []HistoryPosition{o.Before, o.After, o.WindowStart, o.WindowEnd} {
		if p != "" {
			if _, err := ParseHistoryPosition(string(p)); err != nil {
				return o, err
			}
		}
	}
	if o.Before != "" && o.After != "" || (o.WindowStart == "") != (o.WindowEnd == "") || o.WindowStart != "" && o.After != "" {
		return o, ErrInvalidHistoryPageRange
	}
	if o.Weigh == nil {
		return o, historyUnavailable("projection_error", ErrHistoryProjection)
	}
	return o, nil
}
func historyWeigh(ctx context.Context, o ChatHistoryPageOptions, p ChatHistoryPage) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	w, err := o.Weigh(ctx, p)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, historyUnavailable("projection_error", err)
	}
	if w.RESTBytes < 0 || w.WSBytes < 0 || w.ProjectedBytes < 0 || w.ProjectedBytes != max(w.RESTBytes, w.WSBytes) || uint64(w.RESTBytes) > uint64(math.MaxInt) || uint64(w.WSBytes) > uint64(math.MaxInt) {
		return 0, historyUnavailable("projection_error", ErrHistoryProjection)
	}
	return w.ProjectedBytes, nil
}
func historyMode(o ChatHistoryPageOptions) string {
	switch {
	case o.WindowStart != "":
		return "window_refresh"
	case o.Before != "":
		return "older"
	case o.After != "":
		return "newer"
	default:
		return "latest"
	}
}
func historyEmptyPage(sid string, o ChatHistoryPageOptions, cp historyCheckpoint) ChatHistoryPage {
	return ChatHistoryPage{SessionID: sid, Entries: []ChatHistoryEntry{}, Cut: ChatHistoryReadCut{sessionID: sid, generation: cp.Generation, retentionGeneration: cp.RetentionGeneration}, PageInfo: ChatHistoryPageInfo{Mode: historyMode(o), Limit: o.Limit, MinRows: o.MinRows, SoftByteBudget: o.SoftByteBudget, ByteCeiling: DefaultChatHistoryByteCeiling, StopReason: "end", RetentionGeneration: cp.RetentionGeneration, Context: ChatHistoryContext{Spans: []ChatHistorySpan{}, DuplicateIDs: []ChatHistoryDuplicate{}}}}
}
func historyFindEligible(t *chatHistoryIndexTree, rank uint64, forward, inclusive bool) (uint64, bool, error) {
	n, ok, err := t.seek(historyRankKey("e/", rank), forward, inclusive)
	if err != nil || !ok || !historyPrefix(n, "e/") {
		return 0, false, err
	}
	var found uint64
	err = json.Unmarshal(n.Value, &found)
	return found, err == nil, err
}
func historyPageBounds(t *chatHistoryIndexTree, cp historyCheckpoint, o ChatHistoryPageOptions) (uint64, uint64, bool, error) {
	ranks := map[HistoryPosition]uint64{}
	// Resolve all well-formed selectors in this session before comparing order.
	for _, p := range []HistoryPosition{o.Before, o.After, o.WindowStart, o.WindowEnd} {
		if p != "" {
			rank, err := historyTokenRank(t, p)
			if err != nil {
				return 0, 0, false, err
			}
			ranks[p] = rank
		}
	}
	lo, hi := uint64(1), cp.Rank
	forward := o.After != ""
	if o.WindowStart != "" {
		lo, hi = ranks[o.WindowStart], ranks[o.WindowEnd]
		if lo > hi {
			return 0, 0, false, ErrInvalidHistoryPageRange
		}
		if o.Before != "" && (ranks[o.Before] < lo || ranks[o.Before] > hi) {
			return 0, 0, false, ErrInvalidHistoryPageRange
		}
	} else if o.Before == "" && o.After == "" {
		var clearRank uint64
		if _, err := t.get("last/clear", &clearRank); err != nil {
			return 0, 0, false, err
		}
		if clearRank > lo {
			lo = clearRank
		}
	}
	if o.Before != "" {
		hi = min(hi, ranks[o.Before]-1)
	}
	if o.After != "" {
		lo = ranks[o.After] + 1
	}
	return lo, hi, forward, nil
}
func historyPageMetadata(t *chatHistoryIndexTree, cp historyCheckpoint, o ChatHistoryPageOptions, p *ChatHistoryPage) error {
	p.PageInfo.SourceGroupCount = len(p.Entries)
	p.PageInfo.RowCount = 0
	p.HasEarlier = false
	p.HasLater = false
	p.NextBefore = ""
	p.NextAfter = ""
	p.PageInfo.FirstPosition = ""
	p.PageInfo.LastPosition = ""
	for _, e := range p.Entries {
		p.PageInfo.RowCount += e.RowCount
	}
	if len(p.Entries) == 0 {
		return nil
	}
	p.PageInfo.FirstPosition = p.Entries[0].Position
	p.PageInfo.LastPosition = p.Entries[len(p.Entries)-1].Position
	first, err := historyTokenRank(t, p.PageInfo.FirstPosition)
	if err != nil {
		return err
	}
	last, err := historyTokenRank(t, p.PageInfo.LastPosition)
	if err != nil {
		return err
	}
	lower, upper := uint64(1), cp.Rank
	if o.WindowStart != "" {
		lower, err = historyTokenRank(t, o.WindowStart)
		if err != nil {
			return err
		}
		upper, err = historyTokenRank(t, o.WindowEnd)
		if err != nil {
			return err
		}
	}
	before, found, err := historyFindEligible(t, first, false, false)
	if err != nil {
		return err
	}
	p.HasEarlier = found && before >= lower
	after, found, err := historyFindEligible(t, last, true, false)
	if err != nil {
		return err
	}
	p.HasLater = found && after <= upper
	if p.HasEarlier {
		p.NextBefore = p.PageInfo.FirstPosition
	}
	if p.HasLater {
		p.NextAfter = p.PageInfo.LastPosition
	}
	return nil
}
func historyPageContext(t *chatHistoryIndexTree, dir string, cp historyCheckpoint, p *ChatHistoryPage, cache map[uint64]ChatHistoryEntry) error {
	context := ChatHistoryContext{Spans: []ChatHistorySpan{}, DuplicateIDs: []ChatHistoryDuplicate{}}
	spans := map[string]bool{}
	duplicates := map[string]bool{}
	for _, e := range p.Entries {
		rank, err := historyTokenRank(t, e.Position)
		if err != nil {
			return err
		}
		r, _, err := historyReadRecordMeta(t, rank)
		if err != nil {
			return err
		}
		if r.Span != "" {
			spans[r.Span] = true
		}
		for _, id := range r.Calls {
			var ids []string
			if _, err = t.get(historyIDKey("q/", id), &ids); err != nil {
				return err
			}
			for _, span := range ids {
				spans[span] = true
			}
		}
		pairs := [][2]string{{"message", e.Entry.ID}}
		for _, call := range e.Entry.ToolCalls {
			pairs = append(pairs, [2]string{"tool", string(call.ID)})
		}
		for _, pair := range pairs {
			key := historyIDKey("dup/"+pair[0]+"/", pair[1])
			if pair[1] == "" || duplicates[key] {
				continue
			}
			duplicates[key] = true
			var d historyDuplicateRef
			if _, err = t.get(key, &d); err != nil {
				return err
			}
			if d.Count < 2 {
				continue
			}
			canonical, ok, err := historyReadRecordMeta(t, d.Rank)
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("missing duplicate canonical occurrence")
			}
			context.DuplicateIDs = append(context.DuplicateIDs, ChatHistoryDuplicate{Kind: pair[0], ID: pair[1], CanonicalPosition: canonical.Position, OccurrenceCount: d.Count})
		}
	}
	ids := make([]string, 0, len(spans))
	for id := range spans {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		var refs historySpanRef
		if ok, err := t.get(historyIDKey("s/", id), &refs); err != nil {
			return err
		} else if !ok {
			return errors.New("missing span references")
		}
		span := ChatHistorySpan{SpanID: id, HasRun: refs.HasRun}
		for i, rank := range []uint64{refs.Start, refs.State, refs.Message, refs.End} {
			if rank == 0 {
				continue
			}
			r, ok, err := historyReadRecordMeta(t, rank)
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("missing span occurrence")
			}
			e, err := historyProjectEntry(t, dir, cp, p.Cut, r, cache, "dependency")
			if err != nil {
				return err
			}
			switch i {
			case 0:
				span.Start = &e
			case 1:
				span.State = &e
			case 2:
				span.Message = &e
			case 3:
				span.End = &e
			}
			t.resolvedDependency("archive", rank)
		}
		context.Spans = append(context.Spans, span)
	}
	p.PageInfo.Context = context
	return nil
}
func historySelect(t *chatHistoryIndexTree, dir string, cp historyCheckpoint, o ChatHistoryPageOptions) (ChatHistoryPage, error) {
	p := historyEmptyPage(cp.SessionID, o, cp)
	lo, hi, forward, err := historyPageBounds(t, cp, o)
	if err != nil {
		return ChatHistoryPage{}, err
	}
	var latestClear uint64
	if ok, e := t.get("last/clear", &latestClear); e != nil {
		return p, e
	} else if ok {
		r, found, e := historyReadRecordMeta(t, latestClear)
		if e != nil {
			return p, e
		}
		if found {
			p.PageInfo.LatestClear = &ChatHistoryClear{EntryID: r.Address.EntryID, Position: r.Position}
		}
	}
	if o.WindowStart != "" {
		p.PageInfo.StopReason = "range_end"
	}
	if hi < lo {
		p.PageInfo.ProjectedBytes, err = historyWeigh(t.ctx, o, p)
		return p, err
	}
	rank := hi
	if forward {
		rank = lo
	}
	rank, found, err := historyFindEligible(t, rank, forward, true)
	if err != nil {
		return p, err
	}
	if !found || rank < lo || rank > hi {
		p.PageInfo.ProjectedBytes, err = historyWeigh(t.ctx, o, p)
		return p, err
	}
	cache := map[uint64]ChatHistoryEntry{}
	for found && rank >= lo && rank <= hi {
		r, ok, e := historyReadRecordMeta(t, rank)
		if e != nil {
			return p, e
		}
		if !ok || !r.Eligible {
			return p, errors.New("invalid eligible history reference")
		}
		candidate := p
		entry, e := historyProjectEntry(t, dir, cp, p.Cut, r, cache, "selected")
		if e != nil {
			return p, e
		}
		candidate.Entries = make([]ChatHistoryEntry, 0, len(p.Entries)+1)
		if !forward {
			candidate.Entries = append(candidate.Entries, entry)
		}
		candidate.Entries = append(candidate.Entries, p.Entries...)
		if forward {
			candidate.Entries = append(candidate.Entries, entry)
		}
		if e = historyPageMetadata(t, cp, o, &candidate); e != nil {
			return p, e
		}
		if e = historyPageContext(t, dir, cp, &candidate, cache); e != nil {
			return p, e
		}
		weight, e := historyWeigh(t.ctx, o, candidate)
		if e != nil {
			return p, e
		}
		// A2.3: the hard ceiling stops before any group after the first that
		// would cross it, even below min_rows, and outranks a coincident soft
		// budget stop. The rejected lookahead is discarded, not retained.
		ceilingStop := len(p.Entries) > 0 && weight > p.PageInfo.ByteCeiling
		if ceilingStop || len(p.Entries) > 0 && p.PageInfo.RowCount >= o.MinRows && weight > o.SoftByteBudget {
			if m := historyMetrics(t.ctx); m != nil {
				m.SelectedArchiveRecords--
				m.SelectedArchiveBytes -= r.Length
				m.LookaheadArchiveRecords++
				m.LookaheadArchiveBytes += r.Length
			}
			p.PageInfo.StopReason = "byte_budget"
			if ceilingStop {
				p.PageInfo.StopReason = "byte_ceiling"
			}
			break
		}
		p = candidate
		p.PageInfo.ProjectedBytes = weight
		if p.PageInfo.RowCount >= o.Limit {
			p.PageInfo.StopReason = "row_target"
			break
		}
		if len(p.Entries) >= 100 {
			p.PageInfo.StopReason = "source_cap"
			break
		}
		if r.Clear && o.WindowStart == "" {
			p.PageInfo.StopReason = "clear"
			p.PageInfo.StoppedAtClear = true
			break
		}
		next, exists, e := historyFindEligible(t, rank, forward, false)
		if e != nil {
			return p, e
		}
		if !exists || next < lo || next > hi {
			break
		}
		if weight > o.SoftByteBudget && p.PageInfo.RowCount >= o.MinRows {
			p.PageInfo.StopReason = "byte_budget"
			break
		}
		rank, found = next, exists
	}
	if p.PageInfo.ProjectedBytes > o.SoftByteBudget {
		p.PageInfo.ByteBudgetExceeded = true
		p.PageInfo.BudgetOverride = "height_floor"
		if len(p.Entries) == 1 {
			p.PageInfo.BudgetOverride = "atomic_group"
		}
	}
	return p, nil
}

// historySelectEntry projects exactly one eligible occurrence in full (A2.2):
// display shortening is off for it and for every dependency it reads. A
// position this session never bound is unknown; a bound position whose
// record is gone is the retention tombstone, i.e. proven expiry.
func historySelectEntry(t *chatHistoryIndexTree, dir string, cp historyCheckpoint, position HistoryPosition) (ChatHistoryPage, error) {
	rank, err := historyTokenRank(t, position)
	if err != nil {
		return ChatHistoryPage{}, err
	}
	r, present, err := historyReadRecordMeta(t, rank)
	if err != nil {
		return ChatHistoryPage{}, err
	}
	if !present {
		return ChatHistoryPage{}, ErrHistoryEntryExpired
	}
	if !r.Eligible || r.Position != position {
		return ChatHistoryPage{}, ErrHistoryPositionNotFound
	}
	t.fullProjection = true
	cut := ChatHistoryReadCut{sessionID: cp.SessionID, generation: cp.Generation, retentionGeneration: cp.RetentionGeneration}
	entry, err := historyProjectEntry(t, dir, cp, cut, r, map[uint64]ChatHistoryEntry{}, "selected")
	if err != nil {
		return ChatHistoryPage{}, err
	}
	return ChatHistoryPage{SessionID: cp.SessionID, Entries: []ChatHistoryEntry{entry}, Cut: cut}, nil
}

// Initial selection plus at most two reselects after a retention move.
const chatHistoryPageMaxAttempts = 3

// Internal control result: only the byte-budget/retention fallback may switch
// to the worker's published root. A hard error is never a reselect request.
var errHistorySelectPublished = errors.New("select the published history checkpoint")

// historySelector reads one validated selection at a pinned cut: the bounded
// page (historySelect) or one full occurrence (historySelectEntry).
type historySelector func(t *chatHistoryIndexTree, dir string, cp historyCheckpoint) (ChatHistoryPage, error)

// readChatHistoryPage shares the same immutable cut for a page, an entry, or
// a readiness check (nil selector). Cold recovery remains a writer path.
func (us *UnifiedStore) readChatHistoryPage(ctx context.Context, sid string, selectAtCut historySelector) (_ ChatHistoryPage, err error) {
	// Combined read/retirement failure precedence (spec R1-1 / Z, B69): a
	// real pending retirement failure outranks a cancellation, wherever in the
	// attempt the cancellation surfaced, including before any cut is captured.
	// Both causes stay matchable; the public error stays the sanitized one.
	defer func() {
		if err == nil || historyIsStorageFailure(err) || !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			return
		}
		if cleanupErr := us.historyOwner(sid).retryRetired(); cleanupErr != nil {
			err = historyUnavailable("storage_error", errors.Join(err, cleanupErr))
		}
	}()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ChatHistoryPage{}, ctxErr
	}
	store, err := us.openArchiveForUse(sid)
	if err != nil {
		return ChatHistoryPage{}, err
	}
	checkedCold, publishedOnly := false, false
	for attempt := 1; ; {
		if err := ctx.Err(); err != nil {
			return ChatHistoryPage{}, err
		}
		c, moving, err := us.captureHistoryRead(ctx, store, checkedCold, publishedOnly)
		if err != nil {
			return ChatHistoryPage{}, err
		}
		if moving != nil {
			waitErr := historyWait(ctx, func() error {
				select {
				case <-moving:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})
			if waitErr != nil {
				return ChatHistoryPage{}, waitErr
			}
			continue
		}
		if c == nil {
			if _, err = us.reconcileChatHistoryIndexOnDemand(ctx, sid); err != nil {
				if !IsChatSaveRefused(err) {
					return ChatHistoryPage{}, err
				}
			}
			checkedCold = true
			continue
		}
		page, refusal, moved, err := us.readHistoryAtCut(ctx, c, selectAtCut)
		if err == errHistorySelectPublished { //nolint:errorlint // a wrapped error must not count as a fallback request
			checkedCold, publishedOnly = true, true
			continue
		}
		if moved {
			if attempt >= chatHistoryPageMaxAttempts {
				return ChatHistoryPage{}, historyUnavailable("index_inconsistent", errors.New("retention changed during all bounded history read attempts"))
			}
			attempt++
			checkedCold, publishedOnly = false, false
			continue
		}
		if err != nil {
			// Only a bare unknown selector can mean it named a refused entry.
			// A storage or projection error may also wrap this sentinel.
			if refusal != nil && err == ErrHistoryPositionNotFound { //nolint:errorlint // a wrapped position error must not count as a refused entry
				return ChatHistoryPage{}, refusal
			}
			return ChatHistoryPage{}, err
		}
		return page, refusal
	}
}

func (us *UnifiedStore) readHistoryAtCut(ctx context.Context, c *historyReadSnapshot, selectAtCut historySelector) (page ChatHistoryPage, refusal error, moved bool, err error) {
	defer func() {
		if closeErr := c.close(); closeErr != nil {
			moved = false
			err = historyUnavailable("storage_error", errors.Join(err, closeErr))
		}
	}()
	cut := ChatHistoryReadCut{sessionID: c.cp.SessionID, generation: c.cp.Generation, retentionGeneration: c.cp.RetentionGeneration}
	start := ChatHistoryReadMetrics{}
	if m := historyMetrics(ctx); m != nil {
		start = *m
	}
	if selectAtCut != nil {
		if err = historyReadEvent(ctx, chatHistoryReadEvent{SessionID: c.cp.SessionID, Scope: "page", Phase: "cut_captured", Cut: cut}); err != nil {
			if err == ctx.Err() { //nolint:errorlint // a wrapped error must not count as bare cancellation
				return page, nil, false, err
			}
			return page, nil, false, historyUnavailable("storage_error", err)
		}
	}
	page, refusal, err = c.project(us.saver, selectAtCut)
	if refusal == nil && ctx.Err() == nil && historyCanReplayRefusal(err) {
		// Linearize the returned page before a later refusal. Re-run the same
		// cut when a refusal arrived while the selector was returning.
		if _, _, known := c.prefix(us.saver); known != nil {
			page, refusal, err = c.project(us.saver, selectAtCut)
		}
	}
	if c.live && refusal == nil && ctx.Err() == nil && historyOverlayNeedsPublishedRoot(err) {
		// Keep the pin across the fallback wait. On refusal, trim and project
		// these same fixed ends; never substitute a newer head for this cut.
		waitErr := us.saver.waitHistoryPublication(ctx, c.state, c.accepted)
		if waitErr != nil && (historyIsStorageFailure(waitErr) || !IsChatSaveRefused(waitErr)) {
			return ChatHistoryPage{}, nil, false, waitErr
		}
		if _, _, known := c.prefix(us.saver); known == nil {
			if waitErr != nil {
				return ChatHistoryPage{}, nil, false, waitErr
			}
			return ChatHistoryPage{}, nil, false, errHistorySelectPublished
		}
		page, refusal, err = c.project(us.saver, selectAtCut)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		if err != nil && !errors.Is(err, ctxErr) {
			return ChatHistoryPage{}, nil, false, errors.Join(ctxErr, err)
		}
		if err != nil {
			return ChatHistoryPage{}, nil, false, err
		}
		return ChatHistoryPage{}, nil, false, ctxErr
	}
	h := us.lockSession(c.cp.SessionID)
	latest, validationErr := historyLoadCheckpoint(ctx, c.dir, c.cp.SessionID)
	var expired []string
	if validationErr == nil {
		c.store.mu.Lock()
		_, _, expired, _, validationErr = historyCaptureStreams(c.dir, c.cp)
		c.store.mu.Unlock()
	}
	h.Unlock()
	if validationErr != nil {
		return ChatHistoryPage{}, refusal, false, historyUnavailable("storage_error", errors.Join(err, validationErr))
	}
	if latest.RetentionGeneration != c.cp.RetentionGeneration || len(expired) > 0 {
		historyDiscardSelection(ctx, start)
		// Reselect if close succeeds. If the last pin fails to retire its
		// generation, close takes precedence but still needs this read cause.
		return ChatHistoryPage{}, refusal, true, err
	}
	if err != nil && !errors.Is(err, ErrChatHistoryUnavailable) && !errors.Is(err, ErrHistoryPositionNotFound) && !errors.Is(err, ErrHistoryEntryExpired) && !errors.Is(err, ErrInvalidHistoryPosition) && !errors.Is(err, ErrInvalidHistoryPageRange) && !errors.Is(err, ErrHistoryProjection) {
		err = historyUnavailable("storage_error", err)
	}
	return page, refusal, false, err
}

func historyDiscardSelection(ctx context.Context, start ChatHistoryReadMetrics) {
	if m := historyMetrics(ctx); m != nil {
		m.DiscardedArchiveRecords += m.SelectedArchiveRecords - start.SelectedArchiveRecords + m.LookaheadArchiveRecords - start.LookaheadArchiveRecords + m.DependencyArchiveRecords - start.DependencyArchiveRecords
		m.DiscardedArchiveBytes += m.SelectedArchiveBytes - start.SelectedArchiveBytes + m.LookaheadArchiveBytes - start.LookaheadArchiveBytes + m.DependencyArchiveBytes - start.DependencyArchiveBytes
		m.SelectedArchiveRecords = start.SelectedArchiveRecords
		m.SelectedArchiveBytes = start.SelectedArchiveBytes
		m.LookaheadArchiveRecords = start.LookaheadArchiveRecords
		m.LookaheadArchiveBytes = start.LookaheadArchiveBytes
		m.DependencyArchiveRecords = start.DependencyArchiveRecords
		m.DependencyArchiveBytes = start.DependencyArchiveBytes
		m.RetentionRetries++
	}
}

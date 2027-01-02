package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

type turnWaitsLaterOptionKey struct{}

// TurnWaitsLater opts one own-turn write out of its immediate confirmation wait.
var TurnWaitsLater = context.WithValue(context.Background(), turnWaitsLaterOptionKey{}, true)

// WithTurnWaitsLater preserves cancellation while opting in one own-turn write.
func WithTurnWaitsLater(ctx context.Context) context.Context {
	return context.WithValue(ctx, turnWaitsLaterOptionKey{}, true)
}

// ChatSaveRefusedReply is the chat message for a confirmation refusal, not an ordinary write failure.
// The sentence is the contract catalogue's storage_refused variant of transcript_save_failed
// (contracts/components/schemas/LLMError.yaml); the generated catalogues hold the only copy.
var ChatSaveRefusedReply = generated.LLMErrorMessageVariants["transcript_save_failed"]["storage_refused"]

type chatSaveRefusedError struct {
	cause        error
	windowRepair bool
	queuedPage   bool // a confirmed live queue existed before the latch closed it
}

func (e *chatSaveRefusedError) Error() string { return ChatSaveRefusedReply }
func (e *chatSaveRefusedError) Unwrap() error { return e.cause }

func IsChatSaveRefused(err error) bool {
	var refused *chatSaveRefusedError
	return errors.As(err, &refused)
}

// A batch is a saved prefix's dirty files, not a queue of transcript payloads.
// A forced rollover is its own cut; it cannot merge with any other batch.
type chatSaveBatch struct {
	seq, ready            uint64
	day                   string
	archive, rows, marker bool
	archiveBytes          int // exact encoded bytes of the currently admitted record
	firstRow              int // first staged model ordinal when rows is set
	disposition           bool
	dispositionStart      int64
	pageHooks             pageSaveHooks
	names                 bool
	start                 int64  // first unconfirmed byte in archiveCurrentFile
	expiryWindow          []byte // addressed window replacement, before the model cursor
	image                 *stagedWindowImage
	repairWindow          bool
	roll                  *chatDayRoll
}

func (b chatSaveBatch) empty() bool {
	return !b.archive && !b.rows && !b.marker && !b.disposition && b.expiryWindow == nil && b.image == nil && b.roll == nil
}

func (b *chatSaveBatch) merge(next chatSaveBatch) {
	if !b.archive && next.archive {
		b.start, b.day = next.start, next.day
	}
	b.seq = next.seq
	b.archive = b.archive || next.archive
	if !b.rows && next.rows {
		b.firstRow = next.firstRow
	}
	b.rows = b.rows || next.rows
	if !b.disposition && next.disposition {
		b.dispositionStart = next.dispositionStart
	}
	b.disposition = b.disposition || next.disposition
	if next.archive || next.disposition || next.roll != nil {
		b.pageHooks = next.pageHooks
	}
	b.marker = b.marker || next.marker
	b.names = b.names || next.names
	if next.expiryWindow != nil {
		b.expiryWindow = next.expiryWindow
	}
	if next.image != nil {
		b.image = next.image
		b.repairWindow = next.repairWindow
	}
}

// All fields except store are protected by chatSaver.mu. A frozen cut is an
// extra coalescing boundary until the worker has taken that batch.
type pendingChatSave struct {
	store               *ArchiveDayStore
	pending             []chatSaveBatch
	accepted, confirmed uint64
	frozen              uint64
	waiters             map[uint64]int
	entries             map[string]uint64
	confirmations       map[*ChatWriteConfirmation]uint64
	changed             chan struct{}
	failure             error
	refusedFrom         map[string]int64
	page                *pendingPageSave
	pageErr             error         // last finished page result, until a new page is queued
	pageBusy            bool          // a history owner has a fixed read or publication cut
	pageAllowsRollover  bool          // a rebuild detects a moving source rather than pinning its paths
	pageConfirming      bool          // a demand page write excludes same-chat canonical confirmation
	pageWriteDone       chan struct{} // non-nil until the active derived publication finishes
	firstDay            string        // known from the first stamped active partition
	refusedDisposition  *int64
}

type chatSaver struct {
	us      *UnifiedStore
	mu      sync.Mutex
	chats   map[*ArchiveDayStore]*pendingChatSave
	next    uint64
	wake    chan struct{}
	done    chan struct{}
	closed  bool
	writers int
	hook    atomic.Pointer[func(*os.File, func() error) error]
}

func newChatSaver(us *UnifiedStore) *chatSaver {
	s := &chatSaver{us: us, chats: make(map[*ArchiveDayStore]*pendingChatSave), wake: make(chan struct{}, 1), done: make(chan struct{})}
	go s.run()
	return s
}

func (s *chatSaver) signal() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *chatSaver) stateLocked(store *ArchiveDayStore) *pendingChatSave {
	state := s.chats[store]
	if state == nil {
		state = &pendingChatSave{store: store, changed: make(chan struct{}), waiters: make(map[uint64]int), entries: make(map[string]uint64)}
		s.chats[store] = state
	}
	return state
}

func (s *chatSaver) admit(store *ArchiveDayStore, batch chatSaveBatch, wait bool) (*pendingChatSave, uint64, error) {
	return s.admitEntry(store, batch, wait, "", nil)
}

func (s *chatSaver) admitEntry(store *ArchiveDayStore, batch chatSaveBatch, wait bool, id string, receipt *ChatWriteConfirmation) (*pendingChatSave, uint64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if store.removed.Load() {
		return nil, 0, os.ErrNotExist
	}
	state := s.stateLocked(store)
	if state.failure != nil {
		state.exclude(batch)
		return nil, 0, state.failure
	}
	if !batch.empty() {
		state.accepted++
		batch.seq = state.accepted
		state.trackConfirmation(receipt, batch.seq)
		if id != "" {
			state.entries[id] = batch.seq
		}
		s.next++
		batch.ready = s.next
		n := len(state.pending)
		if n > 0 && batch.roll == nil && state.pending[n-1].roll == nil &&
			state.pending[n-1].seq != state.frozen && state.waiters[state.pending[n-1].seq] == 0 && len(state.entries) == 0 {
			state.pending[n-1].merge(batch)
		} else {
			state.pending = append(state.pending, batch)
		}
		s.signal()
	}
	cut := state.accepted
	if wait {
		state.waiters[cut]++
	}
	return state, cut, nil
}

func (s *chatSaver) wait(ctx context.Context, state *pendingChatSave, cut uint64) error {
	s.mu.Lock()
	defer func() {
		if state.waiters[cut]--; state.waiters[cut] == 0 {
			delete(state.waiters, cut)
		}
		s.mu.Unlock()
	}()
	for {
		if cut <= state.confirmed {
			return nil // a later refusal does not undo this confirmation
		}
		if state.failure != nil {
			return state.failure
		}
		changed := state.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			s.mu.Lock()
			return ctx.Err()
		case <-changed:
			s.mu.Lock()
		}
	}
}

func (s *chatSaver) failure(store *ArchiveDayStore) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if store.removed.Load() {
		return os.ErrNotExist
	}
	if state := s.chats[store]; state != nil && state.failure != nil {
		return state.failure
	}
	if s.closed {
		return errors.New("chat storage is closing")
	}
	return nil
}

func (s *chatSaver) run() {
	defer close(s.done)
	for {
		states := s.round()
		for _, state := range states {
			s.serve(state)
		}
		if len(states) != 0 || s.publishOnePage() {
			continue
		}
		s.mu.Lock()
		closed := s.closed && s.writers == 0 && !s.hasPendingLocked() && !s.pageWorkActiveLocked()
		s.mu.Unlock()
		if closed {
			return
		}
		<-s.wake
	}
}

func (s *chatSaver) round() []*pendingChatSave {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ready []*pendingChatSave
	for _, state := range s.chats {
		if len(state.pending) == 0 || state.failure != nil || state.pageConfirming {
			continue
		}
		if state.pageBusy && !state.pageAllowsRollover && state.pending[0].roll != nil {
			// Reading a fixed suffix can overlap append confirmation, but
			// its active partition must not be moved out from under it.
			continue
		}
		state.frozen = state.accepted
		for cut := range state.waiters {
			if cut > state.confirmed && cut < state.frozen {
				state.frozen = cut
			}
		}
		ready = append(ready, state)
	}
	sort.Slice(ready, func(i, j int) bool {
		a, b := ready[i], ready[j]
		aWaiting, bWaiting := a.hasPendingWaiter(), b.hasPendingWaiter()
		if aWaiting != bWaiting {
			return aWaiting
		}
		return a.pending[0].ready < b.pending[0].ready
	})
	return ready
}

// Only waiters whose cut has not been confirmed give a chat priority.
func (state *pendingChatSave) hasPendingWaiter() bool {
	for cut := range state.waiters {
		if cut > state.confirmed {
			return true
		}
	}
	return false
}

func (s *chatSaver) serve(state *pendingChatSave) {
	s.mu.Lock()
	var batch chatSaveBatch
	n := 0
	for n < len(state.pending) && state.pending[n].seq <= state.frozen {
		part := state.pending[n]
		if part.roll != nil {
			if n == 0 {
				batch = part
				n++
			}
			break
		}
		batch.merge(part)
		n++
	}
	clear(state.pending[:n])
	state.pending = state.pending[n:]
	s.mu.Unlock()
	if n == 0 {
		return
	}
	err := s.confirm(state.store, batch)
	var previous *archiveBackendMeta
	var refusedRepair bool
	if err == nil && batch.image != nil {
		previous, err = s.confirmWindow(state.store, batch.image)
		refusedRepair = err != nil && batch.repairWindow
	}
	confirmedAt := time.Now()
	s.mu.Lock()
	if err != nil {
		state.exclude(batch)
		state.refuse(err, previous, refusedRepair)
		s.us.backend.kept.drop(state.store)
	} else {
		state.store.windowSave.confirmed(batch.image)
		state.confirmed = batch.seq
		state.finishConfirmations(confirmedAt, nil)
		if batch.archive && (batch.marker || state.store.initiallyEmpty) && batch.day != "" && state.firstDay == "" {
			state.firstDay = batch.day
		}
		if batch.archive || batch.disposition || batch.roll != nil {
			s.queuePageLocked(state, batch.pageHooks)
		}
		for id, seq := range state.entries {
			if seq <= state.confirmed {
				delete(state.entries, id)
			}
		}
		close(state.changed)
		state.changed = make(chan struct{})
	}
	s.mu.Unlock()
	if err != nil {
		slog.Error("chat save confirmation refused", "session_id", state.store.sessionID, "error", err)
	}
}

func (s *chatSaver) confirm(store *ArchiveDayStore, b chatSaveBatch) error {
	dir := store.dir()
	if b.roll != nil {
		return s.confirmRoll(store, b.roll)
	}
	if b.marker {
		if err := s.confirmPath(filepath.Join(dir, archiveDayMarkFile)); err != nil {
			return err
		}
	}
	if b.archive {
		if err := s.confirmPath(filepath.Join(dir, archiveCurrentFile)); err != nil {
			return err
		}
	}
	if b.names {
		if err := s.confirmDirectory(dir); err != nil {
			return err
		}
	}
	if b.rows {
		if err := s.confirmPath(store.ordinalRowsPath()); err != nil {
			return err
		}
		if b.names {
			if err := s.confirmDirectory(dir); err != nil {
				return err
			}
		}
	}
	if b.disposition {
		if err := s.confirmPath(filepath.Join(dir, inputDispositionFileName)); err != nil {
			return err
		}
		if err := s.confirmDirectory(dir); err != nil {
			return err
		}
	}
	if b.expiryWindow != nil {
		return fileutil.WriteFileAtomicConfirmed(filepath.Join(dir, archiveWindowFile), b.expiryWindow, 0o600, s.syncFile)
	}
	return nil
}

func (s *chatSaver) syncFile(f *os.File) error {
	if hook := s.hook.Load(); hook != nil {
		return (*hook)(f, f.Sync)
	}
	return f.Sync()
}

func (s *chatSaver) confirmPath(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	if err := errors.Join(s.syncFile(f), f.Close()); err != nil {
		return fmt.Errorf("confirm %s: %w", path, err)
	}
	return nil
}

func (s *chatSaver) confirmDirectory(dir string) error {
	return fileutil.SyncDirWith(dir, s.syncFile)
}

// SetSyncChatFileForTest lets a test wrap the store's actual file or directory
// sync. The callback runs the supplied sync itself or returns a refusal.
// A nil callback restores the normal sync.
func (us *UnifiedStore) SetSyncChatFileForTest(fn func(f *os.File, sync func() error) error) {
	if fn == nil {
		us.saver.hook.Store(nil)
	} else {
		us.saver.hook.Store(&fn)
	}
}

// WaitChatPagesForTest waits for queued or running page publication and reports
// its failure or the chat's save refusal. It does not request work.
func (us *UnifiedStore) WaitChatPagesForTest(ctx context.Context, sessionID string) error {
	id := owningSessionID(sessionID)
	s := us.saver
	for {
		var done <-chan struct{}
		var observed *pendingChatSave
		var work *pendingPageSave
		s.mu.Lock()
		for store, state := range s.chats {
			if store.sessionID != id {
				continue
			}
			err := state.failure
			if err == nil {
				err = state.pageErr
			}
			if err != nil {
				s.mu.Unlock()
				return err
			}
			done = state.pageWriteDone
			if state.page != nil {
				work = state.page
				done = work.done
			}
			if done != nil {
				observed = state
				break
			}
		}
		s.mu.Unlock()
		if done == nil {
			return nil
		}
		select {
		case <-done:
			s.mu.Lock()
			err := observed.failure
			if err == nil && work != nil {
				err = work.err // the next queue entry may already have cleared pageErr
			}
			s.mu.Unlock()
			if err != nil {
				return err
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// WaitSaved waits on the fixed prefix accepted when it is called.
func (us *UnifiedStore) WaitSaved(ctx context.Context, sessionID string) error {
	id := owningSessionID(sessionID)
	if err := ctx.Err(); err != nil {
		return err
	}
	store, err := us.openArchiveForUse(id)
	if err != nil {
		return err
	}
	h := us.lockSession(id)
	gate := us.backend.chatGate(id)
	gate.Lock()
	state, cut, captureErr := us.captureChatSaveLocked(id, store)
	gate.Unlock()
	h.Unlock()
	if captureErr != nil {
		return captureErr
	}
	return us.saver.wait(ctx, state, cut)
}

func (s *chatSaver) entryFence(store *ArchiveDayStore, id string) (*pendingChatSave, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.stateLocked(store)
	cut := state.entries[id]
	state.waiters[cut]++
	return state, cut
}

func (s *chatSaver) refusedLimit(day string, store *ArchiveDayStore) (int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if state := s.chats[store]; state != nil {
		limit, ok := state.refusedFrom[day]
		return limit, ok
	}
	return 0, false
}

func (state *pendingChatSave) exclude(b chatSaveBatch) {
	if b.rows {
		state.store.windowSave.excludeFrom(b.firstRow)
	}
	if b.disposition && (state.refusedDisposition == nil || b.dispositionStart < *state.refusedDisposition) {
		start := b.dispositionStart
		state.refusedDisposition = &start
	}
	if !b.archive {
		return
	}
	if state.refusedFrom == nil {
		state.refusedFrom = make(map[string]int64)
	}
	if prev, exists := state.refusedFrom[b.day]; !exists || b.start < prev {
		state.refusedFrom[b.day] = b.start
	}
}

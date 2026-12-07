// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package middleware

// The session store of the signed-in browser set (#1096,
// docs/internal/specs/signed-in-browsers-spec.md C-1; CA ruling 2026-12-03:
// sign-ins live in their own file, not in config.json; CA checkpoint 1
// 2026-12-03: no pending-removal state).
//
// The store is the only reader and writer of $OMNIPUS_HOME/browser_sessions.json
// (config.BrowserSessionsFileName). It keeps the set in memory and writes the
// whole file from it, and keeps what only a running gateway knows:
//
//   - the ids ended in this process: refused from the moment of ending, even
//     when the write that saves the end failed (the next successful write of
//     any cause saves it, because every write starts from the in-memory set,
//     which no longer holds an ended id);
//   - last use per sign-in (founder Q113 B: memory only, a per-entry atomic
//     value never taken under the registry lock; set when a sign-in is made;
//     absent after a restart until the sign-in's first request, FR-091);
//   - the live sockets of each sign-in and the preview-grant revokers, so
//     every end cause closes and revokes them (FR-084, FR-092);
//   - the label derived at the legacy entry's first request (FR-076).
//
// Locks (C-1 "Ending is ordered", FR-095). mu is the session registry lock:
// every change of the set and every write of the file holds it. Local
// sign-in and password change hold it for their whole operation (Begin /
// Done), taking the gateway's configMu inside it for their config.json
// write. Under mu the store takes, in this order and never the other way
// round: revMu (preview-grant revokers, which take a grant store's lock) and
// sockMu (the socket registry). memMu (labels) is a leaf lock. Authentication
// and the expiry check never take mu: they read the view the lock last
// published (an immutable copy, replaced under mu at every change), and the
// expiry check closes sockets under sockMu only. No goroutine that does
// socket I/O holds or takes mu: a socket is closed through a non-blocking
// handle (RegisterSocket).
//
// One store per process (BrowserSessions), bound to its file by Open.

import (
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// BrowserSessionEndCause names why a sign-in ended (FR-088).
type BrowserSessionEndCause string

// End causes, as written in the audit entry (FR-088).
const (
	EndCauseEnd            BrowserSessionEndCause = "end"
	EndCauseSignOutOthers  BrowserSessionEndCause = "sign_out_others"
	EndCauseSignOut        BrowserSessionEndCause = "sign_out"
	EndCausePasswordChange BrowserSessionEndCause = "password_change"
	EndCauseEviction       BrowserSessionEndCause = "eviction"
	EndCauseExpiry         BrowserSessionEndCause = "expiry"
)

// Audit events of the sign-in set (FR-088).
const (
	BrowserSignInCreatedEvent = "browser_sign_in.created"
	BrowserSignInEndedEvent   = "browser_sign_in.ended"
)

// BrowserSessionAuditEvent is one audit entry of the sign-in set. It names
// the account and the sign-in id only: never a cookie value, a hash or a raw
// User-Agent. Cause and Saved are set on BrowserSignInEndedEvent only.
type BrowserSessionAuditEvent struct {
	Event    string
	Username string
	ID       string
	Cause    BrowserSessionEndCause
	Saved    bool
}

// ErrBrowserSessionEndNotSaved is returned when sign-ins were ended (refused
// at once, their sockets closed and preview links revoked) but the write of
// the sign-in file failed. The ids stay refused in memory; the next
// successful write of any cause saves the change. A restart before that
// brings them back (accepted risk, CA checkpoint 1).
var ErrBrowserSessionEndNotSaved = errors.New("browser sign-in ended, but the change could not be saved")

// ErrBrowserSessionStoreClosed is returned by a write before Open bound the
// store to its file.
var ErrBrowserSessionStoreClosed = errors.New("browser sign-in store is not open")

// browserSessionSweepInterval is how often open sockets are checked for
// expiry (FR-084).
const browserSessionSweepInterval = time.Second

// BrowserSessionStore is the session store of the signed-in browsers.
type BrowserSessionStore struct {
	mu    sync.Mutex // the session registry lock
	owner any
	path  string
	users func() []config.UserConfig

	sets  map[string][]config.BrowserSessionEntry // the set; replaced, never changed in place
	ended map[string]struct{}

	view atomic.Pointer[browserSessionView] // published under mu, read without it

	lastUsed sync.Map // id -> *atomic.Int64 (unix nanoseconds); never under mu

	revMu    sync.Mutex
	revokers map[uint64]func(id string)
	nextRev  uint64

	sockMu   sync.Mutex
	sockets  map[string]map[uint64]browserSocket
	nextSock uint64
	// expirySwept holds the ids the expiry check has already ended (under
	// sockMu), so each expired id is revoked, closed and audited once even
	// while it waits in the set for the next write to prune it (FR-088).
	expirySwept map[string]struct{}

	memMu  sync.Mutex
	labels map[string][2]string

	auditMu      sync.Mutex
	audit        func(BrowserSessionAuditEvent)
	endedAudited map[string]struct{} // one ended entry per id (FR-088)

	sweepOnce sync.Once
}

// browserSessionView is the published, immutable copy of the set that
// authentication and the read paths use.
type browserSessionView struct {
	sets  map[string][]config.BrowserSessionEntry
	ended map[string]struct{}
}

type browserSocket struct {
	username  string
	expiresAt time.Time
	close     func()
}

// BrowserSessions is the process-wide store.
var BrowserSessions = NewBrowserSessionStore()

// browserSessionNow is the clock of every sign-in decision (expiry, last
// use). Tests replace it with SetBrowserSessionClockForTest.
var (
	browserSessionClockMu sync.RWMutex
	browserSessionNow     = time.Now
)

// BrowserSessionNow returns the current sign-in clock reading.
func BrowserSessionNow() time.Time {
	browserSessionClockMu.RLock()
	defer browserSessionClockMu.RUnlock()
	return browserSessionNow()
}

// SetBrowserSessionClockForTest replaces the sign-in clock and returns a
// restore function. Not for concurrent use with other tests that set it.
func SetBrowserSessionClockForTest(now func() time.Time) func() {
	browserSessionClockMu.Lock()
	prev := browserSessionNow
	browserSessionNow = now
	browserSessionClockMu.Unlock()
	return func() {
		browserSessionClockMu.Lock()
		browserSessionNow = prev
		browserSessionClockMu.Unlock()
	}
}

// NewBrowserSessionStore returns an empty store that is not open.
func NewBrowserSessionStore() *BrowserSessionStore {
	b := &BrowserSessionStore{}
	b.lockRegistry()
	b.resetLocked()
	b.mu.Unlock()
	return b
}

// resetLocked drops everything in memory; the sockets of the old state are
// closed (non-blocking handles).
func (b *BrowserSessionStore) resetLocked() {
	b.sets = map[string][]config.BrowserSessionEntry{}
	b.ended = map[string]struct{}{}
	b.publishLocked()
	b.lastUsed.Range(func(k, _ any) bool {
		b.lastUsed.Delete(k)
		return true
	})

	b.revMu.Lock()
	b.revokers = map[uint64]func(string){}
	b.revMu.Unlock()

	b.sockMu.Lock()
	for _, set := range b.sockets {
		for _, s := range set {
			s.close()
		}
	}
	b.sockets = map[string]map[uint64]browserSocket{}
	b.expirySwept = map[string]struct{}{}
	b.sockMu.Unlock()

	b.memMu.Lock()
	b.labels = map[string][2]string{}
	b.memMu.Unlock()

	b.auditMu.Lock()
	b.audit = nil
	b.endedAudited = map[string]struct{}{}
	b.auditMu.Unlock()
}

// publishLocked replaces the published view with the current set and a
// copy of the ended ids. Called under mu after every change.
func (b *BrowserSessionStore) publishLocked() {
	v := &browserSessionView{sets: b.sets, ended: make(map[string]struct{}, len(b.ended))}
	for id := range b.ended {
		v.ended[id] = struct{}{}
	}
	b.view.Store(v)
}

func (b *BrowserSessionStore) published() *browserSessionView {
	return b.view.Load()
}

// Open binds the store to its file for owner (the gateway that serves it).
// The same owner opening again changes nothing. A new owner starts the way a
// gateway start does: everything in memory is dropped and the file is read.
// When there is no file yet, the old single-slot sign-ins of config.json
// that carry their issue time (users, read once) become legacy entries and
// the file is written (Q4 A); if that write fails, the entries serve from
// memory and the next successful write saves them. users lists the
// accounts; sign-ins of an account no longer listed are refused at
// authentication and pruned at the next write. A file that cannot be read
// or is not valid is returned as an error and the store starts empty
// without migrating (FR-100); its next write replaces the file.
func (b *BrowserSessionStore) Open(owner any, path string, users func() []config.UserConfig) error {
	b.lockRegistry()
	if b.owner == owner && b.path == path {
		b.mu.Unlock()
		return nil
	}
	b.resetLocked()
	b.owner, b.path, b.users = owner, path, users
	err := b.loadLocked()
	b.publishLocked()
	b.mu.Unlock()
	b.ensureSweeper()
	return err
}

func (b *BrowserSessionStore) loadLocked() error {
	f, exists, err := config.ReadBrowserSessionsFile(b.path)
	if err != nil {
		return err
	}
	if exists {
		b.sets = f.Users
		return nil
	}
	var accounts []config.UserConfig
	if b.users != nil {
		accounts = b.users()
	}
	sets := map[string][]config.BrowserSessionEntry{}
	for name, e := range config.LegacyBrowserSessions(accounts) {
		sets[name] = []config.BrowserSessionEntry{e}
	}
	b.sets = sets
	if werr := config.WriteBrowserSessionsFile(b.path, b.sets); werr != nil {
		slog.Error("auth: could not save the browser sign-in file at start; existing sign-ins keep "+
			"working from memory and the next successful write saves them", "error", werr)
	}
	return nil
}

// lastUseCell returns the atomic last-use cell of id, creating it.
func (b *BrowserSessionStore) lastUseCell(id string) *atomic.Int64 {
	if v, ok := b.lastUsed.Load(id); ok {
		return v.(*atomic.Int64)
	}
	v, _ := b.lastUsed.LoadOrStore(id, new(atomic.Int64))
	return v.(*atomic.Int64)
}

// Touch records an authenticated use of a sign-in: a per-entry atomic
// value, never under the registry lock (C-1: authentication never waits for
// it). A later time wins.
func (b *BrowserSessionStore) Touch(id string, at time.Time) {
	if id == "" || b.IsEnded(id) {
		return
	}
	cell := b.lastUseCell(id)
	n := at.UnixNano()
	for {
		prev := cell.Load()
		if prev >= n || cell.CompareAndSwap(prev, n) {
			return
		}
	}
}

// LastUse returns the in-memory last use of a sign-in since this process
// started. ok is false when it has not been used since.
func (b *BrowserSessionStore) LastUse(id string) (time.Time, bool) {
	v, ok := b.lastUsed.Load(id)
	if !ok {
		return time.Time{}, false
	}
	n := v.(*atomic.Int64).Load()
	if n == 0 {
		return time.Time{}, false
	}
	return time.Unix(0, n), true
}

// SetLabel remembers a label derived in memory for an entry (the migrated
// legacy entry, FR-076); the next write stores it.
func (b *BrowserSessionStore) SetLabel(id, label, kind string) {
	b.memMu.Lock()
	defer b.memMu.Unlock()
	if _, ok := b.labels[id]; !ok {
		b.labels[id] = [2]string{label, kind}
	}
}

// Label returns a label remembered in memory, if any.
func (b *BrowserSessionStore) Label(id string) (label, kind string, ok bool) {
	b.memMu.Lock()
	defer b.memMu.Unlock()
	l, ok := b.labels[id]
	return l[0], l[1], ok
}

// IsEnded reports whether the id was ended in this process (published view).
func (b *BrowserSessionStore) IsEnded(id string) bool {
	_, gone := b.published().ended[id]
	return gone
}

// Sessions returns a copy of an account's sign-ins from the published view:
// every one not ended, including expired ones not yet pruned.
func (b *BrowserSessionStore) Sessions(username string) []config.BrowserSessionEntry {
	return append([]config.BrowserSessionEntry(nil), b.published().sets[username]...)
}

// AddRevoker registers a function that revokes every preview grant of a
// sign-in id. It runs on every end under revMu (under the registry lock
// except for expiry); it may take a grant store's own lock and must not call
// back into the store. Returns a remove function.
func (b *BrowserSessionStore) AddRevoker(fn func(id string)) (remove func()) {
	b.revMu.Lock()
	defer b.revMu.Unlock()
	b.nextRev++
	key := b.nextRev
	b.revokers[key] = fn
	return func() {
		b.revMu.Lock()
		delete(b.revokers, key)
		b.revMu.Unlock()
	}
}

// SetAuditHook sets the function that writes one audit entry per sign-in
// event (FR-088). It is called outside every store lock.
func (b *BrowserSessionStore) SetAuditHook(fn func(BrowserSessionAuditEvent)) {
	b.auditMu.Lock()
	b.audit = fn
	b.auditMu.Unlock()
}

// emit writes the audit entries, at most one ended entry per id.
func (b *BrowserSessionStore) emit(events []BrowserSessionAuditEvent) {
	if len(events) == 0 {
		return
	}
	b.auditMu.Lock()
	hook := b.audit
	out := make([]BrowserSessionAuditEvent, 0, len(events))
	for _, e := range events {
		if e.Event == BrowserSignInEndedEvent {
			if _, seen := b.endedAudited[e.ID]; seen {
				continue
			}
			b.endedAudited[e.ID] = struct{}{}
		}
		out = append(out, e)
	}
	b.auditMu.Unlock()
	if hook == nil {
		return
	}
	for _, e := range out {
		hook(e)
	}
}

// copyLocked returns a copy of the set as a write stores it: without the
// accounts no longer configured, with the labels derived in memory. Under
// mu.
func (b *BrowserSessionStore) copyLocked() map[string][]config.BrowserSessionEntry {
	var known map[string]bool
	if b.users != nil {
		known = map[string]bool{}
		for _, u := range b.users() {
			known[u.Username] = true
		}
	}
	b.memMu.Lock()
	labels := make(map[string][2]string, len(b.labels))
	for id, l := range b.labels {
		labels[id] = l
	}
	b.memMu.Unlock()
	next := make(map[string][]config.BrowserSessionEntry, len(b.sets))
	for name, set := range b.sets {
		if known != nil && !known[name] {
			continue
		}
		kept := make([]config.BrowserSessionEntry, 0, len(set))
		for _, e := range set {
			if l, ok := labels[e.ID]; ok {
				e.Label, e.DeviceKind = l[0], l[1]
			}
			kept = append(kept, e)
		}
		if len(kept) > 0 {
			next[name] = kept
		}
	}
	return next
}

// writeLocked writes sets as the whole file. Under mu.
func (b *BrowserSessionStore) writeLocked(sets map[string][]config.BrowserSessionEntry) error {
	if b.path == "" {
		return ErrBrowserSessionStoreClosed
	}
	return config.WriteBrowserSessionsFile(b.path, sets)
}

// endIDsLocked is the moment of ending (C-1 "Ending is ordered", item 1):
// the ids are marked ended and the view is published (refused from now on),
// their preview grants are revoked and their sockets taken out of the
// registry and closed through their non-blocking handles. No file write.
func (b *BrowserSessionStore) endIDsLocked(ids []string) {
	if len(ids) == 0 {
		return
	}
	for _, id := range ids {
		b.ended[id] = struct{}{}
	}
	b.publishLocked()
	b.revokeAndClose(ids)
	b.memMu.Lock()
	for _, id := range ids {
		delete(b.labels, id)
	}
	b.memMu.Unlock()
	for _, id := range ids {
		b.lastUsed.Delete(id)
	}
}

// revokeAndClose revokes the preview grants of ids and closes their sockets.
// It takes revMu, then sockMu; callers hold the registry lock or (expiry)
// no store lock.
func (b *BrowserSessionStore) revokeAndClose(ids []string) {
	b.revMu.Lock()
	for _, id := range ids {
		for _, revoke := range b.revokers {
			revoke(id)
		}
	}
	b.revMu.Unlock()
	b.sockMu.Lock()
	for _, id := range ids {
		for _, s := range b.sockets[id] {
			s.close()
		}
		delete(b.sockets, id)
	}
	b.sockMu.Unlock()
}

// BrowserSessionOp is one operation that holds the registry lock from Begin
// to Done: local sign-in and password change (C-1 "Ending is ordered", item
// 2). The caller may take configMu inside it, never the other way round.
type BrowserSessionOp struct {
	b      *BrowserSessionStore
	events []BrowserSessionAuditEvent
	done   bool
}

// Begin takes the registry lock for one operation. The caller must call
// Done (deferred) to release it and write the audit entries.
func (b *BrowserSessionStore) Begin() *BrowserSessionOp {
	b.lockRegistry()
	return &BrowserSessionOp{b: b}
}

// Done releases the registry lock and writes the operation's audit entries.
// Calling it again does nothing.
func (op *BrowserSessionOp) Done() {
	if op.done {
		return
	}
	op.done = true
	op.b.mu.Unlock()
	op.b.emit(op.events)
}

// StagedBrowserSession is a new sign-in written to the file but not yet in
// effect: Commit puts it in effect, Rollback writes the file back to the
// set in memory. Used under the operation that staged it.
type StagedBrowserSession struct {
	op       *BrowserSessionOp
	username string
	entry    config.BrowserSessionEntry
	next     map[string][]config.BrowserSessionEntry
	plan     config.BrowserSessionAdmission
	now      time.Time
}

// StageAdmit writes the file with username's new sign-in added (FR-078):
// expired entries are dropped and, with MaxBrowserSessions left, the first
// in the FR-091 order is evicted (last use read as a snapshot). Memory does
// not change: the sign-in counts only once Commit runs. A failed write
// changes nothing and is returned.
func (op *BrowserSessionOp) StageAdmit(username string, entry config.BrowserSessionEntry) (*StagedBrowserSession, error) {
	b := op.b
	now := BrowserSessionNow()
	next := b.copyLocked()
	set := next[username]
	plan := config.PlanBrowserSessionAdmission(set, now, b.LastUse, nil)
	drop := map[string]bool{plan.Evicted: plan.Evicted != ""}
	for _, id := range plan.Expired {
		drop[id] = true
	}
	kept := make([]config.BrowserSessionEntry, 0, len(set)+1)
	for _, e := range set {
		if !drop[e.ID] {
			kept = append(kept, e)
		}
	}
	next[username] = append(kept, entry)
	if err := b.writeLocked(next); err != nil {
		return nil, err
	}
	return &StagedBrowserSession{op: op, username: username, entry: entry, next: next, plan: plan, now: now}, nil
}

// Commit puts a staged sign-in in effect: the set in memory becomes what
// the file holds, the new sign-in counts as used now (FR-091), and the
// evicted sign-in ends (C-1 item 3: only once the write is saved).
func (s *StagedBrowserSession) Commit() {
	op, b := s.op, s.op.b
	b.sets = s.next
	b.publishLocked()
	b.lastUseCell(s.entry.ID).Store(s.now.UnixNano())
	ended := append([]string(nil), s.plan.Expired...)
	for _, id := range s.plan.Expired {
		op.events = append(op.events, BrowserSessionAuditEvent{
			Event: BrowserSignInEndedEvent, Username: s.username, ID: id, Cause: EndCauseExpiry, Saved: true,
		})
	}
	if s.plan.Evicted != "" {
		ended = append(ended, s.plan.Evicted)
		op.events = append(op.events, BrowserSessionAuditEvent{
			Event: BrowserSignInEndedEvent, Username: s.username, ID: s.plan.Evicted, Cause: EndCauseEviction, Saved: true,
		})
	}
	b.endIDsLocked(ended)
	op.events = append(op.events, BrowserSessionAuditEvent{
		Event: BrowserSignInCreatedEvent, Username: s.username, ID: s.entry.ID,
	})
}

// Rollback writes the file back to the set in memory, which the staged
// sign-in never entered. When that write fails too, the file keeps an
// entry whose cookie was never handed out (nobody can use it) and may miss
// the evicted one; the next successful write of any cause restores the
// in-memory set.
func (s *StagedBrowserSession) Rollback() error {
	b := s.op.b
	return b.writeLocked(b.copyLocked())
}

// End ends sign-ins of username in the C-1 item 1 order: the moment of
// ending (removed from the set in memory, refused, preview grants revoked,
// sockets closed), then one write of the file. When the write fails the
// ids stay refused and out of the set in memory, and
// ErrBrowserSessionEndNotSaved (wrapping the write error) is returned; the
// next successful write of any cause saves the change.
func (op *BrowserSessionOp) End(username string, ids []string, cause BrowserSessionEndCause) error {
	if len(ids) == 0 {
		return nil
	}
	b := op.b
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		drop[id] = true
	}
	sets := make(map[string][]config.BrowserSessionEntry, len(b.sets))
	for name, set := range b.sets {
		sets[name] = set
	}
	kept := make([]config.BrowserSessionEntry, 0, len(sets[username]))
	for _, e := range sets[username] {
		if !drop[e.ID] {
			kept = append(kept, e)
		}
	}
	if len(kept) == 0 {
		delete(sets, username)
	} else {
		sets[username] = kept
	}
	b.sets = sets
	b.endIDsLocked(ids)
	err := b.writeLocked(b.copyLocked())
	for _, id := range ids {
		op.events = append(op.events, BrowserSessionAuditEvent{
			Event: BrowserSignInEndedEvent, Username: username, ID: id, Cause: cause, Saved: err == nil,
		})
	}
	if err != nil {
		slog.Error("auth: browser sign-ins ended and refused, but the sign-in file could not be saved; "+
			"the next successful write saves the change, a restart before it brings them back",
			"username", username, "ids", ids, "cause", string(cause), "error", err)
		return fmt.Errorf("%w: %w", ErrBrowserSessionEndNotSaved, err)
	}
	return nil
}

// EndAll ends every unexpired sign-in of username, as End does (password
// change, FR-083). It returns the ids it ended.
func (op *BrowserSessionOp) EndAll(username string, cause BrowserSessionEndCause) ([]string, error) {
	now := BrowserSessionNow()
	var ids []string
	for _, e := range op.b.sets[username] {
		if e.ExpiredAt(now) {
			continue
		}
		ids = append(ids, e.ID)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	return ids, op.End(username, ids, cause)
}

// Admit adds a new sign-in in one step (sign-in through a provider, which
// has no config.json write): StageAdmit, then Commit.
func (b *BrowserSessionStore) Admit(username string, entry config.BrowserSessionEntry) error {
	op := b.Begin()
	defer op.Done()
	staged, err := op.StageAdmit(username, entry)
	if err != nil {
		return err
	}
	staged.Commit()
	return nil
}

// EndAndSave is a one-step BrowserSessionOp.End (End, sign-out-others, Sign
// out).
func (b *BrowserSessionStore) EndAndSave(username string, ids []string, cause BrowserSessionEndCause) error {
	op := b.Begin()
	defer op.Done()
	return op.End(username, ids, cause)
}

// RegisterSocket admits a live connection of sign-in id. Holding the socket
// registry lock, it checks the published view again (FR-095, C-1 item 6):
// an end publishes the view before it takes that lock, so the socket is
// either registered before the end (and closed by it) or refused here.
// closeFn is the socket's close handle: it is called at most once, with a
// store lock held; it must not block and must not write to the connection
// (FR-084). ok is false when the socket must not be admitted; the caller
// refuses it at the handshake.
func (b *BrowserSessionStore) RegisterSocket(
	id, username string, expiresAt time.Time, closeFn func(),
) (unregister func(), ok bool) {
	b.ensureSweeper()
	b.sockMu.Lock()
	defer b.sockMu.Unlock()
	if b.IsEnded(id) || !BrowserSessionNow().Before(expiresAt) {
		return func() {}, false
	}
	b.nextSock++
	key := b.nextSock
	if b.sockets[id] == nil {
		b.sockets[id] = map[uint64]browserSocket{}
	}
	b.sockets[id][key] = browserSocket{username: username, expiresAt: expiresAt, close: closeFn}
	return func() {
		b.sockMu.Lock()
		defer b.sockMu.Unlock()
		if set := b.sockets[id]; set != nil {
			delete(set, key)
			if len(set) == 0 {
				delete(b.sockets, id)
			}
		}
	}, true
}

// ensureSweeper starts the expiry check once: every second it closes the
// sockets of sign-ins past their 24 hours.
func (b *BrowserSessionStore) ensureSweeper() {
	b.sweepOnce.Do(func() {
		go func() {
			t := time.NewTicker(browserSessionSweepInterval)
			defer t.Stop()
			for range t.C {
				b.SweepExpired()
			}
		}()
	})
}

// SweepExpired ends by expiry every sign-in whose 24-hour mark has passed,
// with or without a live socket (FR-084, FR-088). For each such id, once, it
// revokes the preview grants, closes the sockets and writes one
// browser_sign_in.ended entry with cause expiry: an idle socket closes
// without a new request, and a sign-in without a socket is audited too. It
// reads the published view and works under the socket registry's own lock;
// it never takes the registry lock, so a slow file write cannot delay it.
// Expiry needs no write (C-1 item 4): the entry is refused by its issue time
// and the next write prunes it. Ids already ended by another cause are
// skipped. Exported so a test can drive it with a controlled clock.
func (b *BrowserSessionStore) SweepExpired() {
	now := BrowserSessionNow()
	v := b.published()
	var ids []string
	var events []BrowserSessionAuditEvent
	b.sockMu.Lock()
	swept := map[string]struct{}{}
	add := func(username, id string) {
		if _, dup := swept[id]; dup {
			return
		}
		swept[id] = struct{}{}
		if _, done := b.expirySwept[id]; done {
			return
		}
		ids = append(ids, id)
		events = append(events, BrowserSessionAuditEvent{
			Event: BrowserSignInEndedEvent, Username: username, ID: id, Cause: EndCauseExpiry, Saved: true,
		})
	}
	for name, set := range v.sets {
		for _, e := range set {
			if _, gone := v.ended[e.ID]; !gone && e.ExpiredAt(now) {
				add(name, e.ID)
			}
		}
	}
	for id, set := range b.sockets {
		for _, s := range set {
			if !now.Before(s.expiresAt) {
				add(s.username, id)
				break
			}
		}
	}
	// Only ids still expired in the set or the socket registry are kept, so
	// the record shrinks as writes prune the entries.
	//
	// Known limit, accepted (CA 2026-12-06 Q3, addendum 7 Dec 14:18Z): after
	// a restart, an expired sign-in not yet pruned may get its expiry event a
	// second time, because this dedupe record (and endedAudited) lives in
	// memory only.
	b.expirySwept = swept
	b.sockMu.Unlock()
	if len(ids) == 0 {
		return
	}
	b.revokeAndClose(ids)
	b.emit(events)
}

// browserSessionSet is one account with its sign-ins from the published
// view. sessions is shared and must not be changed.
type browserSessionSet struct {
	user     *config.UserConfig
	sessions []config.BrowserSessionEntry
}

// setsFor pairs each configured account with its sign-ins from the
// published view; compares then run on them outside any lock.
func (b *BrowserSessionStore) setsFor(users []config.UserConfig) []browserSessionSet {
	v := b.published()
	out := make([]browserSessionSet, 0, len(users))
	for i := range users {
		if set := v.sets[users[i].Username]; len(set) > 0 {
			out = append(out, browserSessionSet{user: &users[i], sessions: set})
		}
	}
	return out
}

// --- Test seams of the sign-in file write (spec FR-099, was FR-102) ----------

// browserSessionLockHook, when set, is called on the acquiring goroutine
// before every take of a store's registry lock (lock hooks, spec order 13).
var browserSessionLockHook atomic.Pointer[func()]

// lockRegistry takes the session registry lock. Every take goes through it,
// so the lock hook sees each acquisition.
func (b *BrowserSessionStore) lockRegistry() {
	if hook := browserSessionLockHook.Load(); hook != nil {
		(*hook)()
	}
	b.mu.Lock()
}

// SetBrowserSessionRegistryLockHookForTest installs fn, called on the
// acquiring goroutine before every take of the session registry lock of any
// store, so a test can record which goroutines take it (FR-084, FR-091:
// none on the socket-I/O goroutines or the request path). nil removes it;
// the returned function restores the previous hook. Not for parallel tests.
// No production path sets it.
func SetBrowserSessionRegistryLockHookForTest(fn func()) (restore func()) {
	var next *func()
	if fn != nil {
		next = &fn
	}
	prev := browserSessionLockHook.Swap(next)
	return func() { browserSessionLockHook.Store(prev) }
}

// BrowserSessionWriteAttempt is one write of the sign-in file the seam saw.
type BrowserSessionWriteAttempt struct {
	Failed bool // the seam made it fail; the file was left untouched
}

var browserSessionWriteSeam struct {
	sync.Mutex
	installed bool
	fail      bool
	hold      <-chan struct{}
	held      chan struct{}
	attempts  []BrowserSessionWriteAttempt
}

// errBrowserSessionWriteSeam is the failure the seam injects.
var errBrowserSessionWriteSeam = errors.New("browser sign-in file write failed (test seam)")

// installBrowserSessionWriteSeamLocked sets the config write hook once; it reads
// the seam state on every write of the sign-in file.
func installBrowserSessionWriteSeamLocked() {
	if browserSessionWriteSeam.installed {
		return
	}
	browserSessionWriteSeam.installed = true
	config.SetBrowserSessionsWriteHookForTest(func() error {
		browserSessionWriteSeam.Lock()
		hold, held := browserSessionWriteSeam.hold, browserSessionWriteSeam.held
		browserSessionWriteSeam.Unlock()
		if hold != nil {
			select {
			case held <- struct{}{}:
			default:
			}
			<-hold
		}
		browserSessionWriteSeam.Lock()
		defer browserSessionWriteSeam.Unlock()
		browserSessionWriteSeam.attempts = append(browserSessionWriteSeam.attempts,
			BrowserSessionWriteAttempt{Failed: browserSessionWriteSeam.fail})
		if browserSessionWriteSeam.fail {
			return errBrowserSessionWriteSeam
		}
		return nil
	})
}

// clearBrowserSessionWriteSeam removes every seam (tests call the restore
// functions in t.Cleanup).
func clearBrowserSessionWriteSeam() {
	config.SetBrowserSessionsWriteHookForTest(nil)
	browserSessionWriteSeam.Lock()
	browserSessionWriteSeam.installed = false
	browserSessionWriteSeam.fail = false
	browserSessionWriteSeam.hold = nil
	browserSessionWriteSeam.held = nil
	browserSessionWriteSeam.attempts = nil
	browserSessionWriteSeam.Unlock()
}

// SetBrowserSessionWriteFailureForTest installs the failing-write seam on
// every write of the sign-in file (sign-in, its rollback, end, sign-out,
// password change and the start-up migration): with fail true each write fails and
// leaves the file untouched; every attempt is recorded either way
// (BrowserSessionWriteAttemptsForTest). config.json writes are not touched.
// Call again to change fail; the returned function removes all seams. Not
// for parallel tests. No production path sets it.
func SetBrowserSessionWriteFailureForTest(fail bool) (restore func()) {
	browserSessionWriteSeam.Lock()
	browserSessionWriteSeam.fail = fail
	installBrowserSessionWriteSeamLocked()
	browserSessionWriteSeam.Unlock()
	return clearBrowserSessionWriteSeam
}

// SetBrowserSessionWriteHoldForTest installs the barrier seam (spec order 13): every write of the sign-in file first signals on the returned
// held channel (buffered, one slot; a signal is dropped when it is full) and
// then waits until release is closed, with the registry lock held, as a
// slow disk would. The returned function removes all seams. Not for
// parallel tests. No production path sets it.
func SetBrowserSessionWriteHoldForTest(release <-chan struct{}) (held <-chan struct{}, restore func()) {
	ch := make(chan struct{}, 1)
	browserSessionWriteSeam.Lock()
	browserSessionWriteSeam.hold = release
	browserSessionWriteSeam.held = ch
	installBrowserSessionWriteSeamLocked()
	browserSessionWriteSeam.Unlock()
	return ch, clearBrowserSessionWriteSeam
}

// BrowserSessionWriteAttemptsForTest returns the attempts recorded since a
// seam was installed.
func BrowserSessionWriteAttemptsForTest() []BrowserSessionWriteAttempt {
	browserSessionWriteSeam.Lock()
	defer browserSessionWriteSeam.Unlock()
	return append([]BrowserSessionWriteAttempt(nil), browserSessionWriteSeam.attempts...)
}

// Package browsersession is the browser sign-in store of the signed-in
// browsers feature (#1096, docs/internal/specs/signed-in-browsers-spec.md,
// C-1 "Storage" and "Ending is ordered").
//
// The sign-ins of every account live in their own file,
// $OMNIPUS_HOME/browser_sessions.json (FR-100). This package is its only
// reader and writer; it never reads or writes config.json. The set is held
// in memory under one lock (the session registry lock) and published as an
// immutable copy that authentication reads without taking the lock. Last
// use is a per-entry atomic value kept in memory only (FR-091, Q113 B).
package browsersession

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

const (
	// FileName is the sign-in store's file under $OMNIPUS_HOME (FR-100).
	FileName = "browser_sessions.json"
	// MaxPerUser is the cap of browser sign-ins per account (FR-078, Q1 A).
	MaxPerUser = 10
	// Lifetime is the sign-in lifetime counted from issued_at (FR-079, Q112 A).
	Lifetime = 24 * time.Hour

	fileVersion = 1
	idBytes     = 12 // 16 base64url characters (FR-077)
	secretBytes = 32 // 43 base64url characters, as MintSessionToken
)

// End causes written to the audit log (FR-088).
const (
	CauseEnd            = "end"
	CauseSignOutOthers  = "sign_out_others"
	CauseSignOut        = "sign_out"
	CausePasswordChange = "password_change"
	CauseEviction       = "eviction"
	CauseExpiry         = "expiry"
)

// causeRemovedAccount marks the end of a live entry pruned because its
// account no longer exists (C-1 "A removed user"). It is passed to OnEnded
// only and is not one of the audited causes above.
const causeRemovedAccount = "removed_account"

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16}$`)

// ValidID reports whether id has the sign-in id shape (FR-077).
func ValidID(id string) bool { return idPattern.MatchString(id) }

// Entry is one browser sign-in. Every field but lastUse and endHandled is
// immutable after creation.
type Entry struct {
	ID         string
	User       string
	Hash       [sha256.Size]byte // SHA-256 of the cookie's random secret (FR-077)
	IssuedAt   time.Time
	Label      string
	DeviceKind string

	lastUse    atomic.Int64 // unix nanoseconds; 0 = not used since start
	endHandled atomic.Bool  // expiry handled once (FR-084, FR-092)
}

// ExpiresAt is IssuedAt plus the lifetime.
func (e *Entry) ExpiresAt() time.Time { return e.IssuedAt.Add(Lifetime) }

// ExpiredAt reports whether the entry is refused at now (exactly 24 h old is
// refused, D-6 row 3).
func (e *Entry) ExpiredAt(now time.Time) bool { return !now.Before(e.ExpiresAt()) }

// matches reports whether secret is the sign-in's secret, in constant time.
// A fast digest is enough because the secret is 32 random bytes, not a
// password somebody chose.
func (e *Entry) matches(secret string) bool {
	digest := sha256.Sum256([]byte(secret))
	return subtle.ConstantTimeCompare(digest[:], e.Hash[:]) == 1
}

// LastUse returns the in-memory last use, ok=false when none since start.
func (e *Entry) LastUse() (time.Time, bool) {
	n := e.lastUse.Load()
	if n == 0 {
		return time.Time{}, false
	}
	return time.Unix(0, n), true
}

// Touch records a use (FR-091): an atomic store, no lock, no file write.
func (e *Entry) Touch(now time.Time) { e.lastUse.Store(now.UnixNano()) }

// Ended names one ended sign-in.
type Ended struct {
	User  string
	ID    string
	Cause string
}

// Hooks connect the store to the gateway. OnEnded runs under the registry
// lock (or, for expiry, without it) right after the ids stop being accepted
// and before any file write; for the entries of a removed account it runs
// after the write that pruned them, once the lock is released. It must not
// block or write to a socket (FR-084, FR-095). OnSaved runs after the
// write with its outcome; OnCreated after a sign-in is saved and published. UserExists prunes entries of removed
// accounts at the next write; nil keeps every account. OnPublished runs
// after the file load and after every operation, never under the registry
// lock, so the gateway can time the next expiry end (FR-088, FR-092).
type Hooks struct {
	OnEnded     func([]Ended)
	OnSaved     func(ended []Ended, saved bool)
	OnCreated   func(user, id string)
	UserExists  func(user string) bool
	OnPublished func()
	// CandidateCompared runs once per secret comparison in VerifyCandidate,
	// match or miss, so a test can count them; nil in the gateway.
	CandidateCompared func()
	// Now is the store's clock; nil means time.Now.
	Now func() time.Time
}

// Store is the in-memory sign-in set of one gateway with its file.
type Store struct {
	path  string
	hooks Hooks
	now   func() time.Time

	loadOnce sync.Once

	mu  sync.Mutex          // the session registry lock (C-1)
	set map[string][]*Entry // by account; may hold expired entries until the next write

	snap atomic.Pointer[map[string]*Entry] // published: id -> live-or-expired entry
}

// New returns the store for home. The file is read once, on first use.
func New(home string, hooks Hooks) *Store {
	s := &Store{path: filepath.Join(home, FileName), hooks: hooks, now: time.Now, set: map[string][]*Entry{}}
	if hooks.Now != nil {
		s.now = hooks.Now
	}
	empty := map[string]*Entry{}
	s.snap.Store(&empty)
	return s
}

// Path is the store's file path.
func (s *Store) Path() string { return s.path }

// fileEntry and fileDoc are the on-disk shape (C-1 Storage). The file is
// never served or read by the SPA.
type fileEntry struct { // not-wire-format: gateway-private persisted store, never crosses the SPA boundary
	ID         string `json:"id"`
	Hash       string `json:"hash"`
	IssuedAt   string `json:"issued_at"`
	Label      string `json:"label"`
	DeviceKind string `json:"device_kind"`
}

type fileDoc struct { // not-wire-format: gateway-private persisted store, never crosses the SPA boundary
	Version int                    `json:"version"`
	Users   map[string][]fileEntry `json:"users"`
}

func (s *Store) ensureLoaded() {
	s.loadOnce.Do(func() {
		set, err := readFile(s.path)
		if err != nil {
			// FR-100: logged with path and error kind only; an empty set.
			slog.Error("browser sign-ins: the sign-in file could not be read; every browser must sign in again",
				"path", s.path, "error_kind", errorKind(err))
			set = map[string][]*Entry{}
		}
		s.mu.Lock()
		s.set = set
		s.publishLocked()
		s.mu.Unlock()
		if s.hooks.OnPublished != nil {
			s.hooks.OnPublished()
		}
	})
}

func errorKind(err error) string {
	var syn *json.SyntaxError
	switch {
	case errors.As(err, &syn):
		return "invalid_json"
	case errors.Is(err, os.ErrPermission):
		return "permission"
	case errors.Is(err, errInvalidShape):
		return "invalid_shape"
	default:
		return "read_error"
	}
}

var errInvalidShape = errors.New("invalid sign-in file shape")

func readFile(path string) (map[string][]*Entry, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string][]*Entry{}, nil // no sign-ins yet; no migration (Q1 A)
	}
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var doc fileDoc
	if err := dec.Decode(&doc); err != nil {
		var syn *json.SyntaxError
		if errors.As(err, &syn) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %w", errInvalidShape, err)
	}
	if doc.Version != fileVersion || doc.Users == nil {
		return nil, errInvalidShape
	}
	set := make(map[string][]*Entry, len(doc.Users))
	seen := map[string]bool{}
	for user, list := range doc.Users {
		entries := make([]*Entry, 0, len(list))
		for _, fe := range list {
			issued, err := time.Parse(time.RFC3339, fe.IssuedAt)
			hash, hashOK := parseHash(fe.Hash)
			if err != nil || !ValidID(fe.ID) || !hashOK || fe.Label == "" || fe.DeviceKind == "" || seen[fe.ID] {
				return nil, errInvalidShape
			}
			seen[fe.ID] = true
			entries = append(entries, &Entry{
				ID: fe.ID, User: user, Hash: hash, IssuedAt: issued.UTC(),
				Label: fe.Label, DeviceKind: fe.DeviceKind,
			})
		}
		set[user] = entries
	}
	return set, nil
}

// parseHash reads a stored digest: exactly 64 hex characters.
func parseHash(s string) (hash [sha256.Size]byte, ok bool) {
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != len(hash) {
		return hash, false
	}
	copy(hash[:], raw)
	return hash, true
}

// publishLocked replaces the published copy. Caller holds s.mu.
func (s *Store) publishLocked() {
	m := make(map[string]*Entry)
	for _, list := range s.set {
		for _, e := range list {
			m[e.ID] = e
		}
	}
	s.snap.Store(&m)
}

// lookup reads the published copy (no lock).
func (s *Store) lookup(id string) *Entry {
	return (*s.snap.Load())[id]
}

// AuthResult is the outcome of Authenticate.
type AuthResult int

const (
	AuthNone    AuthResult = iota // no usable sign-in (malformed, unknown, wrong secret)
	AuthOK                        // a live sign-in
	AuthExpired                   // a known id past its lifetime (no compare made)
)

// SplitCookie parses "<id>.<secret>" (FR-077). ok=false for every other form.
func SplitCookie(v string) (id, secret string, ok bool) {
	id, secret, found := strings.Cut(v, ".")
	if !found || secret == "" || strings.Contains(secret, ".") || !ValidID(id) {
		return "", "", false
	}
	return id, secret, true
}

// Authenticate resolves a cookie value without taking the registry lock: a
// lookup by id in the published set, then at most one digest compare
// (FR-077). A malformed value or unknown id costs no compare. A known id past
// its lifetime is refused without a compare and its end is handled once
// (FR-079, FR-084).
func (s *Store) Authenticate(cookie string) (*Entry, AuthResult) {
	s.ensureLoaded()
	id, secret, ok := SplitCookie(cookie)
	if !ok {
		return nil, AuthNone
	}
	e := s.lookup(id)
	if e == nil {
		return nil, AuthNone
	}
	now := s.now()
	if e.ExpiredAt(now) {
		s.HandleExpired(e)
		return nil, AuthExpired
	}
	if !e.matches(secret) {
		return nil, AuthNone
	}
	e.Touch(now)
	return e, AuthOK
}

// VerifyCandidate checks one cookie value for the planted-cookie recovery
// (FR-086): verified by its secret, never by the id alone; an expired entry
// is not valid. It reports whether a secret compare was made.
func (s *Store) VerifyCandidate(cookie string) (e *Entry, compared bool) {
	s.ensureLoaded()
	id, secret, ok := SplitCookie(cookie)
	if !ok {
		return nil, false
	}
	e = s.lookup(id)
	if e == nil || e.ExpiredAt(s.now()) {
		return nil, false
	}
	matched := e.matches(secret)
	if s.hooks.CandidateCompared != nil {
		s.hooks.CandidateCompared()
	}
	if !matched {
		return nil, true
	}
	return e, true
}

// IsLivePublished reports whether id is live in the set published so far,
// with one atomic read: no file load and no lock, so a grant store or the
// socket registry may call it under its own lock (FR-095, C-1 item 6).
// Before the first load has published, the set is empty and every id is
// not live (deny-by-default).
// A nil store or a nil published pointer also answers false.
func (s *Store) IsLivePublished(id string) bool {
	if s == nil {
		return false
	}
	m := s.snap.Load()
	if m == nil {
		return false
	}
	e := (*m)[id]
	return e != nil && !e.ExpiredAt(s.now())
}

// Get returns the published entry for id (live or expired), or nil.
func (s *Store) Get(id string) *Entry {
	s.ensureLoaded()
	return s.lookup(id)
}

// HandleExpired runs the expiry end of e once: no file write (C-1 item 4),
// the hooks revoke its grants and close its sockets.
func (s *Store) HandleExpired(e *Entry) {
	if e == nil || !e.endHandled.CompareAndSwap(false, true) {
		return
	}
	ended := []Ended{{User: e.User, ID: e.ID, Cause: CauseExpiry}}
	if s.hooks.OnEnded != nil {
		s.hooks.OnEnded(ended)
	}
	if s.hooks.OnSaved != nil {
		// An expiry end needs no file write, so it has no failed write and
		// is audited saved: true (FR-088).
		s.hooks.OnSaved(ended, true)
	}
}

// NextExpiry returns the earliest end of lifetime among the published
// entries whose expiry end has not run yet, with one atomic read and no
// lock; ok is false when there is none (FR-088, FR-092).
func (s *Store) NextExpiry() (next time.Time, ok bool) {
	for _, e := range *s.snap.Load() {
		if e.endHandled.Load() {
			continue
		}
		if at := e.ExpiresAt(); !ok || at.Before(next) {
			next, ok = at, true
		}
	}
	return next, ok
}

// Expired returns the published entries past their lifetime at now.
func (s *Store) Expired() []*Entry {
	now := s.now()
	var out []*Entry
	for _, e := range *s.snap.Load() {
		if e.ExpiredAt(now) {
			out = append(out, e)
		}
	}
	return out
}

// Do runs fn holding the session registry lock. op is "sign-in",
// "password-change", "end", "sign-out-others" or "sign-out"; site names the
// acquisition site for the lock hook.
func (s *Store) Do(op, site string, fn func(tx *Tx) error) error {
	s.ensureLoaded()
	recordLock("request", site)
	tx := &Tx{s: s, op: op}
	err := s.doLocked(tx, fn)
	// Expired entries a new sign-in dropped from the set end here, outside
	// the registry lock; HandleExpired runs each end once (FR-088, FR-092).
	for _, e := range tx.expiredDropped {
		s.HandleExpired(e)
	}
	// Live entries of removed accounts that the prune dropped end here too,
	// outside the registry lock: their grants are revoked and their sockets
	// closed like any other ended sign-in (FR-092, FR-084, C-1 "A removed
	// user").
	if len(tx.pruned) > 0 && s.hooks.OnEnded != nil {
		s.hooks.OnEnded(tx.pruned)
	}
	if s.hooks.OnPublished != nil {
		s.hooks.OnPublished()
	}
	return err
}

func (s *Store) doLocked(tx *Tx, fn func(tx *Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return fn(tx)
}

// Tx is an operation holding the registry lock.
type Tx struct {
	s  *Store
	op string
	// expiredDropped holds the expired entries whose expiry end has not run
	// and that a committed sign-in left out of the set; Do ends them after
	// the lock is released (FR-088, FR-092).
	expiredDropped []*Entry
	// pruned holds the live entries of removed accounts that a write
	// dropped from the set; Do ends them after the lock is released
	// (C-1 "A removed user").
	pruned []Ended
}

// Barrier is the test-only registry-lock barrier point of this operation
// (FR-091 seam): the operation holds the lock here after its password check.
func (tx *Tx) Barrier() { registryLockBarrier(tx.op) }

// Live returns the user's live sign-ins.
func (tx *Tx) Live(user string) []*Entry {
	now := tx.s.now()
	var out []*Entry
	for _, e := range tx.s.set[user] {
		if !e.ExpiredAt(now) {
			out = append(out, e)
		}
	}
	return out
}

// Lookup returns the user's live sign-in id, or nil.
func (tx *Tx) Lookup(user, id string) *Entry {
	for _, e := range tx.Live(user) {
		if e.ID == id {
			return e
		}
	}
	return nil
}

// Pending is a sign-in whose file write is saved but which is not yet
// published. Commit publishes it; Abort restores the file to the set.
type Pending struct {
	tx      *Tx
	user    string
	list    []*Entry
	entry   *Entry
	evicted []Ended
	// Cookie is the plaintext "<id>.<secret>" for the browser; never stored.
	Cookie string
}

// Entry returns the new sign-in.
func (p *Pending) Entry() *Entry { return p.entry }

// PrepareSignIn builds the new set (expired pruned, the FR-091 first entry
// evicted when 10 remain) and writes it as one file write (FR-078). Nothing
// is published and nothing ends until Commit; a failed write changes
// nothing.
func (tx *Tx) PrepareSignIn(user, label, kind string) (*Pending, error) {
	s := tx.s
	now := s.now()
	id, err := tx.newID()
	if err != nil {
		return nil, err
	}
	secret, err := randomString(secretBytes)
	if err != nil {
		return nil, err
	}
	live := tx.Live(user)
	var evicted []Ended
	if len(live) >= MaxPerUser {
		order := evictionOrder(live)
		drop := map[string]bool{}
		for _, e := range order[:len(live)-MaxPerUser+1] {
			drop[e.ID] = true
			evicted = append(evicted, Ended{User: user, ID: e.ID, Cause: CauseEviction})
		}
		kept := live[:0:0]
		for _, e := range live {
			if !drop[e.ID] {
				kept = append(kept, e)
			}
		}
		live = kept
	}
	entry := &Entry{
		ID: id, User: user, Hash: sha256.Sum256([]byte(secret)), IssuedAt: now.UTC().Truncate(time.Second),
		Label: label, DeviceKind: kind,
	}
	entry.Touch(now) // issuance counts as use (FR-091)
	list := append(append([]*Entry{}, live...), entry)
	next := tx.withUser(user, list)
	if err := s.write(next); err != nil {
		return nil, err
	}
	return &Pending{tx: tx, user: user, list: list, entry: entry, evicted: evicted, Cookie: id + "." + secret}, nil
}

// Commit publishes the saved sign-in and ends the evicted one (C-1 item 3).
func (p *Pending) Commit() {
	s := p.tx.s
	now := s.now()
	for _, e := range s.set[p.user] {
		if e.ExpiredAt(now) && !e.endHandled.Load() {
			p.tx.expiredDropped = append(p.tx.expiredDropped, e)
		}
	}
	s.set[p.user] = p.list
	p.tx.pruneUnknownLocked()
	s.publishLocked()
	if len(p.evicted) > 0 {
		if s.hooks.OnEnded != nil {
			s.hooks.OnEnded(p.evicted)
		}
		if s.hooks.OnSaved != nil {
			s.hooks.OnSaved(p.evicted, true)
		}
	}
	if s.hooks.OnCreated != nil {
		s.hooks.OnCreated(p.user, p.entry.ID)
	}
}

// Abort rewrites the file from the unchanged in-memory set, so a failed
// config.json write leaves no half state (C-1 item 2, R4-MAJ-003).
func (p *Pending) Abort() {
	s := p.tx.s
	if err := s.write(s.set); err != nil {
		slog.Error("browser sign-ins: restoring the sign-in file after a failed sign-in did not save; the next write corrects it",
			"account", p.user, "path", s.path, "error_kind", errorKind(err))
	}
}

// End ends the given ids of user (C-1 item 1): they stop being accepted at
// once (published), the hooks revoke grants and close sockets, then the file
// is written. Ids that are not live are ignored. saveErr is the write error;
// the ids stay ended either way (FR-099).
func (tx *Tx) End(user string, ids []string, cause string) (ended []Ended, saveErr error) {
	s := tx.s
	drop := map[string]bool{}
	for _, id := range ids {
		drop[id] = true
	}
	var kept []*Entry
	for _, e := range s.set[user] {
		if drop[e.ID] && !e.ExpiredAt(s.now()) {
			ended = append(ended, Ended{User: user, ID: e.ID, Cause: cause})
			continue
		}
		kept = append(kept, e)
	}
	if len(ended) == 0 {
		// Nothing ended: no write, so a call that ends nothing answers
		// success even while writes fail (spec line 808). An earlier unsaved
		// removal is saved by the next write of any cause, never retried
		// here (FR-099).
		return nil, nil
	}
	if kept == nil {
		kept = []*Entry{}
	}
	if len(ended) > 0 {
		s.set[user] = kept
		s.publishLocked()
		if s.hooks.OnEnded != nil {
			s.hooks.OnEnded(ended)
		}
	}
	saveErr = s.write(s.set)
	if saveErr != nil {
		ids := make([]string, 0, len(ended))
		for _, e := range ended {
			ids = append(ids, e.ID)
		}
		slog.Error("browser sign-ins: ended sign-ins stay refused, but their removal could not be saved",
			"account", user, "ids", ids, "cause", cause, "error_kind", errorKind(saveErr))
	} else {
		tx.pruneUnknownLocked()
	}
	if len(ended) > 0 && s.hooks.OnSaved != nil {
		s.hooks.OnSaved(ended, saveErr == nil)
	}
	return ended, saveErr
}

// EndAllExcept ends every live sign-in of user but keep ("" ends all).
func (tx *Tx) EndAllExcept(user, keep, cause string) ([]Ended, error) {
	var ids []string
	for _, e := range tx.Live(user) {
		if e.ID != keep {
			ids = append(ids, e.ID)
		}
	}
	return tx.End(user, ids, cause)
}

func (tx *Tx) withUser(user string, list []*Entry) map[string][]*Entry {
	next := make(map[string][]*Entry, len(tx.s.set)+1)
	for u, l := range tx.s.set {
		next[u] = l
	}
	next[user] = list
	return next
}

func (tx *Tx) newID() (string, error) {
	for range 8 {
		id, err := randomString(idBytes)
		if err != nil {
			return "", err
		}
		if tx.s.lookup(id) == nil {
			return id, nil
		}
	}
	return "", errors.New("browser sign-ins: could not pick an unused id")
}

func randomString(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("browser sign-ins: rand: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// evictionOrder sorts entries first-ended-first (FR-091): no last use since
// start by issued_at; then by last use; ties by issued_at, then id. The last
// uses are read once, as a snapshot, while the registry lock is held.
func evictionOrder(entries []*Entry) []*Entry {
	type row struct {
		e    *Entry
		used int64
	}
	rows := make([]row, len(entries))
	for i, e := range entries {
		rows[i] = row{e: e, used: e.lastUse.Load()}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if (a.used == 0) != (b.used == 0) {
			return a.used == 0
		}
		if a.used != b.used {
			return a.used < b.used
		}
		if !a.e.IssuedAt.Equal(b.e.IssuedAt) {
			return a.e.IssuedAt.Before(b.e.IssuedAt)
		}
		return a.e.ID < b.e.ID
	})
	out := make([]*Entry, len(rows))
	for i, r := range rows {
		out[i] = r.e
	}
	return out
}

// pruneUnknownLocked drops the entries of accounts that no longer exist
// (C-1 "A removed user") and publishes the set without them. Each dropped
// entry is queued on tx to end once, after the registry lock is released:
// an expired one through HandleExpired, a live one through OnEnded, so its
// grants are revoked and its sockets closed (FR-092, FR-084). Caller holds
// s.mu.
func (tx *Tx) pruneUnknownLocked() {
	s := tx.s
	if s.hooks.UserExists == nil {
		return
	}
	now := s.now()
	changed := false
	for u, list := range s.set {
		if s.hooks.UserExists(u) {
			continue
		}
		for _, e := range list {
			if e.ExpiredAt(now) {
				if !e.endHandled.Load() {
					tx.expiredDropped = append(tx.expiredDropped, e)
				}
				continue
			}
			if e.endHandled.CompareAndSwap(false, true) {
				tx.pruned = append(tx.pruned, Ended{User: u, ID: e.ID, Cause: causeRemovedAccount})
			}
		}
		delete(s.set, u)
		changed = true
	}
	if changed {
		s.publishLocked()
	}
}

// write saves set as the whole file (0600, atomic), leaving out expired
// entries and accounts that no longer exist. Caller holds s.mu.
func (s *Store) write(set map[string][]*Entry) error {
	now := s.now()
	doc := fileDoc{Version: fileVersion, Users: map[string][]fileEntry{}}
	for user, list := range set {
		if s.hooks.UserExists != nil && !s.hooks.UserExists(user) {
			continue
		}
		out := make([]fileEntry, 0, len(list))
		for _, e := range list {
			if e.ExpiredAt(now) {
				continue
			}
			out = append(out, fileEntry{
				ID: e.ID, Hash: hex.EncodeToString(e.Hash[:]), IssuedAt: e.IssuedAt.UTC().Format(time.RFC3339),
				Label: e.Label, DeviceKind: e.DeviceKind,
			})
		}
		doc.Users[user] = out
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("browser sign-ins: encode: %w", err)
	}
	if failNextWrite() {
		return fmt.Errorf("browser sign-ins: write %s: %w", s.path, errWriteRefusedForTest)
	}
	holdWrite()
	if err := fileutil.WriteFileAtomic(s.path, data, 0o600); err != nil {
		return err
	}
	return nil
}

// LiveFor returns the live sign-ins of user from the published set, without
// the registry lock (the list never waits behind a file write).
func (s *Store) LiveFor(user string) []*Entry {
	s.ensureLoaded()
	now := s.now()
	var out []*Entry
	for _, e := range *s.snap.Load() {
		if e.User == user && !e.ExpiredAt(now) {
			out = append(out, e)
		}
	}
	return out
}

func (s *Store) liveCount(user string) int {
	n := 0
	now := s.now()
	for _, e := range *s.snap.Load() {
		if e.User == user && !e.ExpiredAt(now) {
			n++
		}
	}
	return n
}

// LiveCount reports how many live sign-ins user has in the published set.
func (s *Store) LiveCount(user string) int {
	s.ensureLoaded()
	return s.liveCount(user)
}

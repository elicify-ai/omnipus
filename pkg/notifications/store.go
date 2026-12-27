// Package notifications is the notification centre (#1604, notifications spec
// §8): one file-based, per-recipient store and the one router every producer
// calls (router.go). Each entry belongs to one recipient (a username).
//
// Storage layout (§15.2): one flat directory, $OMNIPUS_HOME/notifications/,
// holding per user u_<sha256 hex>.json (entries) and u_<same>.prefs.json
// (preferences, preferences.go). Each file stores the exact username, and a
// read verifies it. Every read-modify-write holds the store's process mutex and
// the cross-process sidecar lock (§15.3), and is written atomically through
// fileutil.WriteFileAtomic. Each saved change bumps the file's revision
// (§8.4.1); every entry carries the revision of its last change.
package notifications

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/pathsafe"
)

// notificationCap is the per-user count bound (§8.5). Only handled or
// informational entries are evicted to keep it; unresolved Needs-you entries
// are never evicted, so a file may hold more.
const notificationCap = 50

// retentionAge is the age rule (§8.5): an entry created this long ago or
// earlier is deleted, waiting Needs-you entries included. Quarantined corrupt
// files older than this are deleted by the same sweep.
const retentionAge = 30 * 24 * time.Hour

// Errors a store mutation returns. Callers map them: ErrNotFound → 404,
// ErrStoreUnwritable → 500 notification_store_unwritable (§7.3).
var (
	ErrNotFound        = errors.New("notifications: no such notification")
	ErrStoreUnwritable = errors.New("notifications: store could not be written")
	ErrStoreUnreadable = errors.New("notifications: store could not be read")
)

// Target is an entry's navigation target (§7.6), stored with the entry.
type Target struct { // not-wire-format: on-disk form; the wire form is gen.NotificationTarget (wire.go)
	Screen       string `json:"screen"`
	WorkspaceID  string `json:"workspace_id,omitempty"`
	SessionID    string `json:"session_id,omitempty"`
	TaskID       string `json:"task_id,omitempty"`
	RunID        string `json:"run_id,omitempty"`
	PlanID       string `json:"plan_id,omitempty"`
	AgentID      string `json:"agent_id,omitempty"`
	RootPath     string `json:"root_path,omitempty"`
	CollectionID string `json:"collection_id,omitempty"`
	ProviderID   string `json:"provider_id,omitempty"`
}

// Notification is the stored entry. Wire() projects it onto the contract type.
type Notification struct { // not-wire-format: on-disk entry; the wire form is gen.Notification (wire.go)
	Recipient    string `json:"recipient"`
	ID           string `json:"id"`
	Type         string `json:"type"`
	Category     string `json:"category,omitempty"`
	Title        string `json:"title"`
	Body         string `json:"body,omitempty"`
	Severity     string `json:"severity"`
	Read         bool   `json:"read"`
	CreatedAtMs  int64  `json:"created_at_ms"`
	UpdatedAtMs  int64  `json:"updated_at_ms,omitempty"`
	ResolvedAtMs int64  `json:"resolved_at_ms,omitempty"`
	// Revision is the recipient store's revision at this entry's last change.
	Revision    int64  `json:"revision"`
	WorkspaceID string `json:"workspace_id,omitempty"`
	// Target is where the entry navigates. When a caller leaves it nil the
	// store derives it from SessionID (chat) or AgentID (agent).
	Target *Target `json:"target,omitempty"`
	// CoalesceKey is the stable identity of a recurring event (§6): a new
	// event with the same key and kind updates the existing UNRESOLVED entry
	// in place instead of adding a row, and resolve triggers find entries by
	// it. Empty means always a new row.
	CoalesceKey string `json:"coalesce_key,omitempty"`
	// ScheduleID is internal routing data. It is not on the wire (§7.1:
	// schedule_id is removed).
	ScheduleID string `json:"schedule_id,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	AgentID    string `json:"agent_id,omitempty"`
	// Incident fields (§7.1, §14.3): set only on the system-wide provider and
	// resource kinds the incident tracker produces. Provider and every
	// Causes[].Provider are display names; ProviderID is the id.
	ProviderID        string          `json:"provider_id,omitempty"`
	Provider          string          `json:"provider,omitempty"`
	AffectedChatCount int             `json:"affected_chat_count,omitempty"`
	Causes            []IncidentCause `json:"causes,omitempty"`
	CausesOmitted     int             `json:"causes_omitted,omitempty"`
}

// recipientDoc is one recipient's entries file.
type recipientDoc struct { // not-wire-format: the per-user file of §8.4.1/§15.2, never sent to a client
	Username string         `json:"username"`
	Revision int64          `json:"revision"`
	Items    []Notification `json:"items"`
}

// Store is the per-user, file-backed notification store.
type Store struct {
	dir string
	mu  sync.Mutex
	// published is, per recipient, the highest store revision this store
	// has read from or saved to that recipient's file: the floor a
	// recovered document restarts above (recoveryRevision, catchUpLocked).
	// It lives in memory only, so it covers what this running process has
	// seen: after a restart it starts empty, and a file restored from an
	// older copy across a restart is not caught (known limit; a tab that
	// reconnects then still holds its old floor). Guarded by mu.
	published map[string]int64
}

// NewStore returns a store rooted at dir (e.g. $OMNIPUS_HOME/notifications).
// The directory is created on the first write.
func NewStore(dir string) *Store {
	return &Store{dir: dir}
}

// Dir returns the store directory.
func (s *Store) Dir() string { return s.dir }

// userHash is the lowercase hex SHA-256 of the exact username bytes (§15.2).
func userHash(username string) string {
	sum := sha256.Sum256([]byte(username))
	return hex.EncodeToString(sum[:])
}

// userFile returns the entries file of a recipient: u_<sha256 hex>.json.
func (s *Store) userFile(username string) string {
	return filepath.Join(s.dir, "u_"+userHash(username)+".json")
}

// prefsFile returns the preferences file of a recipient: u_<hex>.prefs.json.
func (s *Store) prefsFile(username string) string {
	return filepath.Join(s.dir, "u_"+userHash(username)+".prefs.json")
}

// sanitize maps a username to a filesystem-safe token. It is no longer used
// for file names — §15.2 names every per-user file by the SHA-256 of the
// username, and the sanitize-based files are not migrated (§31.1). It is kept
// only because the pre-landing tests TestSanitize_CrossPlatformSafety and
// TestSanitize_DifferentCaseUsernames_StayDistinct (store_test.go) still call
// it; their reconciliation is the test author's (reported, #1604 landing 1).
func sanitize(name string) string {
	if name == "" {
		return "_"
	}
	b := make([]byte, 0, len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9',
			c == '.', c == '_', c == '-':
			b = append(b, c)
		default:
			b = append(b, '_')
		}
	}
	safe, _ := pathsafe.SanitizeComponent(string(b))
	return safe
}

// withFileLock runs fn under the store's process mutex and the sidecar lock of
// path (§15.3). A failure to prepare the directory or
// the lock is a store-unwritable failure.
func (s *Store) withFileLock(path string, fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return fmt.Errorf("%w: create directory: %w", ErrStoreUnwritable, err)
	}
	var fnErr error
	lockErr := fileutil.WithFlock(fileutil.SidecarLockPath(path), func() error {
		fnErr = fn()
		return nil
	})
	if lockErr != nil {
		return fmt.Errorf("%w: lock %s: %w", ErrStoreUnwritable, filepath.Base(path), lockErr)
	}
	return fnErr
}

// readDoc reads a recipient's entries file. A missing file is an empty
// document. A file that cannot be parsed, or that names a different user
// (§15.2), is reported as bad=true with the reason; the caller decides whether
// to quarantine it.
func readDoc(path, username string) (doc recipientDoc, bad error, err error) {
	doc = recipientDoc{Username: username}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return doc, nil, nil
		}
		return doc, nil, fmt.Errorf("%w: %w", ErrStoreUnreadable, err)
	}
	var parsed recipientDoc
	if uerr := json.Unmarshal(data, &parsed); uerr != nil {
		return doc, fmt.Errorf("not a notification file: %w", uerr), nil
	}
	if parsed.Username != username {
		return doc, errors.New("the file names a different user"), nil
	}
	return parsed, nil, nil
}

// quarantine copies a bad entries file to <file>.corrupt-<unixnano> (§15.2,
// §8.5) and returns the copy's name. The bad file itself stays in place until
// the recovered document atomically replaces it (recoverBadDoc), so the path
// is never left empty: a failed save or a crash in between leaves the bad
// file, which the next attempt recovers again, never a missing file that
// would read as a fresh document at revision 0.
func quarantine(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	target := fmt.Sprintf("%s.corrupt-%d", path, time.Now().UnixNano())
	if err := fileutil.WriteFileAtomic(target, data, 0o600); err != nil {
		return "", err
	}
	return filepath.Base(target), nil
}

// recoveryRevision is the revision a recipient's document restarts at when
// its file could not be read and is replaced: the current Unix time in
// milliseconds, and at least floor+1, where floor is the highest revision
// known to have been published for that file (0 when none is known).
// Revisions otherwise only count writes up from 0, or from an earlier
// recovery value, so the time lies above every revision published from the
// lost file; the floor keeps that true when the clock has stepped back.
// Restarting at 0 instead would make every open tab, which applies only
// strictly newer lists (floor B), ignore the recovered list until the counter
// caught up.
func recoveryRevision(floor int64) int64 {
	return max(time.Now().UnixMilli(), floor+1)
}

// notePublishedLocked raises the recipient's known published revision to rev.
// Caller holds s.mu.
func (s *Store) notePublishedLocked(username string, rev int64) {
	if s.published == nil {
		s.published = map[string]int64{}
	}
	if rev > s.published[username] {
		s.published[username] = rev
	}
}

// recoverBadDoc quarantines a bad entries file (a copy) and then atomically
// replaces it with an empty document at the recovery revision, so the next
// read and every later write continue above everything published from the
// lost file — even when the caller then changes nothing. If the copy cannot
// be made, nothing is saved over the bad file: it is kept for the next
// attempt and the read or write fails with ErrStoreUnwritable, so a change
// makes no entry and pushes nothing (§8.2 step 6). A failure to save the
// recovered document is ErrStoreUnwritable too, and leaves the bad file and
// its copy in place. Each outcome logs one ERROR. Caller holds withFileLock.
func (s *Store) recoverBadDoc(path, username string, reason error) (recipientDoc, error) {
	copyName, err := quarantine(path)
	if err != nil {
		logger.ErrorCF("notifications", "unreadable notification file could not be quarantined; it is kept and nothing is saved over it",
			map[string]any{"recipient": username, "path": path, "reason": reason.Error(), "error": err.Error()})
		return recipientDoc{}, fmt.Errorf("%w: quarantine %s: %w", ErrStoreUnwritable, filepath.Base(path), err)
	}
	doc := recipientDoc{Username: username, Revision: recoveryRevision(s.published[username])}
	if err := s.saveDocLocked(path, doc); err != nil {
		logger.ErrorCF("notifications", "unreadable notification file quarantined, but the fresh list could not be saved; the file is kept",
			map[string]any{"recipient": username, "quarantine": copyName, "reason": reason.Error(), "error": err.Error()})
		return recipientDoc{}, err
	}
	logger.ErrorCF("notifications", "unreadable notification file quarantined; the recipient starts a fresh list",
		map[string]any{"recipient": username, "quarantine": copyName, "reason": reason.Error(), "revision": doc.Revision})
	return doc, nil
}

// loadForWrite reads a recipient's document under the lock, recovering a bad
// file (recoverBadDoc). Caller holds withFileLock. Entries of the removed
// stop_notice kind (D68) are left out, so the next write removes them from
// the file; every other entry is returned, hidden ones included
// (visibleKind).
func (s *Store) loadForWrite(path, username string) (recipientDoc, error) {
	doc, bad, err := readDoc(path, username)
	if err != nil {
		return doc, err
	}
	if bad != nil {
		doc, err = s.recoverBadDoc(path, username, bad)
	} else {
		doc, err = s.catchUpLocked(path, username, doc)
	}
	if err != nil {
		return doc, err
	}
	doc.Items = withoutRemovedKind(doc.Items)
	return doc, nil
}

// withoutRemovedKind returns items without the entries of the removed
// stop_notice kind, as a new slice. Only that one kind is dropped: a kind
// this build merely does not know stays in the file.
func withoutRemovedKind(items []Notification) []Notification {
	kept := make([]Notification, 0, len(items))
	for _, it := range items {
		if it.Type != TypeStopNotice {
			kept = append(kept, it)
		}
	}
	return kept
}

// visibleKind reports whether a stored entry is shown: its kind is in the
// contract catalogue, or it has no kind (only the storage primitive Create
// can write one). An entry of any other kind (one a newer build added, for
// example) is hidden: it is not listed, not counted as unread, not counted
// against the cap and not changed by a user action, but it stays in the
// file, so going back to a build that knows the kind loses nothing. The age
// rule still removes it (§8.5). The removed stop_notice kind is hidden too
// and, in addition, dropped at the next write (loadForWrite).
func visibleKind(n Notification) bool {
	if n.Type == "" {
		return true
	}
	_, ok := LookupKind(n.Type)
	return ok
}

// currentKinds returns the visible entries (visibleKind) as a new slice.
func currentKinds(items []Notification) []Notification {
	kept := make([]Notification, 0, len(items))
	for _, it := range items {
		if visibleKind(it) {
			kept = append(kept, it)
		}
	}
	return kept
}

// catchUpLocked returns doc unchanged when its revision is at or above the
// highest revision this store already published for username. A lower
// revision means the file was deleted or replaced by an older copy outside
// the store (the store never removes a recipient file); publishing it would
// take the counter back, and every open tab would ignore the list (floor B).
// The guarantee holds within one running process only: published is in
// memory, so a deletion or restore combined with a restart is not detected
// (known limit, see Store.published).
// The document then restarts at the recovery revision, keeps whatever entries
// it holds, and is saved once, with one ERROR. A failure to save is
// ErrStoreUnwritable. Caller holds withFileLock.
func (s *Store) catchUpLocked(path, username string, doc recipientDoc) (recipientDoc, error) {
	floor := s.published[username]
	if doc.Revision >= floor {
		s.notePublishedLocked(username, doc.Revision)
		return doc, nil
	}
	fileRevision := doc.Revision
	doc.Revision = recoveryRevision(floor)
	if err := s.saveDocLocked(path, doc); err != nil {
		logger.ErrorCF("notifications", "notification file is behind its published revision and could not be brought forward",
			map[string]any{"recipient": username, "file_revision": fileRevision, "published": floor, "error": err.Error()})
		return recipientDoc{}, err
	}
	logger.ErrorCF("notifications", "notification file is behind its published revision (deleted or replaced outside the store); it restarts above it",
		map[string]any{"recipient": username, "file_revision": fileRevision, "published": floor, "revision": doc.Revision})
	return doc, nil
}

// saveDocLocked saves doc (saveDoc) and records its revision as published.
// Caller holds withFileLock.
func (s *Store) saveDocLocked(path string, doc recipientDoc) error {
	if err := saveDoc(path, doc); err != nil {
		return err
	}
	s.notePublishedLocked(doc.Username, doc.Revision)
	return nil
}

// saveDoc writes a recipient's document atomically. Any failure is
// ErrStoreUnwritable: the caller then makes or changes no entry and pushes
// nothing (§8.2 step 6).
func saveDoc(path string, doc recipientDoc) error {
	if doc.Items == nil {
		doc.Items = []Notification{}
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: encode: %w", ErrStoreUnwritable, err)
	}
	if err := fileutil.WriteFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("%w: %w", ErrStoreUnwritable, err)
	}
	return nil
}

// list reads a recipient's entries (newest first) and the store revision. A
// bad file is recovered under the lock (recoverBadDoc) and reads as empty, at
// a revision above everything published from it; a bad file that cannot be
// recovered is a read failure (ErrStoreUnwritable), never an unsaved list. A
// file behind the revision this store already published is brought forward
// the same way (catchUpLocked).
func (s *Store) list(username string) ([]Notification, int64, error) {
	path := s.userFile(username)
	s.mu.Lock()
	doc, bad, err := readDoc(path, username)
	behind := err == nil && bad == nil && doc.Revision < s.published[username]
	if err == nil && bad == nil && !behind {
		s.notePublishedLocked(username, doc.Revision)
	}
	s.mu.Unlock()
	if err != nil {
		return nil, 0, err
	}
	if bad != nil || behind {
		// Re-read under the sidecar lock before moving the file aside: a
		// writer in another process may have replaced it meanwhile.
		lockErr := s.withFileLock(path, func() error {
			again, stillBad, rerr := readDoc(path, username)
			if rerr != nil {
				return rerr
			}
			if stillBad != nil {
				again, rerr = s.recoverBadDoc(path, username, stillBad)
			} else {
				again, rerr = s.catchUpLocked(path, username, again)
			}
			if rerr != nil {
				return rerr
			}
			doc = again
			return nil
		})
		if lockErr != nil {
			return nil, 0, lockErr
		}
	}
	items := currentKinds(doc.Items)
	sortNewestFirst(items)
	return items, doc.Revision, nil
}

// List returns a recipient's entries, newest first, and the store revision at
// the moment they were read (§7.1 NotificationList.revision).
func (s *Store) List(username string) ([]Notification, int64, error) {
	return s.list(username)
}

// ListForUser returns a recipient's entries, newest first.
func (s *Store) ListForUser(username string) ([]Notification, error) {
	items, _, err := s.list(username)
	return items, err
}

// UnreadCount returns the number of unread entries of a recipient.
func (s *Store) UnreadCount(username string) (int, error) {
	items, _, err := s.list(username)
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range items {
		if !items[i].Read {
			n++
		}
	}
	return n, nil
}

// normalize fills the fields every stored entry carries: a non-empty id, the
// creation time, a severity in the contract enum, the category of a known
// kind, and a target derived from the session or agent when none was given.
func normalize(n Notification, nowMs int64) Notification {
	if n.ID == "" {
		n.ID = generateID()
	}
	if n.CreatedAtMs == 0 {
		n.CreatedAtMs = nowMs
	}
	// An out-of-set severity would be dropped by the browser's schema guard;
	// coerce it to error so the entry still surfaces (M5b).
	if !validSeverity(n.Severity) {
		n.Severity = SeverityError
	}
	if n.Category == "" {
		n.Category = categoryOf(n.Type)
	}
	if n.Target == nil {
		switch {
		case n.SessionID != "":
			n.Target = &Target{Screen: ScreenChat, SessionID: n.SessionID}
		case n.AgentID != "":
			n.Target = &Target{Screen: ScreenAgent, AgentID: n.AgentID}
		}
	}
	return n
}

// upsertResult is what one create-or-coalesce write changed, in order: aged
// entries swept, the created or updated entry, entries evicted by the cap.
type upsertResult struct {
	swept    removal
	item     Notification
	created  bool
	evicted  removal
	revision int64
}

// removal is a set of ids removed in one store change, with the store
// revision right after it. entries holds the removed entries themselves, set
// only by the age sweep, so a change can tell whether its own target was
// swept.
type removal struct {
	ids      []string
	revision int64
	entries  []Notification
}

// upsert creates n, or refreshes the recipient's unresolved entry with the
// same coalesce key and kind (§8.2 step 6, §8.3 "updated": content refreshed,
// read state unchanged). The same write sweeps aged entries (§8.5 "on every
// write") and applies the count cap.
func (s *Store) upsert(n Notification, now time.Time) (upsertResult, error) {
	if n.Recipient == "" {
		return upsertResult{}, errors.New("notifications: empty recipient")
	}
	nowMs := now.UnixMilli()
	n = normalize(n, nowMs)
	path := s.userFile(n.Recipient)
	var res upsertResult
	err := s.withFileLock(path, func() error {
		doc, err := s.loadForWrite(path, n.Recipient)
		if err != nil {
			return err
		}
		res.swept = sweepAged(&doc, now)

		doc.Revision++
		idx := -1
		if n.CoalesceKey != "" {
			for i := range doc.Items {
				it := &doc.Items[i]
				if it.ResolvedAtMs == 0 && it.CoalesceKey == n.CoalesceKey && it.Type == n.Type {
					idx = i
					break
				}
			}
		}
		if idx >= 0 {
			it := &doc.Items[idx]
			it.Title, it.Body, it.Severity, it.Category = n.Title, n.Body, n.Severity, n.Category
			it.Target, it.WorkspaceID = n.Target, n.WorkspaceID
			it.SessionID, it.AgentID, it.ScheduleID = n.SessionID, n.AgentID, n.ScheduleID
			it.ProviderID, it.Provider = n.ProviderID, n.Provider
			it.AffectedChatCount, it.Causes, it.CausesOmitted = n.AffectedChatCount, n.Causes, n.CausesOmitted
			it.UpdatedAtMs = nowMs
			it.Revision = doc.Revision
			res.item = *it
		} else {
			n.Revision = doc.Revision
			doc.Items = append(doc.Items, n)
			res.item = n
			res.created = true
		}
		res.evicted = applyCap(&doc)
		res.revision = doc.Revision
		return s.saveDocLocked(path, doc)
	})
	if err != nil {
		return upsertResult{}, err
	}
	return res, nil
}

// Create stores n directly: coalesce, revision, sweep and cap apply, but no
// preference, masking, recipient or frame step does. It is the storage
// primitive under the router; producers call Store.Notify (router.go), never
// this.
func (s *Store) Create(n Notification) (Notification, error) {
	res, err := s.upsert(n, time.Now())
	if err != nil {
		return Notification{}, err
	}
	return res.item, nil
}

// sweepAged removes every entry whose created_at_ms is retentionAge or older
// (§8.5) as one store change. Returns the removed ids (none: no change).
func sweepAged(doc *recipientDoc, now time.Time) removal {
	cutoff := now.Add(-retentionAge).UnixMilli()
	kept := doc.Items[:0:0]
	var ids []string
	var gone []Notification
	for _, it := range doc.Items {
		if it.CreatedAtMs <= cutoff {
			ids = append(ids, it.ID)
			gone = append(gone, it)
			continue
		}
		kept = append(kept, it)
	}
	if len(ids) == 0 {
		return removal{}
	}
	doc.Items = kept
	doc.Revision++
	return removal{ids: ids, revision: doc.Revision, entries: gone}
}

// isWaitingNeedsYou reports an unresolved Needs-you entry — never evicted by
// the count cap (§8.5, MIN-002).
func isWaitingNeedsYou(n Notification) bool {
	return n.Category == CategoryNeedsYou && n.ResolvedAtMs == 0
}

// applyCap evicts entries over notificationCap, oldest first: handled ones
// (read or resolved) before anything else, then other entries that are not
// waiting Needs-you entries. Waiting Needs-you entries are never evicted, so
// the file may stay over the cap (§8.5). Only visible entries count and only
// visible entries are evicted (visibleKind). One store change; returns the
// ids.
func applyCap(doc *recipientDoc) removal {
	visible := 0
	for i := range doc.Items {
		if visibleKind(doc.Items[i]) {
			visible++
		}
	}
	over := visible - notificationCap
	if over <= 0 {
		return removal{}
	}
	order := make([]int, 0, visible)
	for i := range doc.Items {
		if visibleKind(doc.Items[i]) && !isWaitingNeedsYou(doc.Items[i]) {
			order = append(order, i)
		}
	}
	handled := func(n Notification) bool { return n.Read || n.ResolvedAtMs != 0 }
	// order holds file positions ascending, i.e. write order (upsert only
	// appends; sweep, cap and delete keep the relative order), so the stable
	// sort leaves entries of the same millisecond earliest-written first.
	sort.SliceStable(order, func(a, b int) bool {
		x, y := doc.Items[order[a]], doc.Items[order[b]]
		if handled(x) != handled(y) {
			return handled(x)
		}
		return x.CreatedAtMs < y.CreatedAtMs
	})
	if over > len(order) {
		over = len(order)
	}
	if over == 0 {
		return removal{}
	}
	drop := make(map[int]bool, over)
	ids := make([]string, 0, over)
	for _, i := range order[:over] {
		drop[i] = true
		ids = append(ids, doc.Items[i].ID)
	}
	kept := make([]Notification, 0, len(doc.Items)-over)
	for i, it := range doc.Items {
		if !drop[i] {
			kept = append(kept, it)
		}
	}
	doc.Items = kept
	doc.Revision++
	return removal{ids: ids, revision: doc.Revision}
}

// mutate runs a read-modify-write on one recipient's file. Aged entries are
// swept first (§8.5 "on every write"), so change never sees — and never
// re-sends — an expired entry. change edits the document and reports whether
// it changed anything; only a change is saved, together with the sweep, and
// the sweep's removal is returned only once that save succeeded. A change
// that fails or changes nothing saves nothing, the sweep included (no write
// happened; the next write or the scheduled sweep removes the entries).
func (s *Store) mutate(username string, now time.Time, change func(doc *recipientDoc, swept removal) (bool, error)) (removal, error) {
	if username == "" {
		return removal{}, errors.New("notifications: empty recipient")
	}
	path := s.userFile(username)
	var out removal
	err := s.withFileLock(path, func() error {
		doc, err := s.loadForWrite(path, username)
		if err != nil {
			return err
		}
		swept := sweepAged(&doc, now)
		changed, err := change(&doc, swept)
		if err != nil || !changed {
			return err
		}
		if err := s.saveDocLocked(path, doc); err != nil {
			return err
		}
		out = swept
		return nil
	})
	if err != nil {
		return removal{}, err
	}
	return out, nil
}

// sweptID reports whether id was removed by sweep.
func sweptID(sweep removal, id string) bool {
	for _, x := range sweep.ids {
		if x == id {
			return true
		}
	}
	return false
}

// sweptMatch reports whether sweep removed an unresolved entry of kind
// carrying key.
func sweptMatch(sweep removal, kind, key string) bool {
	for _, it := range sweep.entries {
		if it.Type == kind && it.CoalesceKey == key && it.ResolvedAtMs == 0 {
			return true
		}
	}
	return false
}

// markRead marks one entry read. ErrNotFound for an unknown id; an entry
// that is already read is no change. swept is the age sweep saved with the
// change. An entry the age sweep just removed is a write like deleting a
// swept id (§8.5 "on every write"): the sweep is saved and its removal
// carries the id, and no read change is returned.
func (s *Store) markRead(username, id string, nowMs int64) (*Notification, removal, error) {
	var out *Notification
	swept, err := s.mutate(username, time.UnixMilli(nowMs), func(doc *recipientDoc, sweep removal) (bool, error) {
		if sweptID(sweep, id) {
			return true, nil
		}
		for i := range doc.Items {
			it := &doc.Items[i]
			if it.ID != id || !visibleKind(*it) {
				continue
			}
			if it.Read {
				return false, nil
			}
			doc.Revision++
			it.Read, it.UpdatedAtMs, it.Revision = true, nowMs, doc.Revision
			cp := *it
			out = &cp
			return true, nil
		}
		return false, ErrNotFound
	})
	if err != nil {
		return nil, removal{}, err
	}
	return out, swept, nil
}

// markAllRead marks every unread entry read as one store change. swept is the
// age sweep saved with the change.
func (s *Store) markAllRead(username string, nowMs int64) ([]Notification, removal, error) {
	var out []Notification
	swept, err := s.mutate(username, time.UnixMilli(nowMs), func(doc *recipientDoc, _ removal) (bool, error) {
		next := doc.Revision + 1
		for i := range doc.Items {
			it := &doc.Items[i]
			if it.Read || !visibleKind(*it) {
				continue
			}
			it.Read, it.UpdatedAtMs, it.Revision = true, nowMs, next
			out = append(out, *it)
		}
		if len(out) == 0 {
			return false, nil
		}
		doc.Revision = next
		return true, nil
	})
	if err != nil {
		return nil, removal{}, err
	}
	return out, swept, nil
}

// MarkRead marks one entry read; an unknown or already-read id is not an
// error. Kept for store-level callers; the REST surface goes through
// Store.Read (router.go), which reports an unknown id and pushes the change.
func (s *Store) MarkRead(username, id string) error {
	_, _, err := s.markRead(username, id, time.Now().UnixMilli())
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	return err
}

// MarkAllRead marks every entry of a recipient read. Store-level form of
// Store.ReadAll (router.go), without the push.
func (s *Store) MarkAllRead(username string) error {
	_, _, err := s.markAllRead(username, time.Now().UnixMilli())
	return err
}

// deleteOne removes one entry (§8.5 delete one: real removal from the file).
// An entry the age sweep just removed counts as deleted: the sweep is saved
// and its removal (returned as swept) carries the id.
func (s *Store) deleteOne(username, id string, now time.Time) (out, swept removal, err error) {
	swept, err = s.mutate(username, now, func(doc *recipientDoc, sweep removal) (bool, error) {
		if sweptID(sweep, id) {
			return true, nil
		}
		for i := range doc.Items {
			if doc.Items[i].ID != id || !visibleKind(doc.Items[i]) {
				continue
			}
			doc.Items = append(doc.Items[:i:i], doc.Items[i+1:]...)
			doc.Revision++
			out = removal{ids: []string{id}, revision: doc.Revision}
			return true, nil
		}
		return false, ErrNotFound
	})
	if err != nil {
		return removal{}, removal{}, err
	}
	return out, swept, nil
}

// clearAll removes every visible entry of a recipient as one store change,
// after the age sweep (returned as swept); hidden entries stay (visibleKind).
// A list holding only expired entries is cleared by the sweep alone.
func (s *Store) clearAll(username string, now time.Time) (out, swept removal, err error) {
	swept, err = s.mutate(username, now, func(doc *recipientDoc, sweep removal) (bool, error) {
		hidden := make([]Notification, 0, len(doc.Items))
		ids := make([]string, 0, len(doc.Items))
		for _, it := range doc.Items {
			if visibleKind(it) {
				ids = append(ids, it.ID)
			} else {
				hidden = append(hidden, it)
			}
		}
		if len(ids) == 0 {
			return len(sweep.ids) > 0, nil
		}
		if len(hidden) == 0 {
			hidden = nil
		}
		doc.Items = hidden
		doc.Revision++
		out = removal{ids: ids, revision: doc.Revision}
		return true, nil
	})
	if err != nil {
		return removal{}, removal{}, err
	}
	return out, swept, nil
}

// resolveIn resolves a recipient's unresolved entries of kind carrying key
// (§8.3 "resolved": also read, resolved_at_ms set) as one store change.
// swept is the age sweep saved with it; an expired entry is never resolved.
// A resolve whose target was swept is still a write (§8.5): the sweep is
// saved and its removal sent, as for deleting a swept id.
func (s *Store) resolveIn(username, kind, key string, nowMs int64) ([]Notification, removal, error) {
	var out []Notification
	swept, err := s.mutate(username, time.UnixMilli(nowMs), func(doc *recipientDoc, sweep removal) (bool, error) {
		next := doc.Revision + 1
		for i := range doc.Items {
			it := &doc.Items[i]
			if it.Type != kind || it.CoalesceKey != key || it.ResolvedAtMs != 0 {
				continue
			}
			it.ResolvedAtMs, it.Read, it.UpdatedAtMs, it.Revision = nowMs, true, nowMs, next
			out = append(out, *it)
		}
		if len(out) == 0 {
			return sweptMatch(sweep, kind, key), nil
		}
		doc.Revision = next
		return true, nil
	})
	if err != nil {
		return nil, removal{}, err
	}
	return out, swept, nil
}

// recipients lists the usernames that have an entries file, read from the
// files themselves; a file whose stored username does not hash to its name is
// skipped (it is quarantined the next time its real owner is read).
func (s *Store) recipients() ([]string, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("%w: %w", ErrStoreUnreadable, err)
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if !isEntriesFileName(name) {
			continue
		}
		data, rerr := os.ReadFile(filepath.Join(s.dir, name))
		if rerr != nil {
			logger.ErrorCF("notifications", "notification file could not be read",
				map[string]any{"file": name, "error": rerr.Error()})
			continue
		}
		var doc recipientDoc
		if json.Unmarshal(data, &doc) != nil || doc.Username == "" || "u_"+userHash(doc.Username)+".json" != name {
			continue
		}
		out = append(out, doc.Username)
	}
	sort.Strings(out)
	return out, nil
}

// isEntriesFileName matches u_<64 hex>.json exactly.
func isEntriesFileName(name string) bool {
	if !strings.HasPrefix(name, "u_") || !strings.HasSuffix(name, ".json") || len(name) != len("u_")+64+len(".json") {
		return false
	}
	_, err := hex.DecodeString(name[2 : 2+64])
	return err == nil
}

// sweepUser applies the age rule to one recipient's file as one change.
func (s *Store) sweepUser(username string, now time.Time) (removal, error) {
	return s.mutate(username, now, func(_ *recipientDoc, sweep removal) (bool, error) {
		return len(sweep.ids) > 0, nil
	})
}

// removeOldQuarantines deletes <file>.corrupt-<unixnano> files whose suffix
// time is retentionAge or older (§8.5).
func (s *Store) removeOldQuarantines(now time.Time) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logger.ErrorCF("notifications", "notification directory could not be listed for the retention sweep",
				map[string]any{"error": err.Error()})
		}
		return
	}
	cutoff := now.Add(-retentionAge)
	for _, e := range entries {
		name := e.Name()
		i := strings.LastIndex(name, ".corrupt-")
		if i < 0 {
			continue
		}
		nano, perr := strconv.ParseInt(name[i+len(".corrupt-"):], 10, 64)
		if perr != nil || time.Unix(0, nano).After(cutoff) {
			continue
		}
		if rerr := os.Remove(filepath.Join(s.dir, name)); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
			logger.ErrorCF("notifications", "old quarantined notification file could not be deleted",
				map[string]any{"file": name, "error": rerr.Error()})
		}
	}
}

// sortNewestFirst sorts in place by CreatedAtMs descending. list must be in
// file order, which is write order: upsert only appends, and sweep, cap and
// delete keep the relative order of what stays. Entries of the same
// millisecond therefore come back later-written first: the list is reversed,
// then stably sorted. File order is what is saved, so the order is the same
// after a restart reloads the file, and older files need no extra field.
// Never break ties by ID: ids are random.
func sortNewestFirst(list []Notification) {
	slices.Reverse(list)
	sort.SliceStable(list, func(i, j int) bool {
		return list[i].CreatedAtMs > list[j].CreatedAtMs
	})
}

func generateID() string {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("ntf_%d", time.Now().UnixNano())
	}
	return "ntf_" + hex.EncodeToString(b)
}

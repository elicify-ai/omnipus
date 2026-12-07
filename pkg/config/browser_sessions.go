// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// browser_sessions.go: the signed-in browser set (#1096,
// docs/internal/specs/signed-in-browsers-spec.md, C-1).
//
// One account may be signed in on up to MaxBrowserSessions browsers at once.
// Each sign-in is one BrowserSessionEntry in the sign-in file
// ($OMNIPUS_HOME/browser_sessions.json, CA ruling 2026-12-03), never in
// config.json; the gateway's session store is its only reader and writer.
// The session cookie is "<id>.<secret>": the id is a non-secret routing
// prefix that picks exactly one entry, so an ordinary request costs one
// bcrypt compare (FR-077). The entry stores bcrypt(secret) only, never the
// cookie.
//
// Last use is NOT stored (founder Q113 B): it lives in memory in the gateway
// and is absent after a restart until the sign-in's first request (FR-091).

package config

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// MaxBrowserSessions is how many browsers one account may keep signed in at
// once (founder #1096 Q1 A). A new sign-in past it ends the one used longest
// ago (FR-078).
const MaxBrowserSessions = 10

// BrowserSessionLifetime is how long a browser sign-in lasts, counted from its
// issue time and never renewed (founder Q112 A). Mirrors
// middleware.SessionCookieMaxAge, which pkg/config cannot import.
const BrowserSessionLifetime = 24 * time.Hour

// browserSessionIDBytes is the id's entropy: 96 bits, 16 base64url characters.
const browserSessionIDBytes = 12

// UnknownBrowserLabel is the label of a sign-in whose User-Agent the fixed
// table does not recognise, and of the entry migrated from the old slot.
const UnknownBrowserLabel = "Unknown browser"

// Device kinds of a sign-in (contract BrowserSession.device_kind).
const (
	DeviceKindDesktop = "desktop"
	DeviceKindPhone   = "phone"
	DeviceKindTablet  = "tablet"
	DeviceKindUnknown = "unknown"
)

// browserSessionIDPattern is BrowserSession.id's contract pattern.
var browserSessionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16}$`)

// BrowserSessionEntry is one stored browser sign-in (C-1 Storage). It never
// holds the cookie value: Hash is bcrypt over the cookie's secret part.
type BrowserSessionEntry struct {
	// ID is the non-secret routing prefix of the cookie, assigned once.
	ID string `json:"id"`
	// Hash is bcrypt over the secret part of the cookie only.
	Hash BcryptHash `json:"hash"`
	// IssuedAt is the RFC 3339 UTC sign-in time; the lifetime counts from it.
	IssuedAt string `json:"issued_at"`
	// Label is "<browser> on <system>" from the fixed table, informational.
	Label string `json:"label"`
	// DeviceKind picks the row icon: desktop, phone, tablet or unknown.
	DeviceKind string `json:"device_kind"`
	// Legacy marks the one entry migrated from the old single slot. Only an
	// unprefixed cookie is compared against it (FR-096).
	Legacy bool `json:"legacy,omitempty"`
}

// IssuedTime parses IssuedAt. An unparseable value is an error; callers treat
// such an entry as expired (fail closed).
func (e BrowserSessionEntry) IssuedTime() (time.Time, error) {
	t, err := time.Parse(time.RFC3339, e.IssuedAt)
	if err != nil {
		return time.Time{}, fmt.Errorf("browser session %s: bad issued_at: %w", e.ID, err)
	}
	return t, nil
}

// ExpiresAt is IssuedAt plus BrowserSessionLifetime. ok is false when the
// issue time cannot be parsed.
func (e BrowserSessionEntry) ExpiresAt() (time.Time, bool) {
	t, err := e.IssuedTime()
	if err != nil {
		return time.Time{}, false
	}
	return t.Add(BrowserSessionLifetime), true
}

// ExpiredAt reports whether the sign-in is 24 hours old or older at now
// (FR-079: exactly 24 hours is refused). An unparseable issue time counts as
// expired.
func (e BrowserSessionEntry) ExpiredAt(now time.Time) bool {
	exp, ok := e.ExpiresAt()
	if !ok {
		return true
	}
	return !now.Before(exp)
}

// NewBrowserSessionID returns a fresh 16-character base64url id (96 bits).
func NewBrowserSessionID() (string, error) {
	buf := make([]byte, browserSessionIDBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("browser session: rand.Read: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// ValidBrowserSessionID reports whether id matches the contract pattern.
func ValidBrowserSessionID(id string) bool {
	return browserSessionIDPattern.MatchString(id)
}

// FormatBrowserSessionCookie joins id and secret into the cookie value.
func FormatBrowserSessionCookie(id, secret string) string {
	return id + "." + secret
}

// SplitBrowserSessionCookie splits a cookie value "<id>.<secret>". ok is false
// for any other shape, including a legacy unprefixed value. The secret is not
// checked beyond being non-empty.
func SplitBrowserSessionCookie(value string) (id, secret string, ok bool) {
	id, secret, found := strings.Cut(value, ".")
	if !found || secret == "" || !ValidBrowserSessionID(id) {
		return "", "", false
	}
	return id, secret, true
}

// FindBrowserSession returns the index of the entry with id in sessions, or -1.
func FindBrowserSession(sessions []BrowserSessionEntry, id string) int {
	for i := range sessions {
		if sessions[i].ID == id {
			return i
		}
	}
	return -1
}

// legacyBrowserSessionIndex returns the index of the entry marked legacy, or -1.
func legacyBrowserSessionIndex(sessions []BrowserSessionEntry) int {
	for i := range sessions {
		if sessions[i].Legacy {
			return i
		}
	}
	return -1
}

// MatchBrowserSession finds the entry of one account's set a cookie value
// proves, with at most one bcrypt compare (FR-077):
//
//   - "<id>.<secret>": the entry with that id, compared with the secret;
//   - an unprefixed value: only the entry marked legacy, compared with the
//     whole value;
//   - anything else, or no candidate entry: no compare at all.
//
// It does not check expiry; callers do (they own the clock). Returns the
// entry's index, or -1.
func MatchBrowserSession(sessions []BrowserSessionEntry, cookieValue string) int {
	if cookieValue == "" {
		return -1
	}
	if id, secret, ok := SplitBrowserSessionCookie(cookieValue); ok {
		i := FindBrowserSession(sessions, id)
		if i < 0 || sessions[i].Legacy {
			return -1
		}
		if sessions[i].Hash.Verify(secret) != nil {
			return -1
		}
		return i
	}
	if strings.Contains(cookieValue, ".") {
		// Neither the new form nor a legacy value (MintSessionToken's
		// base64url alphabet has no dot): malformed, no compare (D-6 row 8).
		return -1
	}
	i := legacyBrowserSessionIndex(sessions)
	if i < 0 || sessions[i].Hash.Verify(cookieValue) != nil {
		return -1
	}
	return i
}

// BrowserSessionCandidates reports how many entries of one account's set a
// cookie value could prove, without comparing anything (0 or 1): the
// id-indexed entry, or the legacy entry for an unprefixed value. The
// duplicate-cookie recovery prices its compare budget with it (FR-093).
func BrowserSessionCandidates(sessions []BrowserSessionEntry, cookieValue string) int {
	if cookieValue == "" {
		return 0
	}
	if id, _, ok := SplitBrowserSessionCookie(cookieValue); ok {
		if i := FindBrowserSession(sessions, id); i >= 0 && !sessions[i].Legacy {
			return 1
		}
		return 0
	}
	if strings.Contains(cookieValue, ".") {
		return 0
	}
	if legacyBrowserSessionIndex(sessions) >= 0 {
		return 1
	}
	return 0
}

// BrowserSessionLastUse returns the in-memory last use of a sign-in, or ok
// false when it has not been used since the gateway started (Q113 B).
type BrowserSessionLastUse func(id string) (time.Time, bool)

// BrowserSessionAdmission is what a new sign-in does to an account's set
// (FR-078): the expired entries it prunes, the pending removals it saves, and
// the one entry it evicts ("" when none).
type BrowserSessionAdmission struct {
	Expired []string
	Pending []string
	Evicted string
}

// PlanBrowserSessionAdmission decides what a new sign-in does to the set
// (FR-078): expired entries and pending removals (pending reports them; may
// be nil) are dropped first; then, if MaxBrowserSessions remain, the first in
// the FR-091 eviction order is evicted. lastUse may be nil.
func PlanBrowserSessionAdmission(
	sessions []BrowserSessionEntry,
	now time.Time,
	lastUse BrowserSessionLastUse,
	pending func(id string) bool,
) BrowserSessionAdmission {
	var plan BrowserSessionAdmission
	var alive []BrowserSessionEntry
	for _, s := range sessions {
		switch {
		case s.ExpiredAt(now):
			plan.Expired = append(plan.Expired, s.ID)
		case pending != nil && pending(s.ID):
			plan.Pending = append(plan.Pending, s.ID)
		default:
			alive = append(alive, s)
		}
	}
	if len(alive) < MaxBrowserSessions {
		return plan
	}
	first := alive[0]
	for _, c := range alive[1:] {
		if BrowserSessionEvictsBefore(c, first, lastUse) {
			first = c
		}
	}
	plan.Evicted = first.ID
	return plan
}

// BrowserSessionEvictsBefore reports whether a comes before b in the FR-091
// eviction order: sign-ins not used since the gateway started come first, by
// issue time; then the used ones by last use; ties by issue time, then by id.
// Both entries must have a parseable issue time (unexpired).
func BrowserSessionEvictsBefore(a, b BrowserSessionEntry, lastUse BrowserSessionLastUse) bool {
	var aUsed, bUsed time.Time
	var aHas, bHas bool
	if lastUse != nil {
		aUsed, aHas = lastUse(a.ID)
		bUsed, bHas = lastUse(b.ID)
	}
	if aHas != bHas {
		return !aHas
	}
	if aHas && !aUsed.Equal(bUsed) {
		return aUsed.Before(bUsed)
	}
	aIssued, _ := a.IssuedTime()
	bIssued, _ := b.IssuedTime()
	if !aIssued.Equal(bIssued) {
		return aIssued.Before(bIssued)
	}
	return a.ID < b.ID
}

// browserTable and systemTable are the fixed User-Agent table (Ambiguity
// Warning 1: no parsing library). Order matters: the first match wins, so
// the tokens other browsers also send (Chrome, Safari) come last.
var browserTable = []struct{ token, name string }{
	{"Edg/", "Edge"},
	{"EdgA/", "Edge"},
	{"EdgiOS/", "Edge"},
	{"OPR/", "Opera"},
	{"Opera", "Opera"},
	{"Firefox/", "Firefox"},
	{"FxiOS/", "Firefox"},
	{"CriOS/", "Chrome"},
	{"Chrome/", "Chrome"},
	{"Safari/", "Safari"},
}

var systemTable = []struct{ token, name, kind string }{
	{"iPad", "iPadOS", DeviceKindTablet},
	{"iPhone", "iOS", DeviceKindPhone},
	{"iPod", "iOS", DeviceKindPhone},
	{"CrOS", "ChromeOS", DeviceKindDesktop},
	{"Android", "Android", ""}, // phone or tablet: see androidKind
	{"Windows", "Windows", DeviceKindDesktop},
	{"Macintosh", "macOS", DeviceKindDesktop},
	{"Mac OS X", "macOS", DeviceKindDesktop},
	{"Linux", "Linux", DeviceKindDesktop},
}

// maxBrowserLabelLen is BrowserSession.label's contract maxLength.
const maxBrowserLabelLen = 64

// maxUserAgentReadLen is how much of the User-Agent header DescribeUserAgent
// reads (spec Dataset D-16: only the first 512 bytes; a token that crosses
// byte 512 is not recognised, rows 14 to 14b).
const maxUserAgentReadLen = 512

// DescribeUserAgent derives a sign-in's label and device kind from a
// User-Agent header with the fixed table. The raw User-Agent is never stored
// (FR-076, T8): only these two values are.
func DescribeUserAgent(ua string) (label, deviceKind string) {
	if len(ua) > maxUserAgentReadLen {
		ua = ua[:maxUserAgentReadLen]
	}
	browser := ""
	for _, b := range browserTable {
		if strings.Contains(ua, b.token) {
			browser = b.name
			break
		}
	}
	system, kind := "", DeviceKindUnknown
	for _, s := range systemTable {
		if strings.Contains(ua, s.token) {
			system, kind = s.name, s.kind
			if s.name == "Android" {
				kind = DeviceKindTablet
				if strings.Contains(ua, "Mobile") {
					kind = DeviceKindPhone
				}
			}
			break
		}
	}
	switch {
	case browser == "":
		label = UnknownBrowserLabel
	case system == "":
		label = browser
	default:
		label = browser + " on " + system
	}
	if len(label) > maxBrowserLabelLen {
		label = label[:maxBrowserLabelLen]
	}
	return label, kind
}

// HashBrowserSessionSecret is bcrypt over a sign-in's secret, at the cost
// every other credential uses.
func HashBrowserSessionSecret(secret string) (BcryptHash, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(secret), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("browser session: bcrypt: %w", err)
	}
	return BcryptHash(h), nil
}

// --- The sign-in file (CA ruling 2026-12-03, sign-ins out of config.json) ---

// BrowserSessionsFileName is the sign-in file in the Omnipus home folder. Only
// the gateway's session store reads and writes it; config.json never holds
// sign-ins.
const BrowserSessionsFileName = "browser_sessions.json"

// browserSessionsFileVersion is the file format version.
const browserSessionsFileVersion = 1

// BrowserSessionsFile is the on-disk shape of the sign-in file: per account
// name, its sign-ins. Each entry holds only the C-1 Storage properties.
type BrowserSessionsFile struct {
	Version int                              `json:"version"`
	Users   map[string][]BrowserSessionEntry `json:"users"`
}

// ErrBrowserSessionsFileInvalid is wrapped by ReadBrowserSessionsFile when
// the file exists but is not a valid sign-in file. The error text names the
// path and the kind of problem only, never file content (C-1 Storage).
var ErrBrowserSessionsFileInvalid = errors.New("the browser sign-in file is not valid")

// ReadBrowserSessionsFile reads the sign-in file. exists is false (and err
// nil) when there is no file yet. A file that cannot be read, or is not a
// valid sign-in file (not the expected JSON shape, an unknown property, a
// newer version, an entry missing a required property), is an error whose
// text holds the path and the problem kind only. The session store logs it
// and starts with an empty set without migrating (FR-100); its next write
// replaces the file.
func ReadBrowserSessionsFile(path string) (f BrowserSessionsFile, exists bool, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return BrowserSessionsFile{}, false, nil
		}
		return BrowserSessionsFile{}, true, fmt.Errorf("read the browser sign-in file: %w", err)
	}
	invalid := func(kind string) (BrowserSessionsFile, bool, error) {
		return BrowserSessionsFile{}, true, fmt.Errorf("%s: %s: %w", path, kind, ErrBrowserSessionsFileInvalid)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		// The decoder's own text can quote content (an unknown property's
		// name, an unexpected character), so only the kind is reported.
		return invalid("not a JSON sign-in file of the expected shape")
	}
	if dec.More() {
		return invalid("trailing data after the JSON object")
	}
	if f.Version != browserSessionsFileVersion {
		return invalid(fmt.Sprintf("unsupported version %d (this build reads version %d)",
			f.Version, browserSessionsFileVersion))
	}
	if f.Users == nil {
		f.Users = map[string][]BrowserSessionEntry{}
	}
	for _, set := range f.Users {
		for _, e := range set {
			if !e.complete() {
				return invalid("an entry misses a required property or holds an invalid one")
			}
		}
	}
	return f, true, nil
}

// complete reports whether an entry read from the file has its five
// required properties, with a valid id and issue time (C-1 Storage).
func (e BrowserSessionEntry) complete() bool {
	if !ValidBrowserSessionID(e.ID) || e.Hash == "" || e.Label == "" || e.DeviceKind == "" {
		return false
	}
	_, err := e.IssuedTime()
	return err == nil
}

// browserSessionsWriteHook, when set, runs before every write of the sign-in
// file; an error fails that write and leaves the file untouched (FR-102).
var browserSessionsWriteHook atomic.Pointer[func() error]

// SetBrowserSessionsWriteHookForTest sets (nil clears) the hook that can fail
// writes of the sign-in file. Test-only; no production path sets it.
func SetBrowserSessionsWriteHookForTest(fn func() error) {
	if fn == nil {
		browserSessionsWriteHook.Store(nil)
		return
	}
	browserSessionsWriteHook.Store(&fn)
}

// WriteBrowserSessionsFile writes the whole sign-in file atomically with mode
// 0600 (temporary file, then rename: a failed write leaves the old file).
func WriteBrowserSessionsFile(path string, users map[string][]BrowserSessionEntry) error {
	if hook := browserSessionsWriteHook.Load(); hook != nil {
		if err := (*hook)(); err != nil {
			return fmt.Errorf("write the browser sign-in file: %w", err)
		}
	}
	if users == nil {
		users = map[string][]BrowserSessionEntry{}
	}
	out, err := json.MarshalIndent(BrowserSessionsFile{Version: browserSessionsFileVersion, Users: users}, "", "  ")
	if err != nil {
		return fmt.Errorf("serialize the browser sign-in file: %w", err)
	}
	if err := fileutil.WriteFileAtomic(path, out, 0o600); err != nil {
		return fmt.Errorf("write the browser sign-in file: %w", err)
	}
	return nil
}

// --- Migration of the old single slot (Q4 A, FR-085, FR-096) ---------------

// legacyBrowserSessionIDPrefix is the fixed prefix of the derived legacy id.
const legacyBrowserSessionIDPrefix = "omnipus-legacy-sign-in:"

// LegacyBrowserSessionID is the id the migrated entry gets: the first 16
// characters of base64url(SHA-256("omnipus-legacy-sign-in:" + stored hash)).
// Every start computes the same id until the migration is saved (C-1
// Migration); it reveals nothing usable because the hash is never served.
func LegacyBrowserSessionID(hash BcryptHash) string {
	sum := sha256.Sum256([]byte(legacyBrowserSessionIDPrefix + string(hash)))
	return base64.RawURLEncoding.EncodeToString(sum[:])[:16]
}

// LegacyBrowserSessions builds, for the first start after the update (no
// sign-in file yet), one entry marked legacy per account that still has the
// old session_token_hash in config.json together with a readable
// session_issued_at (Q4 A): the entry keeps that issue time, so its fixed
// expiry stays. An old hash without a readable session_issued_at is not
// migrated: its cookie matches nothing and is refused like an expired
// sign-in (FR-085, FR-096; Chief Architect 12:31Z). Nobody else is signed
// out: the old cookie keeps matching the legacy entry.
func LegacyBrowserSessions(users []UserConfig) map[string]BrowserSessionEntry {
	out := map[string]BrowserSessionEntry{}
	for _, u := range users {
		if u.SessionTokenHash.IsZero() {
			continue
		}
		t, err := time.Parse(time.RFC3339, u.SessionIssuedAt)
		if err != nil {
			continue
		}
		out[u.Username] = BrowserSessionEntry{
			ID:         LegacyBrowserSessionID(u.SessionTokenHash),
			Hash:       u.SessionTokenHash,
			IssuedAt:   t.UTC().Format(time.RFC3339),
			Label:      UnknownBrowserLabel,
			DeviceKind: DeviceKindUnknown,
			Legacy:     true,
		}
	}
	return out
}

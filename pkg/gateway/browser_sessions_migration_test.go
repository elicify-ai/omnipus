// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — the one-time legacy migration
// (TDD order 8).
//
// RED author: qa-lead. Oracles: spec C-1 Migration (the derived id is the
// first 16 characters of the base64url SHA-256 of the fixed prefix
// `omnipus-legacy-sign-in:` followed by the stored bcrypt hash; issued_at is
// the old session_issued_at; an old hash WITHOUT session_issued_at is not
// migrated and is refused like an expired sign-in — Chief Architect 12:31Z,
// founder question FQ-5 built on answer A); FR-085, FR-096; config.json is
// never changed; nobody is signed out by the update (founder Q4 A).

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
)

// bsChromeUA is Dataset D-16 row 1's User-Agent: the label oracle
// "Chrome on macOS", device_kind desktop.
const bsChromeUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

// bsLegacyDerivedID computes the migration's derived id exactly as the spec
// states it: the first 16 characters of base64url(SHA-256(prefix + hash)).
func bsLegacyDerivedID(storedHash string) string {
	sum := sha256.Sum256([]byte("omnipus-legacy-sign-in:" + storedHash))
	return base64.RawURLEncoding.EncodeToString(sum[:])[:16]
}

// bsNewLegacyFixture writes a pre-#1096 config.json (single-slot hash + issue
// time) and builds the fixture whose in-memory account carries the same hash —
// the state an updated-but-pre-engine gateway presents. No
// browser_sessions.json exists yet: the migration's input state. Returns the
// fixture and the stored hash (for the derived-id oracle).
func bsNewLegacyFixture(t *testing.T, token string, issued time.Time) (*bsFixture, string) {
	t.Helper()
	hash := bsHashPassword(t, token)
	var f *bsFixture
	// The fixture constructor writes the base config; the mutate hook runs
	// before the restAPI is built, and the legacy config.json must be on disk
	// before the session store's first read. startAPI is called by the
	// constructor, so the disk write happens right after construction and
	// before any request.
	f = newBSFixtureMut(t, func(cfg *config.Config) {
		cfg.Gateway.Users = []config.UserConfig{{
			Username:         bsUsername,
			SessionTokenHash: config.BcryptHash(hash),
			SessionIssuedAt:  middleware.FormatSessionIssuedAt(issued),
		}}
	})
	user := bsUserJSON(t)
	user["session_token_hash"] = hash
	user["session_issued_at"] = middleware.FormatSessionIssuedAt(issued)
	bsWriteBaseConfig(t, f.home, user)
	return f, hash
}

// bsRequireNoLegacyEntry asserts no entry with legacy:true exists (the file
// may be absent entirely — the store writes it only when it has an entry).
func bsRequireNoLegacyEntry(t *testing.T, home string) {
	t.Helper()
	data, err := os.ReadFile(bsSessionsPath(home))
	if err != nil {
		return // absent: fine
	}
	var m map[string]any
	require.NoError(t, json.Unmarshal(data, &m))
	users, _ := m["users"].(map[string]any)
	for _, raw := range users {
		list, _ := raw.([]any)
		for _, e := range list {
			entry, _ := e.(map[string]any)
			require.NotEqual(t, true, entry["legacy"],
				"no entry with legacy:true may exist here, found %v", entry)
		}
	}
}

// TestBrowserSessions_LegacyMigration_KeepsSignIn is the acceptance scenario
// "The sign-in from before the update keeps working": after the updated
// gateway starts, the old (unprefixed) cookie still answers 200, the list
// shows one sign-in marked current with the browser's label, and
// browser_sessions.json exists (mode 0600) with one entry marked legacy:true
// whose id and issued_at are the spec's derived values — with config.json
// byte-for-byte unchanged.
func TestBrowserSessions_LegacyMigration_KeepsSignIn(t *testing.T) {
	issued := time.Now().Add(-2 * time.Hour)
	token := bsSessionToken(t)
	f, storedHash := bsNewLegacyFixture(t, token, issued)

	before := bsConfigDiskRaw(t, f.home)

	// The old browser keeps working after the update (Q4 A).
	rec := f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", map[string]string{"User-Agent": bsChromeUA}, false)
	bsRequireAuthed(t, rec, "the pre-update cookie after the update")

	// The migration wrote its own file and left config.json alone.
	m := bsSessionsDiskJSON(t, f.home) // RED on base: the file does not exist
	require.Equal(t, float64(1), m["version"], "file version must be 1 (C-1 Storage)")
	users, _ := m["users"].(map[string]any)
	list, ok := users[bsUsername].([]any)
	require.True(t, ok, "the account must hold its entries: %v", users)
	require.Len(t, list, 1, "exactly one entry exists after the migration")
	entry, _ := list[0].(map[string]any)
	require.Equal(t, true, entry["legacy"], "the migrated entry is marked legacy:true")
	require.Equal(t, bsLegacyDerivedID(storedHash), entry["id"],
		"the derived id is the first 16 chars of base64url(SHA-256(\"omnipus-legacy-sign-in:\" + stored hash)) (C-1 Migration)")
	require.Equal(t, middleware.FormatSessionIssuedAt(issued), entry["issued_at"],
		"issued_at is the old session_issued_at, so the entry keeps its fixed expiry")
	require.Equal(t, "Unknown browser", entry["label"],
		"the migrated entry's stored label is \"Unknown browser\" (C-1 Migration); the UA-derived label is a later, in-memory update")
	require.Equal(t, "unknown", entry["device_kind"], "the migrated entry's device_kind starts unknown")
	bsSessionFileMode(t, f.home)
	require.Equal(t, before, bsConfigDiskRaw(t, f.home),
		"config.json must be byte-for-byte unchanged by the migration (FR-085)")

	// The list shows the migrated sign-in, marked current for its own browser,
	// with the label derived at its first request (D-16 row 15: the request
	// above carried Chrome's UA).
	listRec := f.do(http.MethodGet, bsListPath, &bsJar{Session: token}, "", nil, false)
	require.Equalf(t, http.StatusOK, listRec.Code,
		"GET /auth/browser-sessions must list the migrated sign-in (got %d: %s)", listRec.Code, listRec.Body.String())
	body := bsDecodeJSON(t, listRec)
	sessions, _ := body["sessions"].([]any)
	require.Len(t, sessions, 1, "exactly one sign-in is listed")
	row, _ := sessions[0].(map[string]any)
	require.Equal(t, true, row["current"], "the migrating browser's own row is current")
	require.Equal(t, "Chrome on macOS", row["label"],
		"the label is derived at the legacy entry's first request (D-16 row 15)")
	require.Equal(t, "desktop", row["device_kind"])
}

// TestBrowserSessions_LegacyMigration_NoIssueTimeNotCarriedOver is D-6 row 5 /
// the scenario "A legacy entry with no issue time is not carried over" (FQ-5
// built on answer A): an old hash with NO session_issued_at is refused like an
// expired sign-in, no legacy entry exists, and config.json is unchanged.
// The control half (an issue time of 2 h ago → 200) is
// TestBrowserSessions_LegacyMigration_KeepsSignIn.
func TestBrowserSessions_LegacyMigration_NoIssueTimeNotCarriedOver(t *testing.T) {
	token := bsSessionToken(t)
	hash := bsHashPassword(t, token)
	f := newBSFixtureMut(t, func(cfg *config.Config) {
		cfg.Gateway.Users = []config.UserConfig{{
			Username:         bsUsername,
			SessionTokenHash: config.BcryptHash(hash),
			// No SessionIssuedAt: the sign-in predates the field (a build
			// older than 11 Nov 2026).
		}}
	})
	user := bsUserJSON(t)
	user["session_token_hash"] = hash
	// deliberately NO session_issued_at
	bsWriteBaseConfig(t, f.home, user)
	before := bsConfigDiskRaw(t, f.home)

	rec := f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", nil, false)
	bsRequireRefused(t, rec, "an old hash with no recorded issue time (FQ-5 A: refused like an expired sign-in)")

	bsRequireNoLegacyEntry(t, f.home)
	require.Equal(t, before, bsConfigDiskRaw(t, f.home),
		"the refusal must not touch config.json")
}

// TestBrowserSessions_LegacyMigration_SurvivesSavesAndRestarts is the
// scenario "The legacy sign-in survives saves and restarts": after the
// migration, a second browser signs in, an unrelated Gateway setting is saved,
// and the gateway restarts twice — the old cookie still answers 200 after each
// step, browser_sessions.json holds exactly one entry with legacy:true and an
// unchanged id and issued_at (the derivation never runs again once the file
// exists, R2-MAJ-001).
func TestBrowserSessions_LegacyMigration_SurvivesSavesAndRestarts(t *testing.T) {
	issued := time.Now().Add(-2 * time.Hour)
	token := bsSessionToken(t)
	f, storedHash := bsNewLegacyFixture(t, token, issued)
	derivedID := bsLegacyDerivedID(storedHash)

	// First start: the migration runs (the old cookie works, the file appears).
	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", nil, false),
		"the pre-update cookie on the first start")
	bsSessionsDiskJSON(t, f.home) // RED on base: the migration never writes it

	// A second browser signs in and an unrelated Gateway setting is saved.
	newBrowser := f.login("")
	require.NotEqual(t, "", bsSessionID(newBrowser.Session),
		"the second browser's cookie must be new-format (FR-077)")
	put := f.do(http.MethodPut, "/api/v1/config", newBrowser,
		`{"gateway":{"log_level":"debug"}}`, nil, true)
	require.Equalf(t, http.StatusOK, put.Code,
		"the unrelated Settings save must succeed (got %d: %s)", put.Code, put.Body.String())

	// Two restarts. The old cookie still answers 200 after each, and the
	// legacy entry never changes.
	for i := 1; i <= 2; i++ {
		f.restartAPI()
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", nil, false),
			"the pre-update cookie after restart")
		m := bsSessionsDiskJSON(t, f.home)
		users, _ := m["users"].(map[string]any)
		list, _ := users[bsUsername].([]any)
		var legacy map[string]any
		for _, e := range list {
			entry, _ := e.(map[string]any)
			if entry["legacy"] == true {
				legacy = entry
			}
		}
		require.NotNil(t, legacy, "the legacy entry survives restart %d", i)
		require.Equal(t, derivedID, legacy["id"], "the derived id never changes (restart %d)", i)
		require.Equal(t, middleware.FormatSessionIssuedAt(issued), legacy["issued_at"],
			"issued_at never moves (restart %d)", i)
	}
}

// TestBrowserSessions_LegacyMigration_FailedWriteSignsNobodyOut is the
// scenario "A failed migration write signs nobody out": with the write of
// browser_sessions.json made to fail, the first start keeps serving the old
// cookie and config.json stays unchanged (checkpoint 1: no pending-removal
// machinery — the failed write's observable promise is that nobody is signed
// out and nothing else changes; the restart case is an accepted risk and is
// deliberately not pinned here).
//
// CA Q13: arm the write-failure seam BEFORE construction, because the real
// migration writes while the store opens. A directory would fail the read,
// exercising the unreadable-file path instead of this scenario.
func TestBrowserSessions_LegacyMigration_FailedWriteSignsNobodyOut(t *testing.T) {
	t.Cleanup(middleware.SetBrowserSessionWriteFailureForTest(true))
	issued := time.Now().Add(-2 * time.Hour)
	token := bsSessionToken(t)
	f, _ := bsNewLegacyFixture(t, token, issued)
	before := bsConfigDiskRaw(t, f.home)

	// The first start keeps serving; nobody is signed out by the update.
	rec := f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", map[string]string{"User-Agent": bsChromeUA}, false)
	bsRequireAuthed(t, rec, "the old browser while the migration write fails")

	require.Equal(t, before, bsConfigDiskRaw(t, f.home),
		"the failed migration must not touch config.json (FR-085)")
	require.Equal(t, []middleware.BrowserSessionWriteAttempt{{Failed: true}},
		middleware.BrowserSessionWriteAttemptsForTest(), "instrument: the migration attempted one real sign-in-file write and it failed")
	_, err := os.Stat(bsSessionsPath(f.home))
	require.ErrorIs(t, err, os.ErrNotExist, "the failed migration did not publish a file")
}

// TestBrowserSessions_LegacyMigration_EndLegacy is the scenario "Ending the
// legacy sign-in": a new browser ends the migrated entry; the old
// unprefixed cookie is refused and no entry with legacy:true remains.
func TestBrowserSessions_LegacyMigration_EndLegacy(t *testing.T) {
	issued := time.Now().Add(-2 * time.Hour)
	token := bsSessionToken(t)
	f, storedHash := bsNewLegacyFixture(t, token, issued)

	bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", nil, false),
		"the migrated legacy sign-in works first")

	end := f.login("") // browser A, new-format
	rec := f.do(http.MethodDelete, bsEndPath(bsLegacyDerivedID(storedHash)), end, "", nil, true)
	require.Equalf(t, http.StatusNoContent, rec.Code,
		"ending the legacy entry answers 204 (got %d: %s)", rec.Code, rec.Body.String())

	bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", nil, false),
		"the legacy cookie after its sign-in was ended")
	bsRequireNoLegacyEntry(t, f.home)
}

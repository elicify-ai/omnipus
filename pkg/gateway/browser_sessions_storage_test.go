// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_storage_test.go — RED tests for #1096 lane C:
// order 18 TestGetConfig_NeverServesSessions (T8, FR-100: GET /config never
//
//	serves session state or any bcrypt hash under any user)
//
// order 19 TestBrowserSessions_Audit (FR-088: browser_sign_in.created/.ended
//
//	with cause and saved; auditor absent → nothing written)
//
// order 10 TestBrowserSessions_ConfigWritersCannotRestore (FR-100,
//
//	R2-CRIT-001: no config.json writer can bring a removed sign-in
//	back; an unreadable sign-in file signs everybody out)
//
// RED on release: no sign-in set, no store, no audit events. The GET /config
// row additionally fails on a real leak: redactSensitiveFields matches no
// keyword in "hash", so gateway.users[].tokens[].hash crosses the wire today.
package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// TestGetConfig_NeverServesSessions — order 18. Two live sign-ins, a
// config.json that still carries the unused old session_token_hash field, and
// two stored bearer tokens: GET /config contains no `sessions`,
// `session_token_hash` or `hash` key under any user, and no string matching a
// bcrypt hash or browser-secret digest (the configuration must not expose sign-ins).
func TestGetConfig_NeverServesSessions(t *testing.T) {
	home := t.TempDir()
	cfg := laneCFixtureConfigWithBearer(home) // two stored bearer tokens

	// The old install's leftover session fields go into config.json as raw
	// JSON (the UserConfig fields are removed, spec line 289); the store is
	// never read from config.json (FR-100) and GET /config must not serve
	// the keys.
	laneCWriteConfig(t, home, cfg)
	cfgPath := filepath.Join(home, "config.json")
	oldHash, err := configHashOf("the-old-single-slot-cookie")
	require.NoError(t, err)
	raw, err := os.ReadFile(cfgPath)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(raw, &m))
	gw, _ := m["gateway"].(map[string]any)
	users, _ := gw["users"].([]any)
	require.NotEmpty(t, users, "the fixture user must be in config.json")
	user, _ := users[0].(map[string]any)
	user["session_token_hash"] = oldHash // the leftover old single-slot key
	user["session_issued_at"] = time.Now().UTC().Format(time.RFC3339)
	patched, err := json.Marshal(m)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(cfgPath, patched, 0o600))

	laneCWriteSessionsFile(t, home, laneCUsername, []laneCSignInEntry{
		laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
		laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
	})
	srv := laneCStartGatewayOnDiskConfig(t, cfg, home)

	res := laneCBearerGet(t, srv, laneCFixtureBearerRaw(900), "/api/v1/config")
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK, "GET /config")
	mServed := laneCDecode(t, res)

	// No sessions key anywhere in the response.
	require.NotContains(t, mServed, "sessions", "GET /config must not serve the sign-in set (FR-100)")

	// No session state or hash key under any user; no bcrypt-shaped string
	// anywhere in the response (checker F5: the hash may nest — release's
	// gateway.users[].tokens[].hash sits under the user's tokens — so the
	// inspection walks the whole response, and the shape match is a search
	// inside each string value, not an anchored match on the whole document,
	// which can never start with `$2`).
	servedUsers, _ := mServed["gateway"].(map[string]any)["users"].([]any)
	require.NotEmpty(t, servedUsers, "the fixture account must be served")
	for _, u := range servedUsers {
		servedUser, _ := u.(map[string]any)
		for _, banned := range []string{"sessions", "session_token_hash", "hash"} {
			_, present := servedUser[banned]
			require.False(t, present,
				"GET /config must not serve %q under any user (FR-100); got %v", banned, servedUser[banned])
		}
	}
	leaks := laneCBcryptLeaks(mServed, "$")
	require.Empty(t, leaks,
		"GET /config must not serve any credential hash anywhere in the response (FR-100) — "+
			"release serves gateway.users[].tokens[].hash (bearer bcrypt hashes) because redactSensitiveFields "+
			"matches no keyword in \"hash\"; found: %v", leaks)

	// Instrument control (test-side only): a deliberately leaking response —
	// a hash nested exactly where release leaked it, tokens[].hash — must be
	// found by the very scan above. A control-less scanner cannot tell
	// "clean" from "blind" (checker F5).
	leaking := map[string]any{
		"gateway": map[string]any{
			"users": []any{
				map[string]any{
					"username": "someone",
					"tokens":   []any{map[string]any{"hash": mustBcrypt(t, "leaking-plain")}},
					"other":    "prefix " + strings.Repeat("a", 64) + " suffix",
				},
			},
		},
	}
	found := laneCBcryptLeaks(leaking, "$")
	require.ElementsMatch(t, []string{"$.gateway.users[0].tokens[0].hash", "$.gateway.users[0].other"}, found,
		"the instrument control must find both bcrypt and digest leaks, even under an unrelated key")

	// Evidence, not an oracle: the OLD instrument (an anchored regex over the
	// whole serialized document) matched nothing even on the leaking
	// response, because the document starts with `{` — which is exactly why
	// the recursive walker above is the oracle now. Kept as recorded evidence
	// of the defect (checker F5); it is never read as a pass of the product.
	assert.NotRegexp(t, regexp.MustCompile(`^\$2[aby]\$`), serializedConfigJSON(t, leaking),
		"evidence only: the old anchored whole-document form is blind even to a deliberate leak")
}

// TestBrowserSessions_Audit — order 19, FR-088. Each step's events, exactly;
// none holds a cookie value, hash or raw User-Agent; with no auditor the same
// steps write nothing and answer the same.
func TestBrowserSessions_Audit(t *testing.T) {
	t.Run("created and ended events carry cause, account and id, never a cookie or hash", func(t *testing.T) {
		home := t.TempDir()
		laneCWriteSessionsFile(t, home, laneCUsername, []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
		})
		cfg := laneCFixtureConfigWithBearer(home)
		// The auditor exists only when sandbox.audit_log is on (loop_construct
		// initializeAudit gates on cfg.Sandbox.AuditLog; BE report 5b: the
		// hand-built fixture's zero value kept it off, so no event was written).
		cfg.Sandbox.AuditLog = true
		// The audit logger's Dir is the WORKSPACE's parent (initializeAudit:
		// filepath.Join(nal.homePath, "system"), nal.homePath =
		// filepath.Dir(cfg.AgentHomeBasePath())). Production's workspace lives
		// inside the home (Defaults.Home = <home>/workspace); the fixture
		// mirrors that shape so the audit file lands inside THIS test's
		// tmpDir — with the bare tmpDir the parent would be /tmp.
		cfg.Agents.Defaults.Home = filepath.Join(home, "workspace")
		srv := laneCStartGatewayCfg(t, cfg, home)
		a := laneCLogin(t, srv) // browser_sign_in.created
		_ = a
		storedBeforeEnd := browserSessionEntriesOnDisk(t, home, laneCUsername)
		require.Len(t, storedBeforeEnd, 3, "the leak check covers the two seeded sign-ins and the newly created sign-in")

		// End B from A (cause "end").
		aEntry := laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop")
		res := laneCBrowserFromEntry(t, srv, aEntry).
			do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()

		events := laneCAuditEvents(t, home)
		created := laneCAuditOf(events, "browser_sign_in.created")
		ended := laneCAuditOf(events, "browser_sign_in.ended")
		require.Len(t, created, 1, "FR-088: one browser_sign_in.created per sign-in; release writes none")
		require.Len(t, ended, 1, "FR-088: one browser_sign_in.ended for the ended id; release writes none")
		// The event fields ride the auditor's Entry envelope: cause, account
		// and id sit under "details" (pkg/audit Entry.Details; BE report 5b:
		// the row read them at the top level).
		endedDetails, _ := ended[0]["details"].(map[string]any)
		require.Equal(t, "end", endedDetails["cause"], "FR-088: the ended event names its cause")
		require.Equal(t, laneCUsername, endedDetails["account"], "FR-088: the event names the account")
		require.Equal(t, "bbbbbbbbbbbbbbbb", endedDetails["id"], "FR-088: the event names the sign-in id")
		require.Equal(t, laneCUsername, ended[0]["user"], "FR-088: the entry names the gateway principal")

		// No cookie value, no hash, no raw User-Agent anywhere in the events.
		for _, e := range events {
			raw, _ := json.Marshal(e)
			require.NotContains(t, string(raw), "omnipus-session=", "FR-088: no cookie value in audit events")
			assert.NotRegexp(t, regexp.MustCompile(`\$2[aby]\$`), string(raw), "FR-088: no hash in audit events")
			// The audit envelope has its own integrity digest; compare actual
			// stored credential hashes without excluding any event field.
			for _, entry := range storedBeforeEnd {
				hash, ok := entry["hash"].(string)
				require.True(t, ok, "each stored sign-in has an encoded credential hash")
				require.NotContains(t, string(raw), hash, "FR-088: no stored browser hash anywhere in audit events")
			}
		}
	})

	t.Run("every end cause names its exact event", func(t *testing.T) {
		// Checker F6 (spec lines 736–742): one browser_sign_in.ended per
		// ended id with its cause — end (the first subtest above),
		// sign_out_others, sign_out, eviction, expiry, password_change — and
		// for the failed save one ended event with saved: false. Each drive
		// runs twice below: once with the auditor (exact event set asserted)
		// and once with none (the same steps answer the same and write
		// nothing — FR-088's second half, repeated for every drive).
		drives := []struct {
			name string
			run  func(t *testing.T, auditor bool)
		}{
			{"sign_out_others", laneCDriveAuditSignOutOthers},
			{"sign_out", laneCDriveAuditSignOut},
			{"eviction", laneCDriveAuditEviction},
			{"expiry", laneCDriveAuditExpiry},
			{"a failed save writes saved: false and one ERROR naming it", laneCDriveAuditFailedSave},
			{"password_change", laneCDriveAuditPasswordChange},
		}
		for _, drive := range drives {
			t.Run(drive.name, func(t *testing.T) { drive.run(t, true) })
		}
		for _, drive := range drives {
			t.Run("no auditor: "+drive.name, func(t *testing.T) { drive.run(t, false) })
		}
	})
}

// laneCAuditGateway starts the audit fixture gateway: the given seeded
// sign-ins, the auditor on or off per auditor, the audit dir inside this
// test's tmpDir (the auditor's dir is the workspace's parent, so
// Defaults.Home mirrors production's <home>/workspace — see laneCAuditEvents).
func laneCAuditGateway(t *testing.T, auditor bool, entries []laneCSignInEntry) *httptestServerShim {
	t.Helper()
	home := t.TempDir()
	laneCWriteSessionsFile(t, home, laneCUsername, entries)
	cfg := laneCFixtureConfigWithBearer(home)
	if auditor {
		// The auditor exists only when sandbox.audit_log is on (loop_construct
		// initializeAudit gates on cfg.Sandbox.AuditLog; BE report 5b).
		cfg.Sandbox.AuditLog = true
	}
	cfg.Agents.Defaults.Home = filepath.Join(home, "workspace")
	srv := laneCStartGatewayCfg(t, cfg, home)
	browsers := make(map[string]*laneCBrowser, len(entries))
	for _, e := range entries {
		browsers[e.ID] = laneCBrowserFromEntry(t, srv, e)
	}
	return &httptestServerShim{srv: srv, home: home, browsers: browsers, t: t}
}

// laneCRequireEndedEvents asserts the exact browser_sign_in.ended set of one
// audited drive: every event names `cause`, the account and its id, carries
// `saved`, and the ids are exactly wantIDs (order-free). wantCreated pins how
// many sign-ins the drive itself created (seeded sign-ins predate the log).
func laneCRequireEndedEvents(t *testing.T, home string, cause string, saved bool, wantCreated int, wantIDs ...string) {
	t.Helper()
	events := laneCAuditEvents(t, home)
	require.Len(t, laneCAuditOf(events, "browser_sign_in.created"), wantCreated,
		"FR-088: one browser_sign_in.created per sign-in created during the drive")
	ended := laneCAuditOf(events, "browser_sign_in.ended")
	got := make([]string, 0, len(ended))
	for _, e := range ended {
		d, _ := e["details"].(map[string]any)
		require.Equal(t, cause, d["cause"], "FR-088: the ended event for %v names its cause %q (spec lines 736–742)", d["id"], cause)
		require.Equal(t, laneCUsername, d["account"], "FR-088: the event names the account")
		require.Equal(t, saved, d["saved"], "FR-088: the ended event for %v carries saved: %v", d["id"], saved)
		id, _ := d["id"].(string)
		got = append(got, id)
	}
	require.ElementsMatch(t, wantIDs, got,
		"FR-088: exactly one browser_sign_in.ended per ended id (spec lines 736–742)")
}

// laneCRequireNoSavedFalseEvents pins the ruling's other half: in these
// drives the only browser_sign_in.ended carrying saved: false is the failed
// save's own event, which runs in its own isolated gateway (CA ruling
// 20 Dec 22:52Z; FR-088 carries `saved` true or false; spec line 741 pins
// saved: false for the failed save only).
func laneCRequireNoSavedFalseEvents(t *testing.T, home string) {
	t.Helper()
	for _, e := range laneCAuditOf(laneCAuditEvents(t, home), "browser_sign_in.ended") {
		d, _ := e["details"].(map[string]any)
		saved, ok := d["saved"].(bool)
		require.True(t, ok, "FR-088: every ended event carries a bool saved (id %v)", d["id"])
		require.True(t, saved,
			"FR-088: the only saved: false ended event is the failed save's own (CA ruling 20 Dec 22:52Z); got one for id %v", d["id"])
	}
}

// laneCRequireNoAuditFile asserts the no-auditor half: the same steps wrote
// nothing at all.
func laneCRequireNoAuditFile(t *testing.T, home string) {
	t.Helper()
	_, statErr := os.Stat(filepath.Join(home, "system", "audit.jsonl"))
	require.True(t, errors.Is(statErr, os.ErrNotExist),
		"FR-088: with no auditor configured nothing is written to the audit home")
	require.Empty(t, laneCAuditEvents(t, home), "FR-088: no audit events with no auditor configured")
}

func laneCDriveAuditSignOutOthers(t *testing.T, auditor bool) {
	g := laneCAuditGateway(t, auditor, []laneCSignInEntry{
		laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
		laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
		laneCMintEntry("cccccccccccccccc", time.Now().Add(-3*time.Hour), "Firefox on Linux", "desktop"),
	})
	caller := laneCLogin(t, g.srv) // the one browser the bulk keeps
	res := caller.do(http.MethodPost, "/api/v1/auth/browser-sessions/sign-out-others", nil, true)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK, "the bulk sign-out answers 200")
	require.InDelta(t, 3, laneCDecode(t, res)["ended"], 0, "the bulk ends the three other browsers")
	if auditor {
		laneCRequireEndedEvents(t, g.home, "sign_out_others", true, 1,
			"aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb", "cccccccccccccccc")
		laneCRequireNoSavedFalseEvents(t, g.home)
	} else {
		laneCRequireNoAuditFile(t, g.home)
	}
}

func laneCDriveAuditSignOut(t *testing.T, auditor bool) {
	g := laneCAuditGateway(t, auditor, []laneCSignInEntry{
		laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
	})
	b := laneCLogin(t, g.srv)
	// The created-id lookup reads the audit file the login's OnCreated wrote;
	// with no auditor there is no audit file, so the lookup runs only on the
	// audited variant (the no-auditor variant asserts the 204 and that the
	// same steps wrote nothing).
	createdID := ""
	if auditor {
		createdID = laneCFirstCreatedID(t, g.home)
	}
	res := b.do(http.MethodPost, "/api/v1/auth/logout", nil, true)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusNoContent,
		"sign-out answers the unchanged 204 logout contract (contracts/openapi.yaml /auth/logout)")
	if auditor {
		laneCRequireEndedEvents(t, g.home, "sign_out", true, 1, createdID)
		laneCRequireNoSavedFalseEvents(t, g.home)
	} else {
		laneCRequireNoAuditFile(t, g.home)
	}
}

func laneCDriveAuditEviction(t *testing.T, auditor bool) {
	entries := laneCTenEntries()
	g := laneCAuditGateway(t, auditor, entries)
	for _, e := range entries { // last-use order t1..t10 (D-5 row 3's drive)
		g.use(e.ID)
	}
	laneCLogin(t, g.srv) // the 11th evicts the one used longest ago
	if auditor {
		laneCRequireEndedEvents(t, g.home, "eviction", true, 1, entries[0].ID)
		laneCRequireNoSavedFalseEvents(t, g.home)
	} else {
		laneCRequireNoAuditFile(t, g.home)
	}
}

func laneCDriveAuditExpiry(t *testing.T, auditor bool) {
	g := laneCAuditGateway(t, auditor, []laneCSignInEntry{
		laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
		laneCMintEntry("xxxxxxxxxxxxxxxx", time.Now().Add(-24*time.Hour-5*time.Second).UTC(), "Safari on iPadOS", "tablet"),
	})
	// X's request answers 401 (the expiry is enforced server-side, FR-079)
	// and that drive's HandleExpired writes the expiry end once (store.go:
	// Authenticate → HandleExpired; no file write — C-1 item 4 — and per the
	// CA ruling 20 Dec 22:52Z the audited event carries saved: true, not
	// false).
	res := g.browsers["xxxxxxxxxxxxxxxx"].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusUnauthorized, "the expired sign-in is refused")
	resA := g.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
	defer resA.Body.Close()
	laneCRequireStatus(t, resA, http.StatusOK, "control: the live sign-in still authenticates")
	if auditor {
		// CA ruling 20 Dec 22:52Z (expiry saved true): an expiry end event is
		// audited saved: true — FR-088 carries `saved` true or false, and the
		// failed save is the only event spec line 741 pins to saved: false.
		// The product passes false today (browsersession/store.go::
		// HandleExpired → OnSaved(ended, false), the auth path's own expiry
		// write), so this row is an expected product red on HEAD.
		laneCRequireEndedEvents(t, g.home, "expiry", true, 0, "xxxxxxxxxxxxxxxx")
		laneCRequireNoSavedFalseEvents(t, g.home)
	} else {
		laneCRequireNoAuditFile(t, g.home)
	}
}

func laneCDriveAuditFailedSave(t *testing.T, auditor bool) {
	if laneCBrowserSessionsWriteFailSeam == nil {
		t.Fatal("BLOCKED: the FR-099 write-failure seam for browser_sessions.json not implemented on release - spec FR-099, audit scenario line 740 (one browser_sign_in.ended with saved: false), order 19")
	}
	g := laneCAuditGateway(t, auditor, []laneCSignInEntry{
		laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
		laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
	})
	ctrl := laneCArmedWriteFail(t)
	ctrl.setFailing(true)

	// The failed save logs exactly one ERROR naming it (spec line 796); the
	// capture runs only around the End so the harness's own logging stays
	// out of the oracle. Test-side only.
	capture := laneCCaptureLogs(t)
	res := g.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusInternalServerError, "the End's save fails (row 12)")
	laneCRequireExactBody(t, res, laneCErrUnsavedEnd, "the failed save answers the uncoded 500 body")
	errorRecords := capture.errorsContaining("could not be saved")
	require.Len(t, errorRecords, 1,
		"spec line 796: exactly one ERROR is logged naming the failed save; got %v", capture.renderAll())
	rec := errorRecords[0]
	require.Equal(t, laneCUsername, rec.attrs["account"], "the ERROR names the account")
	require.Contains(t, rec.attrs["ids"], "bbbbbbbbbbbbbbbb", "the ERROR names the failed sign-in's id")
	require.Equal(t, "end", rec.attrs["cause"], "the ERROR names the cause")
	for _, banned := range []string{
		g.browsers["aaaaaaaaaaaaaaaa"].session, g.browsers["bbbbbbbbbbbbbbbb"].session,
	} {
		require.NotContains(t, rec.render(), banned,
			"spec line 796: the ERROR carries no cookie value")
	}
	require.NotRegexp(t, regexp.MustCompile(`\$2[aby]\$|(?i:[a-f0-9]{64})`), rec.render(),
		"spec line 796: the ERROR carries no hash")

	if auditor {
		laneCRequireEndedEvents(t, g.home, "end", false, 0, "bbbbbbbbbbbbbbbb")
	} else {
		laneCRequireNoAuditFile(t, g.home)
	}
}

func laneCDriveAuditPasswordChange(t *testing.T, auditor bool) {
	g := laneCAuditGateway(t, auditor, []laneCSignInEntry{
		laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
		laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
	})
	res := g.browsers["aaaaaaaaaaaaaaaa"].do(http.MethodPost, "/api/v1/auth/change-password",
		map[string]any{"current_password": laneCPassword, "new_password": "NewPass456!"}, true)
	defer res.Body.Close()
	laneCRequireStatus(t, res, http.StatusOK, "the password change answers 200")
	// "two for the password change" (spec line 738): every live browser ends,
	// one event each.
	if auditor {
		laneCRequireEndedEvents(t, g.home, "password_change", true, 0,
			"aaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbb")
		laneCRequireNoSavedFalseEvents(t, g.home)
	} else {
		laneCRequireNoAuditFile(t, g.home)
	}
}

// laneCFirstCreatedID returns the id of the drive's first
// browser_sign_in.created event (the id a later ended event must name).
func laneCFirstCreatedID(t *testing.T, home string) string {
	t.Helper()
	created := laneCAuditOf(laneCAuditEvents(t, home), "browser_sign_in.created")
	require.NotEmpty(t, created, "FR-088: the sign-in wrote browser_sign_in.created")
	d, _ := created[0]["details"].(map[string]any)
	id, _ := d["id"].(string)
	require.NotEmpty(t, id, "FR-088: the created event names the sign-in id")
	return id
}

// laneCLogRecord is one captured log record with its attrs flattened.
type laneCLogRecord struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

// render is the record's full text for the no-cookie/no-hash scans.
func (r laneCLogRecord) render() string {
	return r.msg + " " + fmt.Sprint(r.attrs)
}

// laneCLogCapture swaps the default slog logger for a capturing handler and
// restores it on cleanup. Test-side only; the product logs through the
// package-level slog entry points, which read slog.Default().
type laneCLogCapture struct {
	mu      sync.Mutex
	records []laneCLogRecord
}

func laneCCaptureLogs(t *testing.T) *laneCLogCapture {
	t.Helper()
	c := &laneCLogCapture{}
	prev := slog.Default()
	slog.SetDefault(slog.New(c))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return c
}

func (c *laneCLogCapture) Enabled(_ context.Context, _ slog.Level) bool { return true }

func (c *laneCLogCapture) Handle(_ context.Context, r slog.Record) error {
	rec := laneCLogRecord{level: r.Level, msg: r.Message, attrs: map[string]string{}}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = fmt.Sprint(a.Value.Resolve())
		return true
	})
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, rec)
	return nil
}

func (c *laneCLogCapture) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *laneCLogCapture) WithGroup(string) slog.Handler      { return c }

func (c *laneCLogCapture) errorsContaining(needle string) []laneCLogRecord {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []laneCLogRecord
	for _, r := range c.records {
		if r.level == slog.LevelError && strings.Contains(r.msg, needle) {
			out = append(out, r)
		}
	}
	return out
}

func (c *laneCLogCapture) renderAll() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.records))
	for _, r := range c.records {
		out = append(out, r.render())
	}
	return strings.Join(out, " | ")
}

// TestBrowserSessions_ConfigWritersCannotRestore — order 10, FR-100,
// R2-CRIT-001. The config.json writers must not bring a removed sign-in back,
// in both orders, across a restart; an unreadable sign-in file signs everybody
// out.
func TestBrowserSessions_ConfigWritersCannotRestore(t *testing.T) {
	t.Run("a whole-file save from an older copy (config.UpdateConfigFile) — both orders, restart", func(t *testing.T) {
		// Spec lines 819–826, writer 3 of 4, both orders (checker F7). The
		// writer is synchronous, so this test's gap between its read (below)
		// and its write IS the paused-at-barrier form: "the writer has read
		// config.json" — held — "A ends B and gets 204; the writer then
		// completes".
		for _, order := range []string{"writer paused, then the End", "writer completes first, then the End"} {
			t.Run(order, func(t *testing.T) {
				home := t.TempDir()
				entries := []laneCSignInEntry{
					laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
					laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
				}
				laneCWriteSessionsFile(t, home, laneCUsername, entries)
				srv := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home)
				a := laneCBrowserFromEntry(t, srv, entries[0])

				// The writer's read: config.json goes into a snapshot BEFORE
				// anything else — verbatim, so whatever sign-in-related state
				// existed then rides along in the write-back (on this revision
				// that is the fixture's session_token_hash field; sign-ins
				// themselves live in browser_sessions.json, not config.json,
				// so there is nothing else to seed).
				cfgPath := filepath.Join(home, "config.json")
				olderRaw, err := os.ReadFile(cfgPath)
				require.NoError(t, err, "the older copy is read before the end")
				var older map[string]any
				require.NoError(t, json.Unmarshal(olderRaw, &older),
					"the older copy is a faithful snapshot of config.json before the end")

				endB := func() {
					res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
					defer res.Body.Close()
					laneCRequireStatus(t, res, http.StatusNoContent, order+": the End answers 204")
				}
				runWriter := func() {
					// The tree's one writer entry point, config.UpdateConfigFile
					// (the spec's code map names config.SaveConfig, which does
					// not exist at this revision — drift reported; the lead
					// corrects the spec lines separately), writing the WHOLE
					// older snapshot back over the live map, plus this
					// writer's own marker.
					res2, werr := config.UpdateConfigFile(cfgPath, func(m map[string]any) error {
						for k, v := range older {
							m[k] = v
						}
						m["laneC_writer_marker"] = true // the writer's own change
						return nil
					})
					require.NoError(t, werr, "the writer completes its save")
					require.True(t, res2.Committed, "the writer really wrote config.json")
				}
				if order == "writer paused, then the End" {
					endB()
					runWriter()
				} else {
					runWriter()
					endB()
				}

				// The writer's own change is in config.json (the spec's "the
				// writer really ran"), read BEFORE the restart, whose fixture
				// write would clobber it.
				raw, rerr := os.ReadFile(cfgPath)
				require.NoError(t, rerr)
				require.Contains(t, string(raw), "laneC_writer_marker",
					order+": the writer's own change is in config.json (the barrier's done signal alone is not success)")

				// The gateway restarts on the same home folder (spec line 823).
				srv2 := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home)
				b2 := laneCBrowserFromEntry(t, srv2, entries[1])
				resB := b2.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
				defer resB.Body.Close()
				laneCRequireStatus(t, resB, http.StatusUnauthorized,
					order+": B's old cookie answers 401 after the restart")
				require.NotContains(t, laneCSessionIDs(t, home, laneCUsername), "bbbbbbbbbbbbbbbb",
					"FR-100/R2-CRIT-001: the whole-file save must not restore the removed sign-in (spec line 824)")
				require.Equal(t, []string{"aaaaaaaaaaaaaaaa"}, laneCSessionIDs(t, home, laneCUsername),
					"browser_sessions.json holds only A after the writer ran and the restart")
			})
		}
	})

	t.Run("a Settings save (PUT /config) — both orders, restart, the save's own change on disk", func(t *testing.T) {
		// Spec lines 819–826, writer 4 of 4, both orders (checker F7). PUT
		// /config reads the whole config and writes it in one handler — a
		// pause inside it is not reachable without a new product seam (named
		// gap in the author's addendum), so these rows exercise the two
		// write ORDERINGS around the End, not a mid-write pause (the
		// held-at-a-barrier write is the UpdateConfigFile rows' own
		// subtests); the disk effect, the restart and B's 401 are the
		// spec's own assertions.
		for _, order := range []string{"the End's removal saved, then the whole-config PUT write (the PUT must not restore it)", "the whole-config PUT write completes, then the End"} {
			t.Run(order, func(t *testing.T) {
				home := t.TempDir()
				entries := []laneCSignInEntry{
					laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
					laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
				}
				laneCWriteSessionsFile(t, home, laneCUsername, entries)
				srv := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home)
				a := laneCBrowserFromEntry(t, srv, entries[0])

				endB := func() {
					res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
					defer res.Body.Close()
					laneCRequireStatus(t, res, http.StatusNoContent, order+": the End answers 204")
				}
				runWriter := func() {
					// A Settings save (PUT /config) — a real whole-config
					// writer. Port 8099 is the writer's own change: the
					// fixture's port is 8080, so a disk check for 8099 proves
					// THIS save wrote (the old row wrote the fixture's own
					// 8080 and could not have told the PUT's write from it).
					req, rerr := http.NewRequest(http.MethodPut, srv.URL+"/api/v1/config",
						strings.NewReader(`{"gateway":{"port":8099}}`))
					require.NoError(t, rerr)
					req.Header.Set("Authorization", "Bearer "+laneCFixtureBearerRaw(900))
					req.Header.Set("Content-Type", "application/json")
					resPut2, derr := srv.Client().Do(req)
					require.NoError(t, derr)
					body := laneCReadBody(t, resPut2)
					resPut2.Body.Close()
					require.Equal(t, http.StatusOK, resPut2.StatusCode,
						"the Settings save (PUT /config) must succeed (the writer really ran): %s", body)
				}
				if order == "the End's removal saved, then the whole-config PUT write (the PUT must not restore it)" {
					endB()
					runWriter()
				} else {
					runWriter()
					endB()
				}

				// The writer's own change is in config.json, read BEFORE the
				// restart, whose fixture write would clobber it.
				raw, rerr := os.ReadFile(filepath.Join(home, "config.json"))
				require.NoError(t, rerr)
				var disk map[string]any
				require.NoError(t, json.Unmarshal(raw, &disk))
				gw, _ := disk["gateway"].(map[string]any)
				require.Equal(t, float64(8099), gw["port"],
					order+": the Settings save's own change is in config.json (the writer really ran)")

				// The gateway restarts on the same home folder (spec line 823).
				srv2 := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home)
				b2 := laneCBrowserFromEntry(t, srv2, entries[1])
				resB := b2.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
				defer resB.Body.Close()
				laneCRequireStatus(t, resB, http.StatusUnauthorized,
					order+": B's old cookie answers 401 after the restart")
				require.NotContains(t, laneCSessionIDs(t, home, laneCUsername), "bbbbbbbbbbbbbbbb",
					"FR-100: the Settings save must not restore the removed sign-in (spec line 824)")
			})
		}
	})

	t.Run("the config watcher's reload paths (SearXNG repair, web-search role migration) at a barrier", func(t *testing.T) {
		if laneCConfigWriteBarrierSeam == nil {
			t.Fatal("BLOCKED: the config-writer barrier seam (plants the field the writer rewrites, pauses the writer after it read config.json and before it writes) not implemented on release - spec FR-099 (a second hook holds a write at a barrier), order 10, Scenario: No config.json writer can bring a removed sign-in back")
		}
		for _, writer := range []string{"searxng-repair", "web-search-roles"} {
			for _, order := range []string{"writer paused, then the End", "writer completes first, then the End"} {
				t.Run(writer+" / "+order, func(t *testing.T) {
					home := t.TempDir()
					entries := []laneCSignInEntry{
						laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
						laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
					}
					laneCWriteSessionsFile(t, home, laneCUsername, entries)
					srv := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home)
					a := laneCBrowserFromEntry(t, srv, entries[0])

					// Arm the barrier for this writer: the seam plants the
					// field the writer rewrites into home's config.json (the
					// scenario's Given), and that change is what the config
					// watcher reloads on.
					armed := make(chan struct{})
					resume := make(chan struct{})
					done := make(chan struct{}, 1)
					stop := laneCConfigWriteBarrierSeam(home, writer, func() <-chan struct{} {
						close(armed)
						return resume
					}, func() { done <- struct{}{} })
					t.Cleanup(stop)

					select {
					case <-armed:
					case <-time.After(30 * time.Second):
						t.Fatalf("the %s writer never reached its config.json write barrier", writer)
					}

					if order == "writer paused, then the End" {
						// A ends B and gets 204 while the writer is paused
						// holding its stale read.
						res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
						defer res.Body.Close()
						laneCRequireStatus(t, res, http.StatusNoContent, order+": the End answers 204 while the writer is paused")
						close(resume)
						select {
						case <-done:
						case <-time.After(30 * time.Second):
							t.Fatalf("the %s writer never completed its write after release", writer)
						}
					} else {
						// The writer completes first, then A ends B: the same
						// result (the scenario's And).
						close(resume)
						select {
						case <-done:
						case <-time.After(30 * time.Second):
							t.Fatalf("the %s writer never completed its write", writer)
						}
						res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
						defer res.Body.Close()
						laneCRequireStatus(t, res, http.StatusNoContent, order+": the End answers 204 after the writer completed")
					}

					// The writer really ran: its write completed (done), and
					// config.json still parses afterwards (read BEFORE the
					// restart, whose fixture write would clobber it). The
					// done signal alone is not success (the seam signals
					// completion even on a failed write — checker F7), so the
					// writer's OWN persisted effect is asserted on disk:
					// the SearXNG repair scrubs the planted tools.web.searxng
					// section away; the role migration writes its
					// roles_migrated_at marker (searxng_cleanup.go /
					// web_search_roles.go, the writers the seam drives).
					cfgRaw, err := os.ReadFile(filepath.Join(home, "config.json"))
					require.NoError(t, err, "config.json must be readable after the writer ran")
					var cfgMap map[string]any
					require.NoError(t, json.Unmarshal(cfgRaw, &cfgMap),
						order+": the writer's rewrite left config.json parseable")
					tools, _ := cfgMap["tools"].(map[string]any)
					web, _ := tools["web"].(map[string]any)
					switch writer {
					case "searxng-repair":
						_, stillThere := web["searxng"]
						require.False(t, stillThere,
							order+": the SearXNG repair's own change is in config.json — the planted section is scrubbed (the writer really ran)")
					case "web-search-roles":
						marker, _ := web["roles_migrated_at"].(string)
						require.NotEmpty(t, marker,
							order+": the role migration's own change is in config.json — roles_migrated_at is written (the writer really ran)")
					}

					// The gateway restarts on the same home folder.
					srv2 := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home)
					b2 := laneCBrowserFromEntry(t, srv2, entries[1])
					resB := b2.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
					defer resB.Body.Close()
					laneCRequireStatus(t, resB, http.StatusUnauthorized,
						order+": B's old cookie answers 401 after the restart")
					require.NotContains(t, laneCSessionIDs(t, home, laneCUsername), "bbbbbbbbbbbbbbbb",
						order+": browser_sessions.json does not hold B after the restart")
				})
			}
		}
	})

	t.Run("an unreadable sign-in file signs everybody out", func(t *testing.T) {
		home := t.TempDir()
		laneCWriteSessionsFile(t, home, laneCUsername, []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
		})
		// Corrupt the file: present but not valid JSON.
		require.NoError(t, os.WriteFile(filepath.Join(home, laneCSessionsFile), []byte("{not json"), 0o600))

		srv := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home) // the start loads the file
		b := laneCBrowserFromEntry(t, srv, laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"))
		res := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusUnauthorized,
			"an unreadable sign-in file is treated as an empty set — every browser signs in again (FR-100)")
	})
}

// ---------------------------------------------------------------------------
// Helpers.

func configHashOf(plain string) (string, error) {
	h, err := bcrypt.GenerateFromPassword([]byte(plain), bcrypt.MinCost)
	return string(h), err
}

func mustBcrypt(t *testing.T, plain string) string {
	t.Helper()
	h, err := configHashOf(plain)
	require.NoError(t, err)
	return h
}

// laneCBcryptLeaks walks v recursively (maps, slices, any nesting depth) and
// returns the path of every string holding a bcrypt hash or a 64-character
// hexadecimal digest. Embedded hashes are detected under any key.
func laneCBcryptLeaks(v any, path string) []string {
	bcryptShape := regexp.MustCompile(`\$2[aby]\$|(?i:[a-f0-9]{64})`)
	var out []string
	var walk func(node any, at string)
	walk = func(node any, at string) {
		switch n := node.(type) {
		case map[string]any:
			for k, child := range n {
				walk(child, at+"."+k)
			}
		case []any:
			for i, child := range n {
				walk(child, fmt.Sprintf("%s[%d]", at, i))
			}
		case string:
			if bcryptShape.MatchString(n) {
				out = append(out, at)
			}
		case json.Number:
			// numbers never carry the shape
		}
	}
	walk(v, path)
	return out
}

func serializedConfigJSON(t *testing.T, m map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(m)
	require.NoError(t, err)
	return string(raw)
}

// laneCAuditEvents reads the audit log the AgentLoop writes and returns the
// decoded entries (empty when the file does not exist yet). The audit
// logger's Dir is the loop's homePath — the WORKSPACE's parent
// (pkg/agent/loop_construct.go::initializeAudit: filepath.Join(nal.homePath,
// "system") with nal.homePath = filepath.Dir(cfg.AgentHomeBasePath())). The
// audit subtests mirror production's shape (workspace inside the home:
// Defaults.Home = <home>/workspace), so the audit file lands inside THIS
// test's tmpDir — never in the tmpDir's parent.
func laneCAuditEvents(t *testing.T, home string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, "system", "audit.jsonl"))
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, line := range regexp.MustCompile(`\r?\n`).Split(string(data), -1) {
		if line == "" {
			continue
		}
		var m map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &m), "audit.jsonl lines are JSON objects")
		out = append(out, m)
	}
	return out
}

// laneCAuditOf filters the events by their event name.
func laneCAuditOf(events []map[string]any, event string) []map[string]any {
	out := []map[string]any{}
	for _, e := range events {
		if e["event"] == event {
			out = append(out, e)
		}
	}
	return out
}

func TestBrowserSessions_HashLeakScannerRecognizesDigests(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value string
		leaks int
	}{
		{"below_digest_length", strings.Repeat("a", 63), 0},
		{"digest_length", strings.Repeat("a", 64), 1},
		{"embedded_digest", "prefix " + strings.Repeat("a", 64) + " suffix", 1},
		{"longer_hex_value", strings.Repeat("a", 65), 1},
		{"uppercase_digest", strings.Repeat("A", 64), 1},
		{"not_hex", strings.Repeat("z", 64), 0},
		{"bcrypt_a", "$2a$", 1},
		{"bcrypt_b", "$2b$", 1},
		{"bcrypt_y", "$2y$", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found := laneCBcryptLeaks(map[string]any{"other": []any{tc.value}}, "$")
			require.Len(t, found, tc.leaks, "the scanner must recognize encoded credential hashes")
			if tc.leaks != 0 {
				require.Equal(t, []string{"$.other[0]"}, found, "the scanner must identify the exact nested path")
			}
		})
	}
}

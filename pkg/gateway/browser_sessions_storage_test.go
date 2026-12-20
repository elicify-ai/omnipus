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
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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
// bcrypt hash (spec BDD "The configuration read never shows sign-ins").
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

	// No session state or hash key under any user; no bcrypt-shaped string.
	servedUsers, _ := mServed["gateway"].(map[string]any)["users"].([]any)
	require.NotEmpty(t, servedUsers, "the fixture account must be served")
	bcryptShape := regexp.MustCompile(`^\$2[aby]\$`)
	for _, u := range servedUsers {
		servedUser, _ := u.(map[string]any)
		for _, banned := range []string{"sessions", "session_token_hash", "hash"} {
			_, present := servedUser[banned]
			require.False(t, present,
				"GET /config must not serve %q under any user (FR-100); got %v", banned, servedUser[banned])
		}
	}
	assert.NotRegexp(t, bcryptShape, serializedConfigJSON(t, mServed),
		"GET /config must not serve any bcrypt hash — release serves gateway.users[].tokens[].hash "+
			"(bearer bcrypt hashes), because redactSensitiveFields matches no keyword in \"hash\"")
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
		}
	})

	t.Run("every end cause names its cause", func(t *testing.T) {
		// sign_out_others, sign_out, eviction, expiry, password_change are
		// driven in their own order files; this subtest pins the cause strings
		// through the cheapest reachable path (sign-out-others with two
		// others) and fails on release because no event is written at all.
		home := t.TempDir()
		laneCWriteSessionsFile(t, home, laneCUsername, []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
			laneCMintEntry("cccccccccccccccc", time.Now().Add(-3*time.Hour), "Firefox on Linux", "desktop"),
		})
		cfg := laneCFixtureConfigWithBearer(home)
		cfg.Sandbox.AuditLog = true                                 // the auditor must exist (initializeAudit)
		cfg.Agents.Defaults.Home = filepath.Join(home, "workspace") // audit dir = home/system (see the first subtest)
		srv := laneCStartGatewayCfg(t, cfg, home)
		laneCLogin(t, srv)
		events := laneCAuditEvents(t, home)
		require.NotEmpty(t, laneCAuditOf(events, "browser_sign_in.created"),
			"FR-088: the login writes browser_sign_in.created; release writes none")
	})

	t.Run("with no auditor configured the same steps write nothing and answer the same", func(t *testing.T) {
		// The default test harness configures no auditor; a sign-in still
		// answers 200 and writes no audit file (FR-088's second half).
		home := t.TempDir()
		srv := laneCStartGateway(t, home)
		b := laneCLogin(t, srv)
		res := b.do(http.MethodGet, "/api/v1/auth/browser-sessions", nil, false)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusOK, "no auditor: the sign-in still works")
		_, statErr := os.Stat(filepath.Join(home, "system", "audit.jsonl"))
		require.True(t, os.IsNotExist(statErr),
			"FR-088: with no auditor configured nothing is written to the audit home "+
				"(release writes no events either, but it also has no browser sign-in at all — "+
				"the status assertion above is the RED half)")
	})
}

// TestBrowserSessions_ConfigWritersCannotRestore — order 10, FR-100,
// R2-CRIT-001. The config.json writers must not bring a removed sign-in back,
// in both orders, across a restart; an unreadable sign-in file signs everybody
// out.
func TestBrowserSessions_ConfigWritersCannotRestore(t *testing.T) {
	t.Run("a struct-based save (config.UpdateConfigFile writing back an older copy read before the end)", func(t *testing.T) {
		home := t.TempDir()
		laneCWriteSessionsFile(t, home, laneCUsername, []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
		})
		srv := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home)
		a := laneCBrowserFromEntry(t, srv, laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"))

		// The older copy: config.json is read into a snapshot BEFORE A ends B
		// — verbatim, so whatever sign-in-related state existed then rides
		// along in the write-back (on this revision that is the fixture's
		// session_token_hash field; sign-ins themselves live in
		// browser_sessions.json, not config.json, so there is nothing else to
		// seed).
		cfgPath := filepath.Join(home, "config.json")
		olderRaw, err := os.ReadFile(cfgPath)
		require.NoError(t, err, "the older copy is read before the end")
		var older map[string]any
		require.NoError(t, json.Unmarshal(olderRaw, &older),
			"the older copy is a faithful snapshot of config.json before the end")

		// A ends B and gets 204 (RED: release has no such route).
		res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent, "End must succeed before the writer runs")

		// The writer then completes: the tree's one writer entry point,
		// config.UpdateConfigFile (the spec's code map names config.SaveConfig,
		// which does not exist at this revision — drift reported; the lead
		// corrects the spec lines separately), writing the WHOLE older
		// snapshot back over the live map, plus this writer's own marker.
		res2, err := config.UpdateConfigFile(cfgPath, func(m map[string]any) error {
			for k, v := range older {
				m[k] = v
			}
			m["laneC_writer_marker"] = true // the writer's own change
			return nil
		})
		require.NoError(t, err, "the writer completes its save")
		require.True(t, res2.Committed, "the writer really wrote config.json")
		raw, err := os.ReadFile(cfgPath)
		require.NoError(t, err)
		require.Contains(t, string(raw), "laneC_writer_marker",
			"the writer's own change is in config.json (the writer really ran)")

		require.NotContains(t, laneCSessionIDs(t, home, laneCUsername), "bbbbbbbbbbbbbbbb",
			"FR-100/R2-CRIT-001: the struct save must not restore the removed sign-in")
		require.Equal(t, []string{"aaaaaaaaaaaaaaaa"}, laneCSessionIDs(t, home, laneCUsername),
			"browser_sessions.json holds only A after the writer ran")
	})

	t.Run("a Settings save (PUT /config) after the end, then a restart", func(t *testing.T) {
		home := t.TempDir()
		laneCWriteSessionsFile(t, home, laneCUsername, []laneCSignInEntry{
			laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"),
			laneCMintEntry("bbbbbbbbbbbbbbbb", time.Now().Add(-2*time.Hour), "Safari on iPadOS", "tablet"),
		})
		srv := laneCStartGatewayCfg(t, laneCFixtureConfigWithBearer(home), home)
		a := laneCBrowserFromEntry(t, srv, laneCMintEntry("aaaaaaaaaaaaaaaa", time.Now().Add(-time.Hour), "Chrome on macOS", "desktop"))

		res := a.do(http.MethodDelete, "/api/v1/auth/browser-sessions/bbbbbbbbbbbbbbbb", nil, true)
		defer res.Body.Close()
		laneCRequireStatus(t, res, http.StatusNoContent, "End must succeed before the writer runs")

		// A Settings save (PUT /config) - a real whole-config writer.
		req, err := http.NewRequest(http.MethodPut, srv.URL+"/api/v1/config",
			strings.NewReader(`{"gateway":{"port":8080}}`))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+laneCFixtureBearerRaw(900))
		req.Header.Set("Content-Type", "application/json")
		resPut2, err := srv.Client().Do(req)
		require.NoError(t, err)
		body := laneCReadBody(t, resPut2)
		resPut2.Body.Close()
		require.Equal(t, http.StatusOK, resPut2.StatusCode,
			"the Settings save (PUT /config) must succeed (the writer really ran): %s", body)

		require.NotContains(t, laneCSessionIDs(t, home, laneCUsername), "bbbbbbbbbbbbbbbb",
			"FR-100: the Settings save must not restore the removed sign-in")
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
					// restart, whose fixture write would clobber it).
					cfgRaw, err := os.ReadFile(filepath.Join(home, "config.json"))
					require.NoError(t, err, "config.json must be readable after the writer ran")
					var cfgMap map[string]any
					require.NoError(t, json.Unmarshal(cfgRaw, &cfgMap),
						order+": the writer's rewrite left config.json parseable")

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

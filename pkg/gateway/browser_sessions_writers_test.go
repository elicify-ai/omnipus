// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Signed-in browsers (#1096, #1519 lane C) — order 10:
// TestBrowserSessions_ConfigWritersCannotRestore (FR-100, R2-CRIT-001: real
// loader and repair paths, both orders, restart) and the unreadable-file
// scenario with its honest R3-MAJ-003 deletion revival.
//
// RED author: qa-lead. Oracles: the scenario outline "No config.json writer
// can bring a removed sign-in back" (four writer examples, both orders,
// restart), the scenario "An unreadable sign-in file signs everybody out and
// never revives the old slot", R3-MAJ-003 (stated honestly), FR-100. Expected
// outcomes come from the scenarios, never from the code.

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// TestBrowserSessions_ConfigWritersCannotRestore proves that a config.json
// writer running after an End cannot bring the ended sign-in back, in both
// orders, across a restart. The struct-based save is driven for real (the
// real loader and UpdateConfigFile, carrying the copy loaded before the End);
// the reload and PUT /config rows need a barrier inside their handlers and
// are BLOCKED on that seam.
func TestBrowserSessions_ConfigWritersCannotRestore(t *testing.T) {
	// The writer's change marker: a field the stale copy sets so the test can
	// see the writer really ran (the scenario's "the writer's own change is in
	// config.json").
	withMarker := func(t *testing.T, f *bsFixture) *config.Config {
		t.Helper()
		stale, err := config.LoadConfig(filepath.Join(f.home, "config.json"))
		require.NoError(t, err, "the real loader reads config.json")
		stale.Gateway.LogLevel = "debug" // the writer's own change
		return stale
	}
	markerOnDisk := func(t *testing.T, home string) {
		t.Helper()
		var doc map[string]any
		require.NoError(t, json.Unmarshal(bsConfigDiskRaw(t, home), &doc))
		gateway, ok := doc["gateway"].(map[string]any)
		require.True(t, ok, "config.json carries the gateway object")
		require.Equal(t, "debug", gateway["log_level"],
			"the writer's own change is in config.json (the writer really ran)")
	}

	t.Run("struct-based save: read before the end, write after it — the end sticks", func(t *testing.T) {
		f := newBSFixture(t)
		a := f.login(bsChromeUA)
		b := f.login(bsSafariUA)
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false), "precondition: B")

		stale := withMarker(t, f) // the writer has read config.json
		// A ends B and gets 204.
		require.Equal(t, http.StatusNoContent,
			f.do(http.MethodDelete, bsEndPath(bsSessionID(b.Session)), a, "", nil, true).Code,
			"A ends B (204)")
		// The writer then completes: write the already-read stale settings,
		// not a fresh read or a no-op (CA #1519 re-aim, 2026-12-06).
		_, err := config.UpdateConfigFile(filepath.Join(f.home, "config.json"), func(m map[string]any) error {
			raw, err := json.MarshalIndent(stale, "", "  ")
			if err != nil {
				return err
			}
			return json.Unmarshal(raw, &m)
		})
		require.NoError(t, err, "the struct-based save really writes")
		// The gateway restarts.
		f.restartAPI()

		// B's old cookie answers 401; browser_sessions.json does not hold B;
		// the writer's own change is in config.json.
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false),
			"B's old cookie answers 401 — the config writer could not bring it back")
		require.NotContains(t, bsDiskIDs(t, f.home), bsSessionID(b.Session),
			"browser_sessions.json does not hold B")
		markerOnDisk(t, f.home)
	})

	t.Run("struct-based save, reverse order: write first, then the end", func(t *testing.T) {
		f := newBSFixture(t)
		a := f.login(bsChromeUA)
		b := f.login(bsSafariUA)
		stale := withMarker(t, f)
		_, err := config.UpdateConfigFile(filepath.Join(f.home, "config.json"), func(m map[string]any) error {
			raw, err := json.MarshalIndent(stale, "", "  ")
			if err != nil {
				return err
			}
			return json.Unmarshal(raw, &m)
		})
		require.NoError(t, err, "the writer completes first")
		// B is still signed in — a config write alone ends nobody.
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false),
			"B survives the config write (it touched no sign-in)")
		require.Equal(t, http.StatusNoContent,
			f.do(http.MethodDelete, bsEndPath(bsSessionID(b.Session)), a, "", nil, true).Code,
			"A ends B (204)")
		f.restartAPI()

		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, b, "", nil, false),
			"B's old cookie answers 401 after the restart — same result in the reverse order")
		require.NotContains(t, bsDiskIDs(t, f.home), bsSessionID(b.Session),
			"browser_sessions.json does not hold B")
		markerOnDisk(t, f.home)
	})

	// The remaining writer examples pause INSIDE their handler, between its
	// config read and its write: the config watcher's reload with the SearXNG
	// repair, the reload's web-search role migration, and a Settings save
	// (PUT /config). No HTTP-level lever pauses a handler mid-write; the
	// scenario prescribes test barriers for exactly this. BLOCKED, never
	// skipped — required by the scenario outline / order 10.
	t.Run("config watcher reload with the SearXNG repair", func(t *testing.T) {
		t.Fatal("BLOCKED: reload barrier seam (pause gateway_reload setupConfigWatcherPolling → loadConfigInternal → scrubSearXNGConfig between its read and its write) not implemented — " +
			"required by the scenario 'No config.json writer can bring a removed sign-in back' (order 10)")
	})
	t.Run("reload's web-search role migration", func(t *testing.T) {
		t.Fatal("BLOCKED: reload barrier seam (pause executeReload → MigrateWebSearchRoles between its read and its write) not implemented — " +
			"required by the scenario 'No config.json writer can bring a removed sign-in back' (order 10)")
	})
	t.Run("a Settings save (PUT /config)", func(t *testing.T) {
		t.Fatal("BLOCKED: PUT /config barrier seam (pause the handler's save between its read and its write) not implemented — " +
			"required by the scenario 'No config.json writer can bring a removed sign-in back' (order 10)")
	})
}

// TestBrowserSessions_UnreadableFileSignsEverybodyOut drives the scenario of
// the same name: an unreadable sign-in file is treated as an empty set, one
// error names it without leaking its content, the migration never re-runs,
// and R3-MAJ-003's deletion revival is stated honestly for both sides of the
// 24-hour boundary (crafted issued_at ages — no clock seam needed).
func TestBrowserSessions_UnreadableFileSignsEverybodyOut(t *testing.T) {
	t.Run("invalid JSON signs everybody out and never revives the legacy slot", func(t *testing.T) {
		token := bsSessionToken(t)
		f, _ := bsNewLegacyFixture(t, token, time.Now().Add(-time.Hour))
		a := f.login(bsChromeUA) // the migration created the set: legacy + A
		require.Len(t, bsDiskIDs(t, f.home), 2, "instrument: the legacy entry and A's entry are stored")

		// The file becomes unreadable as JSON before the next read.
		require.NoError(t, os.WriteFile(bsSessionsPath(f.home),
			[]byte("{not json at all SECRETCONTENTXYZ"), 0o600))
		logs := &bsLogCapture{}
		prevLogger := slog.Default()
		slog.SetDefault(slog.New(logs))
		f.restartAPI() // the unreadable file is read and logged when the store opens
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", nil, false),
			"the old browser answers 401")
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, a, "", nil, false),
			"browser A answers 401")
		slog.SetDefault(prevLogger)

		errs := logs.errorRecords()
		require.Len(t, errs, 1, "one error is logged naming the unreadable sign-in file, got %d", len(errs))
		blob := errs[0].Message
		errs[0].Attrs(func(at slog.Attr) bool {
			blob += " " + at.Key + "=" + fmt.Sprint(at.Value.Any())
			return true
		})
		require.Contains(t, blob, "browser_sessions", "the error names the unreadable sign-in file")
		require.NotContains(t, blob, "SECRETCONTENTXYZ", "the error holds no file content")

		// No legacy entry exists — the migration never re-runs.
		bsRequireNoLegacyEntry(t, f.home)

		// After A signs in again the file is valid and holds only A's entry.
		a2 := f.login(bsChromeUA)
		require.Equal(t, []string{bsSessionID(a2.Session)}, bsDiskIDs(t, f.home),
			"browser_sessions.json is valid again and holds only A's new entry")
	})

	t.Run("R3-MAJ-003: deleting the file re-runs the migration within 24 h", func(t *testing.T) {
		// Stated honestly, as the scenario's last clause does: this is the
		// documented reason deletion is not a way to sign out. The legacy
		// sign-in is 23 hours old, ended and its removal saved; the file is
		// deleted; the restart runs the migration again and the old cookie
		// answers 200.
		token := bsSessionToken(t)
		f, storedHash := bsNewLegacyFixture(t, token, time.Now().Add(-23*time.Hour))
		a := f.login(bsChromeUA) // migration: legacy + A
		legacyID := bsLegacyDerivedID(storedHash)
		require.Equal(t, http.StatusNoContent,
			f.do(http.MethodDelete, bsEndPath(legacyID), a, "", nil, true).Code,
			"the legacy sign-in is ended and its removal saved")
		require.NotContains(t, bsDiskIDs(t, f.home), legacyID, "instrument: the removal is on disk")

		require.NoError(t, os.Remove(bsSessionsPath(f.home)), "the file is deleted")
		f.restartAPI()
		bsRequireAuthed(t, f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", nil, false),
			"the migration runs again within 24 h — the old cookie answers 200 (documented)")
	})

	t.Run("R3-MAJ-003: after the 24 hours the deleted file does not revive", func(t *testing.T) {
		// CA Q4 / D-6 row 5: migration preserves the original issue time,
		// including an already expired legacy entry. Re-migration cannot reset
		// that time or make its cookie live. Retain the old file by moving it.
		issued := time.Now().Add(-25 * time.Hour).UTC().Truncate(time.Second)
		token := bsSessionToken(t)
		f, hash := bsNewLegacyFixture(t, token, issued)
		bsRequireExpiredLegacyOnDisk(t, f.home, hash, issued)
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", nil, false),
			"the 25-hour-old legacy cookie is refused before the file goes missing")

		require.NoError(t, os.Rename(bsSessionsPath(f.home), bsSessionsPath(f.home)+".before-remigration"))
		f.restartAPI()
		bsRequireExpiredLegacyOnDisk(t, f.home, hash, issued)
		bsRequireRefused(t, f.do(http.MethodGet, bsValidatePath, &bsJar{Session: token}, "", nil, false),
			"re-migration keeps the original issue time — the old cookie still answers 401")
	})
}

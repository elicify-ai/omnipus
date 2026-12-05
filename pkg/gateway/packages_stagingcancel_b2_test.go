package gateway

// RED B2 — the staging lifecycle with several agents (epic #1094, slice B2).
// The B2 delta's traceability names the B1 serialisation test
// (packages_stagingcancel_test.go::TestPackageApply_TwoStagingsSerialised)
// "to extend to a several-agent bundle" (B2A-14: "The landed import gate
// still serialises applies (409 import_in_progress); no lock is held during
// the reload."); the brief adds the cancel side: a several-agent staging
// cancels and leaves nothing. This file lives next to the B1 file and keeps
// it untouched.
//
// Oracle: docs/internal/specs/export-import-b1-spec.md lines 1745-1855 —
// B2A-14, B2A-06 (the format-2 manifest the fixture builds:
// scope "agents", per-element bytes, left_out, selection; no ref/owner/
// requires — Chief Architect ruling 19:01Z, 29 Nov), B2A-12 (the created
// rows answer in manifest order), B2A-10 (the landed upload caps). Every
// expected status, code and count below is transcribed from those rows,
// never read off a handler.
//
// RED today: the landed upload/reader accept format 1 with one agent only —
// staging a format-2 several-agent bundle is refused before anything else in
// these tests can run (B2A-09 moves the reader to formats 1 and 2; B2A-11
// moves the cap). The refusal IS the missing B2 staging surface and the first
// red names it.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// b2BundleAgentIDs returns the source ids of the fixture bundle, in element
// (manifest) order. The ids are stable so a failure replays.
func b2BundleAgentIDs(n int) []string {
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		ids = append(ids, fmt.Sprintf("b2-stage-agent-%02d", i))
	}
	return ids
}

// b2AgentsBundle builds a format-2 several-agent bundle in the shape B2A-06
// fixes: manifest first, scope "agents", per-element bytes, left_out and
// selection, and none of ref/owner/requires. Literal version 2 and scope
// "agents" — never the landed constants, which do not know them yet (the
// pkg/omnpkg fixture b2ArchiveParts follows the same rule).
func b2AgentsBundle(t *testing.T, n int) []byte {
	t.Helper()
	ids := b2BundleAgentIDs(n)
	elements := make([]map[string]any, 0, n)
	files := map[string]any{}
	parts := make([]tarPart, 0, 1+3*n)
	var manifestBody []byte

	// The entries are built first so the manifest's per-file table and the
	// per-element byte totals are derived from the real entry bytes.
	type entry struct {
		name string
		body []byte
	}
	entries := make([]entry, 0, 3*n)
	for i, id := range ids {
		name := fmt.Sprintf("Agent %02d", i)
		record, err := json.Marshal(mainRecord(id, name, "Drafts"))
		require.NoError(t, err)
		soul := []byte(fmt.Sprintf("Stage prompt %02d.\n", i))
		instructions := []byte(fmt.Sprintf("Stage rules %02d.\n", i))
		paths := []string{
			omnpkg.AgentsPrefix + id + "/" + omnpkg.AgentRecordName,
			omnpkg.AgentsPrefix + id + "/" + omnpkg.AgentSoulName,
			omnpkg.AgentsPrefix + id + "/" + omnpkg.AgentInstructionsNm,
		}
		bodies := [][]byte{record, soul, instructions}
		var bytes int64
		for j, path := range paths {
			entries = append(entries, entry{name: path, body: bodies[j]})
			files[path] = map[string]any{"sha256": sha256hex(bodies[j]), "size": len(bodies[j])}
			bytes += int64(len(bodies[j]))
		}
		elements = append(elements, map[string]any{
			"type": omnpkg.ElementTypeAgent, "schema": omnpkg.AgentSchemaVersion,
			"source_id": id, "name": name, "files": paths, "bytes": bytes,
		})
	}

	manifest := map[string]any{
		"format":            omnpkg.FormatName,
		"format_version":    2, // literal: B2's format, not the landed FormatVersion
		"scope":             "agents",
		"elements":          elements,
		"counts":            map[string]int{"agent": n},
		"files":             files,
		"source_build":      "v0.1.1-b2-staging-fixture",
		"created_at":        time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC).Format(time.RFC3339),
		"includes_sessions": false,
		"needs_secrets":     []any{},
		"left_out":          []any{},
		"selection":         map[string]any{"scope": "agents", "agent_ids": ids},
	}
	manifestBody, err := json.Marshal(manifest)
	require.NoError(t, err)

	parts = append(parts, tarPart{name: omnpkg.ManifestEntry, body: manifestBody})
	for _, e := range entries {
		parts = append(parts, tarPart{name: e.name, body: e.body})
	}
	return zstdTar(t, parts)
}

// b2StageBundle stages a several-agent bundle through the real upload route
// and returns the ready staging's id. RED today: the upload refuses the
// format-2 several-agent bundle, and the require below names the refusal.
func b2StageBundle(t *testing.T, api *restAPI, n int) string {
	t.Helper()
	got := callPackageImport(t, api, b2AgentsBundle(t, n))
	require.Equal(t, http.StatusCreated, got.Code,
		"B2 stages a format-2 %d-agent bundle; body=%s", n, got.Body)
	prev := decodePreview(t, got.Body)
	require.NotEmpty(t, prev.StagingId)
	return prev.StagingId
}

// TestStagingCancelHandler_SeveralAgentBundleLeavesNothing — the cancel side
// of the brief's B2A-14 case: a staging holding several agents cancels like
// any staging — 204, the staging folder gone, no agent created, and the slot
// free for the next upload. Nothing of the staged bundle is left behind.
func TestStagingCancelHandler_SeveralAgentBundleLeavesNothing(t *testing.T) {
	api := packageAPI(t)

	agentsBefore := len(api.agentLoop.GetConfig().Agents.List)
	id := b2StageBundle(t, api, 3)
	dir := filepath.Join(api.packageStagingBase(), id)
	_, statErr := os.Stat(dir)
	require.NoError(t, statErr, "fixture: the several-agent staging folder exists")

	got := callPackageCancel(t, api, id)
	require.Equal(t, http.StatusNoContent, got.Code, "the cancel of a ready several-agent staging answers 204; body=%s", got.Body)
	_, statErr = os.Stat(dir)
	require.ErrorIs(t, statErr, os.ErrNotExist, "nothing of the staged bundle is left: the staging folder is gone")
	require.Equal(t, agentsBefore, len(api.agentLoop.GetConfig().Agents.List),
		"a cancel creates no agent, staged agents included")

	prev := stageUpload(t, api, validMainPackage(t))
	require.NotEmpty(t, prev.StagingId, "the freed slot admits the next upload")
}

// TestPackageApply_TwoMultiAgentStagingsSerialised — the traceability's
// extension of TestPackageApply_TwoStagingsSerialised (B2A-14): a several-
// agent staging holds the landed import gate exactly as a one-agent staging
// does — S2's apply answers 409 import_in_progress and stays ready while S1's
// runs; released, S1 answers 200 with one created row per agent in manifest
// order (B2A-12); S2's apply then answers 200. All ordering is by channels —
// no sleeps.
func TestPackageApply_TwoMultiAgentStagingsSerialised(t *testing.T) {
	api := packageAPI(t)
	usePackageSeams(t)
	packageT5.Reload = func() (bool, error) { return true, nil }

	ws := createWorkspaceViaAPI(t, api, "Research", "notes")
	s1 := b2StageBundle(t, api, 3) // RED lands here today: the upload refusal
	s2 := b1StageReady(t, api)
	reg := api.packageRegistry()

	paused := make(chan struct{})
	release := make(chan struct{})
	var pauseOnce sync.Once
	reg.AfterBeginApply = func(string) {
		// Pause only the FIRST apply (S1); S2's second, legitimate apply
		// later in this test reaches BeginApply too and must not re-pause.
		pauseOnce.Do(func() {
			close(paused)
			<-release
		})
	}
	applyDone := make(chan packageHTTP, 1)
	go func() { applyDone <- callPackageApply(t, api, s1, applyBody("new", ws)) }()
	// Deferred release and join (CHECK W02 13b): a failure below must not
	// strand the paused S1 apply holding the serialization lock.
	closeRelease := sync.OnceFunc(func() { close(release) })
	joined := false
	t.Cleanup(func() {
		closeRelease()
		if !joined {
			<-applyDone
		}
	})
	<-paused

	// S2 while S1's several-agent import holds the gate: 409, S2 still ready.
	gotS2 := callPackageApply(t, api, s2, applyBody("new", ws))
	requirePackageStatus(t, gotS2, http.StatusConflict, "import_in_progress")
	st2, err := reg.State(s2)
	require.NoError(t, err)
	require.Equal(t, omnpkg.StagingReady, st2, "S2 stays ready")

	closeRelease()
	gotS1 := <-applyDone
	joined = true // consumed; the cleanup's join is a no-op now
	require.Equal(t, http.StatusOK, gotS1.Code, "S1 answers 200 after the release; body=%s", gotS1.Body)
	res1 := decodeResult(t, gotS1.Body)
	ids := b2BundleAgentIDs(3)
	require.Len(t, res1.Created, 3, "one created row per staged agent")
	for i, created := range res1.Created {
		require.Equal(t, ids[i], created.SourceId, "created rows answer in manifest order (row %d)", i)
		require.NotEqual(t, ids[i], created.NewId, "each row's new id is fresh (row %d)", i)
	}

	// S2's second apply now runs (one at a time).
	gotS2b := callPackageApply(t, api, s2, applyBody("new", ws))
	require.Equal(t, http.StatusOK, gotS2b.Code, "S2's second apply answers 200; body=%s", gotS2b.Body)
	res2 := decodeResult(t, gotS2b.Body)
	require.Len(t, res2.Created, 1)
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// qa-lead RED, Skills & Tools #1963 round 26 item 3; re-aimed round 32 item 1
// (developer round 6, Chief Architect ruling 2026-12-03 "retired tool-loading
// keys: A" narrowing spec line 413). The rule that a bare levels write keeps
// the keys is the Chief Architect ruling at
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1963-retired-keys.md,
// which rejected option B — remove on every write — because B would
// contradict founder Q39 A. Q39 A itself is "remove the built upgrade path".
//
// Round 26 pinned the C-19 startup conversion's same-write removal (spec
// lines 206/209/471 as they stood then): one write through the shared
// config.json writer removed the retired tool-loading keys. That site is
// GONE by ruling A: the shared writer (`UpdateConfigFile`, the load
// included) and the in-memory heal never remove a stored retired key — a
// stored one stays in the file with no effect, and "no start removes it"
// (spec line 228). The removal moved into the user-initiated saves only —
// `PUT /config`, `PUT /performance` and `PATCH /security/permissions` —
// which call the allow-listed helper `StripRetiredToolLoadingKeys` (the one
// identifier ADR-067 §8d exempts, in the one file its allow-list row names).
//
// So this file now pins the narrowed scope at the pkg/config level:
//   - TestUpdateConfigFile_LevelsWriteKeepsRetiredToolLoadingKeys — a bare
//     levels write through the shared writer commits its own change and
//     LEAVES the stored retired keys in the file (spec line 228; the r31
//     gateway pair pins the same scope end to end: a start keeps them, a
//     Settings save removes them);
//   - TestStripRetiredToolLoadingKeys_RemovesRetiredLeaves — the exempt
//     helper itself removes exactly the three retired leaf kinds, from the
//     lower-case tools section and from a case variant, returning their
//     sorted dotted paths; an emptied manifest object is removed and an
//     emptied case-variant section is removed, while the lower-case tools
//     section and every innocent key survive.
//
// RED in round 26 (the writer then removed nothing); green once the writer
// stripped; red again on the round-6 head (the removal left the writer, and
// the keys stay — ta/r32/config-item1-red.log, exit=1, both subtests at the
// leaves assertion); green with the re-aimed oracle from round 32 on.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// retiredToolLoadingLeafPaths reports the retired tool-loading leaves still
// present in a config.json document, as sorted dotted paths. Keys are matched
// case-insensitively, the way encoding/json binds them: a "Tools" case
// variant section is kept by detectUnknownConfigFields and re-served by
// Config.MarshalJSON, so its retired leaves count exactly like the
// lower-case ones.
func retiredToolLoadingLeafPaths(t *testing.T, raw []byte) []string {
	t.Helper()
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc), "config.json must decode as one JSON object")
	var paths []string
	for topKey, v := range doc {
		if !strings.EqualFold(topKey, "tools") {
			continue
		}
		section, ok := v.(map[string]any)
		if !ok {
			continue
		}
		for mk, mv := range section {
			obj, ok := mv.(map[string]any)
			if !ok {
				continue
			}
			switch {
			case strings.EqualFold(mk, "manifest"):
				for k := range obj {
					if strings.EqualFold(k, "compressed") || strings.EqualFold(k, "preview_all_lazy") {
						paths = append(paths, topKey+"."+mk+"."+k)
					}
				}
			case strings.EqualFold(mk, "mcp"):
				for sk, sv := range obj {
					servers, ok := sv.(map[string]any)
					if !ok || !strings.EqualFold(sk, "servers") {
						continue
					}
					for id, idv := range servers {
						server, ok := idv.(map[string]any)
						if !ok {
							continue
						}
						for k := range server {
							if strings.EqualFold(k, "deferred") {
								paths = append(paths, topKey+"."+mk+"."+sk+"."+id+"."+k)
							}
						}
					}
				}
			}
		}
	}
	sort.Strings(paths)
	return paths
}

func TestUpdateConfigFile_LevelsWriteKeepsRetiredToolLoadingKeys(t *testing.T) {
	// The change every subtest makes: it stores one tool level
	// (sandbox.tool_visibility — the persisted levels store, C-6), so the
	// write under test is a real, committed levels write through the shared
	// writer — the write a start's self-heal or an ordinary save makes.
	storeToolLevel := func(m map[string]any) error {
		sandbox, ok := m["sandbox"].(map[string]any)
		if !ok {
			sandbox = map[string]any{}
			m["sandbox"] = sandbox
		}
		sandbox["tool_visibility"] = map[string]any{"write_file": "hidden"}
		return nil
	}

	// assertLevelsStored is the guard: the keeps-assertion below is only
	// meaningful against a write that committed and actually stored a level —
	// never a write that silently did nothing.
	assertLevelsStored := func(t *testing.T, path string) {
		t.Helper()
		onDisk, err := os.ReadFile(path)
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, json.Unmarshal(onDisk, &doc), "written config.json must decode: %s", onDisk)
		sandbox, ok := doc["sandbox"].(map[string]any)
		require.True(t, ok, "the levels write must store the sandbox section, got: %s", onDisk)
		levels, ok := sandbox["tool_visibility"].(map[string]any)
		require.True(t, ok, "the levels write must store sandbox.tool_visibility, got: %s", onDisk)
		require.Equal(t, "hidden", levels["write_file"],
			"the levels write must store the level it was given, got: %s", onDisk)
	}

	t.Run("lower-case keys", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		oldShape := `{"version":1,` +
			`"tools":{"manifest":{"compressed":true,"preview_all_lazy":false},` +
			`"mcp":{"servers":{"fs":{"deferred":true}}}}}`
		require.NoError(t, os.WriteFile(path, []byte(oldShape), 0o600))

		res, err := UpdateConfigFile(path, storeToolLevel)
		require.NoError(t, err)
		require.True(t, res.Committed, "the levels write must commit")

		assertLevelsStored(t, path)
		// The shared writer never removes a stored retired key (spec line 228:
		// "not removed by any start"; line 413 narrowed: the shared
		// config.json writer, the load included, never removes them). The
		// leaves survive under their stored spelling.
		paths := retiredToolLoadingLeafPaths(t, mustRead(t, path))
		assert.ElementsMatch(t,
			[]string{
				"tools.manifest.compressed",
				"tools.manifest.preview_all_lazy",
				"tools.mcp.servers.fs.deferred",
			},
			paths,
			"a bare levels write through the shared writer must leave the stored retired tool-loading keys in config.json (Chief Architect ruling /workspace/omnipus-coordination/decisions/2026-12-03-ca-1963-retired-keys.md: removal leaves the shared writer; option B, remove on every write, was rejected because it contradicts founder Q39 A); found: %v", paths)
	})

	t.Run("Tools case variant", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		oldShape := `{"version":1,` +
			`"Tools":{"manifest":{"compressed":true,"preview_all_lazy":false},` +
			`"mcp":{"servers":{"fs":{"deferred":true}}}}}`
		require.NoError(t, os.WriteFile(path, []byte(oldShape), 0o600))

		res, err := UpdateConfigFile(path, storeToolLevel)
		require.NoError(t, err)
		require.True(t, res.Committed, "the levels write must commit")

		assertLevelsStored(t, path)
		// The case variant rides detectUnknownConfigFields/MarshalJSON; the
		// keeps-rule covers its spelling identically.
		paths := retiredToolLoadingLeafPaths(t, mustRead(t, path))
		assert.ElementsMatch(t,
			[]string{
				"Tools.manifest.compressed",
				"Tools.manifest.preview_all_lazy",
				"Tools.mcp.servers.fs.deferred",
			},
			paths,
			"a bare levels write must leave a case-variant tools section's retired keys in config.json (spec line 228); found: %v", paths)
	})
}

// TestStripRetiredToolLoadingKeys_RemovesRetiredLeaves pins the exempt
// helper's own contract (ADR-067 §8d allow-list row: this exact identifier in
// this exact file — spec line 413 narrowed). This is the removal a person's
// save performs, inside PUT /config, PUT /performance and PATCH
// /security/permissions (pkg/gateway's callers); at this level the pin is the
// helper itself.
func TestStripRetiredToolLoadingKeys_RemovesRetiredLeaves(t *testing.T) {
	t.Run("lower-case section", func(t *testing.T) {
		doc := map[string]any{
			"version": 1,
			"sandbox": map[string]any{"tool_visibility": map[string]any{"write_file": "hidden"}},
			"tools": map[string]any{
				"manifest": map[string]any{"compressed": true, "preview_all_lazy": false},
				"mcp":      map[string]any{"servers": map[string]any{"fs": map[string]any{"deferred": true}}},
			},
		}
		removed := StripRetiredToolLoadingKeys(doc)
		assert.Equal(t,
			[]string{"tools.manifest.compressed", "tools.manifest.preview_all_lazy", "tools.mcp.servers.fs.deferred"},
			removed,
			"the helper returns the removed leaves as sorted dotted paths")
		tools, ok := doc["tools"].(map[string]any)
		require.True(t, ok, "the lower-case tools section survives the strip")
		_, hasManifest := tools["manifest"]
		assert.False(t, hasManifest, "the manifest object, left empty by the strip, is removed")
		servers := tools["mcp"].(map[string]any)["servers"].(map[string]any)["fs"].(map[string]any)
		require.NotNil(t, servers, "the mcp server entry survives (only its deferred leaf is removed)")
		assert.Empty(t, servers, "the fs server object holds nothing after its deferred leaf is removed")
		sandbox := doc["sandbox"].(map[string]any)["tool_visibility"].(map[string]any)
		assert.Equal(t, "hidden", sandbox["write_file"], "innocent keys are untouched by the strip")
	})

	t.Run("case variant emptied by the strip is removed whole", func(t *testing.T) {
		doc := map[string]any{
			"Tools": map[string]any{"manifest": map[string]any{"compressed": true}},
			"tools": map[string]any{"manifest": map[string]any{"compressed": false}},
		}
		removed := StripRetiredToolLoadingKeys(doc)
		assert.Equal(t, []string{"Tools.manifest.compressed", "tools.manifest.compressed"}, removed,
			"both spellings' leaves are removed and returned sorted")
		_, hasVariant := doc["Tools"]
		assert.False(t, hasVariant, "a case-variant tools section the strip empties is removed whole")
		_, hasLower := doc["tools"]
		assert.True(t, hasLower, "the lower-case tools section always survives the strip, even emptied")
	})
}

// mustRead is the file-bytes accessor both keeps-subtests share.
func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return raw
}

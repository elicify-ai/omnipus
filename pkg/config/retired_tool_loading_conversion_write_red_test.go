// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// qa-lead RED, Skills & Tools #1963 round 26 item 3 (spec Dataset D7 row 17,
// C-19 step 3). Spec line 206: `tools.manifest.compressed`,
// `preview_all_lazy` and `MCPServerConfig.deferred` are old-shape values the
// C-19 config.json conversion "removes ... in the same write that stores the
// levels". Spec line 209: "The old keys are removed from `config.json` in
// the same write". Spec line 471 (C-19 step B): inside `UpdateConfigFile`,
// "`tools.manifest.compressed`, `tools.manifest.preview_all_lazy`, every
// `deferred` and the old trust word removed".
//
// The existing pins covered only the REFUSAL surface (C-22: a PUT or
// set_config body naming a retired key is refused —
// retired_tool_loading_put_config_red_test.go, retired_tool_loading_by_name_
// test.go, the pkg/sysagent/tools SetConfig reds). No test pinned the file
// bytes: this one does, through the one writer the spec names as the
// conversion's site. RED in round 26 (nothing removed the keys from the
// written file, so the written config.json still held them); green since the
// writer strips the stored document at the start of every write — the writer
// removes the keys in the same write, spec lines 206 and 209.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// retiredToolLoadingLeafPaths reports the retired tool-loading leaves still
// present in a config.json document, as sorted dotted paths. Keys are matched
// case-insensitively, the way encoding/json binds them: a "Tools" case
// variant section is kept by detectUnknownConfigFields and re-served by
// Config.MarshalJSON, so its retired leaves count exactly like the
// lower-case ones; the writer strips the retired leaves from every such
// section in the same write (spec lines 206 and 209), and removes a
// case-variant section the strip leaves empty.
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

func TestUpdateConfigFile_LevelsWriteDropsRetiredToolLoadingKeys(t *testing.T) {
	// The change every subtest makes: it stores one tool level
	// (sandbox.tool_visibility — the persisted levels store, C-6), so the
	// write under test is exactly "the write that stores the levels" of spec
	// line 206.
	storeToolLevel := func(m map[string]any) error {
		sandbox, ok := m["sandbox"].(map[string]any)
		if !ok {
			sandbox = map[string]any{}
			m["sandbox"] = sandbox
		}
		sandbox["tool_visibility"] = map[string]any{"write_file": "hidden"}
		return nil
	}

	// assertLevelsStored is the guard: the removal below is only meaningful
	// against a write that committed and actually stored a level — never a
	// write that silently did nothing.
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

	assertNoRetiredLeaves := func(t *testing.T, path string) {
		t.Helper()
		onDisk, err := os.ReadFile(path)
		require.NoError(t, err)
		paths := retiredToolLoadingLeafPaths(t, onDisk)
		require.Empty(t, paths,
			"the write that stores the levels must also remove the retired tool-loading keys from config.json in that same write (spec lines 206 and 209, Dataset D7 row 17, C-19 step B at line 471); still present in the written file: %v",
			paths)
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
		assertNoRetiredLeaves(t, path)
	})

	t.Run("Tools case variant", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "config.json")
		// The case variant binds to Config.Tools like the lower-case section
		// (encoding/json) and rides UnknownFields back into every marshal;
		// the same-write removal must cover it too, or the retired keys
		// survive in the file bytes of an old install forever.
		oldShape := `{"version":1,` +
			`"Tools":{"manifest":{"compressed":true,"preview_all_lazy":false},` +
			`"mcp":{"servers":{"fs":{"deferred":true}}}}}`
		require.NoError(t, os.WriteFile(path, []byte(oldShape), 0o600))

		res, err := UpdateConfigFile(path, storeToolLevel)
		require.NoError(t, err)
		require.True(t, res.Committed, "the levels write must commit")

		assertLevelsStored(t, path)
		assertNoRetiredLeaves(t, path)
	})
}

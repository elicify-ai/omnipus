//go:build goolm && stdjson

package gateway

// qa-lead RED, Skills & Tools #1963 round 31 item 4 (CA ruling A, 08:43Z).
// Spec line 228 (founder Q39 A) stands: a stored retired tool-loading key
// ("a stored one has no effect and is not removed by any start") and the
// C-22 row ("not read and no start removes it"). Developer round 6 narrows
// the removal's site: out of the shared config.json write function
// (config.UpdateConfigFile runs stripRetiredToolLoadingKeys on every write
// today, the load included — pkg/config/config_file_write.go::loadConfigBytes
// writes through it) into the user-initiated paths only: the Settings/tool
// save and the C-19 conversion.
//
// (i) TestStart_LeavesStoredRetiredToolLoadingKeysUnchanged was RED in
// round 31 on the pre-round-6 head: one start (the load, then a writer that
// stripped) removed the keys from the file AND derived levels from them.
// GREEN on the round-6 head for the disk half (no start removes a stored
// key); its no-effect oracle is pinned differentially since round 32 — the
// levels with the keys stored equal the levels without them — because the
// C-2 self-heal legitimately fills the fresh-install starting levels either
// way (spec line 229), so emptiness was never the right oracle for "no
// effect".
//
// (ii) TestSettingsSave_RemovesStoredRetiredToolLoadingKeys is GREEN on the
// current head — by the same shared writer the ruling removes — and is
// written as the guard the narrowing must keep: the user-initiated Settings
// save still removes the stored keys. Its red-first proof is pair-mate (i):
// the two together pin the narrowed scope, start keeps, a Settings save
// removes.
//
// Hand-over note: pkg/config/retired_tool_loading_conversion_write_red_test.go
// (round 26) pins the removal against a bare config.UpdateConfigFile call;
// once the removal leaves the shared writer, that test re-aims to the
// user-initiated path (the same oracle, the narrowed site).
import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// q41Seed writes one old-shape config.json holding all three retired
// tool-loading keys with non-default values, so "unchanged" and "removed"
// are meaningful byte facts: tools.manifest.compressed,
// tools.manifest.preview_all_lazy and tools.mcp.servers.github.deferred.
// The shape mirrors the r28 old-instance seed (a loadable minimal document).
func q41Seed(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "config.json")
	seed := `{"version":1,"agents":{"defaults":{},"list":[]},"providers":[],` +
		`"tools":{"manifest":{"compressed":true,"preview_all_lazy":false},` +
		`"mcp":{"servers":{"github":{"deferred":true}}}}}`
	require.NoError(t, os.WriteFile(path, []byte(seed), 0o600))
	return path
}

// q41RetiredLeaves reports the retired tool-loading leaves still present in
// a config.json document, as sorted dotted paths, over every case spelling
// of the tools section (encoding/json binds "Tools" to the same field; the
// writer strips from every case variant, so the oracle counts them equally).
func q41RetiredLeaves(t *testing.T, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc), "config.json must decode as one object: %s", raw)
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

func TestStart_LeavesStoredRetiredToolLoadingKeysUnchanged(t *testing.T) {
	tmpDir := t.TempDir()
	path := q41Seed(t, tmpDir)

	// One start: the boot load (the start's config step, a writer) and the
	// running agent loop built on it — the r28 old-instance start shape.
	loaded, err := config.LoadConfig(path)
	require.NoError(t, err, "an old-shape file with only the retired keys still loads")
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, loaded, msgBus, &restMockProvider{})
	t.Cleanup(al.Close)

	// No effect (Chief Architect ruling /workspace/omnipus-coordination/decisions/2026-12-03-ca-1963-retired-keys.md; spec line 228), pinned differentially: the
	// levels a start ends with are exactly the levels the same document
	// WITHOUT the retired keys produces. The C-2 self-heal (spec line 229)
	// legitimately fills ToolVisibility with the fresh-install starting
	// levels for every tool with no stored level, so "no effect" cannot be
	// pinned as emptiness — the r31 Empty oracle predates that reading of
	// line 229 and was corrected in r32 (the keys-on-disk half below passed
	// on the round-6 head; only this oracle stayed red). The control
	// document is the seed minus the retired keys, removed by the product's
	// own allow-listed helper.
	var withDoc map[string]any
	rawWith, readErr := os.ReadFile(path)
	require.NoError(t, readErr)
	require.NoError(t, json.Unmarshal(rawWith, &withDoc), "the seed config.json must decode: %s", rawWith)
	config.StripRetiredToolLoadingKeys(withDoc)
	controlRaw, marshalErr := json.Marshal(withDoc)
	require.NoError(t, marshalErr)
	controlPath := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(controlPath, controlRaw, 0o600))
	loadedWithout, err := config.LoadConfig(controlPath)
	require.NoError(t, err, "the control document (retired keys removed) still loads")
	assert.Equal(t, loadedWithout.Sandbox.ToolVisibility, loaded.Sandbox.ToolVisibility,
		"a stored retired tool-loading key has no effect on a start: the levels with the keys stored are exactly the levels without them (Chief Architect ruling /workspace/omnipus-coordination/decisions/2026-12-03-ca-1963-retired-keys.md; spec line 228; the C-2 self-heal fills the starting levels either way, spec line 229)")
	var typed map[string]any
	rawTyped, marshalErr := json.Marshal(loaded)
	require.NoError(t, marshalErr)
	require.NoError(t, json.Unmarshal(rawTyped, &typed))
	toolsObj, hasTools := typed["tools"].(map[string]any)
	if hasTools {
		_, hasManifest := toolsObj["manifest"]
		assert.False(t, hasManifest, "the running config must not carry a tools.manifest from the retired switches")
	}

	// Unchanged on disk: one start must not remove a stored retired key
	// (spec line 228: "not removed by any start"; C-22 row: "no start
	// removes it"). RED on the current head: the load is a writer and the
	// shared write function strips the document before writing it.
	leaves := q41RetiredLeaves(t, path)
	assert.ElementsMatch(t,
		[]string{
			"tools.manifest.compressed",
			"tools.manifest.preview_all_lazy",
			"tools.mcp.servers.github.deferred",
		},
		leaves,
		"one start must leave the stored retired tool-loading keys in config.json unchanged (Chief Architect ruling /workspace/omnipus-coordination/decisions/2026-12-03-ca-1963-retired-keys.md; spec line 228)")
}

func TestSettingsSave_RemovesStoredRetiredToolLoadingKeys(t *testing.T) {
	tmpDir := t.TempDir()
	path := q41Seed(t, tmpDir)

	// The running instance behind the Settings save: the r28 start shape.
	loaded, err := config.LoadConfig(path)
	require.NoError(t, err)
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, loaded, msgBus, &restMockProvider{})
	t.Cleanup(al.Close)
	api := &restAPI{agentLoop: al, homePath: tmpDir}

	// One Settings save: the settings screen reads the served settings and
	// saves them back. The body is GET /config minus the sections PUT
	// refuses by design (alwaysRefusedConfigSections) and minus the tools
	// section itself — so the stored retired keys cannot leave by section
	// replacement; if they leave, the save's own removal removed them.
	w := httptest.NewRecorder()
	api.HandleConfig(w, httptest.NewRequest(http.MethodGet, "/api/v1/config", nil))
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var served map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &served), "GET /config body must be an object: %s", w.Body.String())
	// Drop exactly the always-refused sections from the served body — never
	// more — so what remains is what a real Settings save can send: the
	// nested dot-path is deleted at its own level and each mutated level is
	// re-encoded back into its parent (the same walk the r28 old-instance
	// round-trip uses; a dot-path drop on a detached copy is a no-op).
	for _, section := range alwaysRefusedConfigSections {
		parts := strings.Split(section, ".")
		type rawLevel struct {
			parent map[string]json.RawMessage
			key    string
			body   map[string]json.RawMessage
		}
		node := served
		var chain []rawLevel
		reachable := true
		for _, key := range parts[:len(parts)-1] {
			msg, ok := node[key]
			if !ok {
				reachable = false
				break
			}
			var child map[string]json.RawMessage
			if err := json.Unmarshal(msg, &child); err != nil {
				reachable = false
				break
			}
			chain = append(chain, rawLevel{parent: node, key: key, body: child})
			node = child
		}
		if !reachable {
			continue
		}
		delete(node, parts[len(parts)-1])
		for i := len(chain) - 1; i >= 0; i-- {
			var out []byte
			out, err = json.Marshal(chain[i].body)
			require.NoError(t, err)
			chain[i].parent[chain[i].key] = out
		}
	}
	delete(served, "tools")
	body, marshalErr := json.Marshal(served)
	require.NoError(t, marshalErr)

	w = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/api/v1/config", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	api.HandleConfig(w, req)
	require.Equal(t, http.StatusOK, w.Code, "one Settings save of the served settings must be accepted: %s", w.Body.String())

	// The stored retired keys are gone from config.json after the save
	// (developer round 6's user-initiated removal; the shared writer
	// already removed them on the current head — the guard the narrowing
	// must keep).
	leaves := q41RetiredLeaves(t, path)
	assert.Empty(t, leaves,
		"one user-initiated Settings save removes the stored retired tool-loading keys from config.json; still present: %v", leaves)
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// Chief Architect ruling 2026-12-02 (decisions/
// 2026-12-02-ca-1963-retired-keys-and-skills-field.md §1), required test: a
// live old instance's config.json still holds a retired tool-loading key
// (`tools.manifest.compressed` — the field left pkg/config), and the
// whole-config round trip must still work for it: the file LOADS, GET /config
// does not return the key, and a PUT of that GET body (minus the sections
// PUT refuses by design, see alwaysRefusedConfigSections) succeeds. Spec
// line 505: a body that names a retired key is refused by name; a body that
// does not name one is not.
//
// Table-driven over the tools-section spellings an old install may hold
// (Chief Architect condition 2026-12-02 21:12Z for removing the load-drop
// WARN: this round trip is the guard, and it must cover a CASE-VARIANT tools
// section): lower-case "tools", "Tools", and both "tools"+"TOOLS".
//
// alwaysRefusedConfigSections is ONE named list on purpose: if the PUT
// refusal surface ever widens, this test reds here instead of silently
// dropping the new section from its body.
var alwaysRefusedConfigSections = []string{
	"providers",                           // credentials must use /providers (ADR-004 boundary)
	"sandbox",                             // security-sensitive section, refused whole
	"security",                            // security-sensitive section, refused whole
	"agents.defaults.max_tool_iterations", // refused dot-path under agents.defaults
}

func TestUpdateConfig_OldInstanceHoldingRetiredKey_RoundTrips(t *testing.T) {
	manifestSection := `{"manifest":{"compressed":false}}`
	cases := []struct {
		name       string
		toolsSeed  string
		wantLeaves []string
	}{
		{"lower-case tools", `"tools":` + manifestSection, []string{"tools.manifest.compressed"}},
		{"Tools case variant", `"Tools":` + manifestSection, []string{"Tools.manifest.compressed"}},
		{"tools and TOOLS both", `"tools":` + manifestSection + `,"TOOLS":` + manifestSection, []string{"tools.manifest.compressed", "TOOLS.manifest.compressed"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			path := filepath.Join(tmpDir, "config.json")
			minimal := `{"version":1,"agents":{"defaults":{},"list":[]},"providers":[],` +
				tc.toolsSeed + `}`
			require.NoError(t, os.WriteFile(path, []byte(minimal), 0o600))

			// The old instance's file loads, and the stored retired key
			// STAYS in the file: no start removes it (spec line 228;
			// Chief Architect ruling at
			// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1963-retired-keys.md:
			// the shared writer, the load included, never removes). The load
			// re-aims here in r32: the round-28 oracle asserted the load
			// DROPS the key, which was the pre-ruling writer behavior; a
			// case-variant tools section rides detectUnknownConfigFields
			// back into every marshal, which is storage, not a read — the
			// typed config has no field any retired key could land in, and
			// the levels a start derives are the fresh-install starting
			// levels (spec line 229), not anything the key could move.
			loaded, loadErr := config.LoadConfig(path)
			require.NoError(t, loadErr)
			leaves := q41RetiredLeaves(t, path)
			require.ElementsMatch(t, tc.wantLeaves, leaves,
				"no start removes a stored retired tool-loading key from config.json (Chief Architect ruling /workspace/omnipus-coordination/decisions/2026-12-03-ca-1963-retired-keys.md); found: %v", leaves)
			var err error

			// The API serves that loaded config, with its home at the same dir.
			msgBus := bus.NewMessageBus()
			t.Cleanup(msgBus.Close)
			al := mustAgentLoop(t, loaded, msgBus, &restMockProvider{})
			t.Cleanup(al.Close)
			api := &restAPI{agentLoop: al, homePath: tmpDir}

			// GET /config does not return the key.
			w := httptest.NewRecorder()
			r := httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
			api.HandleConfig(w, r)
			require.Equal(t, http.StatusOK, w.Code, w.Body.String())
			body := w.Body.String()
			require.NotContains(t, body, "compressed",
				"GET /config of an old instance must not return the retired tools.manifest.compressed key")

			// Drop exactly the always-refused sections from the served body — never
			// more — so what remains is what a real old instance can round-trip.
			// Nested dot-paths need each mutated level re-encoded back into its
			// parent: a RawMessage tree decoded level by level is otherwise edited on
			// a detached copy (caught by this test's own red run: the dot-path drop
			// was a no-op and PUT answered 403).
			var served map[string]json.RawMessage
			require.NoError(t, json.Unmarshal([]byte(body), &served), "GET /config body must be an object: %s", body)
			for _, section := range alwaysRefusedConfigSections {
				parts := strings.Split(section, ".")
				type rawLevel struct {
					parent map[string]json.RawMessage
					key    string
					body   map[string]json.RawMessage
				}
				node := served
				var chain []rawLevel
				for _, key := range parts[:len(parts)-1] {
					msg, ok := node[key]
					require.True(t, ok, "fixture expectation: GET body carries %s so the drop is real", key)
					var child map[string]json.RawMessage
					require.NoError(t, json.Unmarshal(msg, &child))
					chain = append(chain, rawLevel{parent: node, key: key, body: child})
					node = child
				}
				delete(node, parts[len(parts)-1])
				for i := len(chain) - 1; i >= 0; i-- {
					var out []byte
					out, err = json.Marshal(chain[i].body)
					require.NoError(t, err)
					chain[i].parent[chain[i].key] = out
				}
			}
			// Ruling guard (CA condition 2026-12-02 21:12Z, table-driven):
			// the PUT body must still carry the section the old key lived in
			// — the tools config — under whatever key GET returned it as (an
			// old install may spell it "tools", "Tools", or both), so the
			// test proves THAT part round-trips instead of silently sending
			// less.
			var servedToolKeys []string
			for key := range served {
				if strings.EqualFold(key, "tools") {
					servedToolKeys = append(servedToolKeys, key)
				}
			}
			require.NotEmpty(t, servedToolKeys,
				"guard: GET must return the tools section (under any case spelling) for the round trip to carry it; body: %s", body)
			putBody, err := json.Marshal(served)
			require.NoError(t, err)
			for _, key := range servedToolKeys {
				require.Contains(t, string(putBody), `"`+key+`"`,
					"guard: the dropped-sections round trip must still send the tools section, as %q, in the body it PUTs", key)
			}

			put := httptest.NewRequest(http.MethodPut, "/api/v1/config", bytes.NewReader(putBody))
			put.Header.Set("Content-Type", "application/json")
			pw := httptest.NewRecorder()
			api.updateConfig(pw, put)
			require.Equal(t, http.StatusOK, pw.Code, "PUT of the GET body of an old-instance config (minus the always-refused sections) must succeed: %s", rtlShort(pw.Body.String()))
		})
	}
}

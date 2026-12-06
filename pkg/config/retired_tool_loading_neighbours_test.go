// retired_tool_loading_neighbours_test.go — #2051 row 3: the load-time drop
// of the retired tool-loading keys from a CASE-VARIANT tools section must be
// key-scoped, not section-scoped, and must stay silent.
//
// Oracles (the spec and its rulings only, never the code under test):
//
//   - M3 (neighbours survive): Chief Architect ruling
//     omnipus-coordination/decisions/2026-12-03-ca-1963-retired-keys.md,
//     addendum 5 Dec 03:10Z: "B rejected: case-insensitive matching of every
//     top-level key changes the round-trip of keys that are not retired,
//     wider than row 3." — the sanctioned fix must not change the round-trip
//     of keys that are not retired, so a non-retired member stored next to a
//     retired key inside a case-variant section must survive the load with
//     its exact value. Support: the same ruling's 2026-12-02 §1 condition
//     "a whole-config round trip still works for a config.json that holds an
//     old key" and its 17:30Z correction "The body must still contain the
//     section that held the old key."; the spec names the surviving members
//     (`tools.mcp.servers.<name>`, "every member that config.MCPServerConfig
//     marshals" — skills-tools-redesign-spec.md line 429) and makes the
//     2026-12-03 ruling the authority for this fix (line 415).
//   - M5 (no warning): skills-tools-redesign-spec.md line 230 (C-6,
//     `tools.manifest.compressed` bullet): the retired keys are ones
//     "nothing reads, a stored one has no effect and is not removed by any
//     start (founder Q39 A), no load warning exists".
//   - The dropped keys themselves: spec line 230 — `tools.manifest.compressed`,
//     `tools.manifest.preview_all_lazy`, `MCPServerConfig.deferred`.
//
// Every expected value below is derived from those lines (the neighbour
// values are this test's own fixture; the oracle is that the load preserves
// them exactly). The mutant-kill runs (M3, M5) are the independent checker's
// job; these tests are expected GREEN on the row-3 fix commit db726d283.

package config_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/stretchr/testify/require"
)

// retiredNeighbourSection is one old install's tools section: the retired
// members (manifest.compressed, mcp.servers.legacy-srv.deferred — spec line
// 230) next to members that are NOT retired and that the spec names for
// tools.mcp.servers.<name> ("every member that config.MCPServerConfig
// marshals", line 429): enabled, command and args.
const retiredNeighbourSection = `{"manifest":{"compressed":false},` +
	`"mcp":{"servers":{"legacy-srv":{"enabled":true,"command":"/bin/echo","args":["hi"],"deferred":true}}}}`

// retiredNeighbourSectionAfterDrop is that section with only the retired
// members removed (oracle: ruling 2026-12-03 03:10Z — non-retired keys keep
// their round-trip; spec line 230 — exactly the three retired keys drop).
const retiredNeighbourSectionAfterDrop = `{"mcp":{"servers":{"legacy-srv":` +
	`{"enabled":true,"command":"/bin/echo","args":["hi"]}}}}`

// retiredNeighbourCases mirrors the spellings
// TestUpdateConfig_OldInstanceHoldingRetiredKey_RoundTrips covers (Chief
// Architect condition 2026-12-02 21:12Z: the guard must cover a CASE-VARIANT
// tools section): "Tools", "TOOLS", and both "tools"+"TOOLS". wantUnknownKey
// is the spelling detectUnknownConfigFields keeps as its own top-level key
// (the lower-case "tools" is a declared Config field, never an unknown one).
var retiredNeighbourCases = []struct {
	name           string
	toolsSeed      string
	wantUnknownKey string
}{
	{"Tools case variant", `"Tools":` + retiredNeighbourSection, "Tools"},
	{"TOOLS case variant", `"TOOLS":` + retiredNeighbourSection, "TOOLS"},
	{"tools and TOOLS both", `"tools":` + retiredNeighbourSection + `,"TOOLS":` + retiredNeighbourSection, "TOOLS"},
}

// writeRetiredNeighbourConfig writes a minimal old-instance config.json whose
// tools sections carry the retired keys next to non-retired members (same
// minimal shape TestUpdateConfig_OldInstanceHoldingRetiredKey_RoundTrips
// loads through config.LoadConfig).
func writeRetiredNeighbourConfig(t *testing.T, toolsSeed string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	raw := `{"version":1,"agents":{"defaults":{},"list":[]},"providers":[],` + toolsSeed + `}`
	require.NoError(t, os.WriteFile(p, []byte(raw), 0o600))
	return p
}

// TestLoadConfig_CaseVariantToolsSection_NonRetiredMembersSurviveLoad — the
// load-time drop is key-scoped: after LoadConfig, the case-variant section is
// still served by the marshalled config under its own spelling, still holds
// every non-retired member with its exact original value, and no longer
// holds any retired member (M3 oracle: ruling 2026-12-03 addendum 03:10Z,
// non-retired keys keep their round-trip; spec lines 230 and 415).
func TestLoadConfig_CaseVariantToolsSection_NonRetiredMembersSurviveLoad(t *testing.T) {
	for _, tc := range retiredNeighbourCases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeRetiredNeighbourConfig(t, tc.toolsSeed)

			loaded, err := config.LoadConfig(path)
			require.NoError(t, err)

			// The retired members are gone from the running config (spec
			// line 230: a stored one has no effect). Same whole-config
			// assertions the pkg/gateway round-trip guard makes.
			raw, err := json.Marshal(loaded)
			require.NoError(t, err)
			require.NotContains(t, string(raw), "manifest",
				"the load must drop tools.manifest.compressed from the case-variant section, not carry it into the running config")
			require.NotContains(t, string(raw), "compressed",
				"the load must drop tools.manifest.compressed, not carry it into the running config")

			// The case-variant section itself survives under its own
			// spelling (ruling 2026-12-02 17:30Z: the body must still
			// contain the section that held the old key) — a whole-section
			// drop would lose it here.
			var served map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(raw, &served), "marshalled config must be an object: %s", raw)
			sectionRaw, ok := served[tc.wantUnknownKey]
			require.True(t, ok,
				"the case-variant %q section must survive the load under its own spelling (the drop is key-scoped, not section-scoped); marshalled: %s",
				tc.wantUnknownKey, raw)

			// Inside it: exactly the non-retired members, with their exact
			// original values (ruling 2026-12-03 03:10Z: the round-trip of
			// keys that are not retired must not change).
			require.JSONEq(t, retiredNeighbourSectionAfterDrop, string(sectionRaw),
				"the case-variant section must keep every non-retired member with its exact value and lose only the retired keys")

			// The same members reach the typed config the runtime uses
			// (encoding/json binds the case-variant spelling to the declared
			// tools field), so the neighbour still takes effect after the
			// load, not just round-trips.
			require.Len(t, loaded.Tools.MCP.Servers, 1,
				"the loaded config must expose the non-retired MCP server under tools.mcp.servers")
			server := loaded.Tools.MCP.Servers["legacy-srv"]
			require.Equal(t, config.MCPServerConfig{
				Enabled: true,
				Command: "/bin/echo",
				Args:    []string{"hi"},
			}, server,
				"the non-retired MCP server members must survive the load with their exact values")
		})
	}
}

// retiredLogMarkers are the words a warning about the retired tool-loading
// keys or their drop would carry (the key names of spec line 230, the
// section they sit in, and the drop helper's own name).
var retiredLogMarkers = []string{
	"compressed", "preview_all_lazy", "deferred", "manifest",
	"retired", "tool-loading", "tool loading", "StripRetired",
}

// retiredLoadLogBuf captures both log paths an implementation may use at
// load: the default slog logger and pkg/logger's zerolog file sink (same
// pattern as captureMTIConfigLogs in max_tool_iterations_env_import_test.go).
type retiredLoadLogBuf struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	file string
}

func (b *retiredLoadLogBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *retiredLoadLogBuf) lines() []string {
	b.mu.Lock()
	all := b.buf.String()
	b.mu.Unlock()
	if raw, err := os.ReadFile(b.file); err == nil {
		all += "\n" + string(raw)
	}
	var out []string
	for _, l := range strings.Split(all, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

func retiredLoadIsWarnOrError(l string) bool {
	return strings.Contains(l, "level=WARN") || strings.Contains(l, "level=ERROR") ||
		strings.Contains(l, `"level":"warn"`) || strings.Contains(l, `"level":"error"`)
}

func captureRetiredLoadLogs(t *testing.T) *retiredLoadLogBuf {
	t.Helper()
	b := &retiredLoadLogBuf{file: filepath.Join(t.TempDir(), "retired-load.log")}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(b, &slog.HandlerOptions{Level: slog.LevelDebug})))
	prevLevel := logger.GetLevel()
	logger.SetLevel(logger.INFO)
	if err := logger.EnableFileLogging(b.file); err != nil {
		t.Fatalf("enable file logging: %v", err)
	}
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(prevLevel)
		slog.SetDefault(prev)
	})
	return b
}

// TestLoadConfig_RetiredToolLoadingDrop_LogsNoWarning — the load-time drop of
// the retired tool-loading keys is silent: no WARN or ERROR line during the
// load mentions a retired key, the section, or the drop (M5 oracle:
// skills-tools-redesign-spec.md line 230, C-6: "no load warning exists";
// founder Q39 A).
func TestLoadConfig_RetiredToolLoadingDrop_LogsNoWarning(t *testing.T) {
	for _, tc := range retiredNeighbourCases {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureRetiredLoadLogs(t)
			path := writeRetiredNeighbourConfig(t, tc.toolsSeed)

			_, err := config.LoadConfig(path)
			require.NoError(t, err)

			for _, l := range logs.lines() {
				if !retiredLoadIsWarnOrError(l) {
					continue
				}
				for _, marker := range retiredLogMarkers {
					require.NotContains(t, l, marker,
						"the load of a stored retired tool-loading key must not warn or error (spec line 230: no load warning exists); line: %s", l)
				}
			}
		})
	}
}

// TestRetiredNeighbourLogCapture_Instrument proves captureRetiredLoadLogs can
// see a WARN from BOTH log paths — so a clean scan in
// TestLoadConfig_RetiredToolLoadingDrop_LogsNoWarning means "nothing was
// logged", not "the capture is blind".
func TestRetiredNeighbourLogCapture_Instrument(t *testing.T) {
	logs := captureRetiredLoadLogs(t)
	slog.Warn("neighbour-probe-slog")
	logger.WarnF("neighbour-probe-zerolog", map[string]any{"k": "v"})
	var sawSlog, sawZerolog bool
	for _, l := range logs.lines() {
		if !retiredLoadIsWarnOrError(l) {
			continue
		}
		if strings.Contains(l, "neighbour-probe-slog") {
			sawSlog = true
		}
		if strings.Contains(l, "neighbour-probe-zerolog") {
			sawZerolog = true
		}
	}
	require.True(t, sawSlog, "log capture is blind on the slog path; lines: %v", logs.lines())
	require.True(t, sawZerolog, "log capture is blind on the zerolog path; lines: %v", logs.lines())
}

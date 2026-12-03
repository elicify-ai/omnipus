package omnpkg_test

// B4 connector cleaning — pure classifier (#1094 slice B4, lane BE3).
// Traces to: /workspace/logs/1094/spec-b4-connectors.md "Connector field
// table", Rule T, "Flagged argument names", "Placeholder", B4C-03, B4C-04,
// B4C-05 (names only, deduplicated, sorted), B4C-06 (address-check
// disclosure), B4C-09 / B4C-14 (no value is ever written), BDD export
// scenarios 1, 2 and 4, datasets D-B4-1 and D-B4-2. Expected values are
// taken from those rows; where the spec is silent, the row says so and the
// choice is listed in the BE3 report for the Chief Architect.

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func boolPtr(b bool) *bool { return &b }

// TestB4RuleT: dataset D-B4-1 rows 1-11.
func TestB4RuleT(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"mcp-server-filesystem", false},                     // 1: no digit
		{"@modelcontextprotocol/server-github", false},       // 2: @ and /
		{"AbCd1234EfGh5678Ij", true},                         // 3: rule (a)
		{"abc123de", true},                                   // 4: rule (b), lower boundary
		{"abc123d", false},                                   // 5: 7 chars
		{"ab-12-cd", false},                                  // 6: has -, under 16
		{"ghp_A1b2C3d4E5f6G7h8", true},                       // 7: rule (a) with _
		{"0123456789abcdef0123456789abcdef", true},           // 8: rule (c)
		{"12345678901234567890", false},                      // 9: digits only, limit L4
		{"correcthorsebattery", false},                       // 10: letters only, limit L2
		{"v1", false}, {"2024-01-01", false}, {"mcp", false}, // 11
		{"abcdefghijklmno1", true},                // (a) at 16
		{"abcdefghijklmn-1", true},                // (a) at 16 with -
		{"abcdefghijklm-1", false},                // 15 with -: neither (a) nor (b)
		{"0123456789abcdef0123456789abcde", true}, // 31 hex chars with letters and digits, no separator: rule (b)
		{"", false},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, omnpkg.LooksLikeToken(tc.in), "LooksLikeToken(%q)", tc.in)
	}
	// Rule (c) alone: 32 hex digits with no letter.
	assert.True(t, omnpkg.LooksLikeToken("01234567890123456789012345678901"), "32 hex digits, rule (c)")
	assert.False(t, omnpkg.LooksLikeToken("0123456789012345678901234567890"), "31 digits: below (c), no letter for (a)/(b)")
}

// TestB4CleanArgs: dataset D-B4-1 rows 12-17 and the flagged-name list.
func TestB4CleanArgs(t *testing.T) {
	cases := []struct {
		in      []string
		want    []string
		removed int
	}{
		{[]string{"--api-key=xyz"}, []string{"--api-key=REMOVED"}, 1},                                                               // 12
		{[]string{"--token", "xyz"}, []string{"--token", "REMOVED"}, 1},                                                             // 13
		{[]string{"--token", "--verbose"}, []string{"--token", "--verbose"}, 0},                                                     // 14
		{[]string{"--author=Ann", "--keyboard=us", "--passthrough"}, []string{"--author=Ann", "--keyboard=us", "--passthrough"}, 0}, // 15
		{[]string{"--CLIENT_SECRET=s"}, []string{"--CLIENT_SECRET=REMOVED"}, 1},                                                     // 16
		{[]string{"-p", "8080"}, []string{"-p", "8080"}, 0},                                                                         // 17
		{[]string{"--auth-token", "x"}, []string{"--auth-token", "REMOVED"}, 1},
		{[]string{"--client_secret=x"}, []string{"--client_secret=REMOVED"}, 1},
		{[]string{"--apikey", "x"}, []string{"--apikey", "REMOVED"}, 1},
		{[]string{"--password=a", "--passwd=b", "--pass=c", "--bearer=d", "--credential=e", "--credentials=f", "--pat=g", "--key=h", "--secret=i", "--auth=j"},
			[]string{"--password=REMOVED", "--passwd=REMOVED", "--pass=REMOVED", "--bearer=REMOVED", "--credential=REMOVED", "--credentials=REMOVED", "--pat=REMOVED", "--key=REMOVED", "--secret=REMOVED", "--auth=REMOVED"}, 10},
		{[]string{"--token"}, []string{"--token"}, 0}, // nothing follows
		{[]string{"-y", "@modelcontextprotocol/server-github", "--token=ghp_A1b2C3d4E5f6G7h8"},
			[]string{"-y", "@modelcontextprotocol/server-github", "--token=REMOVED"}, 1}, // BDD export scenario 1
		{[]string{"CANARY1234567890abcd", "serve"}, []string{"REMOVED", "serve"}, 1},   // token-looking positional
		{[]string{"--port=AbCd1234EfGh5678Ij"}, []string{"--port=REMOVED"}, 1},         // token-looking value of an unflagged option (BE3 reading of "token-looking values")
		{[]string{"--token", "AbCd1234EfGh5678Ij"}, []string{"--token", "REMOVED"}, 1}, // counted once
	}
	for _, tc := range cases {
		got, removed := omnpkg.CleanConnectorArgs(tc.in)
		assert.Equal(t, tc.want, got, "args %q", tc.in)
		assert.Equal(t, tc.removed, removed, "removed count for %q", tc.in)
	}
	in := []string{"--token", "x"}
	_, _ = omnpkg.CleanConnectorArgs(in)
	assert.Equal(t, []string{"--token", "x"}, in, "the input slice is not changed in place")
}

// TestB4CleanCommand: dataset D-B4-1 rows 18-19 (OQ-2 A: the connector is
// left out).
func TestB4CleanCommand(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/local/bin/npx":       "npx",
		`C:\tools\srv.exe`:         "srv.exe",
		"npx":                      "npx",
		"/home/CANARYDIR7/bin/srv": "srv",
	} {
		got, ok := omnpkg.CleanConnectorCommand(in)
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"server --key=abc", "run=1", "srv\t--x", "/opt/my tools/srv"} {
		got, ok := omnpkg.CleanConnectorCommand(in)
		assert.False(t, ok, "%q must leave the connector out", in)
		assert.Empty(t, got)
	}
}

// TestB4CleanURL: BDD export scenario 2 and D-B4-1 rows 20-21.
func TestB4CleanURL(t *testing.T) {
	got, info, ok := omnpkg.CleanConnectorURL("https://u:p4ss@notes.example.com/v1/AbCd1234EfGh5678Ij/mcp?api_key=k123&team=blue#t=x")
	require.True(t, ok)
	assert.Equal(t, "https://notes.example.com/v1/REMOVED/mcp?api_key=REMOVED&team=REMOVED", got)
	assert.True(t, info.UserinfoRemoved)
	assert.Equal(t, []string{"api_key", "team"}, info.QueryNamesRemoved)
	assert.True(t, info.FragmentRemoved)
	assert.Equal(t, 1, info.PathSegmentsRemoved)
	assert.True(t, info.HasPath)

	got, info, ok = omnpkg.CleanConnectorURL("https://h/a/b")
	require.True(t, ok)
	assert.Equal(t, "https://h/a/b", got)
	assert.Equal(t, omnpkg.ConnectorURLCleaning{HasPath: true}, info, "clean URL: nothing removed, path present")

	for _, in := range []string{"https://h", "https://h/"} {
		got, info, ok = omnpkg.CleanConnectorURL(in)
		require.True(t, ok)
		assert.Equal(t, in, got)
		assert.False(t, info.HasPath, "%s has no path (no disclosure)", in)
	}

	got, _, ok = omnpkg.CleanConnectorURL("http://[::1]:8080/sse")
	require.True(t, ok)
	assert.Equal(t, "http://[::1]:8080/sse", got, "host and port travel")

	// Spec silent: a URL that cannot be cleaned reliably leaves the connector out.
	for _, in := range []string{"https://h/%zz", "https:opaque-CANARY", "not a url", "/relative/path"} {
		got, _, ok = omnpkg.CleanConnectorURL(in)
		assert.False(t, ok, "%q", in)
		assert.Empty(t, got)
	}
}

// TestB4CleanConnectorScenarios: BDD export scenarios 1, 2 and 4, B4C-05.
func TestB4CleanConnectorScenarios(t *testing.T) {
	t.Run("stdio github", func(t *testing.T) {
		rec, cl := omnpkg.CleanConnector("github", config.MCPServerConfig{
			Enabled: true, Command: "/usr/local/bin/npx",
			Args:    []string{"-y", "@modelcontextprotocol/server-github", "--token=ghp_A1b2C3d4E5f6G7h8"},
			EnvRefs: map[string]string{"GITHUB_TOKEN": "mcp_github_GITHUB_TOKEN"},
		})
		require.False(t, cl.LeftOut)
		assert.Equal(t, omnpkg.ConnectorRecord{
			Schema: 1, Name: "github", Type: "stdio", EnabledAtSource: true,
			Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-github", "--token=REMOVED"},
			EnvNames: []string{"GITHUB_TOKEN"}, HeaderNames: []string{},
		}, rec)
		assert.Equal(t, 1, cl.ArgsRemoved)
		assert.True(t, cl.AddressCheck)
	})
	t.Run("http notes", func(t *testing.T) {
		rec, cl := omnpkg.CleanConnector("notes", config.MCPServerConfig{
			Type: "http", URL: "https://u:p4ss@notes.example.com/v1/AbCd1234EfGh5678Ij/mcp?api_key=k123&team=blue#t=x",
			HeaderRefs: map[string]string{"Authorization": "mcp_notes_header_Authorization"},
		})
		require.False(t, cl.LeftOut)
		assert.Equal(t, "https://notes.example.com/v1/REMOVED/mcp?api_key=REMOVED&team=REMOVED", rec.URL)
		assert.Equal(t, []string{"Authorization"}, rec.HeaderNames)
		assert.Equal(t, []string{}, rec.EnvNames)
		assert.Equal(t, "http", rec.Type)
		assert.True(t, cl.URL.UserinfoRemoved)
		assert.Equal(t, []string{"api_key", "team"}, cl.URL.QueryNamesRemoved)
		assert.True(t, cl.URL.FragmentRemoved)
		assert.Equal(t, 1, cl.URL.PathSegmentsRemoved)
		assert.True(t, cl.AddressCheck)
	})
	t.Run("command with spaces is left out", func(t *testing.T) {
		rec, cl := omnpkg.CleanConnector("legacy", config.MCPServerConfig{Command: "server --key=abc"})
		assert.True(t, cl.LeftOut)
		assert.Equal(t, omnpkg.ConnectorLeftOutCommand, cl.LeftOutReason)
		assert.Equal(t, omnpkg.ConnectorRecord{}, rec, "nothing of a left-out connector is kept")
	})
	t.Run("url that cannot be cleaned is left out", func(t *testing.T) {
		rec, cl := omnpkg.CleanConnector("odd", config.MCPServerConfig{URL: "https://h/%zz?k=CANARY"})
		assert.True(t, cl.LeftOut)
		assert.Equal(t, omnpkg.ConnectorLeftOutURL, cl.LeftOutReason)
		assert.Equal(t, omnpkg.ConnectorRecord{}, rec)
	})
	t.Run("names from literals and refs, deduplicated and sorted", func(t *testing.T) {
		rec, _ := omnpkg.CleanConnector("s", config.MCPServerConfig{
			Command:    "srv",
			Env:        map[string]string{"B": "v1", "A": "v2"},
			EnvRefs:    map[string]string{"A": "r", "C": "r2"},
			Headers:    map[string]string{"X-Key": "v"},
			HeaderRefs: map[string]string{"Authorization": "r", "X-Key": "r"},
			EnvFile:    "/tmp/x.env",
		})
		assert.Equal(t, []string{"A", "B", "C"}, rec.EnvNames)
		assert.Equal(t, []string{"Authorization", "X-Key"}, rec.HeaderNames)
	})
	t.Run("env file dropped and reported", func(t *testing.T) {
		_, cl := omnpkg.CleanConnector("s", config.MCPServerConfig{Command: "srv", EnvFile: "/tmp/x.env"})
		assert.True(t, cl.EnvFileDropped)
	})
	t.Run("type derived as the MCP manager does", func(t *testing.T) {
		// pkg/mcp/manager.go: empty type -> sse when a URL is set, else stdio.
		rec, _ := omnpkg.CleanConnector("a", config.MCPServerConfig{URL: "https://h/sse"})
		assert.Equal(t, "sse", rec.Type)
		rec, _ = omnpkg.CleanConnector("b", config.MCPServerConfig{Command: "srv"})
		assert.Equal(t, "stdio", rec.Type)
		rec, _ = omnpkg.CleanConnector("c", config.MCPServerConfig{Command: "srv", URL: "https://h/sse"})
		assert.Equal(t, "sse", rec.Type, "the manager checks the URL first")
	})
	t.Run("deferred kept, null absent", func(t *testing.T) {
		rec, _ := omnpkg.CleanConnector("a", config.MCPServerConfig{Command: "srv", Deferred: boolPtr(true)})
		require.NotNil(t, rec.Deferred)
		assert.True(t, *rec.Deferred)
		rec, _ = omnpkg.CleanConnector("b", config.MCPServerConfig{Command: "srv"})
		assert.Nil(t, rec.Deferred)
		b, err := json.Marshal(rec)
		require.NoError(t, err)
		assert.NotContains(t, string(b), "deferred")
	})
	t.Run("no address check without path, command or args", func(t *testing.T) {
		_, cl := omnpkg.CleanConnector("a", config.MCPServerConfig{Type: "http", URL: "https://h"})
		assert.False(t, cl.AddressCheck)
	})
}

// TestB4CanariesNeverInRecord: dataset D-B4-2 rows 1-13 and positive
// control 15, over the record JSON and the cleaning report.
func TestB4CanariesNeverInRecord(t *testing.T) {
	servers := map[string]config.MCPServerConfig{
		"canary-visible": {
			Command: "/home/CANARYDIR7/bin/srv",
			Args:    []string{"--api-key=CANARYARG1x2", "--token", "CANARYARG3y4", "--client_secret=CANARYARG5z6", "CANARY1234567890abcd"},
			Env:     map[string]string{"CANARY_ENV_NAME": "CANARYENV0a1b2c3d4"},
			EnvRefs: map[string]string{"OTHER": "mcp_canaryref_custom"},
			EnvFile: "/tmp/CANARYENVFILE.env",
		},
		"remote": {
			Type:       "http",
			URL:        "https://CANARYUSER1:CANARYPASS2@notes.example.com/v1/CANARYpath0123456789ab/mcp?api_key=CANARYQ1a2b&t=CANARYQ3c4d#access_token=CANARYFRAG5e6f",
			Headers:    map[string]string{"Authorization": "Bearer CANARYHDR1q2w3e4r"},
			HeaderRefs: map[string]string{"X-Api": "mcp_remote_header_X-Api"},
		},
	}
	var out strings.Builder
	for name, s := range servers {
		rec, cl := omnpkg.CleanConnector(name, s)
		require.False(t, cl.LeftOut, name)
		b, err := json.Marshal(rec)
		require.NoError(t, err)
		out.Write(b)
		c, err := json.Marshal(cl)
		require.NoError(t, err)
		out.Write(c)
	}
	all := out.String()
	for _, canary := range []string{
		"CANARYENV0a1b2c3d4", "mcp_canaryref_custom", "CANARYHDR1q2w3e4r", "mcp_remote_header_X-Api",
		"CANARYENVFILE", "CANARYUSER1", "CANARYPASS2", "CANARYQ1a2b", "CANARYQ3c4d", "CANARYFRAG5e6f",
		"CANARYpath0123456789ab", "CANARYARG1x2", "CANARYARG3y4", "CANARYARG5z6", "CANARY1234567890abcd", "CANARYDIR7",
	} {
		assert.NotContains(t, all, canary)
	}
	// Positive controls: the scanner reads the output.
	for _, visible := range []string{"canary-visible", "CANARY_ENV_NAME", "Authorization", "X-Api", "api_key", "srv"} {
		assert.Contains(t, all, visible)
	}
}

// TestB4DocumentsLimitsOfCleaning: D-B4-2 L1-L4 — not guarantees; these
// values DO travel and the docs say so. A change here is a product change.
func TestB4DocumentsLimitsOfCleaning(t *testing.T) {
	u, _, ok := omnpkg.CleanConnectorURL("https://CANARYHOST9a8b.example.com/x/ab12cd/12345678901234567890/")
	require.True(t, ok)
	assert.Contains(t, u, "ab12cd", "L1 short path token travels")
	assert.Contains(t, u, "CANARYHOST9a8b", "L3 token in host travels")
	assert.Contains(t, u, "12345678901234567890", "L4 digits-only path travels")
	args, _ := omnpkg.CleanConnectorArgs([]string{"correcthorsebattery"})
	assert.Equal(t, []string{"correcthorsebattery"}, args, "L2 letters-only argument travels")
}

// TestB4ConnectorConfigForImport: field table "Import" column and
// BDD "Import adds the server switched off with refs and no values".
func TestB4ConnectorConfigForImport(t *testing.T) {
	rec := omnpkg.ConnectorRecord{
		Schema: 1, Name: "github", Type: "stdio", EnabledAtSource: true, Deferred: boolPtr(false),
		Command: "npx", Args: []string{"-y", "pkg", "--token=REMOVED"},
		EnvNames: []string{"GITHUB_TOKEN"}, HeaderNames: []string{"Authorization"},
	}
	got := omnpkg.ConnectorConfigForImport(rec, "github-imported")
	assert.Equal(t, config.MCPServerConfig{
		Enabled:    false,
		Deferred:   boolPtr(false),
		Command:    "npx",
		Args:       []string{"-y", "pkg", "--token=REMOVED"},
		Type:       "stdio",
		EnvRefs:    map[string]string{"GITHUB_TOKEN": "mcp_github-imported_GITHUB_TOKEN"},
		HeaderRefs: map[string]string{"Authorization": "mcp_github-imported_header_Authorization"},
	}, got)
	got.Args[0] = "changed"
	assert.Equal(t, "-y", rec.Args[0], "the record is not aliased")

	none := omnpkg.ConnectorConfigForImport(omnpkg.ConnectorRecord{Schema: 1, Name: "u", Type: "http", URL: "https://h/mcp", EnvNames: []string{}, HeaderNames: []string{}}, "u")
	assert.Nil(t, none.EnvRefs)
	assert.Nil(t, none.HeaderRefs)
	assert.Equal(t, []string{"GITHUB_TOKEN", "Authorization"}, omnpkg.ConnectorSecretNames(rec), "Needs a key: env names, then header names")
	assert.Equal(t, "mcp_s_K", omnpkg.ConnectorEnvRef("s", "K"))
	assert.Equal(t, "mcp_s_header_H", omnpkg.ConnectorHeaderRef("s", "H"))
}

package omnpkg_test

// B4 connector cleaning — pure classifier (#1094 slice B4, lane BE3).
// Traces to: /workspace/logs/1094/spec-b4-connectors.md "Connector field
// table", Rule T, "Flagged argument names", "Placeholder", B4C-03, B4C-04,
// B4C-05 (names only, deduplicated, sorted), B4C-06 (address-check
// disclosure: URL with host, command or arguments), B4C-09 / B4C-14 (no
// value is ever written), B4C-11 (key_name_clash, scheme rule), B4C-12 (b)
// (derived refs), B4C-27 (transport filtering, B4-S-03), B4C-28 / B4C-30
// (entry fingerprint), BDD export scenarios 1, 2 and 4, datasets D-B4-1 and
// D-B4-2, CA answer OQ-4 (09:55Z) for the ADR comparison. Expected values are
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

// TestB4CleanCommand: dataset D-B4-1 rows 18-19 as changed by CA ruling 17
// (founder Q3, 2026-12-03): the start command is a program path, so it
// always travels as its program name, spaces and '=' included.
func TestB4CleanCommand(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/local/bin/npx":                   "npx",
		`C:\tools\srv.exe`:                     "srv.exe",
		`C:\Program Files\My Tools\server.exe`: "server.exe",
		"/opt/my tools/srv":                    "srv",
		"npx":                                  "npx",
		"/home/CANARYDIR7/bin/srv":             "srv",
		"run=1":                                "run=1",
		"my server":                            "my server",
	} {
		got, ok := omnpkg.CleanConnectorCommand(in)
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
	for _, in := range []string{"", "/usr/bin/", `C:\tools\`} {
		got, ok := omnpkg.CleanConnectorCommand(in)
		assert.False(t, ok, "%q leaves no program name", in)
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
		assert.Equal(t, []string{"--token"}, cl.RemovedKeys, "CA ruling 17: the removed key is named")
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
		assert.Equal(t, []string{"address: path segment 2", "address: api_key", "address: team"}, cl.RemovedKeys)
	})
	t.Run("command with spaces travels as its program name", func(t *testing.T) {
		rec, cl := omnpkg.CleanConnector("win", config.MCPServerConfig{Command: `C:\Program Files\Srv\srv.exe`, Args: []string{"--port", "8080"}})
		require.False(t, cl.LeftOut, "CA ruling 17: a Windows path no longer loses the server")
		assert.Equal(t, "srv.exe", rec.Command)
		assert.Equal(t, []string{"--port", "8080"}, rec.Args)
	})
	t.Run("command that is only a folder is not carried", func(t *testing.T) {
		rec, cl := omnpkg.CleanConnector("dir", config.MCPServerConfig{Command: "/usr/bin/"})
		assert.True(t, cl.LeftOut)
		assert.Equal(t, omnpkg.ConnectorLeftOutNotCarried, cl.LeftOutReason)
		assert.Equal(t, omnpkg.ConnectorRecord{}, rec)
	})
	t.Run("url that cannot be cleaned is left out", func(t *testing.T) {
		rec, cl := omnpkg.CleanConnector("odd", config.MCPServerConfig{URL: "https://h/%zz?k=CANARY"})
		assert.True(t, cl.LeftOut)
		assert.Equal(t, omnpkg.ConnectorLeftOutNotCarried, cl.LeftOutReason)
		assert.Equal(t, "url", cl.LeftOutDetail)
		assert.Equal(t, omnpkg.ConnectorRecord{}, rec)
	})
	t.Run("url the reader would refuse is left out", func(t *testing.T) {
		rec, cl := omnpkg.CleanConnector("plain", config.MCPServerConfig{URL: "http://public.example.com/mcp"})
		assert.True(t, cl.LeftOut, "http to a public host fails the scheme rule (B4C-11 bad_url)")
		assert.Equal(t, omnpkg.ConnectorLeftOutNotCarried, cl.LeftOutReason)
		assert.Equal(t, omnpkg.ConnectorRecord{}, rec)
	})
	t.Run("env names from literals and refs, deduplicated and sorted (stdio)", func(t *testing.T) {
		rec, _ := omnpkg.CleanConnector("s", config.MCPServerConfig{
			Command:    "srv",
			Env:        map[string]string{"B": "v1", "A": "v2"},
			EnvRefs:    map[string]string{"A": "r", "C": "r2"},
			Headers:    map[string]string{"X-Key": "v"},
			HeaderRefs: map[string]string{"Authorization": "r"},
			EnvFile:    "/tmp/x.env",
		})
		assert.Equal(t, []string{"A", "B", "C"}, rec.EnvNames)
		assert.Equal(t, []string{}, rec.HeaderNames, "stdio does not use headers; not carried")
	})
	t.Run("header names from literals and refs, deduplicated and sorted (http)", func(t *testing.T) {
		rec, _ := omnpkg.CleanConnector("s", config.MCPServerConfig{
			Type: "http", URL: "https://h/mcp",
			Env:        map[string]string{"B": "v1"},
			Headers:    map[string]string{"X-Key": "v"},
			HeaderRefs: map[string]string{"Authorization": "r", "X-Key": "r"},
		})
		assert.Equal(t, []string{"Authorization", "X-Key"}, rec.HeaderNames)
		assert.Equal(t, []string{}, rec.EnvNames, "http does not use env; not carried")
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
		assert.Empty(t, rec.Command, "sse does not use the command; not carried")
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
	t.Run("address check for a URL with host only", func(t *testing.T) {
		_, cl := omnpkg.CleanConnector("a", config.MCPServerConfig{Type: "http", URL: "https://h"})
		assert.True(t, cl.AddressCheck, "B4C-06: a URL, host included, is disclosed")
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
		"stdio-with-url": {
			Command: "srv",
			URL:     "",
			Headers: map[string]string{"X-Stdio": "CANARYSTDIOHDR7k8"},
		},
		"remote": {
			Type:       "http",
			Command:    "CANARYCMDHTTP",
			Args:       []string{"--x=CANARYARGHTTP"},
			Env:        map[string]string{"HTTP_ENV": "CANARYENVHTTP9z"},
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
		"CANARYSTDIOHDR7k8", "X-Stdio", "CANARYCMDHTTP", "CANARYARGHTTP", "CANARYENVHTTP9z", "HTTP_ENV",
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
	u, _, ok := omnpkg.CleanConnectorURL("https://k4F9x2Qpm.example.com/x/k4F9x2Q/123456789012345/")
	require.True(t, ok)
	assert.Contains(t, u, "/k4F9x2Q/", "L1 short path token travels")
	assert.Contains(t, u, "k4F9x2Qpm.example.com", "L3 token in host travels")
	assert.Contains(t, u, "/123456789012345/", "L4 15-digit path segment travels")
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

// TestB4RuleTBoundaries: D-B4-1 r2 additions — lengths 7/8/9 (rule b),
// 15/16/17 (rule a), 31/32/33 hex (rule c), all-letter and all-digit hex,
// separators at each length.
func TestB4RuleTBoundaries(t *testing.T) {
	cases := []struct {
		in   string
		want bool
		why  string
	}{
		{"abc1234", false, "7 mixed: below (b)"},
		{"abc12345", true, "8 mixed: (b)"},
		{"abc123456", true, "9 mixed: (b)"},
		{"abc-1234", false, "8 mixed with -: (b) needs no separator"},
		{"abc_12345", false, "9 mixed with _: (b) needs no separator"},
		{"abcdefg-1234567", false, "15 mixed with -: below (a)"},
		{"abcdefg-12345678", true, "16 mixed with -: (a)"},
		{"abcdefg_123456789", true, "17 mixed with _: (a)"},
		{"abcdefghijklmnopq", false, "17 letters only: no digit (limit L2)"},
		{"1234567890123456", false, "16 digits only: no letter, below (c) (limit L4)"},
		{"0123456789012345678901234567890", false, "31 digits: below (c)"},
		{"01234567890123456789012345678901", true, "32 digits: (c)"},
		{"012345678901234567890123456789012", true, "33 digits: (c)"},
		{"abcdefabcdefabcdefabcdefabcdefa", false, "31 hex letters: below (c), no digit"},
		{"abcdefabcdefabcdefabcdefabcdefab", true, "32 hex letters: (c)"},
		{"ABCDEFABCDEFABCDEFABCDEFABCDEFAB", true, "32 upper-case hex letters: (c)"},
		{"abcdefabcdefabcdefabcdefabcdefag", false, "32 letters with a non-hex letter: not (c), no digit"},
		{"0123456789abcdef-0123456789abcde", true, "32 with a separator: (a), not (c)"},
		{"abc12345!", false, "outside the alphabet"},
		{"%41bc12345", false, "percent sign: outside the alphabet (never decoded)"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, omnpkg.LooksLikeToken(tc.in), "%q: %s", tc.in, tc.why)
	}
}

// TestB4RuleTAgainstADR: CA answer OQ-4 (09:55Z) — Rule T stands provided it
// catches at least what the ADR rule caught. ADR D-E4 (adr-export-import-e2e.md
// line 212) gives a rule, not example strings: "a segment that looks like a
// token (>= 16 chars of base64url/hex alphabet, or mixed letters+digits >= 8)",
// and its canary classes "long URL path tokens" and "flagged args" (line 214
// flagged names). caught are strings of those classes that Rule T removes;
// adrOnly are strings the ADR's literal rule removes and Rule T keeps — the
// accepted deviation (spec OQ-4 A: the literal rule removes package names).
// The two lists are reported to the CA; neither is a guarantee.
func TestB4RuleTAgainstADR(t *testing.T) {
	caught := []string{
		"AbCd1234EfGh5678Ij",               // >= 16 base64url, mixed
		"ghp_A1b2C3d4E5f6G7h8",             // >= 16 base64url with _, mixed (GitHub token shape)
		"sk-proj-A1b2C3d4E5f6",             // >= 16 base64url with -, mixed
		"a1b2c3d4",                         // mixed letters+digits, exactly 8
		"0123456789abcdef0123456789abcdef", // >= 16 hex, 32 long
		"deadbeef0123456789abcdef",         // >= 16 hex, mixed
	}
	for _, s := range caught {
		assert.True(t, omnpkg.LooksLikeToken(s), "ADR class caught by Rule T: %q", s)
		u, _, ok := omnpkg.CleanConnectorURL("https://h/v1/" + s + "/mcp")
		require.True(t, ok)
		assert.Equal(t, "https://h/v1/REMOVED/mcp", u, "as a URL path segment: %q", s)
		args, n := omnpkg.CleanConnectorArgs([]string{s})
		assert.Equal(t, []string{"REMOVED"}, args, "as a positional argument: %q", s)
		assert.Equal(t, 1, n)
	}
	// ADR flagged names: every one is flagged by the spec's (longer) list.
	for _, name := range []string{"token", "key", "secret", "password", "passwd", "auth", "bearer", "credential"} {
		args, n := omnpkg.CleanConnectorArgs([]string{"--" + name + "=v", "--" + name, "v"})
		assert.Equal(t, []string{"--" + name + "=REMOVED", "--" + name, "REMOVED"}, args, "ADR flagged name %q", name)
		assert.Equal(t, 2, n)
	}
	adrOnly := []string{
		"mcp-server-filesystem",   // >= 16 base64url, no digit: a package name (the reason for the deviation)
		"correcthorsebatterystap", // >= 16 letters only (limit L2)
		"1234567890123456",        // >= 16 digits (hex alphabet) under 32 (limit L4)
		"abcdefabcdefabcdef",      // >= 16 hex letters under 32
		"ab12-cd34",               // mixed >= 8 with a separator, under 16
	}
	for _, s := range adrOnly {
		assert.False(t, omnpkg.LooksLikeToken(s), "ADR-only (deviation, reported to the CA): %q", s)
	}
}

// TestB4CleanURLNoDecoding: D-B4-1 — percent-encoded and Unicode segments
// are checked as written and kept; repeated query names listed once.
func TestB4CleanURLNoDecoding(t *testing.T) {
	for _, in := range []string{
		"https://h/v1/%41bCd1234EfGh5678Ij/mcp",
		"https://h/v1/%C3%84bCd1234EfGh5678Ij/mcp",
	} {
		got, info, ok := omnpkg.CleanConnectorURL(in)
		require.True(t, ok, in)
		assert.Equal(t, in, got, "kept as written")
		assert.Zero(t, info.PathSegmentsRemoved)
	}
	got, info, ok := omnpkg.CleanConnectorURL("https://h/v1/\u00c4bCd1234EfGh5678Ij/mcp")
	require.True(t, ok)
	assert.Equal(t, "https://h/v1/%C3%84bCd1234EfGh5678Ij/mcp", got, "Unicode is written escaped and kept")
	assert.Zero(t, info.PathSegmentsRemoved)

	got, info, ok = omnpkg.CleanConnectorURL("https://h/mcp?a=1&a=2&b%20c=3&AbCd1234EfGh5678Ij&plain")
	require.True(t, ok)
	assert.Equal(t, "https://h/mcp?a=REMOVED&a=REMOVED&b%20c=REMOVED&REMOVED&plain", got)
	assert.Equal(t, []string{"a", "b%20c"}, info.QueryNamesRemoved, "names as written, each once")
	assert.Equal(t, 1, info.PathSegmentsRemoved, "token-looking bare query part")
}

// TestB4Transport: B4-S-03 (the manager's precedence) plus the cases the
// table implies: unknown type, a transport without its required field.
func TestB4Transport(t *testing.T) {
	type want struct {
		typ, url, command string
		leftOut           bool
	}
	cases := []struct {
		name string
		in   config.MCPServerConfig
		want want
	}{
		{"url only", config.MCPServerConfig{URL: "https://h/mcp"}, want{typ: "sse", url: "https://h/mcp"}},
		{"command only", config.MCPServerConfig{Command: "npx"}, want{typ: "stdio", command: "npx"}},
		{"both: url first", config.MCPServerConfig{URL: "https://h/mcp", Command: "npx"}, want{typ: "sse", url: "https://h/mcp"}},
		{"neither", config.MCPServerConfig{}, want{leftOut: true}},
		{"stdio type wins", config.MCPServerConfig{Type: "stdio", URL: "https://h/mcp", Command: "npx"}, want{typ: "stdio", command: "npx"}},
		{"http type", config.MCPServerConfig{Type: "http", URL: "https://h/mcp", Command: "npx", Args: []string{"x"}}, want{typ: "http", url: "https://h/mcp"}},
		{"stdio without command", config.MCPServerConfig{Type: "stdio", URL: "https://h/mcp"}, want{leftOut: true}},
		{"http without url", config.MCPServerConfig{Type: "http", Command: "npx"}, want{leftOut: true}},
		{"unknown type", config.MCPServerConfig{Type: "ws", URL: "https://h/mcp"}, want{leftOut: true}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec, cl := omnpkg.CleanConnector("s", tc.in)
			if tc.want.leftOut {
				assert.True(t, cl.LeftOut)
				assert.Equal(t, omnpkg.ConnectorLeftOutNotCarried, cl.LeftOutReason)
				assert.Equal(t, omnpkg.ConnectorRecord{}, rec)
				return
			}
			require.False(t, cl.LeftOut)
			assert.Equal(t, tc.want.typ, rec.Type)
			assert.Equal(t, tc.want.url, rec.URL)
			assert.Equal(t, tc.want.command, rec.Command)
			if rec.Type != "stdio" {
				assert.Nil(t, rec.Args, "args are not carried for %s", rec.Type)
			}
		})
	}
}

// TestB4DocumentedCommandLines: proof P6 and D-B4-1 rows 33 and 44 — the
// documented start commands (docs/operations/tools-configuration.md at
// f5fa94e1d) travel unchanged, except the postgres example's sign-in, which
// is replaced (CA ruling 18.3: it MUST be caught).
func TestB4DocumentedCommandLines(t *testing.T) {
	for _, args := range [][]string{
		{"-y", "@modelcontextprotocol/server-filesystem", "/tmp"},
		{"-y", "@modelcontextprotocol/server-github"},
		{"-y", "@modelcontextprotocol/server-slack"},
		{"-y", "@modelcontextprotocol/server-filesystem", "/workspace"},
		{"-y", "@upstash/context7-mcp"},
		{"-y", "aws-mcp-server"},
	} {
		rec, cl := omnpkg.CleanConnector("doc", config.MCPServerConfig{Command: "npx", Args: args})
		require.False(t, cl.LeftOut, "%q", args)
		assert.Equal(t, "npx", rec.Command)
		assert.Equal(t, args, rec.Args, "documented arguments unchanged")
		assert.Zero(t, cl.ArgsRemoved)
		assert.Empty(t, cl.RemovedKeys)
		assert.True(t, cl.AddressCheck, "disclosed at Review")
	}
	rec, cl := omnpkg.CleanConnector("postgres", config.MCPServerConfig{
		Command: "npx", Args: []string{"-y", "@modelcontextprotocol/server-postgres", "postgresql://user:password@localhost/dbname"},
	})
	require.False(t, cl.LeftOut)
	assert.Equal(t, []string{"-y", "@modelcontextprotocol/server-postgres", "postgresql://REMOVED@localhost/dbname"}, rec.Args)
	assert.Equal(t, 1, cl.ArgsRemoved)
	assert.Equal(t, []string{"argument 3"}, cl.RemovedKeys)
	b, err := json.Marshal(rec)
	require.NoError(t, err)
	assert.NotContains(t, string(b), "password")
	assert.NotContains(t, string(b), "user:")
}

// TestB4ArgumentSignIn: D-B4-1 row 33 — the sign-in part of a web address
// in an argument or option value; everything else kept as written.
func TestB4ArgumentSignIn(t *testing.T) {
	cases := []struct {
		in      []string
		want    []string
		removed int
	}{
		{[]string{"postgresql://user:password@localhost/dbname"}, []string{"postgresql://REMOVED@localhost/dbname"}, 1},
		{[]string{"redis://:CANARYPW9@cache:6379/0"}, []string{"redis://REMOVED@cache:6379/0"}, 1},
		{[]string{"https://ann@h.example.com"}, []string{"https://REMOVED@h.example.com"}, 1},
		{[]string{"mongodb://u:p@a,b/db?x=1"}, []string{"mongodb://REMOVED@a,b/db?x=1"}, 1},
		{[]string{"--db=postgres://u:p@h/db"}, []string{"--db=postgres://REMOVED@h/db"}, 1},
		{[]string{"postgresql://u:p@ss@h/db"}, []string{"postgresql://REMOVED@h/db"}, 1}, // last @ of the address part
		{[]string{"https://h/path@with/at"}, []string{"https://h/path@with/at"}, 0},      // '@' after the address part
		{[]string{"https://h/x?mail=a@b"}, []string{"https://h/x?mail=a@b"}, 0},
		{[]string{"user@host"}, []string{"user@host"}, 0}, // no scheme
		{[]string{"://u:p@h"}, []string{"://u:p@h"}, 0},   // no scheme name
		{[]string{"postgresql://REMOVED@h/db"}, []string{"postgresql://REMOVED@h/db"}, 0},
	}
	for _, tc := range cases {
		got, n := omnpkg.CleanConnectorArgs(tc.in)
		assert.Equal(t, tc.want, got, "%q", tc.in)
		assert.Equal(t, tc.removed, n, "%q", tc.in)
	}
}

// TestB4CommandWords: CA ruling 18.2 — the argument rule runs over the words
// of the command's program name; spacing kept; each replacement is named.
func TestB4CommandWords(t *testing.T) {
	cases := []struct {
		cmd, want string
		removed   int
		keys      []string
	}{
		{"/usr/bin/server --key=CANARYK1 --port=8080", "server --key=REMOVED --port=8080", 1, []string{"--key"}},
		{"/usr/bin/server  --token\tCANARYT2", "server  --token\tREMOVED", 1, []string{"--token"}},
		{"srv CANARY1234567890abcd", "srv REMOVED", 1, []string{"command word 2"}},
		{"srv postgresql://u:CANARYPW3@h/db", "db", 1, nil}, // cleaned, then cut at the last /: nothing left to name
		{`C:\Program Files\My Server\srv.exe`, "srv.exe", 0, nil},
		{"my server", "my server", 0, nil},
		{"srv --token CANARYT4/x", "srv --token REMOVED", 1, []string{"--token"}}, // cleaned before the cut at the last /
		{"AbCd1234EfGh5678Ij", "REMOVED", 1, []string{"command word 1"}},
	}
	for _, tc := range cases {
		rec, cl := omnpkg.CleanConnector("s", config.MCPServerConfig{Command: tc.cmd})
		require.False(t, cl.LeftOut, tc.cmd)
		assert.Equal(t, tc.want, rec.Command, tc.cmd)
		assert.Equal(t, tc.removed, cl.CommandRemoved, tc.cmd)
		assert.Equal(t, tc.keys, cl.RemovedKeys, tc.cmd)
		assert.NotContains(t, rec.Command, "CANARY", tc.cmd)
	}
}

// TestB4KeyNameClash: B4C-11 key_name_clash and B4-G02.
func TestB4KeyNameClash(t *testing.T) {
	assert.True(t, omnpkg.ConnectorKeyNameClash([]string{"header_X"}, []string{"X"}))
	assert.False(t, omnpkg.ConnectorKeyNameClash([]string{"header_X"}, []string{"Y"}))
	assert.False(t, omnpkg.ConnectorKeyNameClash([]string{"X"}, []string{"X"}), "different refs: mcp_s_X and mcp_s_header_X")
	assert.False(t, omnpkg.ConnectorKeyNameClash(nil, nil))
	assert.Equal(t, omnpkg.ConnectorEnvRef("s", "header_X"), omnpkg.ConnectorHeaderRef("s", "X"), "why it is a clash")
}

// TestB4DerivedRefs: B4C-12 (b) — the full derived ref set.
func TestB4DerivedRefs(t *testing.T) {
	assert.Equal(t, []string{"mcp_gh_A", "mcp_gh_B", "mcp_gh_header_Authorization"},
		omnpkg.ConnectorDerivedRefs("gh", []string{"A", "B"}, []string{"Authorization"}))
	assert.Empty(t, omnpkg.ConnectorDerivedRefs("gh", nil, nil))
}

// TestB4EntryFingerprint: B4C-28 / B4C-30 / B8 K-2 — a hash over the name
// and everything the step may overwrite; equal entries hash equal.
func TestB4EntryFingerprint(t *testing.T) {
	base := func() config.MCPServerConfig {
		return config.MCPServerConfig{
			Enabled: true, Deferred: boolPtr(false), Command: "npx", Args: []string{"-y", "pkg"},
			Env: map[string]string{"A": "1", "B": "2"}, EnvRefs: map[string]string{"C": "r"}, EnvFile: "/e",
			Type: "stdio", URL: "", Headers: map[string]string{"H": "v"}, HeaderRefs: map[string]string{"I": "r"},
		}
	}
	fp := func(name string, c config.MCPServerConfig) string {
		t.Helper()
		f, err := omnpkg.ConnectorEntryFingerprint(name, c)
		require.NoError(t, err)
		require.Len(t, f, 64)
		return f
	}
	want := fp("gh", base())
	assert.Equal(t, want, fp("gh", base()), "stable")
	assert.NotEqual(t, want, fp("gh2", base()), "the name key is part of it")
	changes := map[string]func(*config.MCPServerConfig){
		"Enabled":    func(c *config.MCPServerConfig) { c.Enabled = false },
		"Deferred":   func(c *config.MCPServerConfig) { c.Deferred = nil },
		"Command":    func(c *config.MCPServerConfig) { c.Command = "uvx" },
		"Args":       func(c *config.MCPServerConfig) { c.Args = []string{"-y"} },
		"Env":        func(c *config.MCPServerConfig) { c.Env["A"] = "x" },
		"EnvRefs":    func(c *config.MCPServerConfig) { c.EnvRefs["D"] = "r" },
		"EnvFile":    func(c *config.MCPServerConfig) { c.EnvFile = "/f" },
		"Type":       func(c *config.MCPServerConfig) { c.Type = "sse" },
		"URL":        func(c *config.MCPServerConfig) { c.URL = "https://h" },
		"Headers":    func(c *config.MCPServerConfig) { c.Headers["H"] = "w" },
		"HeaderRefs": func(c *config.MCPServerConfig) { c.HeaderRefs = nil },
	}
	for field, change := range changes {
		c := base()
		change(&c)
		assert.NotEqual(t, want, fp("gh", c), "a change to %s changes the fingerprint", field)
	}
	assert.Len(t, changes, 11, "one change per MCPServerConfig field")
}

// TestB4URLSchemeRule: F18 — the same cases as the gateway's rule.
func TestB4URLSchemeRule(t *testing.T) {
	for in, want := range map[string]bool{
		"https://example.com/mcp":   true,
		"http://localhost:8080/sse": true,
		"http://127.0.0.1/sse":      true,
		"http://127.10.0.1/sse":     true,
		"http://[::1]:9000/sse":     true,
		"http://example.com/mcp":    false,
		"ws://localhost/x":          false,
		"ftp://h/x":                 false,
		"":                          false,
		"https://h/%zz":             false,
	} {
		assert.Equal(t, want, omnpkg.MCPURLSchemeValid(in), "%q", in)
	}
}

// TestB4RemovedKeys: CA ruling 17 and spec B4C-23 (b) labels — every
// REMOVED place is named for the server's missing_secrets list, read from
// the configured entry alone.
func TestB4RemovedKeys(t *testing.T) {
	cases := []struct {
		name    string
		command string
		args    []string
		url     string
		want    []string
	}{
		{"flag then value", "npx", []string{"-y", "pkg", "--token", "REMOVED"}, "", []string{"--token"}},
		{"flag with =", "npx", []string{"--api-key=REMOVED", "--port=8080"}, "", []string{"--api-key"}},
		{"positional", "npx", []string{"serve", "x", "REMOVED"}, "", []string{"argument 3"}},
		{"value after a flag with =", "npx", []string{"--a=1", "REMOVED"}, "", []string{"argument 2"}},
		{"first argument", "npx", []string{"REMOVED"}, "", []string{"argument 1"}},
		{"sign-in argument", "npx", []string{"postgresql://REMOVED@h/db"}, "", []string{"argument 1"}},
		{"sign-in option value", "npx", []string{"--db=postgresql://REMOVED@h/db"}, "", []string{"--db"}},
		{"key typed in place", "npx", []string{"--token", "ghp_real"}, "", nil},
		{"command words", "server --key=REMOVED REMOVED", nil, "", []string{"--key", "command word 3"}},
		{"address path and query", "", nil, "https://h/v1/REMOVED/mcp?api_key=REMOVED&api_key=REMOVED&REMOVED&plain", []string{"address: path segment 2", "address: api_key", "address: query part 3"}},
		{"address without placeholders", "", nil, "https://h/v1/mcp?team=blue", nil},
		{"unparseable address ignored", "npx", []string{"--token", "REMOVED"}, "https://h/%zz", []string{"--token"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, omnpkg.ConnectorRemovedKeys(tc.command, tc.args, tc.url))
		})
	}
	// Round trip: what CleanConnector removes is what the entry it imports names.
	rec, cl := omnpkg.CleanConnector("gh", config.MCPServerConfig{
		Command: "npx", Args: []string{"-y", "pkg", "--token", "AbCd1234EfGh5678Ij", "--client_secret=s", "CANARY1234567890abcd", "postgresql://u:p@h/db"},
	})
	require.False(t, cl.LeftOut)
	imported := omnpkg.ConnectorConfigForImport(rec, "gh")
	assert.Equal(t, []string{"--token", "--client_secret", "argument 6", "argument 7"}, omnpkg.ConnectorRemovedKeys(imported.Command, imported.Args, imported.URL))
	assert.Equal(t, cl.RemovedKeys, omnpkg.ConnectorRemovedKeys(imported.Command, imported.Args, imported.URL))
}

// TestB4PathSegmentRule: D-B4-1 rows 1-18 (spec r4, CA point 18 Q-CA-1 A) —
// URL path segments use the ADR rule literally, a separate predicate from
// the argument rule.
func TestB4PathSegmentRule(t *testing.T) {
	cases := []struct {
		seg     string
		removed bool
	}{
		{"v1", false},                              // 1
		{"mcp", false},                             // 2
		{"abcdefgh", false},                        // 3
		{"abcd1234", true},                         // 4
		{"abc1234", false},                         // 5
		{"ABCDEFGHIJKLMNOP", true},                 // 6
		{"ABCDEFGHIJKLMNO", false},                 // 7
		{"my-long-path-name", true},                // 8
		{"0123456789abcdef0123456789abcdef", true}, // 9
		{"123456789012345", false},                 // 10
		{"1234567890123456", true},                 // 11
		{"ab-1-cd-2", true},                        // 12
		{"a-b_c-d_e", false},                       // 13
		{"%41%42%43%44%45%46%47%48", false},        // 14
		{"%C3%BCberlangesegment12345", false},      // 15 (as url.Parse writes the non-ASCII segment)
		{"k4F9x2Q", false},                         // 17
		{"AbCd1234EfGh5678Ij", true},               // 18
	}
	for _, tc := range cases {
		assert.Equal(t, tc.removed, omnpkg.LooksLikePathToken(tc.seg), "predicate %q", tc.seg)
		got, info, ok := omnpkg.CleanConnectorURL("https://h/a/" + tc.seg + "/z")
		require.True(t, ok, tc.seg)
		if tc.removed {
			assert.Equal(t, "https://h/a/REMOVED/z", got, tc.seg)
			assert.Equal(t, 1, info.PathSegmentsRemoved, tc.seg)
		} else {
			assert.Equal(t, "https://h/a/"+tc.seg+"/z", got, tc.seg)
			assert.Zero(t, info.PathSegmentsRemoved, tc.seg)
		}
	}
	// 15 written raw (non-ASCII) is escaped by the parser and then kept.
	got, _, ok := omnpkg.CleanConnectorURL("https://h/\u00fcberlangesegment12345")
	require.True(t, ok)
	assert.Equal(t, "https://h/%C3%BCberlangesegment12345", got)
	// 16: empty, "." and ".." segments are kept.
	for _, in := range []string{"https://h/a//z", "https://h/a/./z", "https://h/a/../z"} {
		kept, info, parsed := omnpkg.CleanConnectorURL(in)
		require.True(t, parsed, in)
		assert.Equal(t, in, kept, "row 16")
		assert.Zero(t, info.PathSegmentsRemoved)
	}
	// Bare query parts use the same rule; arguments do not.
	got, _, ok = omnpkg.CleanConnectorURL("https://h/x?ABCDEFGHIJKLMNOP")
	require.True(t, ok)
	assert.Equal(t, "https://h/x?REMOVED", got)
	args, n := omnpkg.CleanConnectorArgs([]string{"ABCDEFGHIJKLMNOP", "mcp-server-filesystem"})
	assert.Equal(t, []string{"ABCDEFGHIJKLMNOP", "mcp-server-filesystem"}, args, "argument values use the narrower rule")
	assert.Zero(t, n)
}

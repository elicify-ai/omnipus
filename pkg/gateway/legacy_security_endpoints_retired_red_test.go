package gateway

// Order 46 — TestLegacySecurityEndpoints_Retired (S-101; C-22 row 6;
// Dataset D3 row 18). Oracle: the frozen spec of the Skills & Tools redesign.
//   S-101: Given a data folder whose stored trust is block_unverified, an older
//        release's word, when a client calls GET /security/skill-trust, PUT
//        /security/skill-trust, GET /security/tool-policies and PUT
//        /security/tool-policies, the Then-clause is "each answers 404 and
//        nothing is stored". The And-clause that Skills & Tools shows trust Deny
//        for that stored word is asserted by TestUnknownStoredPermission_ReadsAsDeny
//        (S-135, D3 row 1), not here.
//   D3 row 18: PUT /security/skill-trust with warn_unverified answers 404 and
//        stores nothing.
//   C-22 row 6: the endpoints, their handlers, schemas, inbound schemas and
//        API clients are retired, and "A guard test fails if any file in src/,
//        pkg/, cmd/ or tests/ still calls either path".
//
// The HTTP half drives the four calls through the REAL route table
// (registerAdditionalEndpoints — the same call gateway.go makes; a direct
// handler call is not a substitute and would not compile after GREEN deletes
// the handlers). "Nothing is stored" compares sandbox.skill_trust and
// sandbox.tool_policies before and after the PUT attempts.
//
// The guard half scans the four spec-named roots for either path, dropping
// comment-only lines and excluding generated trees (pkg/api/generated,
// src/lib/api/generated — regenerated from contracts/, which C-22 row 6
// retires at the contract source) and the embedded SPA build output
// (pkg/gateway/spa). This test file itself is the one excluded source: it
// drives the retired routes through the mux to prove the 404, so it
// necessarily carries the path strings — both constants live here, and the
// file is deliberately untagged so the untagged consumer sees them (see the
// const block). The planted-positive control proves
// the instrument (the F11 convention): a caller planted AFTER an excluded
// subtree is caught, comment-only and excluded-subtree copies are not, and a
// clean tree passes.
//
// State of the tree this was written against: pkg/gateway/rest.go no longer
// registers the four routes (a comment stands where they were), so the HTTP half
// answers 404 at once and is a conformance guard that is green on arrival; its
// control request proves the table is populated, so a 404 is the retired path's
// own answer. The guard half is red: it lists what still names a retired path
// (the four inbound schema files, src/lib/api/security.ts, src/lib/api/tools.ts,
// tests/e2e/settings-redesign.spec.ts and tests/helpers/settings-gate-g1.tsx).
// The handler files rest_skill_trust.go and rest_tool_policies.go name the paths
// only in comment lines, which the guard skips by the established convention, so
// it does not list them; their deletion is the backend's (CA ruling Q-B).
import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"

	"github.com/stretchr/testify/require"
)

const (
	// legacySkillTrustPath and legacyToolPoliciesPath live here, in the one
	// file the guard excludes: this file drives the retired routes through
	// the mux to prove the 404, so it is the designed carrier of the path
	// strings. The file is deliberately untagged (no //go:build line) so the
	// untagged security_permissions_red_test.go can assert the 404 against
	// the same string with one definition in both build modes; every symbol
	// this file's closure uses is itself defined in untagged files
	// (newTestRestAPIWithHome: rest_extra_test.go, packageTestBearer /
	// packageAuthRequest: packages_t5_harness_test.go, testMuxRegistrar:
	// routes_admin_test.go).
	legacySkillTrustPath   = "/api/v1/security/skill-trust"
	legacyToolPoliciesPath = "/api/v1/security/tool-policies"

	// This file drives the retired routes through the mux to prove the 404,
	// so it carries the path strings itself; the guard excludes exactly this
	// file and nothing else.
	guardSelfRelPath = "pkg/gateway/legacy_security_endpoints_retired_red_test.go"
)

// legacySecurityCall is one S-101 call against the real route table.
type legacySecurityCall struct {
	method, path, body string
}

var legacySecurityCalls = []legacySecurityCall{
	{http.MethodGet, legacySkillTrustPath, ""},
	{http.MethodPut, legacySkillTrustPath, `{"level":"warn_unverified"}`}, // D3 row 18's value
	{http.MethodGet, legacyToolPoliciesPath, ""},
	{http.MethodPut, legacyToolPoliciesPath, `{"policies":{"write_file":"allow"}}`},
}

// normalizedPolicies copies a policies map for comparison, treating nil and
// empty as the same no-entries state (the stored CONTENT is the oracle, not
// the representation).
func normalizedPolicies(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func TestLegacySecurityEndpoints_Retired(t *testing.T) {
	t.Run("S-101: each legacy call answers 404 and stores nothing", func(t *testing.T) {
		api := newTestRestAPIWithHome(t)
		t.Setenv("OMNIPUS_BEARER_TOKEN", packageTestBearer)
		// S-101 Given: a data folder whose stored trust is block_unverified.
		api.agentLoop.GetConfig().Sandbox.SkillTrust = config.SkillTrustLevel("block_unverified")
		policiesBefore := normalizedPolicies(api.agentLoop.GetConfig().Sandbox.ToolPolicies)

		mux := http.NewServeMux()
		api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})

		for _, tc := range legacySecurityCalls {
			var body io.Reader
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			req := packageAuthRequest(t, tc.method, tc.path, body)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			require.Equalf(t, http.StatusNotFound, w.Code,
				"S-101 / C-22 row 6: %s %s is retired and must answer 404", tc.method, tc.path)
		}

		// Instrument: the route table is populated. The four 404s above are then
		// the retired paths' own answer and not the answer of an empty table.
		control := httptest.NewRecorder()
		mux.ServeHTTP(control, packageAuthRequest(t, http.MethodGet, "/api/v1/security/permissions", nil))
		require.NotEqual(t, http.StatusNotFound, control.Code,
			"instrument: GET /security/permissions is served by the same table, so a 404 on a retired path means that path is not registered")

		// "nothing is stored": the PUT attempts leave sandbox.skill_trust at
		// the given block_unverified and sandbox.tool_policies untouched.
		// Read the LIVE config after the calls — the legacy PUTs trigger a
		// reload that replaces the config object, so a pointer captured
		// before the calls would read a stale snapshot.
		after := api.agentLoop.GetConfig()
		require.Equal(t, config.SkillTrustLevel("block_unverified"), after.Sandbox.SkillTrust,
			"S-101: nothing is stored — the retired PUT must not change sandbox.skill_trust")
		require.Equal(t, policiesBefore, normalizedPolicies(after.Sandbox.ToolPolicies),
			"S-101: nothing is stored — the retired tool-policies PUT must not change sandbox.tool_policies")
	})

	t.Run("C-22 row 6: the guard finds no caller of either path in src/, pkg/, cmd/ or tests/", func(t *testing.T) {
		repoRoot := filepath.Join("..", "..")
		for _, root := range []string{"src", "pkg", "cmd", "tests"} {
			if st, err := os.Stat(filepath.Join(repoRoot, root)); err != nil || !st.IsDir() {
				t.Fatalf("BLOCKED: scan root %s is missing — the guard refuses to green on an absent tree", root)
			}
		}
		offenders := scanLegacySecurityPathCallers(t, repoRoot)
		require.Empty(t, offenders,
			"C-22 row 6: files under src/, pkg/, cmd/ or tests/ still reference the retired "+
				"paths /security/skill-trust or /security/tool-policies; the endpoints, their "+
				"handlers, schemas, inbound schemas, API clients and every caller are retired:\n%s",
			strings.Join(offenders, "\n"))
	})

	// The F11 convention: prove the guard could have seen a violation before
	// trusting its empty result on the real tree.
	t.Run("guard instrument: planted-positive and exclusion controls", func(t *testing.T) {
		root := t.TempDir()
		write := func(rel, content string) {
			t.Helper()
			p := filepath.Join(root, filepath.FromSlash(rel))
			require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
			require.NoError(t, os.WriteFile(p, []byte(content+"\n"), 0o600))
		}
		write("src/legacy-caller.ts", `await fetch("/api/v1/security/skill-trust", { method: "PUT" });`)
		write("pkg/note.go", "// legacy /api/v1/security/skill-trust was retired (comment only)")
		// Negative retirement probes use this file's constants. The guard is
		// not disabled for their file, so a second, real legacy caller in the
		// same file MUST still be found.
		write("pkg/gateway/security_permissions_red_test.go", `r := httptest.NewRequest(http.MethodPut, legacySkillTrustPath, nil)`)
		write("tests/z-real-caller.test.ts", `fetch("/api/v1/security/tool-policies");`)
		write("node_modules/leftover.js", `fetch("/api/v1/security/tool-policies");`)
		write("pkg/gateway/spa/assets/app.js", `fetch("/api/v1/security/tool-policies");`)
		write("pkg/api/generated/types.gen.go", `const legacy = "/api/v1/security/skill-trust";`)
		write("src/lib/api/generated/schemas.ts", `fetch("/api/v1/security/tool-policies");`)
		write(guardSelfRelPath, `r := httptest.NewRequest(http.MethodGet, "/api/v1/security/skill-trust", nil)`)

		found := scanLegacySecurityPathCallers(t, root)
		sort.Strings(found)
		require.Len(t, found, 2,
			"both real callers (including a .test.ts) are caught; the intentional constant-based probe is not")
		require.Contains(t, found[0], "src/legacy-caller.ts")
		require.Contains(t, found[1], "tests/z-real-caller.test.ts")
		write("pkg/gateway/security_permissions_red_test.go", `r := httptest.NewRequest(http.MethodPut, "/api/v1/security/skill-trust", nil)`)
		found = scanLegacySecurityPathCallers(t, root)
		require.Len(t, found, 3, "the probe file is NOT blanket-exempt: an unintended direct caller is caught too")
		require.Contains(t, found[0], "pkg/gateway/security_permissions_red_test.go")

		// Only the three exact generated/embed paths are excluded. A live caller
		// does not become harmless because an ancestor has a familiar basename.
		nestedCallers := []string{
			"tests/e2e/testdata/live.ts",
			"tests/fixtures/dist/live.ts",
			"pkg/other/spa/live.go",
			"src/other/generated/live.ts",
		}
		for _, rel := range nestedCallers {
			write(rel, `fetch("/api/v1/security/tool-policies");`)
		}
		found = scanLegacySecurityPathCallers(t, root)
		paths := make([]string, 0, len(found))
		for _, hit := range found {
			paths = append(paths, strings.SplitN(hit, ":", 2)[0])
		}
		want := append([]string{
			"pkg/gateway/security_permissions_red_test.go",
			"src/legacy-caller.ts",
			"tests/z-real-caller.test.ts",
		}, nestedCallers...)
		sort.Strings(want)
		require.Equal(t, want, paths, "misleading directory names never exempt a real caller")

		clean := scanLegacySecurityPathCallers(t, t.TempDir())
		require.Empty(t, clean, "guard instrument: a clean tree passes")
	})
}

// scanLegacySecurityPathCallers walks the four spec-named roots under root,
// skipping generated/build subtrees and comment-only lines, and returns one
// entry per offending file, shaped path:line :: matched line.
func scanLegacySecurityPathCallers(t *testing.T, root string) []string {
	t.Helper()
	skipPaths := map[string]bool{
		"pkg/gateway/spa":       true,
		"pkg/api/generated":     true,
		"src/lib/api/generated": true,
	}
	var offenders []string
	for _, scanRoot := range []string{"src", "pkg", "cmd", "tests"} {
		full := filepath.Join(root, scanRoot)
		if st, statErr := os.Stat(full); statErr != nil || !st.IsDir() {
			continue // fixture trees may not carry all four roots; the real-tree subtest asserts them
		}
		err := filepath.WalkDir(full, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return relErr
			}
			if d.IsDir() {
				if skipPaths[filepath.ToSlash(rel)] {
					// SkipDir skips ONLY this subtree; the walk continues with
					// the siblings (CHECK round 1 finding 11).
					return filepath.SkipDir
				}
				return nil
			}
			if filepath.ToSlash(rel) == guardSelfRelPath {
				return nil
			}
			raw, readErr := os.ReadFile(path)
			if readErr != nil {
				return readErr
			}
			for i, line := range strings.Split(string(raw), "\n") {
				trimmed := strings.TrimSpace(line)
				if trimmed == "" || strings.HasPrefix(trimmed, "//") ||
					strings.HasPrefix(trimmed, "*") || strings.HasPrefix(trimmed, "/*") ||
					strings.HasPrefix(trimmed, "#") {
					continue // comment-only line (the established guard convention)
				}
				if strings.Contains(line, "/security/skill-trust") ||
					strings.Contains(line, "/security/tool-policies") {
					offenders = append(offenders,
						filepath.ToSlash(rel)+":"+strconv.Itoa(i+1)+" :: "+truncate(line, 120))
					break // one offending line is enough to name the file
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("BLOCKED: scanning %s failed: %v", full, err)
		}
	}
	sort.Strings(offenders)
	return offenders
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

//go:build goolm && stdjson

package gateway

// Test 70 harness (Skills & Tools #1963, final spec rev 13b, test table row 70,
// C-19 "A file that cannot be written" and "A file whose skill list is
// incomplete", Dataset D13). Every row of TestUpgrade_UnwritableFileKeepsOldLimits
// is a real start of a data folder (nsBoot: logging and data model, step A, the
// config load, the roster, the agent loop) observed only through what the spec
// names as an observable: the stored bytes, GET /security/permissions, the
// agent tab, a real Skill call of an agent, the Error or Warn of each start.
// Nothing here computes an expected product value.

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uwOldJimDeny is Jim's old record of D13 row 9: OldJim with the old per-agent
// Skill value deny (granted deep-research).
const uwOldJimDeny = `{"id":"jim","name":"Jim","skills":["deep-research"],"skill_grants":{"deep-research":"` +
	upgradefix.DeepResearchIdentity + `"},"tools":{"builtin":{"policies":{"Skill":"deny","edit_skill":"deny"}}}}`

// uwDiag is what one start logged at Warn and Error, lower case, one entry per
// log line (the message and every field of it).
type uwDiag struct {
	errs  []string
	warns []string
}

// uwStart is one real start of a data folder and the log lines it wrote.
type uwStart struct {
	*nsStart
	home  string
	seen  int                 // lines of the folder's gateway.log before this start
	turns *nativeSkillHarness // set by uwBootTurns: the scripted model and the approval path of real turns
}

func uwLogFile(home string) string { return filepath.Join(home, "logs", "gateway.log") }

// uwBoot starts the folder like the gateway does. The log file is appended to
// across the starts of one folder, so the lines already there are counted
// first and a start's diagnostics are the lines after them.
func uwBoot(t *testing.T, home string) *uwStart {
	t.Helper()
	seen := len(upgradefix.ReadLogFile(t, uwLogFile(home)))
	return &uwStart{nsStart: nsBoot(t, home), home: home, seen: seen}
}

// diag returns the Warn and Error lines of this start: pkg/logger's lines from
// the folder's log file and the start's slog lines.
func (s *uwStart) diag(t *testing.T) uwDiag {
	t.Helper()
	var d uwDiag
	lines := upgradefix.ReadLogFile(t, uwLogFile(s.home))
	if len(lines) > s.seen {
		for _, line := range lines[s.seen:] {
			switch line.Level {
			case "error":
				d.errs = append(d.errs, line.Text())
			case "warn", "warning":
				d.warns = append(d.warns, line.Text())
			}
		}
	}
	for _, line := range strings.Split(s.logs.String(), "\n") {
		switch {
		case strings.Contains(line, "level=ERROR"):
			d.errs = append(d.errs, strings.ToLower(line))
		case strings.Contains(line, "level=WARN"):
			d.warns = append(d.warns, strings.ToLower(line))
		}
	}
	return d
}

// uwHasLine reports whether one line holds every word (case-insensitive).
func uwHasLine(lines []string, words ...string) bool {
	for _, line := range lines {
		all := true
		for _, word := range words {
			if !strings.Contains(line, strings.ToLower(word)) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

// uwRequireLine asserts that one of the lines holds every word, and prints the
// lines of that level when none does.
func uwRequireLine(t *testing.T, level string, lines []string, why string, words ...string) {
	t.Helper()
	assert.True(t, uwHasLine(lines, words...), "%s: want a %s line with %q; the start logged these %s lines:\n%s",
		why, level, words, level, strings.Join(lines, "\n"))
}

// uwPermissions reads GET /security/permissions through the real handler.
func uwPermissions(t *testing.T, api *restAPI) gen.PermissionSettings {
	t.Helper()
	w := nsGet(api)
	require.Equal(t, http.StatusOK, w.Code, "GET /security/permissions: %s", w.Body.String())
	var got gen.PermissionSettings
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), "body %s", w.Body.String())
	return got
}

// uwSkillGlobals returns the global value the settings page shows for each key.
func uwSkillGlobals(perms gen.PermissionSettings, keys ...string) map[string]string {
	out := map[string]string{}
	for _, key := range keys {
		out[key] = string(perms.SkillPolicies[key])
	}
	return out
}

// uwAgentOverrides reads the agent tab: the per-skill override the screen shows
// for each granted skill of the agent (only the skills that have one).
func uwAgentOverrides(t *testing.T, api *restAPI, agentID string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, raw := range readAgentToolsSkills(t, api, agentID) {
		entry, ok := raw.(map[string]any)
		require.True(t, ok, "the agent tab's skill entry is an object: %T", raw)
		if policy, has := entry["configured_policy"].(string); has {
			key, _ := entry["key"].(string)
			out[key] = policy
		}
	}
	return out
}

// uwStoredOverrides returns the per-skill overrides stored in an agent record
// (tools.skills.policies).
func uwStoredOverrides(record map[string]any) map[string]string {
	return upgradefix.StringMap(upgradefix.Child(upgradefix.Child(upgradefix.Child(record, "tools"), "skills"), "policies"))
}

// uwHasSkillTool reports whether the record still holds the old per-agent Skill value.
func uwHasSkillTool(record map[string]any) bool {
	return len(upgradefix.OldRecordValues(record)) > 0
}

// uwCleanEndStateProblems is the S-110 clean end state of the whole folder
// (config.json, every agent record, every path), except the records named in
// skip (Ray's malformed file of row 11 is excluded while malformed).
func uwCleanEndStateProblems(t *testing.T, dir string, skip ...string) []string {
	t.Helper()
	snap := nsSnap(t, dir)
	files := map[string][]byte{upgradefix.ConfigRel: snap.config}
	for rel, raw := range snap.records {
		files[rel] = raw
	}
	for _, rel := range skip {
		delete(files, rel)
	}
	return upgradefix.CleanEndStateProblems(files, snap.files)
}

// uwRequireS110Globals asserts the global values of the S-110 end state on the
// settings page: every skill Deny (the old global value), the Skill tool Allow,
// trust Ask (the converted warn_unverified).
func uwRequireS110Globals(t *testing.T, perms gen.PermissionSettings, why string) {
	t.Helper()
	assert.Equal(t, map[string]string{"plan": "deny", "deep-research": "deny", nsProjectKey: "deny"},
		uwSkillGlobals(perms, "plan", "deep-research", nsProjectKey),
		"%s: S-110 end state, every skill's global value is the old global Skill deny", why)
	assert.Equal(t, "allow", string(perms.Policies["Skill"]), "%s: the Skill tool itself is Allow", why)
	assert.Equal(t, "ask", string(perms.SkillTrust), "%s: trust is the converted warn_unverified, Ask", why)
}

// uwRequireNewShape asserts the stored config.json and the three records hold
// no old-shape value.
func uwRequireNewShape(t *testing.T, h *upgradefix.Home, why string, records ...string) {
	t.Helper()
	assert.Empty(t, upgradefix.OldConfigValues(h.JSON(t, upgradefix.ConfigRel)), "%s: config.json holds no old-shape value", why)
	for _, rel := range records {
		assert.False(t, uwHasSkillTool(h.JSON(t, rel)), "%s: %s holds no per-agent Skill value", why, rel)
	}
}

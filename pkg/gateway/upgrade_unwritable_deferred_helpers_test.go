//go:build goolm && stdjson

package gateway

// Test 70, rows of Dataset D13 where a file's skill list is incomplete (Skills &
// Tools #1963, spec rev 13b plus the amendment 072f09d2a; C-19 "A file whose skill
// list is incomplete"; D13 rows 14, 15, 16, 19, 20, 21): the helpers.
//
// The three causes the spec names make a skill list incomplete:
//
//	row 14  W1's mount folder is unavailable
//	row 15  W1's mount record cannot be read
//	row 16  $OMNIPUS_HOME/skills cannot be listed
//
// Each cause is set up on the files of the folder (no mock), and each setup
// checks itself, so a cause that does not bind is a failed fixture and never a
// green row. Nothing here computes an expected product value: the expected values
// are written in the rows from the spec's columns.

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uwCause is one way a skill list is incomplete.
type uwCause struct {
	name            string
	miaDeferred     bool     // Mia's record needs W1, so it stays old while W1 cannot be read (rows 14, 15)
	installedListed bool     // the installed skills can still be listed, so GET and the agent tab can be read (rows 14, 15)
	errWords        []string // loose words of the cause in the Error that names config.json (Q-CAUSE-WORDS)
	apply           func(t *testing.T, h *upgradefix.Home) (repair func())
}

// uwCauseMountFolder is D13 row 14: W1's mount folder is unavailable.
var uwCauseMountFolder = uwCause{
	name: "W1's mount folder is unavailable", miaDeferred: true, installedListed: true, errWords: []string{"w1"},
	apply: func(t *testing.T, h *upgradefix.Home) func() {
		t.Helper()
		require.NoError(t, os.RemoveAll(h.Mount), "fixture: remove W1's project folder")
		_, err := os.Stat(h.Mount)
		require.True(t, errors.Is(err, fs.ErrNotExist), "fixture (instrument): W1's project folder is gone, stat says %v", err)
		return func() {
			require.NoError(t, os.MkdirAll(h.Mount, 0o700), "repair: W1's project folder is back")
			h.AddProjectSkill(t, "notes")
		}
	},
}

// uwCauseMountRecord is D13 row 15: W1's mount record cannot be read.
var uwCauseMountRecord = uwCause{
	name: "W1's mount record cannot be read", miaDeferred: true, installedListed: true, errWords: []string{"w1"},
	apply: func(t *testing.T, h *upgradefix.Home) func() {
		t.Helper()
		path, err := workspace.MountStorePath(h.Dir, "w1")
		require.NoError(t, err, "fixture: the path of W1's mount record")
		original, err := os.ReadFile(path)
		require.NoError(t, err, "fixture: W1's mount record exists before the cause")
		broken := []byte(`{"workspace_id":"w1","mounts":[`)
		require.NoError(t, os.WriteFile(path, broken, 0o600), "fixture: cut W1's mount record")
		require.False(t, json.Valid(broken), "fixture (instrument): the mount record is no longer valid JSON")
		return func() {
			require.NoError(t, os.WriteFile(path, original, 0o600), "repair: W1's mount record has its bytes back")
		}
	},
}

// uwCauseSkillsFolder is D13 row 16: $OMNIPUS_HOME/skills cannot be listed (the
// spec's example: a permission error). The folder keeps existing and its mode is
// 0: the start creates a missing skills folder (datamodel.Init, which is also why
// row 17 is not a whole-start row), and a regular file where the folder should be
// stops the start before anything is loaded (first run, u-test-U18-r16.log), so
// neither stands for the spec's cause. A mode of 0 binds for any user but root;
// the fixture says so loudly when it does not (never a skip, never a green).
var uwCauseSkillsFolder = uwCause{
	name: "the skills folder cannot be listed", miaDeferred: false, installedListed: false, errWords: []string{"skills folder"},
	apply: func(t *testing.T, h *upgradefix.Home) func() {
		t.Helper()
		folder := h.Path("skills")
		info, err := os.Stat(folder)
		require.NoError(t, err, "fixture: the skills folder exists before the cause")
		require.True(t, info.IsDir(), "fixture: the skills path is a folder before the cause")
		mode := info.Mode().Perm()
		// The temp folder cannot be removed while a folder inside it has mode 0:
		// this cleanup is registered after the temp folder's own, so it runs first.
		t.Cleanup(func() { _ = os.Chmod(folder, mode) })
		require.NoError(t, os.Chmod(folder, 0), "fixture: take every permission off the skills folder")
		_, listErr := os.ReadDir(folder)
		require.Error(t, listErr, "fixture (instrument): the skills folder cannot be listed; a mode of 0 does not bind for root, and this process has uid %d", os.Geteuid())
		require.True(t, errors.Is(listErr, fs.ErrPermission), "fixture (instrument): a permission error, not a missing folder (a missing folder is row 17): %v", listErr)
		return func() {
			require.NoError(t, os.Chmod(folder, mode), "repair: the skills folder can be read again")
		}
	},
}

// uwSettings reads GET /security/permissions; ok is false after a recorded
// failure (the later assertions that need the body are skipped, the rest of the
// row goes on).
func uwSettings(t *testing.T, api *restAPI, why string) (gen.PermissionSettings, bool) {
	t.Helper()
	var got gen.PermissionSettings
	w := nsGet(api)
	if !assert.Equal(t, http.StatusOK, w.Code, "%s: GET /security/permissions answers 200; body %s", why, w.Body.String()) {
		return got, false
	}
	return got, assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &got), "%s: the settings body decodes: %s", why, w.Body.String())
}

// uwTab reads the agent tab of one agent: its skill entries by key; ok is false
// after a recorded failure.
func uwTab(t *testing.T, api *restAPI, agentID, why string) (map[string]map[string]any, bool) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/agents/"+agentID+"/tools", nil)
	w := httptest.NewRecorder()
	api.HandleAgentToolsRegistry(w, withAdminRole(r), agentID)
	if !assert.Equal(t, http.StatusOK, w.Code, "%s: the agent tab of %s answers 200; body %s", why, agentID, w.Body.String()) {
		return nil, false
	}
	var resp struct {
		Skills []map[string]any `json:"skills"`
	}
	if !assert.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "%s: the agent tab body decodes: %s", why, w.Body.String()) {
		return nil, false
	}
	out := map[string]map[string]any{}
	for _, entry := range resp.Skills {
		key, _ := entry["key"].(string)
		out[key] = entry
	}
	return out, true
}

// uwField returns a string member of a tab entry ("" when absent or null).
func uwField(entry map[string]any, field string) string {
	text, _ := entry[field].(string)
	return text
}

// uwTabWant is what the agent tab shows for one skill of one agent: the global
// value, the agent's own override and the effective policy. An empty effective
// is not asserted (trust can change an Allow).
type uwTabWant struct {
	global, configured, effective string
}

// uwRequireTabEntry compares one tab entry with the spec's values. The override
// is its own assertion (label Q-TAB-KEPT): the spec says "Agent overrides: Mia
// Ask on plan and notes (kept or translated)" and names no field, so a red there
// is a spec-gap question before it is a defect.
func uwRequireTabEntry(t *testing.T, tab map[string]map[string]any, key string, want uwTabWant, why string) {
	t.Helper()
	entry, found := tab[key]
	if !assert.True(t, found, "%s: the agent tab lists skill %q; it lists %d entries", why, key, len(tab)) {
		return
	}
	assert.Equal(t, want.global, uwField(entry, "global_policy"), "%s: tab %s, the global value is the converted view's", why, key)
	assert.Equal(t, want.configured, uwField(entry, "configured_policy"), "%s: tab %s, the agent's override (Q-TAB-KEPT)", why, key)
	if want.effective != "" {
		assert.Equal(t, want.effective, uwField(entry, "effective_policy"), "%s: tab %s, the effective policy is the strictest of the two layers", why, key)
	}
}

// uwRequireGlobals asserts what the settings page shows after a conversion:
// the three skills' global values, the Skill tool Allow and trust Ask (the
// converted warn_unverified).
func uwRequireGlobals(t *testing.T, perms gen.PermissionSettings, want map[string]string, why string) {
	t.Helper()
	assert.Equal(t, want, uwSkillGlobals(perms, "plan", "deep-research", nsProjectKey), "%s: the global values of the skills on the settings page", why)
	assert.Equal(t, "allow", string(perms.Policies["Skill"]), "%s: the Skill tool itself is Allow", why)
	assert.Equal(t, "ask", string(perms.SkillTrust), "%s: trust is the converted warn_unverified, Ask", why)
}

// uwRequireRecordsNew asserts the records hold no per-agent Skill value.
func uwRequireRecordsNew(t *testing.T, h *upgradefix.Home, why string, records ...string) {
	t.Helper()
	for _, rel := range records {
		assert.False(t, uwHasSkillTool(h.JSON(t, rel)), "%s: %s holds no per-agent Skill value (it is new)", why, rel)
	}
}

// uwProbe records what GET and the agent tabs answer while the installed skills
// cannot be listed. No spec line decides these answers (rows 16 and 19, third
// cause), so they are observed, never asserted.
func uwProbe(t *testing.T, st *uwStart, why string) {
	t.Helper()
	t.Logf("%s: observation, not asserted (no spec line decides it): GET /security/permissions answers %d", why, nsGet(st.api).Code)
	for _, id := range []string{"mia", "jim"} {
		w := httptest.NewRecorder()
		st.api.HandleAgentToolsRegistry(w, withAdminRole(httptest.NewRequest(http.MethodGet, "/api/v1/agents/"+id+"/tools", nil)), id)
		t.Logf("%s: observation, not asserted: the agent tab of %s answers %d", why, id, w.Code)
	}
}

// uwWriteLog records every atomic write through the one write seam; nothing
// fails. The seam is one hook, so a row that counts writes uses this and not
// watchFileWrites.
type uwWriteLog struct {
	mu    sync.Mutex
	paths []string
}

func uwRecordWrites(t *testing.T) *uwWriteLog {
	t.Helper()
	log := &uwWriteLog{}
	restore := upgradefix.SetWriteFault(t)(func(path string, _ []byte) error {
		log.mu.Lock()
		defer log.mu.Unlock()
		log.paths = append(log.paths, path)
		return nil
	})
	t.Cleanup(restore)
	return log
}

func (l *uwWriteLog) mark() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.paths)
}

func (l *uwWriteLog) since(mark int) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.paths[mark:]...)
}

// uwConversionWrites keeps the writes of config.json and of agent records, as
// "<folder>/<file>", the files a conversion or a repair would write.
func uwConversionWrites(paths []string) []string {
	var out []string
	for _, path := range paths {
		dir := filepath.ToSlash(filepath.Dir(path))
		if filepath.Base(path) == "config.json" || strings.HasSuffix(dir, "/entities/agents") {
			out = append(out, filepath.Base(filepath.Dir(path))+"/"+filepath.Base(path))
		}
	}
	return out
}

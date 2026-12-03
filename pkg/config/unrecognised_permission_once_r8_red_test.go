//go:build goolm && stdjson

package config_test

// R8 RED tests — ST-11 (Mac hands-on 2dc3042ad, fix round R8): the
// "Unrecognised permission value in <file> at <keyPath>" Error line repeats
// on a normal instance because every read-path LoadConfig call logs it
// again (the SPA polls the pending-restart endpoint every 10 s, and agent
// records are re-read every turn).
//
// Oracle: hands-on row ST-11 and the lead's steer (accepted as proposed by
// the CA note of 2026-12-03): the line is logged ONCE PER PROCESS per file
// and key path; repeated loads of the same file do not repeat it. "Logging
// again when the state changes" is NOT part of R8 and is not pinned here.
// A normal instance (every stored value recognised) logs none. The sentence
// itself, its level, the file-and-key naming and the never-stored-text rule
// stay as C-3 fixes them (spec line 1142) and are already pinned by the
// S-135 pack; this file pins only the repetition rule.
//
// RED today: normalizeSandboxPermissions and NormalizeAgentPermissions log
// through logUnrecognisedPermission on every call, so the second load below
// writes a second line.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// r8OnceLog sends the production logger's lines to a file and returns the
// path (the same instrument the commit-point pack uses).
func r8OnceLog(t *testing.T) string {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "r8-once.log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	return logPath
}

// r8OnceLines returns the Error lines that carry every word.
func r8OnceLines(t *testing.T, logPath string, words ...string) []upgradefix.LogLine {
	t.Helper()
	return upgradefix.LinesMentioning(upgradefix.ReadLogFile(t, logPath), "error", words...)
}

// r8OnceSeedHome writes seed as the config.json of a fresh data folder
// without settling it: the unrecognised value must survive into the loads.
func r8OnceSeedHome(t *testing.T, seed string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	path := filepath.Join(dir, "config.json")
	require.NoError(t, os.WriteFile(path, []byte(seed), 0o600))
	return path
}

const r8OnceSeed = `{"version":1,"sandbox":{"skill_trust":"warn_unverified"}}`

// r8OnceTrust reads sandbox.skill_trust straight out of the stored file.
func r8OnceTrust(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var doc struct {
		Sandbox struct {
			SkillTrust string `json:"skill_trust"`
		} `json:"sandbox"`
	}
	require.NoError(t, json.Unmarshal(raw, &doc))
	return doc.Sandbox.SkillTrust
}

// TestUnrecognisedValue_LogsOncePerFileAndKey is the ST-11 repetition pin.
func TestUnrecognisedValue_LogsOncePerFileAndKey(t *testing.T) {
	t.Run("config.json loaded repeatedly logs the line once", func(t *testing.T) {
		logPath := r8OnceLog(t)
		path := r8OnceSeedHome(t, r8OnceSeed)

		// Settle pass: the first load lands the C-2 self-heal (a load-time
		// repair beside the point of this test) and logs the line once. After
		// it, the stored bytes are the settled document the repetition rule
		// is judged on.
		_, err := config.LoadConfig(path)
		require.NoError(t, err, "C-3: the load goes on with the value stored in it")
		require.Len(t, r8OnceLines(t, logPath, "Unrecognised permission value in", "sandbox.skill_trust"), 1,
			"instrument: the settled load logged the line once")
		before, err := os.ReadFile(path)
		require.NoError(t, err)

		const loads = 4 // reads, not loads of the running config: the 10 s SPA poll shape
		for i := 0; i < loads; i++ {
			_, err := config.LoadConfig(path)
			require.NoError(t, err, "C-3: the load goes on with the value stored in it")
		}

		lines := r8OnceLines(t, logPath, "Unrecognised permission value in", "sandbox.skill_trust")
		assert.Len(t, lines, 1,
			"ST-11, steer 2026-12-03: the line is logged once per process per file and key; %d further loads of the same file must not repeat it", loads)
		if len(lines) > 0 {
			assert.NotContains(t, lines[0].Raw, "warn_unverified",
				"C-3: the line never carries the stored text")
			assert.Contains(t, lines[0].Raw, "config.json",
				"C-3: the line names the file")
		}

		after, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, before, after, "C-3: repeated loads never rewrite the file")
		stored := r8OnceTrust(t, path)
		assert.Equal(t, "warn_unverified", stored,
			"C-3: the file keeps the unrecognised value until that setting is saved")
	})

	t.Run("an agent record read repeatedly logs its line once", func(t *testing.T) {
		logPath := r8OnceLog(t)
		configPath := r8OnceSeedHome(t, `{"version":1}`)
		home := filepath.Dir(configPath)
		store := agentstore.New(home)
		mia := config.AgentConfig{ID: "mia", Home: filepath.Join(home, "agents", "mia")}
		mia.Tools = &config.AgentToolsCfg{}
		mia.Tools.Builtin.Policies = map[string]config.ToolPolicy{"send_email": config.ToolPolicy("Allow")} // wrong case: unrecognised
		require.NoError(t, store.Create("mia", &mia))

		const reads = 3 // every Get/List and the per-turn skill authority read the record
		for i := 0; i < reads; i++ {
			_, err := store.Get("mia")
			require.NoError(t, err)
		}

		lines := r8OnceLines(t, logPath, "Unrecognised permission value in", "tools.builtin.policies.send_email")
		assert.Len(t, lines, 1,
			"ST-11, steer 2026-12-03: one line per file and key for the life of the process; %d reads of the record must not repeat it", reads)
	})

	t.Run("a normal instance logs no such line at all", func(t *testing.T) {
		logPath := r8OnceLog(t)
		path := r8OnceSeedHome(t, `{"version":1,"sandbox":{"skill_trust":"ask","tool_policies":{"send_email":"deny"}}}`)
		for i := 0; i < 3; i++ {
			_, err := config.LoadConfig(path)
			require.NoError(t, err)
		}
		assert.Empty(t, r8OnceLines(t, logPath, "Unrecognised permission value"),
			"ST-11: a normal instance (every stored value recognised) never logs the line")
	})
}

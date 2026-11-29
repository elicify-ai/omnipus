//go:build goolm && stdjson

package gateway

// Skills & Tools #1963, final spec rev 13b (C-19 "each file converts itself,
// nothing marks the upgrade"): the boot's skill-map cleanup follows the
// conversion of config.json, never the other way round.
//
// Oracles:
//
//	C-2 step C / "Self-heal": the heal "runs inside the same config.UpdateConfigFile
//	call as the C-19 conversion, after it, on the converted content, and is
//	skipped while that content still holds an old-shape value ... when the file
//	cannot be written the heal's result exists in memory only".
//	C-19 "A file that cannot be written": Omnipus "logs an Error naming the file at
//	each start and tries again at the next start; the stored bytes stay old.
//	Meanwhile every reader uses the converted view ... the config load decodes the
//	converted bytes".
//	S-16 example 4: the old global Skill value is deny and the agent has none:
//	every skill's global permission is deny.
//	D13 row 10: config.json is old and cannot be written: it stays
//	byte-identical, the converted view holds every skill at Deny and the Skill
//	tool at Allow, the Error names config.json at each start; after the repair
//	config.json is new.
//	SC-008 / ST-27: once the file is converted a further start makes no write.
//
// Why it matters (the failure this test guards): a boot cleanup that stored
// Ask for a skill while config.json still held the old Deny would put a value
// on disk that is neither the old value nor the planned one; the next start
// would read it as a person's choice and keep it, losing the Deny.
//
// Re-created for rev 13b. The earlier form stopped a ledgered upgrade at its
// last durable step; nothing of that exists any more, the stopped state is now
// the one the spec names: a config.json whose atomic write fails. The second
// subtest is the same flow without the fault, so a red first subtest says which
// half failed.
//
// Fixture: seedOldShapeHome (an old global Skill value, the legacy trust word,
// one installed skill notes-helper, one custom agent) with the old global Skill
// value changed to deny.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// oldGlobalDenyHome is seedOldShapeHome with the S-16 example 4 value: the old
// global Skill value deny. It returns the home, the config path and the stored
// bytes of the old file.
func oldGlobalDenyHome(t *testing.T) (home, configPath string, stored []byte) {
	t.Helper()
	home = seedOldShapeHome(t, "allow")
	configPath = filepath.Join(home, "config.json")
	document := waitingReadJSON(t, configPath)
	waitingChild(t, waitingChild(t, document, "sandbox"), "tool_policies")["Skill"] = "deny"
	raw, err := json.Marshal(document)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(configPath, raw, 0o600))
	stored, err = os.ReadFile(configPath)
	require.NoError(t, err)
	require.NotContains(t, waitingChild(t, waitingReadJSON(t, configPath), "sandbox"), "skill_policies",
		"fixture: the old file holds no per-skill value yet")
	return home, configPath, stored
}

func TestBootSkillHeal_WaitsForTheUpgrade(t *testing.T) {
	t.Run("config.json cannot be written: the boot goes on with the converted view and the cleanup writes nothing", func(t *testing.T) {
		home, configPath, before := oldGlobalDenyHome(t)

		// Start 1: the atomic write of config.json fails (D13 row 10).
		attempts, disarm := watchFileWrites(t, "config.json", true)
		cfg, err := config.LoadConfig(configPath)
		require.NoError(t, err, "C-19 / D13 row 10: a config.json that cannot be written still loads, through the converted view")
		require.Positive(t, attempts.Load(), "instrument: the load tried to convert config.json and the write fault fired")
		triedByTheLoad := attempts.Load()
		healSkillPolicyMaps(cfg, home, configPath)
		assert.Equal(t, triedByTheLoad, attempts.Load(),
			"C-2 step C: the boot cleanup makes no write while config.json still holds an old-shape value")
		after, err := os.ReadFile(configPath)
		require.NoError(t, err)
		assert.Equal(t, string(before), string(after), "D13 row 10: config.json is byte-identical to before")
		assert.Equal(t, "deny", cfg.Sandbox.SkillPolicies[waitingSkillKey],
			"S-16 example 4, D13 row 10: the loaded configuration is the converted view, the old Deny, never an Ask from the cleanup")

		// Start 2: the fault is repaired. The conversion is written once and keeps the Deny.
		disarm()
		repaired, err := config.LoadConfig(configPath)
		require.NoError(t, err)
		healSkillPolicyMaps(repaired, home, configPath)
		stored, ok := storedGlobalSkillPolicy(t, configPath, waitingSkillKey)
		require.True(t, ok, "D13 row 10 after the repair: config.json is new and stores %s", waitingSkillKey)
		assert.Equal(t, "deny", stored, "S-16 example 4: an old global Skill deny gives every skill a global deny; the cleanup passes for nobody's change")
		assert.Equal(t, "deny", repaired.Sandbox.SkillPolicies[waitingSkillKey], "the loaded configuration agrees with the stored file")
		assert.Equal(t, "allow", waitingChild(t, waitingChild(t, waitingReadJSON(t, configPath), "sandbox"), "tool_policies")["Skill"],
			"D13 row 10: the converted Skill tool is Allow; the per-skill value decides")
	})

	t.Run("config.json can be written: the conversion keeps the Deny, the cleanup adds nothing, a further start writes nothing", func(t *testing.T) {
		home, configPath, before := oldGlobalDenyHome(t)

		writes, disarm := watchFileWrites(t, "config.json", false)
		cfg, err := config.LoadConfig(configPath)
		require.NoError(t, err)
		require.Positive(t, writes.Load(), "instrument: the load converted and wrote config.json")
		afterLoad := writes.Load()
		healSkillPolicyMaps(cfg, home, configPath)
		assert.Equal(t, afterLoad, writes.Load(), "SC-008: once config.json is converted the boot cleanup has nothing to write")
		converted, err := os.ReadFile(configPath)
		require.NoError(t, err)
		require.NotEqual(t, string(before), string(converted), "instrument: the stored file is no longer the old file")
		stored, ok := storedGlobalSkillPolicy(t, configPath, waitingSkillKey)
		require.True(t, ok, "S-16 example 4: the converted file stores %s", waitingSkillKey)
		assert.Equal(t, "deny", stored, "S-16 example 4: an old global Skill deny gives every skill a global deny, never an Ask")
		assert.Equal(t, "deny", cfg.Sandbox.SkillPolicies[waitingSkillKey], "the loaded configuration agrees with the stored file")
		assert.Equal(t, "allow", waitingChild(t, waitingChild(t, waitingReadJSON(t, configPath), "sandbox"), "tool_policies")["Skill"],
			"D13 row 10: the converted Skill tool is Allow; the per-skill value decides")

		// A further start (SC-008, ST-27): nothing is left to convert or repair.
		disarm()
		again, _ := watchFileWrites(t, "config.json", false)
		reloaded, err := config.LoadConfig(configPath)
		require.NoError(t, err)
		healSkillPolicyMaps(reloaded, home, configPath)
		assert.Zero(t, again.Load(), "SC-008: a start on a converted config.json makes no conversion or repair write")
		final, err := os.ReadFile(configPath)
		require.NoError(t, err)
		assert.Equal(t, string(converted), string(final), "the converted file is unchanged by a further start")
	})
}

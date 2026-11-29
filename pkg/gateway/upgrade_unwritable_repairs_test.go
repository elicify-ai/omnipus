//go:build goolm && stdjson

package gateway

// Test 70, Dataset D13 row 10 for the OTHER load-time repairs, and the two writer
// sub-rows of test table row 70 (Skills & Tools #1963, spec rev 13b with the
// amendment 072f09d2a; C-19 "A file that cannot be written", the one-writer rule,
// and the last row of the refusal table, "any other writer through
// UpdateConfigFile").
//
// Why the first group exists. Row 10 (upgrade_unwritable_config_row_test.go)
// starts a data folder whose config.json is old and cannot be written. Several
// features repair config.json while it loads, and each repair is one
// read-convert-change-replace cycle of config.UpdateConfigFile. While the file
// holds an old value every such cycle converts the document and so tries to
// write; under row 10's fault every write fails. Row 10 reproduces BE-21-1 (the
// SearXNG scrub's second pass returns the write error, which aborts the load).
// Team-lead's instruction was: if the other load-time repairs fail the same way
// under the same fault, add a row for each, without fixing anything. Reading the
// loader (pkg/config/config.go::decodeConfigData, config_file_write.go::
// loadRepairRefused) says only the scrub hands the error back to the loader; the
// other four (CLI-token relocation, legacy agents.list strip, the
// max_tool_iterations env import, the web-search roles migration) log a Warn and
// go on. They cannot be reached under the fault today, because the scrub aborts
// the load before them, so every faulted row below is expected red at its first
// start for the reason of row 10, and every assertion after that start is
// UNVERIFIED until BE-21-1 is fixed: none of it has run against production. The
// rows exist so the fix is checked against all five repairs, not only the scrub.
//
// Each repair has two rows:
//   - "D13 row 10 control, no fault: <repair> lands in the one start": the same
//     folder, no fault. It proves the fixture carries the repair's trigger and that
//     the "result is stored" predicate can see the repair land. Without it a red
//     after the repair could be the predicate's own.
//   - "D13 row 10 with <repair> pending": row 10 with that repair's trigger added
//     to the old config.json. Oracle, the columns of D13 row 10:
//     <stored>       config.json byte-identical at each faulted start; the records new
//     <effective>    GET /security/permissions shows the converted view
//     <diagnostic>   an Error naming config.json at each start; every start completes
//     <repair>       remove the write fault
//     <after_repair> config.json holds no old value; clean end state; no Error
//     naming config.json.
//     One column is not C-19 text and is a characterization of the repair's own
//     documented result: after the repair, the repair's result is stored (the
//     "cli" user's hash in gateway.cli_token and no "cli" user; agents.list gone;
//     tools.web.roles_migrated_at set). Sources: pkg/config/
//     cli_token_migration_test.go, ADR-054 section 11 item 8, web-search-provider-
//     model-spec.md "Migration".
//
// Instrument limit (written here, not hidden): the env import of
// max_tool_iterations is boot-only, claimed once per process and per config path
// (config.claimMaxToolIterationsBootLoad), and a failed write is "retried on the
// next boot". A test cannot restart the process, so its result is asserted in the
// unfaulted control only; after the repair the faulted row says nothing about it.
// The marker that import writes (agents.defaults.max_tool_iterations_env_imported,
// tool-iteration-limit-spec.md D6) belongs to that feature, not to the skills
// upgrade; the founder rule "the one-time upgrade leaves no upgrade state" is
// about the skills conversion and is not asserted against that marker.
//
// The second group (D13 row 22, "any other writer through UpdateConfigFile") has
// no black-box entry point. The refusal table's last row says "none known that can
// touch these keys today" and reading the writers agrees: the command-line writers
// (pkg/app/internal/clitoken::upsertCLIToken, pkg/app/internal/onboard::
// mutateConfigFile) and the five load-time repairs change gateway.*, providers,
// agents.* and tools.web.*, never an old skill key. So row 70's two sub-rows
// (a command-line writer; a load-time repair of another feature that would remove
// the last old value) cannot be driven as a real writer. What can be checked is
// the refusal of the one entry every writer goes through, with a pure change that
// removes the last old value (the probe); the two sub-rows themselves stay as loud
// BLOCKED rows until the architect amends row 70 or names a writer.

import (
	"fmt"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// uwLegacyCLIHash is the token hash of the legacy "cli" user in
	// pkg/config/cli_token_migration_test.go.
	uwLegacyCLIHash = "$2a$10$legacyclihash"
	// uwEnvLimit is row 1 of the Dataset "Env import" of tool-iteration-limit-spec.md
	// (80, in range), with no import marker and a stored global.
	uwEnvLimit = 80
)

// uwRepair is one load-time repair of another feature, carried by the old
// config.json of the S-110 folder.
type uwRepair struct {
	name string
	// seed writes the S-110 folder with the repair's trigger (and sets the
	// process environment the repair reads).
	seed func(t *testing.T) *upgradefix.Home
	// problems lists what a stored config.json lacks for the repair's own result
	// to be stored; empty means the result is stored.
	problems func(doc map[string]any) []string
	// retryable is false when the repair cannot run again in this process after
	// the fault is removed (the env import, see the instrument limit above).
	retryable bool
}

// uwSeedRepairFixture writes the S-110 folder, edits its old config.json to carry
// a trigger and, when settled, completes the file with what a release that
// already ran the web-search roles migration left in it (uwSettleOtherWriters), so
// that exactly one repair of the row is pending.
func uwSeedRepairFixture(t *testing.T, settled bool, edit func(doc map[string]any)) *upgradefix.Home {
	t.Helper()
	h := upgradefix.SeedS110(t)
	if edit != nil {
		doc := h.JSON(t, upgradefix.ConfigRel)
		edit(doc)
		h.Write(t, upgradefix.ConfigRel, upgradefix.Marshal(t, doc))
	}
	if settled {
		uwSettleOtherWriters(t, h)
	}
	return h
}

func uwAddLegacyCLIUser(doc map[string]any) {
	upgradefix.Set(doc, []any{map[string]any{"username": "cli", "token_hash": uwLegacyCLIHash}}, "gateway", "users")
}

func uwAddLegacyAgentsList(doc map[string]any) {
	upgradefix.Set(doc, []any{map[string]any{"id": "mia"}}, "agents", "list")
}

func uwCLITokenProblems(doc map[string]any) []string {
	var out []string
	if hash := upgradefix.Path(doc, "gateway", "cli_token", "hash"); hash != uwLegacyCLIHash {
		out = append(out, fmt.Sprintf("gateway.cli_token.hash is %v, want the legacy hash", hash))
	}
	users, _ := upgradefix.Path(doc, "gateway", "users").([]any)
	for _, raw := range users {
		if user, _ := raw.(map[string]any); user["username"] == "cli" {
			out = append(out, `gateway.users still holds the "cli" entry`)
		}
	}
	return out
}

func uwAgentsListProblems(doc map[string]any) []string {
	if _, stored := upgradefix.Child(doc, "agents")["list"]; stored {
		return []string{"agents.list is still stored"}
	}
	return nil
}

func uwEnvImportProblems(doc map[string]any) []string {
	var out []string
	defaults := upgradefix.Child(upgradefix.Child(doc, "agents"), "defaults")
	if defaults["max_tool_iterations"] != float64(uwEnvLimit) {
		out = append(out, fmt.Sprintf("agents.defaults.max_tool_iterations is %v, want %d", defaults["max_tool_iterations"], uwEnvLimit))
	}
	if defaults["max_tool_iterations_env_imported"] != true {
		out = append(out, "agents.defaults.max_tool_iterations_env_imported is not true")
	}
	return out
}

func uwRolesProblems(doc map[string]any) []string {
	if stamp, _ := upgradefix.Path(doc, "tools", "web", "roles_migrated_at").(string); stamp == "" {
		return []string{"tools.web.roles_migrated_at is not stored"}
	}
	return nil
}

// uwRepairs lists the four other load-time repairs one by one (each with only its
// own repair pending) and all of them at once: the old config.json that still
// holds a legacy "cli" gateway user and a legacy agents.list while the roles
// migration is pending too.
func uwRepairs() []uwRepair {
	return []uwRepair{
		{
			name: "CLI-token relocation",
			seed: func(t *testing.T) *upgradefix.Home {
				return uwSeedRepairFixture(t, true, uwAddLegacyCLIUser)
			},
			problems: uwCLITokenProblems, retryable: true,
		},
		{
			name: "legacy agents.list strip",
			seed: func(t *testing.T) *upgradefix.Home {
				return uwSeedRepairFixture(t, true, uwAddLegacyAgentsList)
			},
			problems: uwAgentsListProblems, retryable: true,
		},
		{
			name: "max_tool_iterations env import",
			seed: func(t *testing.T) *upgradefix.Home {
				t.Setenv(config.MaxToolIterationsEnvVar, fmt.Sprint(uwEnvLimit))
				return uwSeedRepairFixture(t, true, nil)
			},
			problems: uwEnvImportProblems, retryable: false,
		},
		{
			name: "web-search roles migration",
			seed: func(t *testing.T) *upgradefix.Home {
				return uwSeedRepairFixture(t, false, nil)
			},
			problems: uwRolesProblems, retryable: true,
		},
		{
			name: "every load-time repair at once",
			seed: func(t *testing.T) *upgradefix.Home {
				return uwSeedRepairFixture(t, false, func(doc map[string]any) {
					uwAddLegacyCLIUser(doc)
					uwAddLegacyAgentsList(doc)
				})
			},
			problems: func(doc map[string]any) []string {
				var out []string
				out = append(out, uwCLITokenProblems(doc)...)
				out = append(out, uwAgentsListProblems(doc)...)
				return append(out, uwRolesProblems(doc)...)
			},
			retryable: true,
		},
	}
}

// uwRequirePending checks the instrument before the first start: the stored
// config.json is old, the repair's own result is NOT stored yet (so its trigger
// is carried and the predicate can tell), and returns the stored bytes.
func uwRequirePending(t *testing.T, h *upgradefix.Home, r uwRepair) string {
	t.Helper()
	doc := h.JSON(t, upgradefix.ConfigRel)
	require.NotEmpty(t, upgradefix.OldConfigValues(doc), "fixture: config.json is in the old shape")
	require.NotEmpty(t, r.problems(doc), "fixture (instrument): the %s result is not stored before the first start, so the trigger is carried", r.name)
	return string(h.Read(t, upgradefix.ConfigRel))
}

// uwRowRepairControl is the unfaulted control of one repair: one start, and
// config.json holds no old value and the repair's own result.
func uwRowRepairControl(r uwRepair) func(t *testing.T) {
	return func(t *testing.T) {
		why := "D13 row 10 control, no fault: " + r.name
		h := r.seed(t)
		uwRequirePending(t, h, r)

		st := uwBoot(t, h.Dir)
		defer st.stop()
		doc := h.JSON(t, upgradefix.ConfigRel)
		assert.Empty(t, upgradefix.OldConfigValues(doc), "%s: config.json holds no old value after the one start", why)
		assert.Empty(t, r.problems(doc), "%s: the repair's own result is stored after the one start", why)
		assert.Empty(t, uwCleanEndStateProblems(t, h.Dir), "%s: clean end state", why)
		uwRequireS110Globals(t, uwPermissions(t, st.api), why)
		assert.False(t, uwHasLine(st.diag(t).errs, "config.json"), "%s: no Error names config.json when nothing fails", why)
	}
}

// uwRequireFaultedStart is row 10's <stored>, <effective> and <diagnostic> at one
// faulted start.
func uwRequireFaultedStart(t *testing.T, h *upgradefix.Home, st *uwStart, before, why string) {
	t.Helper()
	assert.Equal(t, before, string(h.Read(t, upgradefix.ConfigRel)), "%s: D13 row 10 <stored>, config.json is byte-identical to before", why)
	for _, rel := range upgradefix.AgentRels {
		assert.False(t, uwHasSkillTool(h.JSON(t, rel)), "%s: D13 row 10 <stored>, %s is new", why, rel)
	}
	uwRequireS110Globals(t, uwPermissions(t, st.api), why+": <effective>, the converted view")
	uwRequireLine(t, "error", st.diag(t).errs, why+": D13 row 10 <diagnostic>, an Error naming config.json", "config.json")
}

// uwRowRepairFaulted is row 10 with one repair pending: two starts while every
// write of config.json fails, then the repair (the fault removed) and one start.
func uwRowRepairFaulted(r uwRepair) func(t *testing.T) {
	return func(t *testing.T) {
		why := "D13 row 10 with " + r.name + " pending"
		h := r.seed(t)
		before := uwRequirePending(t, h, r)

		attempts, disarm := watchFileWrites(t, "config.json", true)
		for start := 1; start <= 2; start++ {
			label := fmt.Sprintf("%s, faulted start %d", why, start)
			fired := attempts.Load()
			st := uwBoot(t, h.Dir) // BE-21-1: today the load aborts here
			require.Greater(t, attempts.Load(), fired, "instrument (%s): the write of config.json was attempted and the fault fired", label)
			uwRequireFaultedStart(t, h, st, before, label)
			st.stop()
		}

		disarm()
		st := uwBoot(t, h.Dir)
		defer st.stop()
		doc := h.JSON(t, upgradefix.ConfigRel)
		assert.Empty(t, upgradefix.OldConfigValues(doc), "%s <after_repair>: config.json holds no old value", why)
		if r.retryable {
			assert.Empty(t, r.problems(doc), "%s <after_repair>: the repair's own result is stored", why)
		}
		assert.Empty(t, uwCleanEndStateProblems(t, h.Dir), "%s <after_repair>: clean end state", why)
		uwRequireS110Globals(t, uwPermissions(t, st.api), why+" <after_repair>")
		assert.False(t, uwHasLine(st.diag(t).errs, "config.json"), "%s <after_repair>: the repaired start logs no Error naming config.json", why)
	}
}

// uwRowOtherWriterProbe is D13 row 22 for "any other writer through
// UpdateConfigFile" (the last row of the refusal table), driven at the one entry
// every writer goes through: a pure change that removes the last old value (the
// trust word) of a config.json whose skill list is incomplete (W1's folder is
// unavailable) is refused with the row's sentence, stores nothing and attempts no
// write; the same call after the repair is not refused and commits.
func uwRowOtherWriterProbe(t *testing.T) {
	const why = "D13 row 22 any other writer through UpdateConfigFile"
	fx := uwRefusalSeed(t, uwRefusalTrustConfig(t), uwOldTrust)
	path := fx.h.Path(upgradefix.ConfigRel)
	writes := uwRecordWrites(t)
	removeTrust := func(doc map[string]any) error {
		upgradefix.Delete(doc, "sandbox", "skill_trust")
		return nil
	}

	mark := writes.mark()
	res, err := config.UpdateConfigFile(path, removeTrust)
	var incomplete *config.SkillListIncompleteError
	if assert.ErrorAs(t, err, &incomplete, "%s: <diagnostic>, the refusal is the skill-list error; the call returned %v", why, err) {
		assert.Equal(t, "mount_unavailable", incomplete.Reason, "%s: <diagnostic>, the reason", why)
		assert.Equal(t, "w1", incomplete.WorkspaceID, "%s: <diagnostic>, the workspace", why)
		assert.Equal(t, "W1", incomplete.Place, "%s: <diagnostic>, the place the sentence names", why)
		assert.Equal(t, uwSentenceMount, incomplete.Error(), "%s: <diagnostic>, the sentence a command-line writer prints", why)
	}
	assert.False(t, res.Committed, "%s: nothing was committed", why)
	uwRequireByteIdentical(t, fx, why+": after the refused call")
	assert.Empty(t, writes.since(mark), "%s: W5-01, no atomic write was attempted before the refusal", why)

	fx.repair()
	mark = writes.mark()
	res, err = config.UpdateConfigFile(path, removeTrust)
	require.NoError(t, err, "%s: <after_repair>, the same call is not refused once the skills can be read", why)
	assert.True(t, res.Committed, "%s: <after_repair>, the same call commits", why)
	assert.NotEmpty(t, writes.since(mark), "%s: control, the write hook sees the write of the same call after the repair", why)
}

// uwRowCommandLineWriter is the first sub-row of test table row 70 for the
// writers table: a command-line writer that would remove the last old value
// prints the sentence on stderr, exits non-zero and leaves the file byte-identical.
func uwRowCommandLineWriter(t *testing.T) {
	t.Fatal("BLOCKED: test table row 70 asks for a command-line writer that would remove the last old value of a " +
		"deferred config.json (sentence on stderr, non-zero exit, file byte-identical), and no such writer exists: " +
		"the command-line writers (pkg/app/internal/clitoken::upsertCLIToken, pkg/app/internal/onboard::mutateConfigFile) " +
		"change gateway.cli_token, gateway.users, providers and agents.defaults.default_model, never an old skill key, " +
		"and the refusal table's last row says \"none known that can touch these keys today\". " +
		"Needs the architect (Q-OTHER-WRITER-ROWS): amend row 70 to the probe 'D13 row 22 any other writer through " +
		"UpdateConfigFile', or name the writer. Spec: docs/internal/specs/skills-tools-redesign-spec.md, C-19 refusal table " +
		"last row and test table row 70")
}

// uwRowLoadRepairOfAnotherFeature is the second sub-row: a load-time repair of
// another feature that would remove the last old value is skipped with one Error
// naming the file, and the load goes on with the converted view.
func uwRowLoadRepairOfAnotherFeature(t *testing.T) {
	t.Fatal("BLOCKED: test table row 70 asks for a load-time repair of another feature that would remove the last old " +
		"value of a deferred config.json (skipped, one Error naming the file, the load goes on with the converted view), " +
		"and no such repair exists: the five load-time repairs (SearXNG scrub, CLI-token relocation, legacy agents.list " +
		"strip, max_tool_iterations env import, web-search roles migration; pkg/config/config.go::decodeConfigData and " +
		"pkg/gateway/gateway_boot_credentials.go::bootCredentials) change gateway.*, agents.*, providers and tools.web.*, " +
		"never an old skill key, and the refusal table's last row says \"none known that can touch these keys today\". " +
		"Needs the architect (Q-OTHER-WRITER-ROWS): amend row 70 to the probe 'D13 row 22 any other writer through " +
		"UpdateConfigFile', or name the repair. Spec: docs/internal/specs/skills-tools-redesign-spec.md, C-19 refusal " +
		"table last row and test table row 70")
}

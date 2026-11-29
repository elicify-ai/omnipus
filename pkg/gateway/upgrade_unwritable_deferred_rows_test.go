//go:build goolm && stdjson

package gateway

// Test 70, rows 14, 15, 16, 19, 20 and 21 of Dataset D13 (Skills & Tools #1963,
// spec rev 13b plus 072f09d2a; C-19 "A file whose skill list is incomplete";
// NM-02, NM-04, R2-02, W-02).
//
// A file whose conversion needs a skill list that cannot be read is deferred as a
// whole: its stored bytes are untouched and every old key stays as the trigger;
// every reader uses the converted view with the projection of C-19 (the old
// Skill value becomes the value of every skill without its own value, and the
// Skill tool itself is Allow); the Error names the file and the cause at each
// start; when the cause is repaired the file converts and the end state is the
// row's. The rows differ in the cause and in the old global value:
//
//	14  W1's mount folder is unavailable            global Skill deny
//	15  W1's mount record cannot be read            global Skill deny
//	16  the skills folder cannot be listed          global Skill deny
//	19  rows 14, 15, 16 again                       global Skill allow (+ compressed)
//	20  row 19 with the cause of row 14, four starts (before, before, after, after)
//	21  row 14 plus explicit per-skill allow for plan in both files (W-02)
//
// The outcome of a real Skill call (test 70 asks for it per row) is slice B2.
// Every row here is one real start of a data folder written by hand
// (uwBoot), observed through the stored bytes, GET /security/permissions, the
// agent tab and the Error of that start. The assertions of one start are
// assert, not require, so one run lists every difference of that start.

import (
	"fmt"
	"testing"

	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// uwScenario is one deferred row: the starting files, the cause and the spec's
// columns for it.
type uwScenario struct {
	row    string // "D13 row 14", the label of every message
	config string // config.json literal ("" = the S-110 old config, global Skill deny)
	mia    string // Mia's record literal ("" = the S-110 old record)
	cause  uwCause

	globals         map[string]string // GET while deferred: plan and deep-research (nil: only observed)
	miaPlan         uwTabWant         // the tab's plan entry of Mia while deferred
	jimDeepResearch uwTabWant         // the tab's deep-research entry of Jim while deferred

	miaStoredConverted map[string]string // Mia's stored overrides when her record converts at step A (cause without W1)
	after              map[string]string // GET after the repair: plan, deep-research, project:w1/notes
	afterMia           map[string]string // Mia's stored overrides after the repair

	turns []uwTurnWant // the outcome of a real Skill call while the list is incomplete (slice B2)
}

// uwBefore is what a deferred start must leave byte-identical.
type uwBefore struct{ config, mia string }

// uwSeedDeferred writes the S-110 folder with the scenario's variants and checks
// the fixture is in the old shape.
func uwSeedDeferred(t *testing.T, sc uwScenario) (*upgradefix.Home, uwBefore) {
	t.Helper()
	h := upgradefix.SeedS110(t)
	if sc.config != "" {
		h.Write(t, upgradefix.ConfigRel, sc.config)
	}
	if sc.mia != "" {
		h.Write(t, upgradefix.MiaRel, sc.mia)
	}
	uwSettleOtherWriters(t, h)
	require.NotEmpty(t, upgradefix.OldConfigValues(h.JSON(t, upgradefix.ConfigRel)), "fixture: config.json is in the old shape")
	require.Equal(t, []string{"tools.builtin.policies.Skill"}, upgradefix.OldRecordValues(h.JSON(t, upgradefix.MiaRel)), "fixture: Mia's record is in the old shape")
	return h, uwBefore{config: string(h.Read(t, upgradefix.ConfigRel)), mia: string(h.Read(t, upgradefix.MiaRel))}
}

// uwSettleOtherWriters completes the old config.json with what a release that
// already ran the one-time ADR-096 D11 web-search roles migration left in it
// (tools.web with its roles_migrated_at marker). The dataset's minimal old config
// has no such block, so that migration, an ordinary save of its own change that
// C-19 allows on a deferred file, would rewrite config.json at the first start and
// the row's "byte-identical" could never hold for a reason that has nothing to do
// with the skill conversion (Q-OTHER-WRITER). This is a fixture completion, never
// an assertion change: the rows still compare the stored bytes byte for byte, so
// any writer that still fires shows as a failed row with its diff.
func uwSettleOtherWriters(t *testing.T, h *upgradefix.Home) {
	t.Helper()
	doc := upgradefix.ParseObject(t, "deferred fixture config.json", h.Read(t, upgradefix.ConfigRel))
	upgradefix.Set(doc, "duckduckgo", "tools", "web", "default_provider")
	upgradefix.Set(doc, "none", "tools", "web", "fallback_provider")
	upgradefix.Set(doc, "2026-01-01T00:00:00Z", "tools", "web", "roles_migrated_at")
	// Slice B2: an Ask is settled without a card where Auto-approve is active (C-12
	// table, ordinary permission check, R2-Q2 A), and a config with no
	// sandbox.auto_approve loads as true. The row Outcome sentences name Ask as the
	// decision a person meets, so Auto-approve is pinned off to make it observable
	// as a card (Q-AUTO-ASK for the architect: the dataset leaves it unspecified).
	// No conversion touches this key.
	upgradefix.Set(doc, false, "sandbox", "auto_approve")
	h.Write(t, upgradefix.ConfigRel, upgradefix.Marshal(t, doc))
}

// uwScenarioDenyMaster is rows 14, 15 and 16: the S-110 old global Skill deny.
func uwScenarioDenyMaster(row string, cause uwCause) uwScenario {
	sc := uwScenario{
		row: row, cause: cause,
		after:    map[string]string{"plan": "deny", "deep-research": "deny", nsProjectKey: "deny"},
		afterMia: map[string]string{"plan": "ask", nsProjectKey: "ask"},
		// Rows 14-16 <effective>: every skill without its own value Deny (the old
		// global value), Mia Ask on top: the strictest layer decides.
		turns: []uwTurnWant{{"mia", "plan", uwWantRefused}, {"jim", "deep-research", uwWantRefused}},
	}
	if cause.installedListed {
		sc.globals = map[string]string{"plan": "deny", "deep-research": "deny"}
		sc.miaPlan = uwTabWant{global: "deny", configured: "ask", effective: "deny"}
		sc.jimDeepResearch = uwTabWant{global: "deny"}
	}
	if !cause.miaDeferred {
		sc.miaStoredConverted = map[string]string{"plan": "ask", nsProjectKey: "ask"}
	}
	return sc
}

// uwScenarioAllowMaster is row 19 (and row 20): the old global Skill value is
// allow, tools.manifest.compressed is still there, no per-skill keys; Mia keeps
// her own Skill: ask.
func uwScenarioAllowMaster(t *testing.T, row string, cause uwCause) uwScenario {
	t.Helper()
	doc := upgradefix.ParseObject(t, "old config", []byte(upgradefix.OldConfig))
	upgradefix.Set(doc, "allow", "sandbox", "tool_policies", "Skill")
	sc := uwScenario{
		row: row, cause: cause, config: upgradefix.Marshal(t, doc),
		after:    map[string]string{"plan": "allow", "deep-research": "allow", nsProjectKey: "allow"},
		afterMia: map[string]string{"plan": "ask", nsProjectKey: "ask"},
		// Row 19 <effective> Outcome: Mia's plan and notes Ask; every other agent
		// and skill Allow.
		turns: []uwTurnWant{{"mia", "plan", uwWantAsk}, {"jim", "deep-research", uwWantAllowed}},
	}
	if cause.installedListed {
		sc.globals = map[string]string{"plan": "allow", "deep-research": "allow"}
		sc.miaPlan = uwTabWant{global: "allow", configured: "ask", effective: "ask"}
		sc.jimDeepResearch = uwTabWant{global: "allow"}
	}
	if !cause.miaDeferred {
		sc.miaStoredConverted = map[string]string{"plan": "ask", nsProjectKey: "ask"}
	}
	return sc
}

// uwScenarioKeptBesideExplicit is row 21: row 14 plus an explicit allow for
// plan in the old config.json (sandbox.skill_policies.plan) and in Mia's old
// record (tools.skills.policies.plan). The kept Deny fills only the skills
// without a value of their own.
func uwScenarioKeptBesideExplicit(t *testing.T) uwScenario {
	t.Helper()
	cfg := upgradefix.ParseObject(t, "old config", []byte(upgradefix.OldConfig))
	upgradefix.Set(cfg, "allow", "sandbox", "skill_policies", "plan")
	mia := upgradefix.ParseObject(t, "old Mia", []byte(upgradefix.OldMia))
	upgradefix.Set(mia, "allow", "tools", "skills", "policies", "plan")
	return uwScenario{
		row: "D13 row 21", cause: uwCauseMountFolder,
		config: upgradefix.Marshal(t, cfg), mia: upgradefix.Marshal(t, mia),
		globals:         map[string]string{"plan": "allow", "deep-research": "deny"},
		miaPlan:         uwTabWant{global: "allow", configured: "allow"},
		jimDeepResearch: uwTabWant{global: "deny"},
		after:           map[string]string{"plan": "allow", "deep-research": "deny", nsProjectKey: "deny"},
		afterMia:        map[string]string{"plan": "allow", nsProjectKey: "ask"},
		// Row 21 Outcome: plan runs for Mia (Allow on both layers; the kept Deny
		// does not remove the Skill tool); deep-research Deny.
		turns: []uwTurnWant{{"mia", "plan", uwWantAllowed}, {"jim", "deep-research", uwWantRefused}},
	}
}

// uwRunDeferredRow is the sequence of rows 14, 15, 16, 19 and 21: two starts
// while the list is incomplete, the repair, one start after it.
func uwRunDeferredRow(t *testing.T, sc uwScenario) {
	h, before := uwSeedDeferred(t, sc)
	repair := sc.cause.apply(t, h)
	for start := 1; start <= 2; start++ {
		why := fmt.Sprintf("%s (%s), start %d before the repair", sc.row, sc.cause.name, start)
		st := uwBootTurns(t, h.Dir)
		uwCheckDeferredStart(t, h, st, sc, before, why)
		st.stop()
	}
	repair()
	uwCheckAfterRepair(t, h, sc)
}

// uwCheckDeferredStart asserts the columns of a row at one start while its list
// is incomplete.
func uwCheckDeferredStart(t *testing.T, h *upgradefix.Home, st *uwStart, sc uwScenario, before uwBefore, why string) {
	t.Helper()
	assert.Equal(t, before.config, string(h.Read(t, upgradefix.ConfigRel)),
		"%s: %s <stored>, config.json is byte-identical to before (every old key stays: the deferred conversion)", why, sc.row)
	uwRequireRecordsNew(t, h, why+": "+sc.row+" <stored>, Jim's and Ray's records are new", upgradefix.JimRel, upgradefix.RayRel)
	if sc.cause.miaDeferred {
		assert.Equal(t, before.mia, string(h.Read(t, upgradefix.MiaRel)),
			"%s: %s <stored>, Mia's record is byte-identical to before (her Skill value needs W1)", why, sc.row)
	} else {
		mia := h.JSON(t, upgradefix.MiaRel)
		assert.False(t, uwHasSkillTool(mia), "%s: %s <stored>, Mia's record is new (it needs only her mounts)", why, sc.row)
		assert.Equal(t, sc.miaStoredConverted, uwStoredOverrides(mia), "%s: %s <stored>, Mia's plan and notes overrides are Ask", why, sc.row)
	}
	uwCheckDeferredReaders(t, st, sc, why)
	diag := st.diag(t)
	uwRequireLine(t, "error", diag.errs, why+": "+sc.row+" <diagnostic>, an Error naming config.json and the cause",
		append([]string{"config.json"}, sc.cause.errWords...)...)
	if sc.cause.miaDeferred {
		uwRequireLine(t, "error", diag.errs, why+": "+sc.row+" <diagnostic>, an Error naming Mia's record and the cause", "mia.json", "w1")
	}
	uwCheckTurns(t, st, sc.turns, why+": "+sc.row)
}

// uwCheckDeferredReaders is <effective> through the two screens a person reads:
// the settings page (GET /security/permissions) and the agent tab. While the
// installed skills cannot be listed they are only observed.
func uwCheckDeferredReaders(t *testing.T, st *uwStart, sc uwScenario, why string) {
	t.Helper()
	if !sc.cause.installedListed {
		uwProbe(t, st, why)
		return
	}
	if perms, ok := uwSettings(t, st.api, why); ok {
		assert.Equal(t, sc.globals, uwSkillGlobals(perms, "plan", "deep-research"),
			"%s: %s <effective>, the global value of every skill without its own value", why, sc.row)
		// W-02 takes the old Skill value out of the tool-policy maps (the Skill
		// tool itself is fixed Allow at run time; its outcome is slice B2), so GET
		// shows no old deny or ask as the tool's policy.
		assert.NotContains(t, []string{"deny", "ask"}, string(perms.Policies["Skill"]),
			"%s: %s <effective>, the old Skill value is out of the tool-policy maps (W-02), so the Skill tool is not denied or asked", why, sc.row)
		assert.Equal(t, "ask", string(perms.SkillTrust), "%s: %s <effective>, trust is the converted warn_unverified, Ask", why, sc.row)
	}
	if tab, ok := uwTab(t, st.api, "mia", why); ok {
		uwRequireTabEntry(t, tab, "plan", sc.miaPlan, why+": "+sc.row+", Mia")
	}
	if tab, ok := uwTab(t, st.api, "jim", why); ok {
		uwRequireTabEntry(t, tab, "deep-research", sc.jimDeepResearch, why+": "+sc.row+", Jim")
	}
}

// uwCheckAfterRepair starts the folder once after the repair and asserts
// <after_repair>: every file new, the row's global values and overrides, the
// clean end state, and no Error naming config.json any more.
func uwCheckAfterRepair(t *testing.T, h *upgradefix.Home, sc uwScenario) {
	t.Helper()
	why := sc.row + " (" + sc.cause.name + "), after the repair"
	st := uwBoot(t, h.Dir)
	defer st.stop()
	assert.Empty(t, upgradefix.OldConfigValues(h.JSON(t, upgradefix.ConfigRel)), "%s: <after_repair>, config.json is new", why)
	uwRequireRecordsNew(t, h, why+": <after_repair>", upgradefix.MiaRel, upgradefix.JimRel, upgradefix.RayRel)
	assert.Equal(t, sc.afterMia, uwStoredOverrides(h.JSON(t, upgradefix.MiaRel)), "%s: <after_repair>, Mia's overrides", why)
	for _, rel := range []string{upgradefix.JimRel, upgradefix.RayRel} {
		assert.Empty(t, uwStoredOverrides(h.JSON(t, rel)), "%s: <after_repair>, %s holds no override", why, rel)
	}
	if perms, ok := uwSettings(t, st.api, why); ok {
		uwRequireGlobals(t, perms, sc.after, why+": <after_repair>")
	}
	assert.Empty(t, uwCleanEndStateProblems(t, h.Dir), "%s: <after_repair>, clean end state", why)
	assert.False(t, uwHasLine(st.diag(t).errs, "config.json"),
		"control: the repaired start logs no Error naming config.json, so a reader can tell a deferred start from a repaired one")
}

// uwRowRestartBeforeAndAfterRecovery is D13 row 20: row 19 with the cause of
// row 14, started twice before the folder returns and twice after. Starts 2 and
// 4 make no conversion write (the recorder counts every atomic write; start 1
// must show the conversion writes of Jim's record, so a recorder that saw
// nothing cannot pass start 2).
func uwRowRestartBeforeAndAfterRecovery(t *testing.T) {
	sc := uwScenarioAllowMaster(t, "D13 row 20", uwCauseMountFolder)
	h, before := uwSeedDeferred(t, sc)
	writes := uwRecordWrites(t)
	repair := sc.cause.apply(t, h)
	for start := 1; start <= 2; start++ {
		why := fmt.Sprintf("%s (%s), start %d before the folder returns", sc.row, sc.cause.name, start)
		mark := writes.mark()
		st := uwBootTurns(t, h.Dir)
		uwCheckDeferredStart(t, h, st, sc, before, why)
		st.stop()
		made := uwConversionWrites(writes.since(mark))
		if start == 1 {
			assert.Contains(t, made, "agents/jim.json",
				"instrument: the recorder saw the conversion write of Jim's record at start 1, so an empty list at start 2 means no write; it saw %v", made)
			continue
		}
		assert.Empty(t, made, "%s: <stored>, start 2 makes no conversion write", why)
	}
	repair()
	uwCheckAfterRepair(t, h, sc)
	mark := writes.mark()
	st := uwBootTurns(t, h.Dir)
	// Start 4 "as row 19's result": Mia's plan Ask, everyone else Allow.
	uwCheckTurns(t, st, sc.turns, sc.row+" (after the repair, start 4)")
	st.stop()
	assert.Empty(t, uwConversionWrites(writes.since(mark)), "%s: <after_repair>, start 4 makes no conversion write", sc.row)
}

//go:build goolm && stdjson

package gateway

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

// Test 72, group G2: the pairing writer against a turn-start heal, and a
// system-agent save while the file is deferred (items (g) and (h) of the row).
// Spec: the lock order (line 437), "Rejection and publication" (line 435), the
// deferred-file rule (line 450), FR-080 and review round 3, finding R3-03.
//
// The two items, word for word:
//   - (g) "the real pairing writer (orderedConfigJSONLocked through
//     updateConfigJSONLocked) against a turn-start heal (storeNewProjectSkillKeys
//     inside MutateConfig), run concurrently many times with a deadlock detector:
//     both finish, both changes kept (R3-03)"
//   - (h) "a system-agent save during a deferred file: the published live config
//     keeps the converted view (old Skill fallback, fixed Skill tool), and a real
//     turn reads it back (R3-03, revision 4)"
//
// What R3-03 says the inversion is, and what it asks for:
//   - the two lines of the finding's diagram: "REST writer: configMu ->
//     config-file lock -> prepareConfigJSONLocked -> GetConfig -> waits for
//     AgentLoop.mu" and "Turn heal: AgentLoop.mu -> UpdateConfigFile -> waits for
//     config-file lock"
//   - "Test the real pairing writer against a turn-start heal. Parking a plain
//     reload before rename, as 72(e) currently specifies, does not exercise this
//     inversion."
//
// What the spec says about the order, word for word:
//   - "restAPI.configMu (REST and the system agent's LockConfigWrites), then the
//     agent-loop lock (AgentLoop.mu), then the config.json lock."
//   - "The config.json lock is a leaf: while it is held, nothing takes configMu,
//     the agent-loop lock, an entity lock or the config.json lock again, and a
//     change callback never loads, reloads or saves the config and never calls an
//     agent-loop accessor."
//   - "The pairing writer is split (pkg/gateway/pairing_config_write.go): the part
//     of prepareConfigJSONLocked that reads the agent loop (a.agentLoop.GetConfig()
//     for CopyChannelOrderFrom) runs first, under configMu and before the
//     config.json lock, and hands a copied channel order to the change callback;"
//
// What the spec says about the live config after a save, and about a deferred file:
//   - "Live state therefore equals the stored file even when the file already held
//     newer unrelated values."
//   - "Ordinary saves still apply their own change to the stored document and
//     nothing more (ConfigWrite.Deferred)"
//   - the heal's side of it (FR-080): "GET /skills and agent turns MUST create
//     missing project-skill keys at first sight and remove them with their
//     workspace or folder (C-19)." The starting values of a new project skill:
//     "Their starting permission is Ask, like every newly added skill (ST-Q3 B)"
//     and "Their starting level is Name and short description."
//
// The rows, in file order (the free-running stress is last, so a real deadlock
// cannot hide the rows before it):
//  1. instrument: a real turn of Mia in W1 stores the key of a project skill that is
//     new (permission ask, level name_and_description), so the heal the later rows
//     race against is the one that runs at a turn start.
//  2. instrument: the real heal holds the agent loop's lock while it waits for the
//     config.json lock (R3-03's second half): another writer is parked inside the
//     config.json writer lock, the turn is seen waiting on it with the heal on its
//     stack, and a reader of the agent loop is seen waiting behind the heal.
//  3. instrument: a changed live skill value changes the outcome of a real Skill
//     call, so the read-back of row 5 is able to see a difference.
//  4. (g2) the pairing writer reads the agent loop before it takes the config.json
//     lock. This row is MY ADDITION beyond the literal row (g), labelled so: the
//     window of the real inversion is a few instructions wide and R3-03 itself says
//     a parked write does not reach it. A holder of the loop's lock stands in for the
//     heal (row 2 shows the real heal is one); a PATCH through the real handler is
//     seen waiting for the loop in the head of the writer with nothing stored, and a
//     direct writer takes the config.json lock and finishes while it waits. Under the
//     inverted order the PATCH would hold the config.json lock while it waits, and
//     the direct writer could not finish. After the release both changes are kept.
//  5. (h) a save during a deferred file, as described in the Row 5 paragraphs below.
//  6. (g) the real pairing writer and a real turn-start heal, started together 24
//     times with changing offsets, each round with a bounded wait that prints every
//     goroutine on a deadlock: both finish, both changes are kept.
//
// How the rows read, and what each cannot do:
//   - The pairing writer is the real one only when a channel manager is attached to
//     the agent loop: the writer's store of pairing orders comes from it. Rows 4 and
//     6 attach channels.NewManagerForTesting (the one constructor the channels
//     package keeps for tests); the plain start of the other rows has none, and the
//     PATCH then takes the writer's other path. With the manager the PATCH's change
//     function runs twice (a preview and the write, the defect of group Q); the
//     change of these rows (a skill permission value) is the same when run twice.
//   - Row 6 is a statistical race, not a proof. Against the code as it is, the
//     split order cannot deadlock, so a pass means 24 rounds without a deadlock and
//     without a lost value; it does not show the window was hit in every round. Row 4
//     is the deterministic guard that the loop read comes first. A deadlock shows as
//     the goroutine dump of a failed bounded wait and then, because the start's
//     cleanup needs the loop lock the stuck goroutine holds, as the package timeout.
//   - Row 4's holder is a MutateConfig callback that waits; it is not the heal. Row 2
//     is what shows the real heal holds the same lock while it waits for the file.
//     Neither row can show a deadlock between the real heal and the PATCH in one
//     run; row 6 is the row that tries.
//   - Row 5. The deferred start is row (f)'s file (the S-110 old config: global Skill
//     deny, the old trust word, plus a stored web result count of 7) with D13 row
//     14's cause (W1's folder is unavailable), so the file keeps its old values. The
//     file is written once, before the first start. The save is a real set_config of
//     a key unrelated to the skills, called through the gateway's own system-tool
//     wiring. The oracles are the spec's: the stored file differs from before by that
//     one leaf (the diff skips nothing, the stored version included) and keeps every
//     old value (line 450); the save writes no agent record (each file is its own
//     cycle, line 412), so Mia's record is as it was right before the save; the live
//     config holds the saved value (line 435) and has no old Skill value left in the
//     tool-policy map ("the Skill tool itself is fixed Allow at run time", line
//     450); the converted view the spec names (config.ReadConfigView) shows the same
//     take-out, which the row checks first so a wrong premise cannot hide behind a
//     wrong install. What a deferred start shows about the skills without a value of
//     their own (the old Skill value as their global permission, the spec's "old
//     Skill fallback") is test 70's (D13 rows 14 and 15, red today: the page answers
//     Ask and the calls load the skill where the spec says Deny) and is NOT asserted
//     here in absolute terms. Two reads of it are RELATIVE, taken before the save and
//     after it: the settings page (the global value of three skills, the Skill
//     tool's own policy, the trust word) and the outcome of the two real Skill calls
//     of row 14. The relative reads can see a wrong install that changes the
//     decision data; they cannot see a defect the start already has. Row 3 shows
//     the outcome of a call follows the live global value of a skill on a converted
//     start; it cannot show that for a deferred start, where the outcome is the very
//     thing test 70 has red.
//   - Row 5 and Mia's record. The deferred START already rewrites Mia's record in
//     the gateway as it is (the roster completion persists every core agent's seeded
//     view through the typed store, so the stored Skill value of a deferred record is
//     gone from disk); that is D13 row 14's stored column, owned by test 70 and red
//     there today (class: product defect, an Ask lost on disk). Row 5 therefore
//     does not hold the record to the seeded bytes, which would report test 70's red a
//     second time under this row's name and hide whether the save itself touches a
//     record. It takes the record's bytes right before the save and asserts the save
//     leaves them as they are; the stages (after the start, after the wiring, after
//     the real turns) are logged as observations, never asserted.
//   - Row 5's turns are not bound to a workspace, so the heal does not run in them:
//     the spec's "the self-heal writes nothing to it" (line 450) for a deferred file
//     is not driven here.
//   - The heal turns of rows 1, 2, 4 and 6 are run with ProcessScheduled on a start
//     that has no lifecycle store, which needs no boot epoch; the turns of row 5
//     (Skill calls through the loop's direct entry) run on a start with the lifecycle
//     store and are not workspace-bound. ProcessDirectWithChannelAs drops the session
//     id, so it cannot make a workspace-bound turn.
//   - The spec says AgentLoop.SwapWrittenConfig installs the stored view; the code
//     installs through a second MutateConfig (its own doc comment says so). Row 5
//     asserts the outcome, not the mechanism.
//
// Mutations for CHECK (listed, not run by the author):
//  1. the turn-start heal does not store the key of a new project skill: rows 1, 2
//     and 6 red (the key is not stored);
//  2. the pairing writer reads the agent loop inside the change callback, that is
//     after it took the config.json lock (the relocation R3-03 warns about): row 4
//     red (the direct writer cannot finish while the PATCH waits), and row 6 red or
//     deadlocked;
//  3. the pairing writer writes the file before it reads the agent loop: row 4 red
//     (the stored bytes changed while the PATCH waited for the loop);
//  4. the heal stores the permission but not the level, or the reverse: rows 1 and 6
//     red;
//  5. the install after a committed system-agent save decodes the stored file without
//     the deferred projection (the old Skill value stays in the live tool-policy map):
//     row 5 red (the tool-policy map, and the page or the real calls where they follow
//     it);
//  6. the install after a committed save keeps the caller's clone (the stale live
//     values and not the saved value): row 5 red (the saved value is missing);
//  7. a system-agent save of a config key also persists the agent records (the roster
//     completion runs again after the save, or the save re-writes the typed record):
//     row 5 red (Mia's record differs from the bytes right before the save).
//
// Expected GREEN on arrival (the split writer and the converted-view install
// exist): a conformance guard, not a RED test. Its proof of failability is the
// three instrument rows, the premises each row checks before it acts, and the
// mutation list above.

const (
	dwgWorkspace = "w1"
	dwgMia       = "mia"
	// dwgKeyPrefix makes the key of a project skill of W1: project:<W>/<slug>.
	dwgKeyPrefix = "project:w1/"
	// dwgRounds is the number of races of the stress row.
	dwgRounds = 24

	// The stack frames the barriers look for.
	dwgHealFrame    = "storeNewProjectSkillKeys"
	dwgHeadFrame    = "(*AgentLoop).GetConfig"
	dwgOrderedFrame = "updateConfigJSONLocked"
)

func dwgHealGroup(t *testing.T) {
	t.Run("instrument_a_turn_on_a_workspace_stores_the_key_of_a_new_project_skill", dwgInstrumentHealTurn)
	t.Run("instrument_the_real_heal_holds_the_loop_lock_while_it_waits_for_the_config_json_lock", dwgInstrumentHealHoldsLoop)
	t.Run("instrument_a_changed_live_skill_value_changes_a_real_turn", dwgInstrumentTurnReadsLiveValue)
	t.Run("g2_the_pairing_writer_reads_the_loop_before_it_takes_the_config_json_lock", dwgRowLoopReadFirst)
	t.Run("h_a_system_agent_save_during_a_deferred_file_keeps_the_converted_view", dwgRowSaveDuringDeferred)
	t.Run("g_the_real_pairing_writer_against_a_turn_start_heal_many_times", dwgRowPairingWriterVersusHeal)
}

// ---------------------------------------------------------------------------
// Fixtures.

// dwgStart is a settled start of a data folder that holds user content only
// (installed skills alpha and beta, workspace W1 with its folder mounted and the
// project skill notes, Mia in W1's core team) and the current-shape config of
// group F1 without its MCP server: an enabled server would make the first turn try
// to connect it.
func dwgStart(t *testing.T) (*upgradefix.Home, *dwsFixture) {
	t.Helper()
	h := nsSeedUserContent(t)
	doc := upgradefix.ParseObject(t, "current-shape config without the MCP block", []byte(dwsConfig()))
	upgradefix.Delete(doc, "tools", "mcp")
	h.Write(t, upgradefix.ConfigRel, upgradefix.Marshal(t, doc))
	fx := dwsStart(t, h, true)
	require.NotNil(t, fx.st.rc.agentLoop, "fixture: the start has an agent loop")
	_, ok := fx.st.rc.agentLoop.GetRegistry().GetAgent(dwgMia)
	require.True(t, ok, "fixture: Mia is registered at the first start, so a turn of hers can run in W1 (she is W1's core team)")
	return h, fx
}

// dwgTurn runs one real turn of the agent bound to workspace W1; the heal runs
// at its start. It never calls require, so rows can run it in a goroutine.
func dwgTurn(al *agent.AgentLoop, agentID string) error {
	store := al.GetSessionStore()
	meta, err := store.NewScheduledSession(agentID)
	if err != nil {
		return fmt.Errorf("a scheduled session of %s: %w", agentID, err)
	}
	w1 := dwgWorkspace
	if err := store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &w1}); err != nil {
		return fmt.Errorf("bind the session to W1: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := al.ProcessScheduled(ctx, agentID, meta.ID, "hello", "scheduled", meta.ID); err != nil {
		return fmt.Errorf("the turn of %s in W1: %w", agentID, err)
	}
	return nil
}

// dwgStored reads one stored value of a map under sandbox in config.json.
func dwgStored(t *testing.T, cfgPath, section, key string) (any, bool) {
	t.Helper()
	return dwAt(dwReadDoc(t, cfgPath), "sandbox", section, key)
}

// dwgLoopHold holds the agent loop's lock: a MutateConfig whose callback waits
// until it is released.
type dwgLoopHold struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	run     *dwRun
}

func dwgHoldLoop(t *testing.T, al *agent.AgentLoop) *dwgLoopHold {
	t.Helper()
	hold := &dwgLoopHold{entered: make(chan struct{}), release: make(chan struct{})}
	hold.run = dwGo(func() error {
		return al.MutateConfig(func(*config.Config) error {
			close(hold.entered)
			<-hold.release
			return nil
		})
	})
	t.Cleanup(func() {
		hold.Release()
		select {
		case <-hold.run.done:
		case <-time.After(dwBarrierWait):
		}
	})
	select {
	case <-hold.entered:
	case <-hold.run.done:
		t.Fatalf("fixture: the holder's MutateConfig returned (error %v) without entering its callback", hold.run.err)
	case <-time.After(dwBarrierWait):
		t.Fatalf("fixture: the holder never entered MutateConfig's callback within %v.\n%s", dwBarrierWait, dwDump())
	}
	return hold
}

// Release lets the holder's callback return.
func (h *dwgLoopHold) Release() { h.once.Do(func() { close(h.release) }) }

// dwgStartPatch runs one PATCH of /security/permissions through the real handler
// in its own goroutine (nsPatch has no require, which a goroutine must not call).
func dwgStartPatch(api *restAPI, body string) *dwPatch {
	p := &dwPatch{}
	p.run = dwGo(func() error {
		p.rec = nsPatch(api, body)
		return nil
	})
	return p
}

// ---------------------------------------------------------------------------
// Instrument rows.

// Instrument 1: the heal the later rows race against is the one a real turn runs.
func dwgInstrumentHealTurn(t *testing.T) {
	h, fx := dwgStart(t)
	const slug = "gamma"
	key := dwgKeyPrefix + slug
	h.AddProjectSkill(t, slug)
	before := dwReadDoc(t, fx.cfgPath)
	_, stored := dwAt(before, "sandbox", "skill_policies", key)
	require.False(t, stored, "instrument: before a turn reads W1's shelf the new project skill has no stored permission")

	require.NoError(t, dwgTurn(fx.st.rc.agentLoop, dwgMia), "instrument: a real turn of Mia in W1 ends without an error")

	after := dwReadDoc(t, fx.cfgPath)
	policy, ok := dwAt(after, "sandbox", "skill_policies", key)
	assert.True(t, ok, "FR-080: the turn stores the permission of the new project skill %s", key)
	assert.Equal(t, "ask", policy, "line 397: the starting permission of a new project skill is Ask")
	level, ok := dwAt(after, "sandbox", "skill_visibility", key)
	assert.True(t, ok, "FR-080: the turn stores the level of the new project skill %s", key)
	assert.Equal(t, "name_and_description", level, "line 397: the starting level of a new project skill is Name and short description")
	assert.Empty(t, dwLostLeaves(before, after), "the heal keeps every value that was stored")
	assert.Equal(t, "ask", fx.st.rc.agentLoop.GetConfig().Sandbox.SkillPolicies[key], "the running config holds the key too")
}

// Instrument 2: R3-03's second half. The turn-start heal runs inside the agent
// loop's lock and waits for the config.json lock, so anything that reads the loop
// meanwhile waits behind it.
func dwgInstrumentHealHoldsLoop(t *testing.T) {
	h, fx := dwgStart(t)
	al := fx.st.rc.agentLoop
	const slug = "gamma"
	key := dwgKeyPrefix + slug
	h.AddProjectSkill(t, slug)

	pk := dwParkFirstWrite(t, fx.cfgPath)
	holder := pk.Track(dwGo(dwsDirect(fx.cfgPath, dwsSetPath(float64(9), "tools", "web", "brave", "max_results"))))
	dwWaitWriteParked(t, pk, holder, "the other writer")

	turn := pk.Track(dwGo(func() error { return dwgTurn(al, dwgMia) }))
	dwWaitLockWaiter(t, "the turn-start heal", turn, func() string { return fmt.Sprintf("error %v", turn.err) },
		dwConfigFrame, dwgHealFrame)

	require.Zero(t, dwLockWaiters(dwgHeadFrame), "instrument: nothing waits on the agent loop's lock before the reader starts")
	reader := pk.Track(dwGo(func() error { _ = al.GetConfig(); return nil }))
	dwWaitLockWaiter(t, "a reader of the agent loop", reader, nil, dwgHeadFrame)
	assert.False(t, reader.finished(), "a reader of the agent loop waits while the heal waits for the config.json lock")

	pk.Release()
	holder.wait(t, "the other writer")
	turn.wait(t, "the turn-start heal")
	reader.wait(t, "the reader of the agent loop")
	require.NoError(t, holder.err, "the other writer saved")
	require.NoError(t, turn.err, "the turn ended")

	doc := dwReadDoc(t, fx.cfgPath)
	brave, _ := dwAt(doc, "tools", "web", "brave", "max_results")
	assert.Equal(t, float64(9), brave, "the other writer's value is kept")
	policy, ok := dwAt(doc, "sandbox", "skill_policies", key)
	assert.True(t, ok, "the heal's key is stored after the other writer finished")
	assert.Equal(t, "ask", policy, "the heal's value")
}

// Instrument 3: the outcome of a real Skill call follows the live value of the
// skill, so a read-back through a real call is able to see a difference. On D13
// row 14's files with no cause (the Deny control of slice B2: every list is
// complete, the first start converts everything) every skill without a value of its
// own is Deny and Mia holds her own Ask for plan, so her plan call is refused (the
// strictest layer decides). With the live global value of plan changed to allow the
// strictest layer is her own Ask, and the same call raises a card (Auto-approve is
// pinned off by the fixture, so an Ask is a card a person meets).
func dwgInstrumentTurnReadsLiveValue(t *testing.T) {
	nsGuardProcess(t)
	sc := uwScenarioDenyMaster("G2 instrument", uwNoCause)
	h, _ := uwSeedDeferred(t, sc)
	st := uwBootTurns(t, h.Dir)
	defer st.stop()
	require.Empty(t, upgradefix.OldConfigValues(h.JSON(t, upgradefix.ConfigRel)),
		"fixture (instrument): with no cause the first start converts config.json")

	before := st.skillCall(t, "mia", "plan")
	t.Logf("instrument: before the change: %s", before.describe())
	require.Equal(t, uwWantRefused, before.kind(),
		"instrument: on row 14's files with no cause Mia's plan is refused (the Deny control); observed: %s", before.describe())

	require.NoError(t, st.rc.agentLoop.MutateConfig(func(c *config.Config) error {
		if c.Sandbox.SkillPolicies == nil {
			c.Sandbox.SkillPolicies = map[string]string{}
		}
		c.Sandbox.SkillPolicies["plan"] = "allow"
		return nil
	}), "instrument: the live global value of plan is changed to allow")
	after := st.skillCall(t, "mia", "plan")
	t.Logf("instrument: after the change: %s", after.describe())
	assert.Equal(t, uwWantAsk, after.kind(),
		"instrument: with the live global value allow the strictest layer is Mia's own Ask, so the same call raises a card; "+
			"a read-back through a real call can see a difference; observed: %s", after.describe())
}

// ---------------------------------------------------------------------------
// Row (g2): the order of the pairing writer, deterministic.

func dwgRowLoopReadFirst(t *testing.T) {
	const why = "row 72 (g2), line 437: the pairing writer reads the loop first"
	_, fx := dwgStart(t)
	al := fx.st.rc.agentLoop
	al.SetChannelManager(channels.NewManagerForTesting(nil))
	before := dwFileBytes(t, fx.cfgPath)

	hold := dwgHoldLoop(t, al)
	patch := dwgStartPatch(fx.st.api, `{"skill_policies":{"alpha":"allow"}}`)
	t.Cleanup(func() {
		hold.Release()
		select {
		case <-patch.run.done:
		case <-time.After(dwBarrierWait):
		}
	})
	dwWaitLockWaiter(t, "the PATCH", patch.run, patch.outcome, dwPatchFrame, dwgOrderedFrame, dwgHeadFrame)
	assert.Equal(t, string(before), string(dwFileBytes(t, fx.cfgPath)),
		"%s: while the PATCH waits for the loop nothing of it is stored yet (the read of the loop precedes the write)", why)

	probe := dwGo(dwsDirect(fx.cfgPath, dwsSetPath(float64(9), "tools", "web", "brave", "max_results")))
	select {
	case <-probe.done:
	case <-time.After(dwBarrierWait):
		t.Errorf("%s: a direct writer of config.json did not finish while the PATCH waited for the loop's lock; "+
			"the PATCH holds the config.json lock while it waits (the inversion of R3-03).\n%s", why, dwDump())
	}
	assert.False(t, patch.run.finished(), "%s: the PATCH is still waiting for the loop's lock while the direct writer finished", why)

	hold.Release()
	patch.run.wait(t, "the PATCH")
	probe.wait(t, "the direct writer")
	require.NoError(t, probe.err, "%s: the direct writer saved", why)
	assert.Equal(t, http.StatusOK, patch.rec.Code, "%s: the PATCH answered %s", why, patch.outcome())

	doc := dwReadDoc(t, fx.cfgPath)
	brave, _ := dwAt(doc, "tools", "web", "brave", "max_results")
	assert.Equal(t, float64(9), brave, "%s: the direct writer's value is kept", why)
	alpha, _ := dwAt(doc, "sandbox", "skill_policies", "alpha")
	assert.Equal(t, "allow", alpha, "%s: the PATCH's value is kept", why)
}

// ---------------------------------------------------------------------------
// Row (h): a system-agent save during a deferred file.

// dwgWireTools wires the gateway's system tools onto a start that was begun
// with the scripted model (the tail of dwsStartWith).
func dwgWireTools(t *testing.T, st *uwStart, cfgPath string) *dwsFixture {
	t.Helper()
	rc := st.rc
	rc.runningServices = &services{restAPIRef: st.api}
	if rc.centralMCPReg == nil {
		rc.centralMCPReg = tools.NewMCPRegistry()
	}
	rc.wireSystemTools()
	return &dwsFixture{st: st.nsStart, cfgPath: cfgPath, tool: func(name string) tools.Tool {
		t.Helper()
		tool, ok := rc.centralBuiltinReg.Get(name)
		require.True(t, ok, "the gateway's system-tool wiring registers %s", name)
		return tool
	}}
}

// dwgOutcomes runs the two real Skill calls of D13 row 14 and names what each
// came to; it logs what each call observed.
func dwgOutcomes(t *testing.T, st *uwStart, when string) []string {
	t.Helper()
	var out []string
	for _, call := range [][2]string{{"mia", "plan"}, {"jim", "deep-research"}} {
		seen := st.skillCall(t, call[0], call[1])
		t.Logf("%s: %s calls %s: observed %s", when, call[0], call[1], seen.describe())
		out = append(out, fmt.Sprintf("%s calls %s: %s", call[0], call[1], seen.kind()))
	}
	return out
}

// dwgToolSkill is the value a document stores for the Skill tool in the global
// tool-policy map ("" when it stores none).
func dwgToolSkill(doc map[string]any) string {
	v, _ := dwAt(doc, "sandbox", "tool_policies", "Skill")
	s, _ := v.(string)
	return s
}

// dwgPage is what the settings page shows about skills: the global value of three
// skills, the Skill tool's own policy and the trust word.
func dwgPage(t *testing.T, api *restAPI) map[string]string {
	t.Helper()
	perms := uwPermissions(t, api)
	out := uwSkillGlobals(perms, "plan", "deep-research", nsProjectKey)
	out["tool:Skill"] = string(perms.Policies["Skill"])
	out["skill_trust"] = string(perms.SkillTrust)
	return out
}

func dwgRowSaveDuringDeferred(t *testing.T) {
	const why = "row 72 (h): a system-agent save during a deferred file"
	nsGuardProcess(t)
	// Row (f)'s file (the S-110 old config with a stored web result count of 7, the leaf
	// the save changes) and row 14's cause: W1's folder is unavailable, so the skill
	// list is incomplete and the file stays deferred. The fixture is written once,
	// before the first start, and never edited afterwards.
	sc := uwScenarioDenyMaster("G2 (h)", uwCauseMountFolder)
	sc.config = dwsOldConfig(t)
	h, before := uwSeedDeferred(t, sc)
	cfgPath := h.Path(upgradefix.ConfigRel)
	storedBefore := dwDecode(t, []byte(before.config))
	oldBefore := upgradefix.OldConfigValues(storedBefore)
	require.Equal(t, "7", dwsMaxResults(storedBefore), "fixture (instrument): the old file stores the leaf the save changes")
	require.Equal(t, "deny", dwgToolSkill(storedBefore), "fixture (instrument): the old file stores the global Skill deny")
	sc.cause.apply(t, h)
	st := uwBootTurns(t, h.Dir)
	defer st.stop()
	require.Equal(t, before.config, string(dwFileBytes(t, cfgPath)), "fixture (instrument): the deferred start leaves config.json byte-identical")
	dwgMiaStage(t, h, before.mia, "after the deferred start")
	fx := dwgWireTools(t, st, cfgPath)
	require.Equal(t, before.config, string(dwFileBytes(t, cfgPath)), "fixture (instrument): wiring the system tools writes nothing")
	dwgMiaStage(t, h, before.mia, "after the system tools were wired")

	// Premises, from the spec's own words (line 450): the converted view takes the old
	// Skill value out of the tool-policy map. The settings page and the real calls
	// are read BEFORE the save and compared with the same reads after it: what a
	// deferred start shows is test 70's (D13 rows 14 and 15, red today), and this row
	// owns only that the save changes nothing of it.
	require.NotContains(t, []string{"deny", "ask"}, dwgToolSkill(dwgConvertedView(t, cfgPath)),
		"premise (the converted view the spec names, line 450): the old Skill value is out of the tool-policy map")
	require.Equal(t, 7, st.rc.agentLoop.GetConfig().Tools.Web.DuckDuckGo.MaxResults, "fixture (instrument): the live config holds the stored value")
	pageBefore := dwgPage(t, st.api)
	t.Logf("before the save: the settings page shows %v", pageBefore)
	outcomesBefore := dwgOutcomes(t, st, "before the save")
	require.Equal(t, before.config, string(dwFileBytes(t, cfgPath)), "fixture (instrument): the real turns before the save wrote nothing to config.json")
	dwgMiaStage(t, h, before.mia, "after the two real Skill calls")
	// The record's baseline for THIS row: its bytes right before the save (see the
	// header, the Row 5 and Mia's record paragraph).
	miaBeforeSave := string(h.Read(t, upgradefix.MiaRel))

	res := dwxSet(t, fx, dwsMaxResultsKey, float64(11))
	require.False(t, res.IsError, "%s: an ordinary save is not refused; %s", why, dwxAnswered(res))

	storedAfter := dwDecode(t, dwFileBytes(t, cfgPath))
	assert.Equal(t, []string{"tools.web.duckduckgo.max_results (was 7, now 11)"}, dwsDiff(storedBefore, storedAfter),
		"%s: line 450, the save applies its own change to the stored document and nothing more", why)
	assert.ElementsMatch(t, oldBefore, upgradefix.OldConfigValues(storedAfter),
		"%s: every old value is still stored (the save converted nothing)", why)
	assert.Equal(t, miaBeforeSave, string(h.Read(t, upgradefix.MiaRel)),
		"%s: line 412, the save is one cycle of config.json and writes no agent record: Mia's record is byte-identical to what it was right before the save (its bytes at the deferred START are test 70's)", why)

	live := st.rc.agentLoop.GetConfig()
	assert.Equal(t, 11, live.Tools.Web.DuckDuckGo.MaxResults, "%s: line 435, the live config is the stored file's, it holds the saved value", why)
	assert.NotContains(t, []string{"deny", "ask"}, string(live.Sandbox.ToolPolicies["Skill"]),
		"%s: line 450, the old Skill value is out of the live tool-policy map (the Skill tool itself is fixed Allow)", why)
	assert.Equal(t, pageBefore, dwgPage(t, st.api), "%s: the settings page answers the same about skills after the save as before it", why)
	assert.Equal(t, outcomesBefore, dwgOutcomes(t, st, "after the save"),
		"%s: a real Skill call comes to the same outcome after the save as before it", why)
}

// dwgConvertedView is the converted view of the stored file, read with the reader
// the spec names (config.ReadConfigView), as a document.
func dwgConvertedView(t *testing.T, cfgPath string) map[string]any {
	t.Helper()
	view, err := config.ReadConfigView(cfgPath)
	require.NoError(t, err, "the converted view of the stored file is readable")
	return dwDecode(t, view)
}

// dwgMiaStage logs, at one stage of row (h), whether Mia's record still holds the
// seeded bytes and which old-shape values it still stores. It is an observation,
// never an oracle: whether a deferred start may rewrite the record is test 70's
// (D13 row 14, stored column). The row only needs to know where in its own sequence
// the record changed, so that a red of the row can be placed.
func dwgMiaStage(t *testing.T, h *upgradefix.Home, seeded, stage string) {
	t.Helper()
	same := "different from"
	if string(h.Read(t, upgradefix.MiaRel)) == seeded {
		same = "identical to"
	}
	t.Logf("observation, %s: Mia's record is %s the seeded bytes; old-shape values still stored in it: %v",
		stage, same, upgradefix.OldRecordValues(h.JSON(t, upgradefix.MiaRel)))
}

// ---------------------------------------------------------------------------
// Row (g): the real pairing writer against a real turn-start heal.

// dwgRace starts one PATCH and one heal turn together; the one that is started
// late waits a round-dependent time first, so the rounds meet at different points.
func dwgRace(fx *dwsFixture, round int, body string) (*dwPatch, *dwRun) {
	gate := make(chan struct{})
	delay := time.Duration(round%8) * 50 * time.Microsecond
	patchLate := round%2 == 1
	patch := &dwPatch{}
	patch.run = dwGo(func() error {
		<-gate
		if patchLate {
			time.Sleep(delay)
		}
		patch.rec = nsPatch(fx.st.api, body)
		return nil
	})
	turn := dwGo(func() error {
		<-gate
		if !patchLate {
			time.Sleep(delay)
		}
		return dwgTurn(fx.st.rc.agentLoop, dwgMia)
	})
	close(gate)
	return patch, turn
}

// dwgWaitBoth is the deadlock detector: both runs finish within the bound, or the
// row fails with every goroutine's stack.
func dwgWaitBoth(t *testing.T, round int, runs ...*dwRun) {
	t.Helper()
	deadline := time.After(dwBarrierWait)
	for _, r := range runs {
		select {
		case <-r.done:
		case <-deadline:
			t.Fatalf("round %d: the PATCH and the turn-start heal did not both finish within %v (a deadlock between them?).\n%s",
				round, dwBarrierWait, dwDump())
		}
	}
}

func dwgRowPairingWriterVersusHeal(t *testing.T) {
	h, fx := dwgStart(t)
	al := fx.st.rc.agentLoop
	al.SetChannelManager(channels.NewManagerForTesting(nil))
	levels := []string{"allow", "deny", "ask"}
	for round := 0; round < dwgRounds; round++ {
		slug := fmt.Sprintf("round%02d", round)
		key := dwgKeyPrefix + slug
		h.AddProjectSkill(t, slug)
		want := levels[round%len(levels)] // never the value stored by the round before
		patch, turn := dwgRace(fx, round, fmt.Sprintf(`{"skill_policies":{"alpha":%q}}`, want))
		dwgWaitBoth(t, round, patch.run, turn)

		require.NoError(t, patch.run.err, "round %d: the PATCH handler did not panic", round)
		require.NotNil(t, patch.rec, "round %d: the PATCH answered", round)
		assert.Equal(t, http.StatusOK, patch.rec.Code, "round %d: the PATCH answered %s", round, patch.outcome())
		assert.NoError(t, turn.err, "round %d: the turn ended without an error", round)

		doc := dwReadDoc(t, fx.cfgPath)
		alpha, _ := dwAt(doc, "sandbox", "skill_policies", "alpha")
		assert.Equal(t, want, alpha, "round %d: the PATCH's change is kept", round)
		policy, ok := dwAt(doc, "sandbox", "skill_policies", key)
		assert.True(t, ok, "round %d: the heal's key %s is stored", round, key)
		assert.Equal(t, "ask", policy, "round %d: the heal's permission", round)
		level, ok := dwAt(doc, "sandbox", "skill_visibility", key)
		assert.True(t, ok, "round %d: the heal's level of %s is stored", round, key)
		assert.Equal(t, "name_and_description", level, "round %d: the heal's level", round)
		if t.Failed() {
			return
		}
	}
	t.Logf("%d rounds: each round's PATCH and heal turn finished and both changes were kept", dwgRounds)
}

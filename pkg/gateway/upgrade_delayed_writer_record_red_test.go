package gateway

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

// Test 72, group R: the delayed writers of an AGENT RECORD (the two ordinary-writer
// pairs (c2a) and (c2b) of the row). Spec: NM-01 (line 413, the one-writer rule) and
// its writer-lock table (the agent record's lock is the entity store's in-process
// mutex, then the sidecar entities/agents/<id>.lock; every writer, Store.Update and
// UpdateRaw among them, reads inside that lock; each hands in only its own change);
// test row 72 item (c), "separate store instances".
//
// Removed with the start-up upgrade path (founder decision Q39 A, 2026-11-30, the
// greenfield rule: no install holds an old-shape record, nothing converts one): row
// (c) (ConvertAgentRecords parked on Mia's record while Store.Update changes her plan
// override), its orientation twin (the Update parked, a second converter writes
// nothing), the converter as a writer, and every assertion that named step A of C-19
// (an old Skill value becomes per-skill overrides) or S-110's end state. Rows (c2a)
// and (c2b) are kept and re-seeded from records in the current shape (dwRecordHome):
// their oracle is NM-01, which never needed the old shape.
//
// Writer 1 is parked at the very top of WriteFileAtomic by
// fileutil.SetWriteFaultForTest, so it sits inside the record's in-process mutex and
// sidecar flock with the file on disk still the seeded record. Writer 2 is a different
// store instance; the kit's stack barrier must see it waiting on a lock BEFORE writer
// 1 is released, and the row fails with a goroutine dump when writer 2 answered
// instead. Every write of Mia's record is recorded (order, bytes): the count is the
// oracle that exactly two writes happen, writer 1's and writer 2's.
//
// Why the pairs: only a pair where the first writer changes something of its own can
// show a lost update (Q-72-MUT).
//   - (c2a)  first: UpdateRaw with its own change notes -> deny, second: Update
//   - (c2b)  first: Update plan -> deny, second: UpdateRaw notes -> deny
//
// Store.Update takes the skills mutation lock BEFORE the entity lock
// (agentstore/skill_grants.go, the lock order), UpdateRaw takes only the entity
// lock. So an Update that waits for the record already holds the skills lock,
// and a second Update of ANY record would wait behind it; the instrument row
// that shows another record is not blocked therefore uses UpdateRaw.
// The REST agent update (MutateState) stages and replaces the file itself and
// never calls fileutil.WriteFileAtomic, so the write-fault seam cannot park it;
// this group drives the writers row 72 (c) names.
//
// Mutations for CHECK (listed, not run by the author):
//  1. UpdateRaw reads the record before the entity lock: (c2b) red (the stale read
//     puts plan: ask back over the Update's plan: deny); (c2a) stays green, UpdateRaw
//     being the first writer there;
//  2. Update (updateConverted) reads before the entity lock: (c2a) red (writer 1's
//     notes: deny is lost); (c2b) stays green, the Update being the first writer there;
//  3. no entity lock at all: both rows red.
//
// Expected GREEN on arrival (the writer lock exists): a conformance guard, not a
// RED test; its proof of failability is the two instrument rows and the
// mutation list above.

// The names the rows use. The skill names and the project key are Dataset D13's
// (Mia is granted plan, W1 mounts a project folder holding notes).
const (
	dwMiaID    = "mia"
	dwPlanKey  = "plan"
	dwNotesKey = "project:w1/notes"
	dwJimSkill = "deep-research"

	// Frames that identify a writer while it waits for the record's lock.
	dwFrameRaw    = "pkg/agentstore.(*Store).UpdateRaw("
	dwFrameUpdate = "pkg/agentstore.(*Store).updateConverted("
)

// The two agent records of the rows, in the current shape, literal. Mia is granted
// plan, holds her own overrides for plan and for the mounted project skill notes (both
// Ask) and one other tool entry, edit_skill: deny; Jim is granted deep-research and
// holds no override. Never marshalled from production structs: a round trip could
// erase the exact stored values.
const (
	dwMiaRecord = `{"id":"mia","name":"Mia","skills":["plan"],"skill_grants":{"plan":"` + upgradefix.PlanIdentity + `"},` +
		`"tools":{"builtin":{"policies":{"edit_skill":"deny"}},"skills":{"policies":{"plan":"ask","project:w1/notes":"ask"}}}}`
	dwJimRecord = `{"id":"jim","name":"Jim","skills":["deep-research"],"skill_grants":{"deep-research":"` + upgradefix.DeepResearchIdentity + `"},` +
		`"tools":{"builtin":{"policies":{"edit_skill":"deny"}}}}`
)

func dwRecordGroup(t *testing.T) {
	t.Run("instrument_barrier_counts_the_record_waiter_and_not_the_parked_holder", dwRecordInstrumentWaiter)
	t.Run("instrument_a_raw_writer_of_another_record_finishes_while_mias_write_is_parked", dwRecordInstrumentOtherRecord)
	t.Run("c2a_raw_change_parked_update_waits_and_both_changes_survive", dwRecordRawVsUpdate)
	t.Run("c2b_update_parked_raw_change_waits_and_both_changes_survive", dwRecordUpdateVsRaw)
}

// dwRecordHome is a data folder in the current shape holding the two records above,
// the installed skills they are granted (each with its identity file, so a write binds
// the grants it already holds) and workspace W1 with its mounted project folder.
// t.Setenv points OMNIPUS_HOME at the folder for the in-process pieces of the
// fixture (workspace records).
func dwRecordHome(t *testing.T) *upgradefix.Home {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	h := &upgradefix.Home{Dir: dir}
	h.Write(t, upgradefix.MiaRel, dwMiaRecord)
	h.Write(t, upgradefix.JimRel, dwJimRecord)
	h.InstallSkill(t, dwPlanKey, upgradefix.PlanIdentity)
	h.InstallSkill(t, dwJimSkill, upgradefix.DeepResearchIdentity)
	h.SeedWorkspaceW1(t)
	return h
}

// dwRecordWriter is one writer of an agent record, as a row starts it. frames
// are the stack frames the writer shows while it waits for the record's lock.
type dwRecordWriter struct {
	what   string
	frames []string
	run    func(home string) error
}

// dwUpdateWriter is agentstore.Store.Update of agent id (its own store
// instance) setting one per-skill override.
func dwUpdateWriter(id, skill string, value config.ToolPolicy) dwRecordWriter {
	return dwRecordWriter{
		what:   "agentstore.Store.Update of " + id,
		frames: []string{dwFrameUpdate},
		run: func(home string) error {
			_, err := agentstore.New(home).Update(id, func(agent *config.AgentConfig) error {
				if agent.Tools == nil {
					agent.Tools = &config.AgentToolsCfg{}
				}
				if agent.Tools.Skills == nil {
					agent.Tools.Skills = &config.AgentSkillsCfg{}
				}
				if agent.Tools.Skills.Policies == nil {
					agent.Tools.Skills.Policies = map[string]config.ToolPolicy{}
				}
				agent.Tools.Skills.Policies[skill] = value
				return nil
			})
			return err
		},
	}
}

// dwRawWriter is agentstore.Store.UpdateRaw of agent id (its own store
// instance) with a change of its own: it sets one per-skill override on the
// stored bytes the entry hands in, which is how every whole-record writer
// that is not a typed Update enters (the self-heal's removal of gone project
// keys is one of them).
func dwRawWriter(id, skill, value string) dwRecordWriter {
	return dwRecordWriter{
		what:   "agentstore.Store.UpdateRaw of " + id,
		frames: []string{dwFrameRaw},
		run: func(home string) error {
			_, err := agentstore.New(home).UpdateRaw(id, func(stored []byte) ([]byte, error) {
				var rec map[string]any
				if err := json.Unmarshal(stored, &rec); err != nil {
					return nil, fmt.Errorf("the record handed to the change is not JSON: %w", err)
				}
				dwSection(dwSection(dwSection(rec, "tools"), "skills"), "policies")[skill] = value
				return json.MarshalIndent(rec, "", "  ")
			})
			return err
		},
	}
}

// dwRecordPair seeds the current-shape folder and runs two writers of Mia's
// record: writer 1 is parked inside its write, writer 2 is seen waiting on a
// lock, inspect (when given) runs with both in position, then writer 1 is
// released and both must finish without error. It returns the folder and the
// parker holding every write of Mia's record.
func dwRecordPair(t *testing.T, first, second dwRecordWriter, inspect func(h *upgradefix.Home, pk *dwParker)) (*upgradefix.Home, *dwParker) {
	t.Helper()
	h := dwRecordHome(t)
	miaPath := h.Path(upgradefix.MiaRel)
	pk := dwParkFirstWrite(t, miaPath)

	w1 := pk.Track(dwGo(func() error { return first.run(h.Dir) }))
	dwWaitWriteParked(t, pk, w1, first.what+" (writer 1)")
	require.Equal(t, dwMiaRecord, string(dwFileBytes(t, miaPath)),
		"while writer 1 is parked inside its write, Mia's file on disk is still the seeded record")

	w2 := pk.Track(dwGo(func() error { return second.run(h.Dir) }))
	dwWaitLockWaiter(t, second.what+" (writer 2)", w2, func() string { return fmt.Sprintf("error: %v", w2.err) }, second.frames...)
	require.Equal(t, dwMiaRecord, string(dwFileBytes(t, miaPath)),
		"while writer 2 waits for the record's lock, Mia's file on disk is still the seeded record")
	if inspect != nil {
		inspect(h, pk)
	}

	pk.Release()
	w1.wait(t, first.what+" (writer 1)")
	w2.wait(t, second.what+" (writer 2)")
	require.NoError(t, w1.err, "%s (writer 1) must succeed", first.what)
	require.NoError(t, w2.err, "%s (writer 2) must succeed", second.what)
	return h, pk
}

// dwRecordOverrides is the per-skill overrides a stored record holds
// (tools.skills.policies), as strings.
func dwRecordOverrides(doc map[string]any) map[string]string {
	out := map[string]string{}
	policies, _ := dwAt(doc, "tools", "skills", "policies")
	members, _ := policies.(map[string]any)
	for key, value := range members {
		out[key] = fmt.Sprint(value)
	}
	return out
}

// dwRequireMiaKept is what no writer of these rows may lose: the record's
// other tool entry (edit_skill: deny) and the grant of plan.
func dwRequireMiaKept(t *testing.T, doc map[string]any, why string) {
	t.Helper()
	edit, _ := dwAt(doc, "tools", "builtin", "policies", "edit_skill")
	require.Equal(t, "deny", edit, "%s: Mia's edit_skill: deny is kept (a writer changes only its own value)", why)
	granted, _ := dwAt(doc, "skills")
	require.Equal(t, []any{dwPlanKey}, granted, "%s: Mia is still granted plan", why)
}

// I-R1: the barrier counts a waiter and not the parked holder.
func dwRecordInstrumentWaiter(t *testing.T) {
	first := dwRawWriter(dwMiaID, dwNotesKey, "deny")
	second := dwUpdateWriter(dwMiaID, dwPlanKey, "deny")
	dwRecordPair(t, first, second, func(_ *upgradefix.Home, _ *dwParker) {
		require.Equal(t, 1, dwLockWaiters(second.frames...),
			"instrument: the barrier counts the Update that waits for Mia's record lock")
		require.Zero(t, dwLockWaiters(first.frames...),
			"instrument: the barrier does not count the parked whole-record writer; it sits on a channel inside the write seam, it is not waiting on a lock")
	})
}

// I-R2: another record is not blocked while Mia's write is parked, so the wait
// the barrier sees is the wait for Mia's record lock and not a stall of every
// writer.
func dwRecordInstrumentOtherRecord(t *testing.T) {
	first := dwRawWriter(dwMiaID, dwNotesKey, "deny")
	second := dwUpdateWriter(dwMiaID, dwPlanKey, "deny")
	other := dwRawWriter("jim", dwJimSkill, "deny")
	dwRecordPair(t, first, second, func(h *upgradefix.Home, pk *dwParker) {
		run := pk.Track(dwGo(func() error { return other.run(h.Dir) }))
		run.wait(t, "instrument: UpdateRaw of Jim's record while Mia's write is parked")
		require.NoError(t, run.err, "instrument: UpdateRaw of Jim's record")
		jim := h.JSON(t, upgradefix.JimRel)
		require.Equal(t, map[string]string{dwJimSkill: "deny"}, dwRecordOverrides(jim),
			"instrument: Jim's record holds the change of the writer that was not blocked")
	})
}

// (c2a): the parked writer is a whole-record writer with a change of its own;
// the Update waits and lands on that writer's record.
func dwRecordRawVsUpdate(t *testing.T) {
	h, pk := dwRecordPair(t, dwRawWriter(dwMiaID, dwNotesKey, "deny"), dwUpdateWriter(dwMiaID, dwPlanKey, "deny"), nil)
	miaPath := h.Path(upgradefix.MiaRel)

	writes := pk.Writes()
	require.Len(t, writes, 2, "NM-01: two writers, two writes of Mia's record (got %d)", len(writes))
	w1 := dwDecode(t, writes[0])
	require.Equal(t, map[string]string{dwPlanKey: "ask", dwNotesKey: "deny"}, dwRecordOverrides(w1),
		"NM-01 (writer 1's write): read inside the lock and changed: the stored plan: ask plus its own notes: deny")

	final := dwReadDoc(t, miaPath)
	require.Equal(t, writes[1], dwFileBytes(t, miaPath), "the file that stays is the Update's write; nothing wrote after it")
	require.Equal(t, map[string]string{dwPlanKey: "deny", dwNotesKey: "deny"}, dwRecordOverrides(final),
		"NM-01: both changes survive, writer 1's notes: deny and the Update's plan: deny")
	require.Empty(t, dwLostLeaves(w1, final, "tools.skills.policies."+dwPlanKey),
		"NM-01: every leaf of writer 1's record is kept, except the plan override the Update changed")
	dwRequireMiaKept(t, final, "after both writers")
}

// (c2b): the parked writer is the Update; the whole-record writer waits and
// lands on the Update's record.
func dwRecordUpdateVsRaw(t *testing.T) {
	h, pk := dwRecordPair(t, dwUpdateWriter(dwMiaID, dwPlanKey, "deny"), dwRawWriter(dwMiaID, dwNotesKey, "deny"), nil)
	miaPath := h.Path(upgradefix.MiaRel)

	writes := pk.Writes()
	require.Len(t, writes, 2, "NM-01: two writers, two writes of Mia's record (got %d)", len(writes))
	w1 := dwDecode(t, writes[0])
	require.Equal(t, map[string]string{dwPlanKey: "deny", dwNotesKey: "ask"}, dwRecordOverrides(w1),
		"NM-01 (writer 1's write): the Update keeps what it reads (notes: ask) and sets its own plan: deny")

	final := dwReadDoc(t, miaPath)
	require.Equal(t, writes[1], dwFileBytes(t, miaPath), "the file that stays is the second writer's write; nothing wrote after it")
	require.Equal(t, map[string]string{dwPlanKey: "deny", dwNotesKey: "deny"}, dwRecordOverrides(final),
		"NM-01: both changes survive, the Update's plan: deny and the whole-record writer's notes: deny")
	require.Empty(t, dwLostLeaves(w1, final, "tools.skills.policies."+dwNotesKey),
		"NM-01: every leaf of the Update's record is kept, except the notes override the second writer changed")
	dwRequireMiaKept(t, final, "after both writers")
}

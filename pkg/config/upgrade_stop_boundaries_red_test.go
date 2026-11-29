//go:build goolm && stdjson

package config_test

// Test table row 49 (final spec rev 13b, founder rule 2026-11-28): S-110, S-16,
// Dataset D13 rows 1-8, 12, 13, 17 and 18, C-19 "each file converts itself,
// nothing marks the upgrade".
//
// Every start of Omnipus is a real child process (tests/helpers/upgradefix)
// running the two real entries the spec names: skillperm.ConvertAgentRecords
// (step A) and config.LoadConfig on the files (steps B and C). The write seam
// fileutil.SetWriteFaultForTest counts every atomic write and ends the process
// BEFORE the n-th one; the data folders, the stored bytes and the logs are read
// from the actual files. The fixture is the literal S-110 folder written by
// hand from the dataset; no expected value is read off the code.
//
// Per row the test asserts: stop before the n-th write for every n, each write
// is one whole file (a complete valid document that already holds no old-shape
// value), the row's own columns (the stored values, the diagnostic), that every
// stop point converges to the same end state, that no file is written more
// often than in an uninterrupted start, and that a further start makes no
// write at all. No ledger, snapshot, marker, lock-of-the-upgrade, done check,
// pending flag or Skills-tab notice exists in this design (founder rule), so
// none is asserted.
//
// A seam that is not wired fails "BLOCKED: native binding not implemented"
// before any child exists. Mutation targets (CHECK): convert in two writes of
// one file; write a file that is already new; skip the further-start check by
// rewriting on every start; overwrite a person's kept value; drop a record on
// a stop; read another file's old value from a new file.

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const upgradeTestName = "TestSkillPermissionsUpgrade_StopAtEveryStep"

const (
	// A stray atomic-write temp file left by an earlier crash: the generic
	// os.CreateTemp name, not named after the upgrade (D13 rows 2 and 6).
	strayRecordRel  = "entities/agents/.tmp-3141592653"
	strayRecordText = `{"id":"mia","tools":`
	strayConfigRel  = ".tmp-2718281828"
	strayConfigText = `{"version":1,"sandbox":`
)

// d13Row is one row of Dataset D13 (the rows test 49 owns).
type d13Row struct {
	name string
	// seed writes the row's <state> (the data folder before the first start).
	seed func(t *testing.T) *upgradefix.Home
	// state asserts the row's <stored> and <effective> columns on the files
	// after one complete start (also after a stop and a restart).
	state func(t *testing.T, h *upgradefix.Home)
	// warn asserts the row's <diagnostic> column on the first uninterrupted
	// start's log. nil means the column says "none": no Warn or Error about
	// the conversion at any start.
	warn func(t *testing.T, log []upgradefix.LogLine)
	// mustWrite are written exactly once by the complete start; mustNotWrite
	// are not written at all ("Mia's record not written again").
	mustWrite, mustNotWrite []string
}

// endState is the S-110 end state: plan, deep-research and project:w1/notes
// globally Deny; Mia's overrides plan and project:w1/notes Ask; Jim and Ray
// with no skill override; Skill fixed Allow (Scenario S-110).
type endState struct {
	global map[string]string // exact sandbox.skill_policies
	mia    map[string]string // exact tools.skills.policies of Mia; nil = not asserted
	trust  string            // sandbox.skill_trust after the conversion (C-3)
}

var s110End = endState{
	global: map[string]string{"plan": "deny", "deep-research": "deny", "project:w1/notes": "deny"},
	mia:    map[string]string{"plan": "ask", "project:w1/notes": "ask"},
	trust:  "ask",
}

func TestSkillPermissionsUpgrade_StopAtEveryStep(t *testing.T) {
	if upgradefix.IsChild() {
		upgradefix.RunChild(t)
		return
	}
	t.Run("disk observer instrument", assertUpgradeDiskInstrument)
	t.Run("disk observer instrument real workspace mount", assertUpgradeMountInstrument)
	t.Run("detector instrument", assertUpgradeDetectorInstrument)
	t.Run("log instrument", assertUpgradeLogInstrument)
	for _, row := range d13Rows() {
		t.Run(row.name, func(t *testing.T) { runD13Row(t, row) })
	}
	t.Run("D13#18 stop after step A, then the inventory changes", runD13Row18)
}

func seedOld(t *testing.T) *upgradefix.Home { return upgradefix.SeedS110(t) }

func d13Rows() []d13Row {
	everyRecord := []string{upgradefix.JimRel, upgradefix.MiaRel, upgradefix.RayRel}
	allFiles := append([]string{upgradefix.ConfigRel}, everyRecord...)
	endStateRow := func(t *testing.T, h *upgradefix.Home) { assertEndState(t, h, s110End) }
	return []d13Row{
		{
			name: "D13#1 everything old", seed: seedOld, state: endStateRow,
			mustWrite: allFiles,
		},
		{
			name: "D13#2 Mia's record old plus a stray temp file beside it",
			seed: func(t *testing.T) *upgradefix.Home {
				h := seedOld(t)
				h.Write(t, strayRecordRel, strayRecordText)
				return h
			},
			state: func(t *testing.T, h *upgradefix.Home) {
				assertEndState(t, h, s110End)
				assert.Equal(t, strayRecordText, string(h.Read(t, strayRecordRel)), "D13#2: the stray file is still there, unread and unchanged")
			},
			mustWrite: allFiles,
		},
		{
			name: "D13#3 Mia new, Jim and Ray and config old",
			seed: func(t *testing.T) *upgradefix.Home {
				h := seedOld(t)
				h.Write(t, upgradefix.MiaRel, scratchConverted(t).mia)
				return h
			},
			state:     endStateRow,
			mustWrite: []string{upgradefix.ConfigRel, upgradefix.JimRel, upgradefix.RayRel}, mustNotWrite: []string{upgradefix.MiaRel},
		},
		{
			name: "D13#4 every agent new, config old",
			seed: func(t *testing.T) *upgradefix.Home {
				h := seedOld(t)
				scratch := scratchConverted(t)
				h.Write(t, upgradefix.MiaRel, scratch.mia)
				h.Write(t, upgradefix.JimRel, scratch.jim)
				h.Write(t, upgradefix.RayRel, scratch.ray)
				return h
			},
			state:     endStateRow,
			mustWrite: []string{upgradefix.ConfigRel}, mustNotWrite: everyRecord,
		},
		{
			name: "D13#5 every agent old, config new",
			seed: func(t *testing.T) *upgradefix.Home {
				h := seedOld(t)
				h.Write(t, upgradefix.ConfigRel, scratchConverted(t).config)
				return h
			},
			state:     endStateRow,
			mustWrite: everyRecord, mustNotWrite: []string{upgradefix.ConfigRel},
		},
		{
			name: "D13#6 config old plus a stray temp file beside it",
			seed: func(t *testing.T) *upgradefix.Home {
				h := seedOld(t)
				h.Write(t, strayConfigRel, strayConfigText)
				return h
			},
			state: func(t *testing.T, h *upgradefix.Home) {
				assertEndState(t, h, s110End)
				assert.Equal(t, strayConfigText, string(h.Read(t, strayConfigRel)), "D13#6: the stray file is still there, unread and unchanged")
			},
			mustWrite: allFiles,
		},
		d13Row7(),
		d13Row8(),
		d13Row12(),
		d13Row13(),
		{
			name: "D13#17 the skills folder does not exist",
			seed: func(t *testing.T) *upgradefix.Home {
				h := seedOld(t)
				h.RemoveAll(t, "skills")
				return h
			},
			state: func(t *testing.T, h *upgradefix.Home) {
				// A missing folder is empty and complete: only the one project skill
				// gets a global value (Deny).
				assertEndState(t, h, endState{global: map[string]string{"project:w1/notes": "deny"}, trust: "ask"})
			},
			mustWrite: allFiles,
		},
	}
}

// d13Row7: everything new, self-heal not yet run. The heal adds only absent keys.
func d13Row7() d13Row {
	return d13Row{
		name: "D13#7 everything new, self-heal not yet run",
		seed: func(t *testing.T) *upgradefix.Home {
			scratch := scratchConverted(t)
			cfg := upgradefix.ParseObject(t, "scratch config", []byte(scratch.config))
			for _, tool := range []string{"read_file", "serve_web", "browser_evaluate"} {
				require.NotNil(t, upgradefix.Path(cfg, "sandbox", "tool_visibility", tool),
					"D7 rows 1-3, 17: the conversion stores the starting level of %s in sandbox.tool_visibility", tool)
			}
			// Heal pending: two tool levels and every skill level are absent.
			upgradefix.Delete(cfg, "sandbox", "tool_visibility", "read_file")
			upgradefix.Delete(cfg, "sandbox", "tool_visibility", "serve_web")
			upgradefix.Delete(cfg, "sandbox", "skill_visibility")
			// Two levels a person set that differ from the starting level: the
			// heal adds only absent keys and never overwrites these.
			upgradefix.Set(cfg, "full", "sandbox", "tool_visibility", "browser_evaluate")
			upgradefix.Set(cfg, "full", "sandbox", "skill_visibility", "plan")
			h := seedOld(t)
			h.Write(t, upgradefix.ConfigRel, upgradefix.Marshal(t, cfg))
			h.Write(t, upgradefix.MiaRel, scratch.mia)
			h.Write(t, upgradefix.JimRel, scratch.jim)
			h.Write(t, upgradefix.RayRel, scratch.ray)
			return h
		},
		state: func(t *testing.T, h *upgradefix.Home) {
			// Expected: the converted file (D7 rows 1-3, 14, 18 levels), except the two
			// levels a person set, which stay as set.
			want := upgradefix.ParseObject(t, "scratch config", []byte(scratchConverted(t).config))
			upgradefix.Set(want, "full", "sandbox", "tool_visibility", "browser_evaluate")
			upgradefix.Set(want, "full", "sandbox", "skill_visibility", "plan")
			assert.Equal(t, want, h.JSON(t, upgradefix.ConfigRel),
				"D13#7: the heal restores the absent levels (D7 rows 1-3, 14, 18) and changes nothing that is present")
		},
		mustWrite: []string{upgradefix.ConfigRel}, mustNotWrite: []string{upgradefix.JimRel, upgradefix.MiaRel, upgradefix.RayRel},
	}
}

// d13Row8: a person's values added to the old files before the start are kept.
func d13Row8() d13Row {
	return d13Row{
		name: "D13#8 a person's values in the old files",
		seed: func(t *testing.T) *upgradefix.Home {
			h := seedOld(t)
			cfg := upgradefix.ParseObject(t, "old config", []byte(upgradefix.OldConfig))
			upgradefix.Set(cfg, "ask", "sandbox", "skill_policies", "plan")
			h.Write(t, upgradefix.ConfigRel, upgradefix.Marshal(t, cfg))
			mia := upgradefix.ParseObject(t, "old Mia", []byte(upgradefix.OldMia))
			upgradefix.Set(mia, "deny", "tools", "skills", "policies", "plan")
			h.Write(t, upgradefix.MiaRel, upgradefix.Marshal(t, mia))
			return h
		},
		state: func(t *testing.T, h *upgradefix.Home) {
			assertEndState(t, h, endState{
				global: map[string]string{"plan": "ask", "deep-research": "deny", "project:w1/notes": "deny"},
				mia:    map[string]string{"plan": "deny", "project:w1/notes": "ask"},
				trust:  "ask",
			})
		},
		warn: func(t *testing.T, log []upgradefix.LogLine) {
			warns := upgradefix.LinesMentioning(log, "warn", "plan")
			require.GreaterOrEqual(t, len(warns), 2, "D13#8: both kept values are logged at Warn, one line each: %v", log)
			var forConfig, forMia bool
			for _, line := range warns {
				text := line.Text()
				forConfig = forConfig || strings.Contains(text, "skill_policies") || strings.Contains(text, "config.json")
				forMia = forMia || strings.Contains(text, "mia")
			}
			assert.True(t, forConfig, "D13#8: a Warn line names the kept global value of plan and config.json")
			assert.True(t, forMia, "D13#8: a Warn line names Mia's kept plan value and her record")
		},
		mustWrite: append([]string{upgradefix.ConfigRel}, upgradefix.AgentRels...),
	}
}

// d13Row12: everything new, then a person writes compressed: true back by hand.
//
// Spec tension (question Q-ROW12-WARN, kept visible on purpose): this row's
// <diagnostic> cell says "none", so the row asserts no Warn and no Error about
// the conversion, as the cell is written. Step B (C-19 table, row B) and D13 row 8
// say a key that already holds a value is kept "logged at Warn". Here the file
// holds Skill: allow beside three skill values that are Deny, so a conversion that
// reads Skill: allow as the old global value keeps three stored values and, by the
// step B rule, logs three Warn lines. Both cells cannot hold for the same data;
// the assertion follows the cell of THIS row and is not loosened to match what the
// code logs. A ruling decides which cell changes.
func d13Row12() d13Row {
	return d13Row{
		name: "D13#12 an old key written back by hand",
		seed: func(t *testing.T) *upgradefix.Home {
			scratch := scratchConverted(t)
			cfg := upgradefix.ParseObject(t, "scratch config", []byte(scratch.config))
			upgradefix.Set(cfg, true, "tools", "manifest", "compressed")
			h := seedOld(t)
			h.Write(t, upgradefix.ConfigRel, upgradefix.Marshal(t, cfg))
			h.Write(t, upgradefix.MiaRel, scratch.mia)
			h.Write(t, upgradefix.JimRel, scratch.jim)
			h.Write(t, upgradefix.RayRel, scratch.ray)
			return h
		},
		state: func(t *testing.T, h *upgradefix.Home) {
			want := upgradefix.ParseObject(t, "scratch config", []byte(scratchConverted(t).config))
			got := h.JSON(t, upgradefix.ConfigRel)
			for _, doc := range []map[string]any{want, got} {
				if manifest := upgradefix.Child(upgradefix.Child(doc, "tools"), "manifest"); manifest != nil && len(manifest) == 0 {
					upgradefix.Delete(doc, "tools", "manifest")
				}
			}
			assert.Equal(t, want, got, "D13#12: the key is removed and no stored level changes (every level is present): data decides, not a flag")
		},
		mustWrite: []string{upgradefix.ConfigRel}, mustNotWrite: upgradefix.AgentRels,
	}
}

// d13Row13: a hand-written new-shape config is not converted.
func d13Row13() d13Row {
	const identity = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	return d13Row{
		name: "D13#13 hand-written new-shape config with Skill allow",
		seed: func(t *testing.T) *upgradefix.Home {
			h := seedOld(t)
			// A non-built-in skill: the spec does not say whether a shipped
			// built-in without a known-built-ins record is Ask or Allow.
			h.RemoveAll(t, "skills")
			h.InstallSkill(t, "field-notes", identity)
			h.Write(t, upgradefix.ConfigRel, `{"version":1,"agents":{"defaults":{"max_tool_iterations":3}},"sandbox":{"tool_policies":{"Skill":"allow","bash":"ask","edit_skill":"deny"},"skill_trust":"ask","god_mode":false},"tools":{"mcp":{"servers":{}}}}`)
			for _, id := range []string{"mia", "jim", "ray"} {
				h.Write(t, "entities/agents/"+id+".json", `{"id":"`+id+`","name":"`+strings.ToUpper(id[:1])+id[1:]+`","skills":[],"tools":{"builtin":{"policies":{"edit_skill":"deny"}}}}`)
			}
			return h
		},
		state: func(t *testing.T, h *upgradefix.Home) {
			cfg := h.JSON(t, upgradefix.ConfigRel)
			policies := upgradefix.StringMap(upgradefix.Child(upgradefix.Child(cfg, "sandbox"), "skill_policies"))
			assert.Equal(t, "ask", policies["field-notes"], "D13#13: not converted, so the heal gives the skill Ask, never the Allow an old-shape reading of Skill: allow would give")
			for key, level := range policies {
				assert.Equal(t, "ask", level, "D13#13: never looser than before; %s", key)
			}
			assert.Equal(t, "allow", upgradefix.Child(upgradefix.Child(cfg, "sandbox"), "tool_policies")["Skill"])
			assert.Equal(t, "name_and_description",
				upgradefix.StringMap(upgradefix.Child(upgradefix.Child(cfg, "sandbox"), "skill_visibility"))["field-notes"],
				"D7 row 14: a skill with no level gets Name and short description from the heal")
		},
		mustWrite: []string{upgradefix.ConfigRel}, mustNotWrite: upgradefix.AgentRels,
	}
}

// runD13Row drives one row: an uninterrupted reference start, then a stop
// before every write n of it, a restart and a further start.
func runD13Row(t *testing.T, row d13Row) {
	upgradefix.RequireStartSeams(t)

	ref := row.seed(t)
	originals := trackedFiles(t, ref)
	first := startHome(t, ref, 0, upgradefix.StepsAll)
	require.Zero(t, first.ExitCode, "the uninterrupted start must complete:\n%s", first.Output)
	require.NotEmpty(t, first.Writes, "every row of this test converts or repairs at least one file")
	assert.Empty(t, upgradefix.WriteProblems(first.Writes, upgradefix.WriteRules{}), "each write is one whole file: %v", upgradefix.WrittenPaths(first.Writes))
	assertRowWrites(t, row, first.Writes)
	row.state(t, ref)
	assertCleanHome(t, ref)
	if row.warn != nil {
		row.warn(t, first.Log)
	} else {
		assert.Empty(t, upgradefix.UpgradeDiagnostics(first.Log), "<diagnostic> is none: no Warn or Error about the conversion")
	}
	refFinal := trackedFiles(t, ref)
	assertFurtherStartWritesNothing(t, ref, row.warn == nil)

	for n := 1; n <= len(first.Writes); n++ {
		t.Run(fmt.Sprintf("stop before write %d of %d", n, len(first.Writes)), func(t *testing.T) {
			h := row.seed(t)
			stopped := startHome(t, h, n, upgradefix.StepsAll)
			require.Equal(t, upgradefix.StopExitCode, stopped.ExitCode, "the process must reach write %d and be stopped there, not return:\n%s", n, stopped.Output)
			require.NotNil(t, stopped.Stopped, "the write seam recorded the stop")
			assert.Len(t, stopped.Writes, n-1, "exactly the writes before the stop went through")
			assertCrashState(t, h, originals, refFinal)

			second := startHome(t, h, 0, upgradefix.StepsAll)
			require.Zero(t, second.ExitCode, "the start after the stop must complete:\n%s", second.Output)
			all := append(append([]upgradefix.WriteRecord{}, stopped.Writes...), second.Writes...)
			assert.Empty(t, upgradefix.WriteProblems(all, upgradefix.WriteRules{}), "across the stop and the restart each file is one whole write: %v", upgradefix.WrittenPaths(all))
			assert.Equal(t, sortedCopy(upgradefix.WrittenPaths(first.Writes)), sortedCopy(upgradefix.WrittenPaths(all)),
				"a stop and a restart write every file exactly as often as an uninterrupted start (nothing written twice, nothing skipped)")
			final := trackedFiles(t, h)
			for rel, want := range refFinal {
				assert.JSONEq(t, string(want), string(final[rel]), "every stop point converges to the same end state: %s", rel)
			}
			row.state(t, h)
			assertCleanHome(t, h)
			if row.warn == nil {
				assert.Empty(t, upgradefix.UpgradeDiagnostics(append(append([]upgradefix.LogLine{}, stopped.Log...), second.Log...)),
					"<diagnostic> is none at the stopped start and at the restart")
			}
			assertFurtherStartWritesNothing(t, h, row.warn == nil)
		})
	}
}

// runD13Row18: stop after step A (agents new, Mia's notes Ask); before the next
// start notes is removed from W1 and the project skill todo is added; config old.
func runD13Row18(t *testing.T) {
	upgradefix.RequireStartSeams(t)
	h := seedOld(t)
	oldConfig := h.Read(t, upgradefix.ConfigRel)

	stepA := startHome(t, h, 0, upgradefix.StepsAgents)
	require.Zero(t, stepA.ExitCode, "step A alone must complete:\n%s", stepA.Output)
	assert.Equal(t, sortedCopy(upgradefix.AgentRels), sortedCopy(upgradefix.WrittenPaths(stepA.Writes)), "D13#18: step A writes the three agent records and nothing else")
	assert.Equal(t, oldConfig, h.Read(t, upgradefix.ConfigRel), "D13#18: config.json is still old after step A")
	assert.Equal(t, s110End.mia, miaOverrides(t, h),
		"D13#18 precondition: after step A Mia's notes override is Ask")

	h.RemoveProjectSkill(t, "notes")
	h.AddProjectSkill(t, "todo")
	second := startHome(t, h, 0, upgradefix.StepsAll)
	require.Zero(t, second.ExitCode, "the next start must complete:\n%s", second.Output)

	cfg := h.JSON(t, upgradefix.ConfigRel)
	sandbox := upgradefix.Child(cfg, "sandbox")
	assert.Equal(t, map[string]string{"plan": "deny", "deep-research": "deny", "project:w1/todo": "deny"},
		upgradefix.StringMap(upgradefix.Child(sandbox, "skill_policies")),
		"D13#18: todo is globally Deny (read from the old Skill: deny), the gone notes has no key: each file reads the inventory of its own write")
	assert.NotContains(t, upgradefix.StringMap(upgradefix.Child(sandbox, "skill_visibility")), "project:w1/notes", "D13#18: no level for the gone project skill")
	assert.Equal(t, map[string]string{"plan": "ask"}, miaOverrides(t, h), "D13#18: Mia's gone notes override is removed by the heal; no override for todo")
	assert.NotContains(t, upgradefix.WrittenPaths(second.Writes), upgradefix.JimRel, "D13#18: Jim's record is already new and is not written again")
	assert.NotContains(t, upgradefix.WrittenPaths(second.Writes), upgradefix.RayRel, "D13#18: Ray's record is already new and is not written again")
	assert.Empty(t, upgradefix.UpgradeDiagnostics(second.Log), "<diagnostic> is none")
	assertCleanHome(t, h)
	assertFurtherStartWritesNothing(t, h, true)
}

// miaOverrides is Mia's stored per-skill overrides (tools.skills.policies).
func miaOverrides(t *testing.T, h *upgradefix.Home) map[string]string {
	t.Helper()
	record := h.JSON(t, upgradefix.MiaRel)
	return upgradefix.StringMap(upgradefix.Child(upgradefix.Child(upgradefix.Child(record, "tools"), "skills"), "policies"))
}

func startHome(t *testing.T, h *upgradefix.Home, stopAt int, steps string) upgradefix.Result {
	t.Helper()
	return upgradefix.RunStart(t, upgradefix.Start{TestName: upgradeTestName, Home: h.Dir, StopAt: stopAt, Steps: steps})
}

// newFiles are the four files as the conversion writes them (a scratch start on
// the S-110 fixture), used as the "new" side of rows 3, 4, 5, 7 and 12. They are
// inputs only: every row's end state is asserted from the spec's values.
type newFiles struct{ config, mia, jim, ray string }

var scratchCache *newFiles

func scratchConverted(t *testing.T) newFiles {
	t.Helper()
	if scratchCache != nil {
		return *scratchCache
	}
	h := seedOld(t)
	res := startHome(t, h, 0, upgradefix.StepsAll)
	require.Zero(t, res.ExitCode, "scratch start (to obtain the new-shape files) must complete:\n%s", res.Output)
	assertEndState(t, h, s110End)
	out := newFiles{
		config: string(h.Read(t, upgradefix.ConfigRel)), mia: string(h.Read(t, upgradefix.MiaRel)),
		jim: string(h.Read(t, upgradefix.JimRel)), ray: string(h.Read(t, upgradefix.RayRel)),
	}
	scratchCache = &out
	return out
}

func trackedFiles(t *testing.T, h *upgradefix.Home) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, rel := range append([]string{upgradefix.ConfigRel}, upgradefix.AgentRels...) {
		out[rel] = h.Read(t, rel)
	}
	return out
}

func treeNames(t *testing.T, h *upgradefix.Home) []string {
	t.Helper()
	tree := upgradefix.ReadTree(t, h.Dir)
	names := make([]string, 0, len(tree))
	for name := range tree {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func sortedCopy(in []string) []string {
	out := slices.Clone(in)
	slices.Sort(out)
	return out
}

func assertRowWrites(t *testing.T, row d13Row, writes []upgradefix.WriteRecord) {
	t.Helper()
	paths := upgradefix.WrittenPaths(writes)
	count := func(rel string) int {
		n := 0
		for _, path := range paths {
			if path == rel {
				n++
			}
		}
		return n
	}
	for _, rel := range row.mustWrite {
		assert.Equal(t, 1, count(rel), "%s: %s is written exactly once by the complete start (all writes: %v)", row.name, rel, paths)
	}
	for _, rel := range row.mustNotWrite {
		assert.Zero(t, count(rel), "%s: %s is not written (all writes: %v)", row.name, rel, paths)
	}
}

// assertCrashState: after a stop before a write every file is whole, and is
// either still the original or already its final form (one atomic write per file).
func assertCrashState(t *testing.T, h *upgradefix.Home, originals, refFinal map[string][]byte) {
	t.Helper()
	for rel, current := range trackedFiles(t, h) {
		require.True(t, json.Valid(current), "C-19: after a stop %s is a whole JSON document, never a partial one", rel)
		isOriginal := bytes.Equal(current, originals[rel])
		isFinal := upgradefix.JSONEqual(current, refFinal[rel])
		assert.True(t, isOriginal || isFinal, "C-19: after a stop %s is either untouched or already its complete final form, never in between:\n%s", rel, current)
	}
}

// assertEndState asserts the S-110 end state (or a row's variant) from the files.
func assertEndState(t *testing.T, h *upgradefix.Home, want endState) {
	t.Helper()
	cfg := h.JSON(t, upgradefix.ConfigRel)
	sandbox := upgradefix.Child(cfg, "sandbox")
	assert.Equal(t, want.global, upgradefix.StringMap(upgradefix.Child(sandbox, "skill_policies")),
		"S-110: global skill permissions (the old global Skill: deny read from the old file, never inferred from the fixed Allow)")
	assert.Equal(t, "allow", upgradefix.Child(sandbox, "tool_policies")["Skill"], "C-6: the Skill tool is fixed Allow")
	assert.Equal(t, want.trust, sandbox["skill_trust"], "C-3: the old trust word is replaced in the same write")
	assert.Equal(t, "deny", upgradefix.Child(sandbox, "tool_policies")["edit_skill"], "an unrelated setting is kept")
	assert.Equal(t, "ask", upgradefix.Child(sandbox, "tool_policies")["bash"], "an unrelated setting is kept")
	assert.EqualValues(t, 3, upgradefix.Path(cfg, "agents", "defaults", "max_tool_iterations"), "an unrelated setting is kept")
	levels := upgradefix.StringMap(upgradefix.Child(sandbox, "tool_visibility"))
	assert.Equal(t, "full", levels["read_file"], "D7 row 1: one of the 36 tools starts Full")
	assert.Equal(t, "name_and_description", levels["serve_web"], "D7 row 2")
	assert.Equal(t, "hidden", levels["browser_evaluate"], "D7 row 3")
	skillLevels := upgradefix.StringMap(upgradefix.Child(sandbox, "skill_visibility"))
	for key := range want.global {
		assert.Equal(t, "name_and_description", skillLevels[key], "D7 row 14: every skill starts at Name and short description: %s", key)
	}

	for _, rel := range upgradefix.AgentRels {
		record := h.JSON(t, rel)
		assert.Equal(t, "deny", upgradefix.Child(upgradefix.Child(upgradefix.Child(record, "tools"), "builtin"), "policies")["edit_skill"], "%s: an unrelated per-agent value is kept", rel)
		overrides := upgradefix.StringMap(upgradefix.Child(upgradefix.Child(upgradefix.Child(record, "tools"), "skills"), "policies"))
		switch {
		case rel == upgradefix.MiaRel && want.mia != nil:
			assert.Equal(t, want.mia, overrides, "S-110: Mia's overrides come from her own record")
		case rel != upgradefix.MiaRel:
			assert.Empty(t, overrides, "S-110: %s had Skill: allow, which is removed, not copied: no skill override", rel)
		}
	}
}

// assertCleanHome asserts the clean end state of Scenario S-110 and that the
// unrelated file was never touched.
func assertCleanHome(t *testing.T, h *upgradefix.Home) {
	t.Helper()
	files := map[string][]byte{upgradefix.ConfigRel: h.Read(t, upgradefix.ConfigRel)}
	for _, rel := range upgradefix.AgentRels {
		files[rel] = h.Read(t, rel)
	}
	assert.Empty(t, upgradefix.CleanEndStateProblems(files, treeNames(t, h)), "S-110 clean end state")
	assert.Equal(t, upgradefix.UnrelatedContent, string(h.Read(t, upgradefix.UnrelatedRel)), "an unrelated file is never rewritten")
}

// assertFurtherStartWritesNothing: after the conversion a start makes no
// conversion or repair write (logs are not counted).
func assertFurtherStartWritesNothing(t *testing.T, h *upgradefix.Home, diagnosticNone bool) {
	t.Helper()
	before := upgradefix.ReadTree(t, h.Dir)
	third := startHome(t, h, 0, upgradefix.StepsAll)
	require.Zero(t, third.ExitCode, "a further start must complete:\n%s", third.Output)
	assert.Empty(t, upgradefix.WrittenPaths(third.Writes), "C-19, D7 row 15: a further start makes no conversion or repair write")
	assert.Empty(t, upgradefix.FilesUnchangedProblems(before, upgradefix.ReadTree(t, h.Dir), upgradefix.IgnoreLocksAndTemps),
		"C-19: no name, mode, byte or atomic same-bytes rewrite changes at a further start")
	if diagnosticNone {
		assert.Empty(t, upgradefix.UpgradeDiagnostics(third.Log), "a further start logs nothing about the conversion")
	}
}

// ---- instruments: the detectors and the disk observer can see what they are for ----

func assertUpgradeDetectorInstrument(t *testing.T) {
	t.Run("WriteProblems sees every shape the founder rule forbids", func(t *testing.T) {
		bad := []upgradefix.WriteRecord{
			{N: 1, Path: "config.json", Payload: []byte(`{"tools":{"manifest":{"compressed":true}},"sandbox":{"skill_trust":"warn_unverified"}}`)},
			{N: 2, Path: "config.json", Payload: []byte(`{"sandbox":`)},
			{N: 3, Path: "entities/.skill-permissions-upgrade-ledger.json", Payload: []byte(`{}`)},
			{N: 4, Path: "entities/agents/mia.json", Payload: []byte(`{"tools":{"builtin":{"policies":{"Skill":"ask"}}}}`)},
		}
		problems := strings.Join(upgradefix.WriteProblems(bad, upgradefix.WriteRules{}), "\n")
		for _, want := range []string{
			"write 1 to config.json still holds sandbox.skill_trust=warn_unverified",
			"write 1 to config.json still holds tools.manifest.compressed",
			"write 2 to config.json is not one whole JSON document",
			"write 3 is to a path named after the upgrade",
			"write 4 to entities/agents/mia.json still holds tools.builtin.policies.Skill",
			"config.json was written 2 times, at most 1 allowed",
		} {
			assert.Contains(t, problems, want, "positive control: the detector must report %q", want)
		}
		good := []upgradefix.WriteRecord{
			{N: 1, Path: "config.json", Payload: []byte(`{"sandbox":{"tool_policies":{"Skill":"allow"},"skill_trust":"ask"}}`)},
			{N: 2, Path: "entities/agents/mia.json", Payload: []byte(`{"tools":{"builtin":{"policies":{"edit_skill":"deny"}}}}`)},
		}
		assert.Empty(t, upgradefix.WriteProblems(good, upgradefix.WriteRules{}), "negative control: a clean sequence reports nothing")
		assert.Empty(t, upgradefix.WriteProblems(good[:1], upgradefix.WriteRules{MaxPerPath: map[string]int{"config.json": 2}}))
	})
	t.Run("CleanEndStateProblems sees an old key, a Skill value and an upgrade file", func(t *testing.T) {
		files := map[string][]byte{
			"config.json":              []byte(`{"sandbox":{"migrations":{"skill_permissions":"done"},"tool_policies":{"Skill":"deny"}},"tools":{"mcp":{"servers":{"s":{"deferred":true}}}}}`),
			"entities/agents/jim.json": []byte(`{"tools":{"builtin":{"policies":{"Skill":"allow"}}}}`),
		}
		names := []string{"config.json", "entities/.skill-permissions-upgrade-snapshot.done.json"}
		problems := strings.Join(upgradefix.CleanEndStateProblems(files, names), "\n")
		for _, want := range []string{"sandbox.migrations", "sandbox.tool_policies.Skill=deny", "tools.mcp.servers.s.deferred", "entities/agents/jim.json still holds tools.builtin.policies.Skill", "named after the upgrade"} {
			assert.Contains(t, problems, want, "positive control: %q", want)
		}
		clean := map[string][]byte{"config.json": []byte(`{"sandbox":{"tool_policies":{"Skill":"allow"},"skill_trust":"ask"}}`)}
		assert.Empty(t, upgradefix.CleanEndStateProblems(clean, []string{"config.json", "entities/agents/jim.json"}), "negative control")
	})
	t.Run("the name check looks past a workspace's own hidden evidence repository, and only past it", func(t *testing.T) {
		// The real workspace mount creates workspaces/<id>/work/.git/omnipus-gitevidence.marker.
		// That file is not an upgrade marker, so it must not fail the clean end state; any other
		// path that carries an upgrade word still must.
		evidence := "workspaces/w1/work/.git/omnipus-gitevidence.marker"
		clean := map[string][]byte{"config.json": []byte(`{}`)}
		assert.Empty(t, upgradefix.CleanEndStateProblems(clean, []string{"config.json", evidence}),
			"negative control: a marker file inside a .git folder is not named after the upgrade")
		for _, genuine := range []string{
			"workspaces/w1/work/upgrade-done",
			"workspaces/w1/work/omnipus.marker",
			"workspaces/w1/.github/upgrade-marker",
			"workspaces/w1/not.git/upgrade-marker",
			"entities/.skill-permissions-pending.json",
			"system/skill-ledger.json",
		} {
			problems := strings.Join(upgradefix.CleanEndStateProblems(clean, []string{"config.json", evidence, genuine}), "\n")
			assert.Contains(t, problems, genuine, "positive control: %q is named after the upgrade and must be reported", genuine)
			assert.NotContains(t, problems, evidence, "the evidence file is still not reported beside %q", genuine)
		}
		writes := []upgradefix.WriteRecord{{N: 1, Path: evidence, Payload: []byte(`x`)}, {N: 2, Path: "system/upgrade-done", Payload: []byte(`x`)}}
		got := strings.Join(upgradefix.WriteProblems(writes, upgradefix.WriteRules{}), "\n")
		assert.Contains(t, got, "write 2 is to a path named after the upgrade", "positive control for a write")
		assert.NotContains(t, got, "write 1 is to a path named after the upgrade", "negative control for a write inside .git")
	})
	t.Run("UpgradeDiagnostics keeps only Warn and Error lines about the conversion", func(t *testing.T) {
		lines := []upgradefix.LogLine{
			{Level: "warn", Raw: `{"level":"warn","message":"skill permissions: agent record entities/agents/ray.json is left as it is"}`},
			{Level: "error", Raw: `{"level":"error","message":"config.json: sandbox.skill_trust could not be written"}`},
			{Level: "info", Raw: `{"level":"info","message":"skill permissions: converted"}`},
			{Level: "warn", Raw: `{"level":"warn","message":"provider endpoint is slow"}`},
		}
		got := upgradefix.UpgradeDiagnostics(lines)
		require.Len(t, got, 2, "positive and negative control together: two topic lines of the right level, no info line, no unrelated warning")
		assert.Contains(t, got[0].Raw, "ray.json")
		assert.Contains(t, got[1].Raw, "skill_trust")
	})
}

// assertUpgradeLogInstrument is the positive control for the diagnostics
// column: lines the real production logger writes to its file sink at Warn and
// Error about the conversion are seen by the reader and the detector, an Info
// line and an unrelated Warn are not.
func assertUpgradeLogInstrument(t *testing.T) {
	path := filepath.Join(t.TempDir(), "instrument.jsonl")
	require.NoError(t, logger.EnableFileLogging(path))
	t.Cleanup(logger.DisableFileLogging)
	logger.WarnCF("skill permissions", "skill permissions: agent record entities/agents/ray.json is left as it is: instrument", map[string]any{"agent": "ray"})
	logger.ErrorCF("skill permissions", "config.json: sandbox.skill_trust could not be written: instrument", map[string]any{"file": "config.json"})
	logger.InfoC("skill permissions", "skill permissions: converted: instrument")
	logger.WarnC("providers", "provider endpoint is slow: instrument")
	logger.DisableFileLogging()

	lines := upgradefix.ReadLogFile(t, path)
	require.Len(t, lines, 4, "instrument: the file sink holds the four lines written: %v", lines)
	assert.Equal(t, []string{"warn", "error", "info", "warn"},
		[]string{lines[0].Level, lines[1].Level, lines[2].Level, lines[3].Level}, "instrument: the level of each real log line is read")
	assert.Contains(t, lines[0].Message, "ray.json", "instrument: the message of each real log line is read")
	diag := upgradefix.UpgradeDiagnostics(lines)
	require.Len(t, diag, 2, "instrument: exactly the Warn and the Error about the conversion are diagnostics: %v", diag)
	assert.Contains(t, diag[0].Raw, "ray.json")
	assert.Contains(t, diag[1].Raw, "skill_trust")
	assert.Len(t, upgradefix.LinesMentioning(lines, "warn", "ray"), 1, "instrument: a Warn is found by a word of its text")
}

func assertUpgradeDiskInstrument(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, "existing.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"marker":"before"}`), 0o600))
	before := upgradefix.ReadTree(t, home)
	require.NoError(t, os.WriteFile(filepath.Join(home, "new-unlisted-record.json"), []byte("ADDED-9Z"), 0o600))
	added := upgradefix.ReadTree(t, home)
	require.NotEqual(t, before.Digest(nil), added.Digest(nil), "instrument: a new unlisted path must be visible")
	require.NoError(t, os.WriteFile(path, []byte(`{"marker":"after"}`), 0o600))
	require.NotEqual(t, added.Digest(nil), upgradefix.ReadTree(t, home).Digest(nil), "instrument: changed existing bytes must be visible")
	object := upgradeReadObject(t, home, "existing.json")
	require.Equal(t, "after", object["marker"], "instrument: raw reader sees actual changed state")

	t.Run("a sidecar lock and a stray temp are not writes", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{}`), 0o600))
		quiet := upgradefix.ReadTree(t, dir)
		require.NoError(t, os.WriteFile(filepath.Join(dir, "config.json.lock"), nil, 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".tmp-1"), []byte("x"), 0o600))
		assert.Empty(t, upgradefix.FilesUnchangedProblems(quiet, upgradefix.ReadTree(t, dir), upgradefix.IgnoreLocksAndTemps))
		assert.NotEmpty(t, upgradefix.FilesUnchangedProblems(quiet, upgradefix.ReadTree(t, dir), nil), "without the filter the new files are visible")
	})
}

// upgradeTreeLinks lists the symlink entries of a fingerprint, sorted.
func upgradeTreeLinks(tree upgradefix.Tree) []string { return tree.Links() }

// assertUpgradeMountInstrument is the positive control for the whole-tree
// fingerprint on the fixture's real workspace mount (CHECK round 4 N22):
// workspace.CreateMount puts a symlink to the host project directory inside
// the home, so the observer has to account for that link as itself: never
// reject it (a correct upgrader leaves the protected mount intact), never
// follow it out of the home, and still see an unrelated file change or a
// replaced link. It runs the real fixture and no upgrader, so it is observed
// on today's product.
func assertUpgradeMountInstrument(t *testing.T) {
	t.Run("the real mount link is recorded as itself and not followed", func(t *testing.T) {
		h := upgradefix.SeedS110(t)
		mount := workspace.AllowedMountRoots(h.Dir, "w1")[0]
		tree := upgradefix.ReadTree(t, h.Dir)
		links := upgradeTreeLinks(tree)
		require.Len(t, links, 1, "instrument: the fixture's one real workspace mount is the tree's one symlink: %v", links)
		require.Equal(t, mount, string(tree[links[0]].Body), "instrument: the link is recorded with its own target text")
		for name, entry := range tree {
			require.False(t, strings.HasPrefix(name, links[0]+string(filepath.Separator)),
				"instrument: nothing behind the link enters the home fingerprint: %s", name)
			require.NotContains(t, string(entry.Body), "PROJECT-NOTES-9Z",
				"instrument: the mounted project's files are outside the home fingerprint: %s", name)
		}
		assert.Empty(t, upgradefix.FilesUnchangedProblems(tree, upgradefix.ReadTree(t, h.Dir), nil))
	})
	for _, change := range []struct {
		name string
		// digestSees is true when names, modes and bytes already show the
		// change; false when only the entry's own identity (inode) does, which
		// is what FilesUnchangedProblems' same-file check compares.
		digestSees bool
		apply      func(t *testing.T, home, link, mount string)
	}{
		{"an unrelated file's bytes change", true, func(t *testing.T, home, _, _ string) {
			require.NoError(t, os.WriteFile(filepath.Join(home, "unrelated", "retain.bin"), []byte("CHANGED-9Z\n"), 0o600))
		}},
		{"the mount link is retargeted", true, func(t *testing.T, _, link, _ string) {
			require.NoError(t, os.Remove(link))
			require.NoError(t, os.Symlink(t.TempDir(), link))
		}},
		{"the mount link is replaced by a regular file", true, func(t *testing.T, _, link, _ string) {
			require.NoError(t, os.Remove(link))
			require.NoError(t, os.WriteFile(link, []byte("not a link"), 0o600))
		}},
		{"the mount link is replaced by a new link to the same target", false, func(t *testing.T, _, link, mount string) {
			fresh := link + ".new"
			require.NoError(t, os.Symlink(mount, fresh))
			require.NoError(t, os.Rename(fresh, link)) // atomic replace: the new inode exists while the old one does
		}},
	} {
		t.Run("still sees: "+change.name, func(t *testing.T) {
			h := upgradefix.SeedS110(t)
			mount := workspace.AllowedMountRoots(h.Dir, "w1")[0]
			before := upgradefix.ReadTree(t, h.Dir)
			links := upgradeTreeLinks(before)
			require.Len(t, links, 1, "instrument: the fixture's one real workspace mount is the tree's one symlink: %v", links)
			change.apply(t, h.Dir, filepath.Join(h.Dir, links[0]), mount)
			after := upgradefix.ReadTree(t, h.Dir)
			problems := upgradefix.FilesUnchangedProblems(before, after, nil)
			require.NotEmpty(t, problems, "instrument: the change is visible to the observer")
			if !change.digestSees {
				require.Equal(t, before.Digest(nil), after.Digest(nil), "instrument: a same-target link has the same name, mode and target text")
				require.False(t, os.SameFile(before[links[0]].Info, after[links[0]].Info),
					"instrument: the replacement link's own identity differs from the original's")
			}
		})
	}
}

// ---- helpers kept for pkg/config tests that still read the old way (re-aimed in a later Part U step) ----

type upgradeDiskEntry struct {
	info fs.FileInfo
	body []byte
}

// readUpgradeTree fingerprints every path under home with the original
// observer (a symlink is recorded as itself and never followed).
func readUpgradeTree(t testing.TB, home string) map[string]upgradeDiskEntry {
	t.Helper()
	out := map[string]upgradeDiskEntry{}
	for name, entry := range upgradefix.ReadTree(t, home) {
		out[name] = upgradeDiskEntry{entry.Info, entry.Body}
	}
	return out
}

func upgradeTreeDigest(tree map[string]upgradeDiskEntry) [32]byte {
	keys := make([]string, 0, len(tree))
	for key := range tree {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	hash := sha256.New()
	for _, key := range keys {
		entry := tree[key]
		fmt.Fprintf(hash, "%q:%o:%d:", key, entry.info.Mode(), len(entry.body))
		hash.Write(entry.body)
	}
	return [32]byte(hash.Sum(nil))
}

func assertUpgradeTreeUnchanged(t testing.TB, before, after map[string]upgradeDiskEntry) {
	t.Helper()
	require.Equal(t, upgradeTreeDigest(before), upgradeTreeDigest(after), "C-19: no bytes, names or modes change after done")
	for name, old := range before {
		current, ok := after[name]
		require.True(t, ok)
		assert.True(t, os.SameFile(old.info, current.info), "C-19: no same-bytes atomic rewrite of %s", name)
		assert.Equal(t, old.info.ModTime(), current.info.ModTime(), "C-19: no same-inode rewrite of %s", name)
	}
}

func upgradeReadObject(t testing.TB, home, relative string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, relative))
	require.NoError(t, err, "read actual persisted %s", relative)
	var object map[string]any
	require.NoError(t, json.Unmarshal(raw, &object), "parse actual persisted %s", relative)
	return object
}

func upgradeChildObject(t testing.TB, parent map[string]any, key string) map[string]any {
	t.Helper()
	value, ok := parent[key].(map[string]any)
	require.True(t, ok, "actual object must carry %s", key)
	return value
}

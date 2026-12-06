//go:build goolm && stdjson

package config_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/skillperm"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/require"
)

// Kit of test 75 (TestSelfHeal_AuxiliaryWorkAfterNoOp). Nothing here is an
// oracle: every expected value of the rows comes from the spec text named in
// the row. What the kit gives the rows:
//
//   - a settled data folder (the current-shape fixture below, then one real
//     start of it) and the file readers the rows compare;
//   - a real stop: a start that the write seam ends before a chosen atomic
//     write (tests/helpers/upgradefix), found by running a twin folder to the
//     end first, so the stop lands on a write that follows config.json's
//     replace and the row asserts which file it landed before;
//   - a parked reconcile in a real child process: skillperm.HealConfigFile
//     whose release of config.json's writer lock waits for the parent. The
//     lock release is the first thing after the config.json part of the heal,
//     and the effects run after it, so the child stands exactly between the
//     two. It must be a separate process because fileutil.WithFlock runs the
//     unlock seam while config.UpdateConfigFile still holds config.json's
//     in-process mutex: a second reconcile in the same process would wait
//     for the parked one;
//   - the other writers the interleavings need: Mia's record through its own
//     lock (agentstore.Store.UpdateRaw), the project folder, an installed
//     built-in, a second reconcile in the parent.
//
// The barrier is observed, never assumed: the child writes a marker file from
// inside the seam, the parent reads the files while the child is still alive,
// and the control rows show that the same barrier lets the effect run once it
// is released.

const ahTestName = "TestSelfHeal_AuxiliaryWorkAfterNoOp"

const (
	ahParkFlag   = "--self-heal-park-child"
	ahEnvHome    = "AH_HOME"
	ahEnvMarker  = "AH_MARKER"
	ahEnvRelease = "AH_RELEASE"
	ahEnvLog     = "AH_LOG"
)

const (
	// ahBarrierWait bounds the wait for a child to reach the barrier (a child
	// is a whole test binary starting up); a miss is reported with its output.
	ahBarrierWait = 60 * time.Second
	// ahHold is the longest a parked child waits for its release before it
	// fails, so a failed row never leaves a process behind.
	ahHold = 2 * time.Minute
	// ahFinishWait bounds the wait for a released child to end.
	ahFinishWait = 60 * time.Second
)

const (
	// ahProjectKey is the project skill key of the fixture (W1's folder holds
	// the project skill notes).
	ahProjectKey = "project:w1/notes"
	// ahKnownRel is the record the heal grows.
	ahKnownRel = "system/known-builtin-skills.json"
)

// Built-in skills the rows install. Each one is shipped in the binary
// (pkg/skills/embedded; ahRequireShipped checks it) and none is part of the
// fixture's folder, so installing one is the arrival of a built-in shipped by
// a newer release. K, X and Y are the names of the spec's interleavings (b)
// and (d).
const (
	ahBuiltinK = "verify"
	ahBuiltinX = "interview"
	ahBuiltinY = "orchestrate"
)

var ahIdentity = map[string]string{
	ahBuiltinK: "aaaaaaaa-0000-4000-8000-00000000000a",
	ahBuiltinX: "aaaaaaaa-0000-4000-8000-00000000000b",
	ahBuiltinY: "aaaaaaaa-0000-4000-8000-00000000000c",
}

// ---------------------------------------------------------------------------
// Data folders.

// ahUse points the in-process pieces of the product (workspace records) at
// the folder of the row. ahSeedCurrent already does it; a row that builds a
// second folder calls it again for the folder it goes on with.
func ahUse(t *testing.T, h *upgradefix.Home) {
	t.Helper()
	t.Setenv(config.EnvHome, h.Dir)
}

func ahRequireShipped(t *testing.T, slugs ...string) {
	t.Helper()
	require.Subset(t, skills.DefaultSkillNames(), slugs, "premise: the binary ships these built-in skills (pkg/skills/embedded)")
}

// The files of the fixture, literal and in the shape every file is stored in
// now (row 75: "fresh-install fixtures, founder Q39 A"; no older shape is
// converted any more, so none is seeded). They are never marshalled from
// production structs: a struct round trip could erase an exact stored value.
//
// config.json stores a global Deny for the two installed built-ins and for the
// project skill key, and no level of any kind, so the first start's heal has
// work to do (the levels, the known-builtins record). Mia stores her own
// overrides, Ask for plan and for the project key; Jim and Ray store none.
const (
	ahConfigJSON = `{"version":1,"agents":{"defaults":{"max_tool_iterations":3}},"sandbox":{"tool_policies":{"Skill":"allow","bash":"ask","edit_skill":"deny"},"skill_policies":{"plan":"deny","deep-research":"deny","project:w1/notes":"deny"},"god_mode":false},"tools":{"mcp":{"discovery":{"enabled":true},"servers":{}}}}`
	ahMiaJSON    = `{"id":"mia","name":"Mia","skills":["plan"],"skill_grants":{"plan":"` + upgradefix.PlanIdentity + `"},"tools":{"skills":{"policies":{"plan":"ask","project:w1/notes":"ask"}}}}`
	ahJimJSON    = `{"id":"jim","name":"Jim","skills":["deep-research"],"skill_grants":{"deep-research":"` + upgradefix.DeepResearchIdentity + `"}}`
	ahRayJSON    = `{"id":"ray","name":"Ray","skills":[]}`
)

// ahSeedCurrent writes the fixture folder: the four files above, the installed
// skills plan and deep-research (each with its identity file), workspace W1
// (Mia in its core team) with a real mounted project folder that holds the
// project skill notes, and one unrelated file no heal may touch. t.Setenv
// points OMNIPUS_HOME at the folder for the in-process pieces of the fixture
// (workspace records).
func ahSeedCurrent(t *testing.T) *upgradefix.Home {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	h := &upgradefix.Home{Dir: dir}
	h.Write(t, upgradefix.ConfigRel, ahConfigJSON)
	h.Write(t, upgradefix.MiaRel, ahMiaJSON)
	h.Write(t, upgradefix.JimRel, ahJimJSON)
	h.Write(t, upgradefix.RayRel, ahRayJSON)
	h.InstallSkill(t, "plan", upgradefix.PlanIdentity)
	h.InstallSkill(t, "deep-research", upgradefix.DeepResearchIdentity)
	h.Write(t, upgradefix.UnrelatedRel, upgradefix.UnrelatedContent)
	h.SeedWorkspaceW1(t)
	return h
}

// ahConverged seeds the fixture and runs one real start on it, which settles
// the folder: the heal adds the levels and the known-builtins record. It then
// checks the values the fixture stores (plan, deep-research and the project key
// are globally Deny; Mia's overrides for plan and the project key are Ask) as
// the premise of the row: a start that changed one of them would make every
// later comparison read a different folder.
func ahConverged(t *testing.T) *upgradefix.Home {
	t.Helper()
	h := ahSeedCurrent(t)
	res := upgradefix.RunStart(t, upgradefix.Start{TestName: ahTestName, Home: h.Dir})
	require.Zero(t, res.ExitCode, "the first start of the fixture folder must complete:\n%s", res.Output)
	for _, key := range []string{"plan", "deep-research", ahProjectKey} {
		require.Equal(t, "deny", ahPolicies(t, h)[key], "premise (the fixture's stored value): %s is globally Deny", key)
	}
	require.Equal(t, map[string]string{"plan": "ask", ahProjectKey: "ask"}, ahMia(t, h),
		"premise (the fixture's stored value): Mia's overrides for plan and the project key are Ask")
	return h
}

// ahWork is the repair a settled folder is left with after a change: the
// project key is gone (the agent-record cleanup has work) and/or a built-in
// skill was installed later (known-builtin-skills.json has to grow).
type ahWork struct {
	Gone    bool
	Builtin string
}

var (
	ahGoneOnly    = ahWork{Gone: true}
	ahBuiltinOnly = ahWork{Builtin: ahBuiltinK}
	ahBothWork    = ahWork{Gone: true, Builtin: ahBuiltinK}
)

func ahInstall(t *testing.T, h *upgradefix.Home, slug string) {
	t.Helper()
	ahRequireShipped(t, slug)
	h.InstallSkill(t, slug, ahIdentity[slug])
}

// apply makes the change on a settled folder.
func (w ahWork) apply(t *testing.T, h *upgradefix.Home) {
	t.Helper()
	if w.Gone {
		h.RemoveProjectSkill(t, "notes")
	}
	if w.Builtin != "" {
		ahInstall(t, h, w.Builtin)
	}
}

// paths are the effect files that are left to do after config.json's replace.
func (w ahWork) paths() []string {
	var out []string
	if w.Builtin != "" {
		out = append(out, ahKnownRel)
	}
	if w.Gone {
		out = append(out, upgradefix.MiaRel)
	}
	return out
}

// ---------------------------------------------------------------------------
// Readers and the state checks the rows share.

func ahMap(t *testing.T, h *upgradefix.Home, rel string, keys ...string) map[string]string {
	t.Helper()
	object, _ := upgradefix.Path(h.JSON(t, rel), keys...).(map[string]any)
	return upgradefix.StringMap(object)
}

// ahPolicies and ahVisibility are config.json's two skill maps.
func ahPolicies(t *testing.T, h *upgradefix.Home) map[string]string {
	t.Helper()
	return ahMap(t, h, upgradefix.ConfigRel, "sandbox", "skill_policies")
}

func ahVisibility(t *testing.T, h *upgradefix.Home) map[string]string {
	t.Helper()
	return ahMap(t, h, upgradefix.ConfigRel, "sandbox", "skill_visibility")
}

// ahMia is Mia's own skill overrides.
func ahMia(t *testing.T, h *upgradefix.Home) map[string]string {
	t.Helper()
	return ahMap(t, h, upgradefix.MiaRel, "tools", "skills", "policies")
}

// ahKnownSet lists the shipped built-ins named anywhere in the known-builtins
// record, sorted. The spec fixes what the record holds (the built-ins healed
// in a run) and not how the file is laid out, so every string of the document
// is looked at, keys and values alike. nil means the file does not exist.
func ahKnownSet(t *testing.T, h *upgradefix.Home) []string {
	t.Helper()
	if !h.Exists(ahKnownRel) {
		return nil
	}
	var doc any
	require.NoError(t, json.Unmarshal(h.Read(t, ahKnownRel), &doc), "%s must be one JSON document", ahKnownRel)
	shipped := skills.DefaultSkillNames()
	found := []string{}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			if slices.Contains(shipped, x) {
				found = append(found, x)
			}
		case []any:
			for _, element := range x {
				walk(element)
			}
		case map[string]any:
			for key, element := range x {
				walk(key)
				walk(element)
			}
		}
	}
	walk(doc)
	slices.Sort(found)
	return slices.Compact(found)
}

// ahRequireConfigRight is the config.json part of the work, done: a gone
// project key is out of both maps, and a built-in installed later holds the
// new-release Allow at the starting visibility (line 154 of the spec: Allow
// for a built-in shipped by a newer release; name_and_description for a key
// with no stored level).
func ahRequireConfigRight(t *testing.T, h *upgradefix.Home, w ahWork) {
	t.Helper()
	if w.Gone {
		require.NotContains(t, ahPolicies(t, h), ahProjectKey, "config.json no longer holds the gone project key in skill_policies")
		require.NotContains(t, ahVisibility(t, h), ahProjectKey, "config.json no longer holds the gone project key in skill_visibility")
	}
	if w.Builtin != "" {
		require.Equal(t, "allow", ahPolicies(t, h)[w.Builtin], "config.json gives the built-in %s installed later the new-release Allow", w.Builtin)
		require.Equal(t, "name_and_description", ahVisibility(t, h)[w.Builtin], "config.json gives %s the starting visibility", w.Builtin)
	}
}

// ahRequireCleanup reads the agent-record effect: done means the gone project
// key left Mia's record and plan stays; not done means her record still holds
// both overrides exactly as the first start left them.
func ahRequireCleanup(t *testing.T, h *upgradefix.Home, done bool) {
	t.Helper()
	want := map[string]string{"plan": "ask", ahProjectKey: "ask"}
	what := "the agent-record cleanup has not run: Mia still holds the gone key"
	if done {
		want = map[string]string{"plan": "ask"}
		what = "the agent-record cleanup has run: only the gone key left Mia's record"
	}
	require.Equal(t, want, ahMia(t, h), what)
}

// ahRequireGrowth reads the known-builtins effect for one built-in.
func ahRequireGrowth(t *testing.T, h *upgradefix.Home, slug string, done bool) {
	t.Helper()
	known := ahKnownSet(t, h)
	require.Subset(t, known, []string{"deep-research", "plan"}, "the record never loses a built-in it already held")
	if done {
		require.Contains(t, known, slug, "known-builtin-skills.json has grown by %s", slug)
	} else {
		require.NotContains(t, known, slug, "known-builtin-skills.json has not grown by %s yet", slug)
	}
}

// ahRequireWorkState reads the whole state of the work: config.json is right,
// and each effect is done when its file is in done.
func ahRequireWorkState(t *testing.T, h *upgradefix.Home, w ahWork, done []string) {
	t.Helper()
	ahRequireConfigRight(t, h, w)
	if w.Gone {
		ahRequireCleanup(t, h, slices.Contains(done, upgradefix.MiaRel))
	}
	if w.Builtin != "" {
		ahRequireGrowth(t, h, w.Builtin, slices.Contains(done, ahKnownRel))
	}
}

// ahRequireSameFinalState compares the files a start settles, as values, with
// those of the folder that was brought to the same point by one uninterrupted
// start: a stop and a restart, or two recoveries, must end where one run ends.
func ahRequireSameFinalState(t *testing.T, got, want *upgradefix.Home) {
	t.Helper()
	for _, rel := range []string{upgradefix.ConfigRel, upgradefix.JimRel, upgradefix.MiaRel, upgradefix.RayRel, ahKnownRel} {
		require.Equal(t, want.Exists(rel), got.Exists(rel), "%s exists in both folders", rel)
		if !want.Exists(rel) {
			continue
		}
		require.True(t, upgradefix.JSONEqual(got.Read(t, rel), want.Read(t, rel)),
			"%s differs from the same work done by one uninterrupted start:\n got: %s\nwant: %s", rel, got.Read(t, rel), want.Read(t, rel))
	}
}

// ahCanonical resolves the folder part of a path, so a path the seam reports
// compares with the one the row built even when the temp folder is a link.
func ahCanonical(path string) string {
	dir, base := filepath.Split(filepath.Clean(path))
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return filepath.Join(dir, base)
}

// ahExcept is the filter of a comparison that lets only the named files
// change: it ignores sidecar locks and temp files, as every no-write
// comparison does, and the named files, which the step is allowed to write.
func ahExcept(rels ...string) func(rel string) bool {
	return func(rel string) bool { return upgradefix.IgnoreLocksAndTemps(rel) || slices.Contains(rels, rel) }
}

// ---------------------------------------------------------------------------
// A real stop between config.json's replace and an effect.

// ahStopPoint is one atomic write of a start that the write seam ends the
// process before. Before and After are the paths of the writes of an
// uninterrupted start of the same folder, split at that write.
type ahStopPoint struct {
	N        int
	Path     string
	Before   []string
	After    []string
	Finished *upgradefix.Home
}

// ahFinishedTwin builds a settled folder, makes the change and runs one real
// start to the end on it: the state the work leads to when nothing stops it.
func ahFinishedTwin(t *testing.T, w ahWork) (*upgradefix.Home, upgradefix.Result) {
	t.Helper()
	twin := ahConverged(t)
	w.apply(t, twin)
	full := upgradefix.RunStart(t, upgradefix.Start{TestName: ahTestName, Home: twin.Dir})
	require.Zero(t, full.ExitCode, "the uninterrupted twin start must complete:\n%s", full.Output)
	return twin, full
}

// ahDiscoverStop runs the twin and returns the stop point of the effect-th
// effect (1-based) after config.json's replace. It fails unless the twin
// replaced config.json first and then wrote exactly the effect files the work
// names: a changed write order is a red of the row, not a silent change of
// what it tests.
func ahDiscoverStop(t *testing.T, w ahWork, effect int) ahStopPoint {
	t.Helper()
	twin, full := ahFinishedTwin(t, w)
	paths := upgradefix.WrittenPaths(full.Writes)
	require.NotEmpty(t, paths, "instrument: the twin start made no write")
	require.Equal(t, upgradefix.ConfigRel, paths[0], "instrument: the twin start replaces config.json first; it wrote %v", paths)
	require.ElementsMatch(t, w.paths(), paths[1:], "instrument: after config.json the twin start wrote exactly the effect files; it wrote %v", paths)
	require.True(t, effect >= 1 && effect <= len(w.paths()), "instrument: effect %d of %d", effect, len(w.paths()))
	return ahStopPoint{
		N: full.Writes[effect].N, Path: paths[effect],
		Before: slices.Clone(paths[:effect]), After: slices.Clone(paths[effect:]), Finished: twin,
	}
}

// ahStopAt builds the row's folder (settled, then the change) and runs one
// real start that the write seam ends before the stop point. It returns the
// folder and its fingerprint from just before that start. It fails unless the
// process ended at the seam, before the intended file, after exactly the
// writes of the twin that precede it.
func ahStopAt(t *testing.T, w ahWork, point ahStopPoint) (*upgradefix.Home, upgradefix.Tree) {
	t.Helper()
	h := ahConverged(t)
	w.apply(t, h)
	before := upgradefix.ReadTree(t, h.Dir)
	stop := upgradefix.RunStart(t, upgradefix.Start{TestName: ahTestName, Home: h.Dir, StopAt: point.N})
	require.Equal(t, upgradefix.StopExitCode, stop.ExitCode, "the start must end at the write seam:\n%s", stop.Output)
	require.NotNil(t, stop.Stopped, "instrument: no write was stopped")
	require.Equal(t, point.Path, stop.Stopped.Path, "instrument: the stop must land before %s", point.Path)
	require.Equal(t, point.Before, upgradefix.WrittenPaths(stop.Writes), "instrument: before the stop the start made the writes of the twin that precede it")
	return h, before
}

// ahRestart runs one real start with no stop and returns it, completed.
func ahRestart(t *testing.T, h *upgradefix.Home) upgradefix.Result {
	t.Helper()
	res := upgradefix.RunStart(t, upgradefix.Start{TestName: ahTestName, Home: h.Dir})
	require.Zero(t, res.ExitCode, "the next start must complete:\n%s", res.Output)
	return res
}

// ahRequireNothingLeft runs one more real start and asserts that it makes no
// write and changes no file: the work is finished, not repeated.
func ahRequireNothingLeft(t *testing.T, h *upgradefix.Home) {
	t.Helper()
	before := upgradefix.ReadTree(t, h.Dir)
	res := ahRestart(t, h)
	require.Empty(t, upgradefix.WrittenPaths(res.Writes), "a further start makes no repair write")
	require.Empty(t, upgradefix.FilesUnchangedProblems(before, upgradefix.ReadTree(t, h.Dir), upgradefix.IgnoreLocksAndTemps), "a further start changes no file")
}

// ahRequireRestartFinishedTheRest asserts what the next start did: it wrote
// exactly the effect files the stop left over (the order is not asserted) and
// no other file, config.json included, was written, replaced or touched.
func ahRequireRestartFinishedTheRest(t *testing.T, h *upgradefix.Home, afterStop upgradefix.Tree, restart upgradefix.Result, point ahStopPoint) {
	t.Helper()
	require.ElementsMatch(t, point.After, upgradefix.WrittenPaths(restart.Writes),
		"the restart writes exactly the effects the stop left over, and no config.json replace")
	require.Empty(t, upgradefix.FilesUnchangedProblems(afterStop, upgradefix.ReadTree(t, h.Dir), ahExcept(point.After...)),
		"the restart changes no file but the effects the stop left over")
}

// ---------------------------------------------------------------------------
// A reconcile parked between the config.json part and the effects.

func ahIsParkChild() bool { return slices.Contains(os.Args, ahParkFlag) }

// ahRunParkChild is the child branch of the dispatcher: one reconcile,
// skillperm.HealConfigFile (what GET /skills and the boot call). The first
// release of config.json's writer lock is the heal's own, and the effects run
// after it. The unlock seam writes the marker, then waits for the release
// file; it returns nil so the effects run.
func ahRunParkChild(t *testing.T) {
	t.Helper()
	home, marker, release := os.Getenv(ahEnvHome), os.Getenv(ahEnvMarker), os.Getenv(ahEnvRelease)
	if home == "" || marker == "" || release == "" {
		t.Fatal("park child: the data folder, marker or release path is missing")
	}
	t.Setenv(config.EnvHome, home)
	require.NoError(t, logger.EnableFileLogging(os.Getenv(ahEnvLog)))
	t.Cleanup(logger.DisableFileLogging)
	configPath := filepath.Join(home, upgradefix.ConfigRel)
	lockPath := ahCanonical(fileutil.SidecarLockPath(configPath))
	var parked atomic.Bool
	restore := fileutil.SetUnlockFaultForTest(func(path string) error {
		if ahCanonical(path) != lockPath || !parked.CompareAndSwap(false, true) {
			return nil
		}
		if err := os.WriteFile(marker, []byte("parked\n"), 0o600); err != nil {
			return fmt.Errorf("park child: write the marker: %w", err)
		}
		for deadline := time.Now().Add(ahHold); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			if _, err := os.Stat(release); err == nil {
				return nil
			}
		}
		return fmt.Errorf("park child: not released within %v", ahHold)
	})
	t.Cleanup(restore)
	if _, _, err := skillperm.HealConfigFile(configPath); err != nil {
		t.Errorf("park child: skillperm.HealConfigFile returned an error: %v", err)
	}
	if !parked.Load() {
		t.Error("park child: the reconcile never released config.json's writer lock, so it never reached the barrier")
	}
}

// ahParked is one parked child as the parent sees it.
type ahParked struct {
	cmd     *exec.Cmd
	marker  string
	release string
	logPath string
	output  *bytes.Buffer
	done    chan struct{}
	exit    int
	relOnce sync.Once
	relErr  error
}

// ahStartParked starts a child that runs one reconcile of the folder and
// parks it at the release of config.json's writer lock. The cleanup lets it
// go and, failing that, ends it, so no row leaves a process behind.
func ahStartParked(t *testing.T, home string) *ahParked {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err, "locate the test binary")
	dir := t.TempDir()
	p := &ahParked{
		marker: filepath.Join(dir, "marker"), release: filepath.Join(dir, "release"),
		logPath: filepath.Join(dir, "child.log"), output: &bytes.Buffer{}, done: make(chan struct{}),
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	p.cmd = exec.CommandContext(ctx, exe, "-test.run=^"+ahTestName+"$", "-test.v", "--", ahParkFlag)
	p.cmd.Env = append(os.Environ(),
		ahEnvHome+"="+home, ahEnvMarker+"="+p.marker, ahEnvRelease+"="+p.release, ahEnvLog+"="+p.logPath)
	p.cmd.Stdout, p.cmd.Stderr = p.output, p.output
	require.NoError(t, p.cmd.Start(), "start the parked child")
	go func() {
		defer close(p.done)
		err := p.cmd.Wait()
		var exit *exec.ExitError
		switch {
		case err == nil:
		case errors.As(err, &exit):
			p.exit = exit.ExitCode()
		default:
			p.exit = -1
		}
	}()
	t.Cleanup(func() {
		_ = p.Release()
		select {
		case <-p.done:
		case <-time.After(15 * time.Second):
			_ = p.cmd.Process.Kill()
			<-p.done
		}
		cancel()
	})
	return p
}

// dump ends the child if it still runs and returns its output.
func (p *ahParked) dump() string {
	_ = p.cmd.Process.Kill()
	<-p.done
	return p.output.String()
}

// Alive reports whether the child process is still running.
func (p *ahParked) Alive() bool {
	select {
	case <-p.done:
		return false
	default:
		return true
	}
}

// WaitParked blocks until the child wrote its marker from inside the unlock
// seam: config.json's writer lock is released and the effects have not begun.
func (p *ahParked) WaitParked(t *testing.T, what string) {
	t.Helper()
	deadline := time.After(ahBarrierWait)
	for {
		if _, err := os.Stat(p.marker); err == nil {
			return
		}
		select {
		case <-p.done:
			t.Fatalf("%s: the child ended (exit %d) before it parked at the release of config.json's lock.\n%s", what, p.exit, p.output.String())
		case <-deadline:
			t.Fatalf("%s: the child did not park within %v.\n%s", what, ahBarrierWait, p.dump())
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// Release lets the parked child go on (idempotent).
func (p *ahParked) Release() error {
	p.relOnce.Do(func() { p.relErr = os.WriteFile(p.release, []byte("go\n"), 0o600) })
	return p.relErr
}

// Finish waits for the released child to end and returns its exit code.
func (p *ahParked) Finish(t *testing.T) int {
	t.Helper()
	select {
	case <-p.done:
		return p.exit
	case <-time.After(ahFinishWait):
		t.Fatalf("the released child did not finish within %v.\n%s", ahFinishWait, p.dump())
		return -1
	}
}

// ErrorLines are the Error lines of the child's log.
func (p *ahParked) ErrorLines(t *testing.T) []upgradefix.LogLine {
	t.Helper()
	return upgradefix.LinesMentioning(upgradefix.ReadLogFile(t, p.logPath), "error")
}

// ahRequireFinished releases the child and asserts that it ended normally
// with no Error line: the effects finished, none reported a failure.
func ahRequireFinished(t *testing.T, p *ahParked, what string) {
	t.Helper()
	require.NoError(t, p.Release())
	code := p.Finish(t)
	require.Zero(t, code, "%s must end normally:\n%s", what, p.output.String())
	require.Empty(t, p.ErrorLines(t), "%s logged an Error line", what)
}

// ---------------------------------------------------------------------------
// The other writers.

// ahStoreMiaOverrides stores values in Mia's skill overrides the way any
// other writer of her record does: inside the record's own lock
// (agentstore.Store.UpdateRaw), over the record as stored.
func ahStoreMiaOverrides(t *testing.T, h *upgradefix.Home, values map[string]string) {
	t.Helper()
	written, err := agentstore.New(h.Dir).UpdateRaw("mia", func(stored []byte) ([]byte, error) {
		doc := upgradefix.ParseObject(t, upgradefix.MiaRel, stored)
		for key, value := range values {
			upgradefix.Set(doc, value, "tools", "skills", "policies", key)
		}
		return json.MarshalIndent(doc, "", "  ")
	})
	require.NoError(t, err, "the other writer stores Mia's overrides")
	require.True(t, written, "the other writer's values must reach Mia's record")
}

// ---------------------------------------------------------------------------
// In-process seams.

// ahWriteRecorder records the path of every atomic write that reaches the
// write seam and, when it was given a target, fails every write of that file
// before its rename.
type ahWriteRecorder struct {
	mu       sync.Mutex
	target   string
	cause    error
	paths    []string
	failures int
	restore  func()
	once     sync.Once
}

func ahInstallWriteSeam(t *testing.T, target string, cause error) *ahWriteRecorder {
	t.Helper()
	w := &ahWriteRecorder{cause: cause}
	if target != "" {
		w.target = ahCanonical(target)
	}
	w.restore = fileutil.SetWriteFaultForTest(func(path string, _ []byte) error {
		w.mu.Lock()
		defer w.mu.Unlock()
		canonical := ahCanonical(path)
		w.paths = append(w.paths, canonical)
		if w.target != "" && canonical == w.target {
			w.failures++
			return w.cause
		}
		return nil
	})
	t.Cleanup(w.Lift)
	return w
}

// ahWatchWrites records every atomic write and fails none.
func ahWatchWrites(t *testing.T) *ahWriteRecorder { t.Helper(); return ahInstallWriteSeam(t, "", nil) }

// ahFailConfigWrites records every atomic write and fails every write of
// config.json with cause.
func ahFailConfigWrites(t *testing.T, configPath string, cause error) *ahWriteRecorder {
	t.Helper()
	return ahInstallWriteSeam(t, configPath, cause)
}

// Lift removes the seam (idempotent).
func (w *ahWriteRecorder) Lift() { w.once.Do(w.restore) }

// TakeRel returns the writes recorded so far, as paths relative to the data
// folder, and clears the record.
func (w *ahWriteRecorder) TakeRel(home string) []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	base := ahCanonical(home)
	out := make([]string, 0, len(w.paths))
	for _, path := range w.paths {
		rel, err := filepath.Rel(base, path)
		if err != nil {
			rel = path
		}
		out = append(out, filepath.ToSlash(rel))
	}
	w.paths = nil
	return out
}

// Failures counts the writes the seam failed.
func (w *ahWriteRecorder) Failures() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.failures
}

// ahUnlockFault fails the release of config.json's writer lock once.
type ahUnlockFault struct {
	fired   atomic.Int32
	restore func()
	once    sync.Once
}

func ahFailConfigUnlockOnce(t *testing.T, configPath string, cause error) *ahUnlockFault {
	t.Helper()
	lockPath := ahCanonical(fileutil.SidecarLockPath(configPath))
	f := &ahUnlockFault{}
	f.restore = fileutil.SetUnlockFaultForTest(func(path string) error {
		if ahCanonical(path) == lockPath && f.fired.CompareAndSwap(0, 1) {
			return cause
		}
		return nil
	})
	t.Cleanup(f.Lift)
	return f
}

// Lift removes the seam (idempotent).
func (f *ahUnlockFault) Lift() { f.once.Do(f.restore) }

// Fired counts the releases the seam failed (0 or 1).
func (f *ahUnlockFault) Fired() int { return int(f.fired.Load()) }

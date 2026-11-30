//go:build goolm && stdjson

package config_test

import (
	"errors"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/skillperm"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/require"
)

// TestSelfHeal_AuxiliaryWorkAfterNoOp is test 75 of the Skills & Tools
// redesign spec (frozen spec a6fff3715, the Test table section, row 75;
// Scenario S-137; requirements R3-04 and W4-02, revisions 6 and 7). It runs on
// the row's "fresh-install fixtures, founder Q39 A": files in the shape every
// file is stored in now, one real start to settle them (ahConverged in the
// kit), and no older shape anywhere. The self-heal does two things outside
// config.json: it grows system/known-builtin-skills.json and it removes gone
// project keys from agent records. What the spec fixes about them (the
// lock-order paragraph, and row 75 of the test table):
//
//   - when they run: they are idempotent and run after UpdateConfigFile
//     returned without an error, whether it committed or found nothing to
//     change; "so a stop between the config.json replace and either effect is
//     finished at the next reconcile, which finds config.json already right";
//     "they never run after a failed config.json write, and neither is
//     described as rolled back";
//   - what they read: "Each effect is fresh when it runs (revision 6, W4-02);
//     nothing computed before is replayed"; the cleanup removes only the
//     project keys still gone inside the record's own lock, and "a key whose
//     skill came back, or an override another writer stored meanwhile, stays";
//     the record grows by a locked read and union, and "it never writes a set
//     smaller than or older than the stored one";
//   - what counts as new: "never every built-in this process ships, so a
//     shipped built-in whose folder is installed later still counts as new and
//     gets the new-release Allow of C-2".
//
// Row 75 names the means: "stop via fileutil.SetWriteFaultForTest parking,
// then process restart, between the config.json replace and each auxiliary
// effect", and the interleavings, "each with an observed barrier between the
// config completion and the effect":
//
//	(a) reconcile sees project key K gone and parks before the cleanup; the folder returns and another writer stores Mia's override for K; the cleanup then keeps K
//	(b) reconcile A will add {K, X} and parks; reconcile B writes {K, X, Y}; A resumes: the stored set is a superset of {K, X, Y}
//	(c) two no-op recoveries at once both finish, and the result equals one recovery
//	(d) revision 7 (R5-02): the binary ships built-in Y whose folder is not installed; a no-op heal runs and known-builtin-skills.json does not gain Y; Y is then installed and the next heal gives Y the new-release Allow and records it
//
// How the rows realise it (two choices to read, both explained in the kit):
//
//   - A stop is a real child process that the write seam ends before the n-th
//     atomic write (tests/helpers/upgradefix), and the restart is the next
//     real start of the same folder. The rows stop before each effect: before
//     the agent-record cleanup, before the known-builtins growth, and, with
//     both pending, before the first and before the second.
//   - The interleavings (a) to (c) park a real child reconcile at the release
//     of config.json's writer lock, which is exactly between the config.json
//     completion and the effect, through fileutil.SetUnlockFaultForTest. The
//     write seam cannot be the parking point: a writer parked inside an
//     effect's own write holds that effect's locks. The parent reads the
//     files while the child is alive (the observed barrier) and a control row
//     shows the effect running when the barrier is released.
//
// The order of the two effects is not asserted (the spec does not fix it);
// the rows compare sets of written files. The layout of the known-builtins
// record is not in the spec; the rows ask which shipped built-ins it names.
// The expected values are the spec's: a gone key leaves config.json and
// Mia's record, a built-in installed later gets Allow and is recorded, the
// record never shrinks, a restart does not replace config.json again, and a
// stopped run ends where an uninterrupted run ends.
//
// Mutations CHECK is expected to run, one narrow test each, and what turns
// red (calls by reading, not yet run):
//
//   - replay a precomputed gone-key list in the cleanup: (a);
//   - write a known-builtins set without the locked re-read: (b);
//   - gate the auxiliary work on Committed alone: the four stop rows (the
//     restart commits nothing) and the lock-release row (committed, then an
//     error);
//   - skip the effects when config.json needs no replace: the four stop rows
//     and (c);
//   - run the effects after a failed config.json write: both failed-write rows;
//   - record every built-in the binary ships: (d);
//   - take no lock for the effects: (c) can only show it by chance, its
//     overlap after the release is not forced (stated limit).
//
// Every row of this test is a conformance guard written against a finished
// implementation: a row that is green on arrival has no red proof of its own.
func TestSelfHeal_AuxiliaryWorkAfterNoOp(t *testing.T) {
	if upgradefix.IsChild() {
		upgradefix.RunChild(t)
		return
	}
	if ahIsParkChild() {
		ahRunParkChild(t)
		return
	}
	t.Run("instrument a settled folder needs no repair", ahRowSettled)
	t.Run("R3-04 stop before the agent-record cleanup then restart", func(t *testing.T) { ahRunStopRestart(t, ahGoneOnly, 1) })
	t.Run("R3-04 stop before known-builtin-skills.json grew then restart", func(t *testing.T) { ahRunStopRestart(t, ahBuiltinOnly, 1) })
	t.Run("R3-04 both effects pending stop before the first then restart", func(t *testing.T) { ahRunStopRestart(t, ahBothWork, 1) })
	t.Run("R3-04 both effects pending stop before the second then restart", func(t *testing.T) { ahRunStopRestart(t, ahBothWork, 2) })
	t.Run("R3-04 failed config.json write on the reconcile entry runs neither effect", ahRowFailedWriteReconcile)
	t.Run("R3-04 failed config.json write on the start entry runs neither effect", ahRowFailedWriteStart)
	t.Run("R3-04 failed release of the config.json lock after the replace runs neither effect", ahRowLockReleaseError)
	t.Run("W4-02 a the cleanup keeps what came back or was stored meanwhile", ahRowCleanupKeepsFreshState)
	t.Run("W4-02 a control the cleanup removes the gone key after the barrier", ahRowCleanupControl)
	t.Run("W4-02 b the growth keeps what another reconcile wrote", ahRowGrowthKeepsOtherWriter)
	t.Run("W4-02 b control the growth adds its set after the barrier", ahRowGrowthControl)
	t.Run("W4-02 c two recoveries at once end where one recovery ends", ahRowTwoRecoveries)
	t.Run("W4-02 d a shipped built-in counts as new only when it is installed", ahRowShippedBuiltinNotInstalled)
}

// ahRowSettled is the instrument of every other row: the fixture after its
// first start is a settled folder, so a further start has nothing to repair and
// writes nothing. Without it a row's claim that the restart wrote exactly the
// leftover effect could be a start that repairs something else.
func ahRowSettled(t *testing.T) {
	h := ahConverged(t)
	require.Equal(t, []string{"deep-research", "plan"}, ahKnownSet(t, h),
		"premise: known-builtin-skills.json names the two built-ins the first start installed and healed")
	ahRequireNothingLeft(t, h)
}

// ahRunStopRestart is R3-04's stop rows: the start is stopped before the
// effect-th effect after config.json's replace, and the next start finds
// config.json already right (no replace) and still finishes what is left.
func ahRunStopRestart(t *testing.T, w ahWork, effect int) {
	point := ahDiscoverStop(t, w, effect)
	h, beforeStop := ahStopAt(t, w, point)
	afterStop := upgradefix.ReadTree(t, h.Dir)
	require.Empty(t, upgradefix.FilesUnchangedProblems(beforeStop, afterStop, ahExcept(point.Before...)),
		"the stopped start changed no file but the ones it wrote before the stop")
	ahRequireWorkState(t, h, w, point.Before[1:])

	restart := ahRestart(t, h)
	ahRequireRestartFinishedTheRest(t, h, afterStop, restart, point)
	ahRequireWorkState(t, h, w, w.paths())
	ahRequireSameFinalState(t, h, point.Finished)
	ahRequireNothingLeft(t, h)
}

// ahRowFailedWriteReconcile is R3-04's failed write on the reconcile entry
// (what GET /skills and the boot call): config.json cannot be written, so
// neither effect runs, nothing changes, and the next reconcile does it all.
func ahRowFailedWriteReconcile(t *testing.T) {
	h := ahConverged(t)
	ahBothWork.apply(t, h)
	ahUse(t, h)
	configPath := h.Path(upgradefix.ConfigRel)
	before := upgradefix.ReadTree(t, h.Dir)
	cause := errors.New("injected: config.json cannot be written")
	faults := ahFailConfigWrites(t, configPath, cause)

	_, _, err := skillperm.HealConfigFile(configPath)
	require.Error(t, err, "the reconcile reports the failed config.json write")
	require.ErrorContains(t, err, cause.Error())
	ahRequireNoEffectAfterFailedWrite(t, h, faults, before)

	next := ahWatchWrites(t)
	_, _, err = skillperm.HealConfigFile(configPath)
	require.NoError(t, err, "the next reconcile, with config.json writable again")
	ahRequireWholeWorkDone(t, h, next.TakeRel(h.Dir))
}

// ahRowFailedWriteStart is the same on the start entry (config.LoadConfig):
// what the load reports about the failed write is test 74's; here only the
// effects count.
func ahRowFailedWriteStart(t *testing.T) {
	h := ahConverged(t)
	ahBothWork.apply(t, h)
	ahUse(t, h)
	configPath := h.Path(upgradefix.ConfigRel)
	before := upgradefix.ReadTree(t, h.Dir)
	faults := ahFailConfigWrites(t, configPath, errors.New("injected: config.json cannot be written"))

	_, _ = config.LoadConfig(configPath)
	ahRequireNoEffectAfterFailedWrite(t, h, faults, before)

	restart := ahRestart(t, h)
	ahRequireWholeWorkDone(t, h, upgradefix.WrittenPaths(restart.Writes))
}

// ahRequireNoEffectAfterFailedWrite reads what the failed config.json write
// left: the seam really failed a config.json write, no write of either effect
// file was even attempted, and no file changed.
func ahRequireNoEffectAfterFailedWrite(t *testing.T, h *upgradefix.Home, faults *ahWriteRecorder, before upgradefix.Tree) {
	t.Helper()
	attempts := faults.TakeRel(h.Dir)
	faults.Lift()
	require.Positive(t, faults.Failures(), "instrument: the seam failed a config.json write")
	require.Contains(t, attempts, upgradefix.ConfigRel, "instrument: config.json's replace was attempted")
	for _, effect := range ahBothWork.paths() {
		require.NotContains(t, attempts, effect, "after a failed config.json write the effect on %s does not run", effect)
	}
	require.Empty(t, upgradefix.FilesUnchangedProblems(before, upgradefix.ReadTree(t, h.Dir), upgradefix.IgnoreLocksAndTemps),
		"a failed config.json write changes no file")
}

// ahRequireWholeWorkDone is the next reconcile after a failure that stopped
// everything: it replaced config.json and finished both effects.
func ahRequireWholeWorkDone(t *testing.T, h *upgradefix.Home, writes []string) {
	t.Helper()
	require.ElementsMatch(t, append([]string{upgradefix.ConfigRel}, ahBothWork.paths()...), writes,
		"the next reconcile replaces config.json and finishes both effects")
	ahRequireWorkState(t, h, ahBothWork, ahBothWork.paths())
}

// ahRowLockReleaseError is the lock-release variant: config.json is replaced,
// then releasing its writer lock fails, so UpdateConfigFile returns an error,
// and the effects run only after a call that returned without one. The next
// reconcile finds config.json already right and finishes both.
func ahRowLockReleaseError(t *testing.T) {
	h := ahConverged(t)
	ahBothWork.apply(t, h)
	ahUse(t, h)
	configPath := h.Path(upgradefix.ConfigRel)
	cause := errors.New("injected: the release of the config.json writer lock failed")
	watch := ahWatchWrites(t)
	fault := ahFailConfigUnlockOnce(t, configPath, cause)

	_, _, err := skillperm.HealConfigFile(configPath)
	require.Error(t, err, "the reconcile reports the failed release")
	require.ErrorContains(t, err, cause.Error())
	require.Equal(t, 1, fault.Fired(), "instrument: the seam failed the release of config.json's lock once")
	require.Equal(t, []string{upgradefix.ConfigRel}, watch.TakeRel(h.Dir),
		"the only write was config.json's replace: after the failed release neither effect ran")
	ahRequireWorkState(t, h, ahBothWork, nil)

	_, _, err = skillperm.HealConfigFile(configPath)
	require.NoError(t, err, "the next reconcile")
	require.ElementsMatch(t, ahBothWork.paths(), watch.TakeRel(h.Dir),
		"the next reconcile finds config.json already right (no replace) and finishes both effects")
	ahRequireWorkState(t, h, ahBothWork, ahBothWork.paths())
}

// ahRowCleanupKeepsFreshState is interleaving (a). The reconcile parks after
// removing K from config.json. The folder returns and another writer stores
// Mia's overrides (K, and a new value for plan). The cleanup, released, reads
// the record and the project skills fresh, so it keeps K (its skill came back)
// and keeps the override the other writer stored meanwhile.
func ahRowCleanupKeepsFreshState(t *testing.T) {
	h := ahConverged(t)
	ahGoneOnly.apply(t, h)
	miaBefore := h.Read(t, upgradefix.MiaRel)
	child := ahStartParked(t, h.Dir)
	child.WaitParked(t, "the reconcile")

	require.True(t, child.Alive(), "barrier: the reconcile is parked, not finished")
	ahRequireWorkState(t, h, ahGoneOnly, nil)
	require.Equal(t, miaBefore, h.Read(t, upgradefix.MiaRel), "barrier: Mia's record is byte for byte what the first start left")

	h.AddProjectSkill(t, "notes")
	other := map[string]string{"plan": "deny", ahProjectKey: "deny"}
	ahStoreMiaOverrides(t, h, other)
	ahRequireFinished(t, child, "the parked reconcile")
	require.Equal(t, other, ahMia(t, h), "the cleanup kept K (its skill came back) and the override stored meanwhile")
}

// ahRowCleanupControl is (a)'s control and the instrument of its barrier: with
// nothing in between, the same parked reconcile does remove K from Mia's
// record once it is released. Without this row (a)'s "keeps K" could be a
// cleanup that never runs.
func ahRowCleanupControl(t *testing.T) {
	h := ahConverged(t)
	ahGoneOnly.apply(t, h)
	child := ahStartParked(t, h.Dir)
	child.WaitParked(t, "the reconcile")

	require.True(t, child.Alive(), "barrier: the reconcile is parked, not finished")
	ahRequireWorkState(t, h, ahGoneOnly, nil)

	ahRequireFinished(t, child, "the parked reconcile")
	ahRequireWorkState(t, h, ahGoneOnly, ahGoneOnly.paths())
}

// ahRowGrowthKeepsOtherWriter is interleaving (b). Reconcile A, in a child,
// has made config.json give K and X the new-release Allow and parks before
// growing the record. Reconcile B, here, installs Y and runs to the end, so
// the record holds {K, X, Y}. A resumes with its older set {K, X}: the record
// must still name K, X and Y.
func ahRowGrowthKeepsOtherWriter(t *testing.T) {
	h := ahConverged(t)
	ahInstall(t, h, ahBuiltinK)
	ahInstall(t, h, ahBuiltinX)
	child := ahStartParked(t, h.Dir)
	child.WaitParked(t, "reconcile A")

	require.True(t, child.Alive(), "barrier: reconcile A is parked, not finished")
	for _, slug := range []string{ahBuiltinK, ahBuiltinX} {
		ahRequireWorkState(t, h, ahWork{Builtin: slug}, nil)
	}

	ahInstall(t, h, ahBuiltinY)
	ahUse(t, h)
	_, _, err := skillperm.HealConfigFile(h.Path(upgradefix.ConfigRel))
	require.NoError(t, err, "reconcile B")
	all := []string{ahBuiltinK, ahBuiltinX, ahBuiltinY}
	require.Subset(t, ahKnownSet(t, h), all, "instrument: reconcile B wrote {K, X, Y} while A is parked")

	ahRequireFinished(t, child, "reconcile A")
	require.Subset(t, ahKnownSet(t, h), all, "the stored set is a superset of {K, X, Y} after A resumed")
	require.Subset(t, ahKnownSet(t, h), []string{"deep-research", "plan"}, "the record is never smaller than it was")
}

// ahRowGrowthControl is (b)'s control: reconcile A alone, released at the
// barrier, grows the record by its own set. Without it (b)'s superset could be
// a growth that never runs.
func ahRowGrowthControl(t *testing.T) {
	h := ahConverged(t)
	ahInstall(t, h, ahBuiltinK)
	ahInstall(t, h, ahBuiltinX)
	child := ahStartParked(t, h.Dir)
	child.WaitParked(t, "reconcile A")

	require.True(t, child.Alive(), "barrier: reconcile A is parked, not finished")
	for _, slug := range []string{ahBuiltinK, ahBuiltinX} {
		ahRequireWorkState(t, h, ahWork{Builtin: slug}, nil)
	}

	ahRequireFinished(t, child, "reconcile A")
	for _, slug := range []string{ahBuiltinK, ahBuiltinX} {
		ahRequireWorkState(t, h, ahWork{Builtin: slug}, []string{ahKnownRel})
	}
}

// ahRowTwoRecoveries is (c): the state a stop leaves (config.json right, both
// effects pending) is recovered by two reconciles at once. Both are parked at
// the barrier, released together, and both finish; the files equal those of
// one uninterrupted run. The overlap after the release is not forced.
func ahRowTwoRecoveries(t *testing.T) {
	point := ahDiscoverStop(t, ahBothWork, 1)
	h, _ := ahStopAt(t, ahBothWork, point)
	afterStop := upgradefix.ReadTree(t, h.Dir)
	first := ahStartParked(t, h.Dir)
	second := ahStartParked(t, h.Dir)
	first.WaitParked(t, "recovery 1")
	second.WaitParked(t, "recovery 2")

	require.Empty(t, upgradefix.FilesUnchangedProblems(afterStop, upgradefix.ReadTree(t, h.Dir), upgradefix.IgnoreLocksAndTemps),
		"barrier: both recoveries wait before their effects and have changed no file")
	require.NoError(t, first.Release())
	require.NoError(t, second.Release())
	ahRequireFinished(t, first, "recovery 1")
	ahRequireFinished(t, second, "recovery 2")

	ahRequireWorkState(t, h, ahBothWork, ahBothWork.paths())
	ahRequireSameFinalState(t, h, point.Finished)
	ahRequireNothingLeft(t, h)
}

// ahRowShippedBuiltinNotInstalled is (d): the binary ships built-in K, whose
// folder is not installed. A heal with nothing to do writes nothing and the
// record does not gain K; once K is installed the next heal treats it as new:
// Allow, and recorded.
func ahRowShippedBuiltinNotInstalled(t *testing.T) {
	h := ahConverged(t)
	ahRequireShipped(t, ahBuiltinK)
	ahUse(t, h)
	configPath := h.Path(upgradefix.ConfigRel)
	require.NotContains(t, ahPolicies(t, h), ahBuiltinK, "premise: K is shipped but not installed, so config.json holds no key for it")
	before := upgradefix.ReadTree(t, h.Dir)
	watch := ahWatchWrites(t)

	_, _, err := skillperm.HealConfigFile(configPath)
	require.NoError(t, err, "a no-op heal")
	require.Empty(t, watch.TakeRel(h.Dir), "a heal with nothing to do writes nothing")
	require.Equal(t, []string{"deep-research", "plan"}, ahKnownSet(t, h),
		"the record does not gain a shipped built-in whose folder is not installed")
	require.Empty(t, upgradefix.FilesUnchangedProblems(before, upgradefix.ReadTree(t, h.Dir), upgradefix.IgnoreLocksAndTemps),
		"a heal with nothing to do changes no file")

	ahInstall(t, h, ahBuiltinK)
	_, _, err = skillperm.HealConfigFile(configPath)
	require.NoError(t, err, "the next heal, after K was installed")
	ahRequireWorkState(t, h, ahBuiltinOnly, ahBuiltinOnly.paths())
	require.Equal(t, []string{"deep-research", "plan", ahBuiltinK}, ahKnownSet(t, h), "the record names K now, and only K more")
}

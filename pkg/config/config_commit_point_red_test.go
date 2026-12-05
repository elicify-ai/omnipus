//go:build goolm && stdjson

package config_test

// Test table row 74, TestConfigWrite_CommitPoint (frozen spec a6fff3715, the Test
// table section, row 74), the pkg/config half: S-137, W-01, and the BE-21-1
// rider. The spec's commit-point paragraph (C-19, "Commit point") says what each
// outcome of config.UpdateConfigFile and config.CreateConfigFileIfAbsent is; the
// pkg/gateway half of this test (the config_commit_point_*_red_test.go files of
// pkg/gateway) drives the same outcomes through the real PATCH handlers and the
// system agent's tools. Every row here runs on a current-shape file: founder
// decision Q39 A (2026-11-30) removed the start-up conversion, so no row seeds an
// old-shape document.
//
// Faults are injected through the three seams the spec names, never by editing
// production code: fileutil.SetWriteFaultForTest (before the rename),
// fileutil.SetAfterRenameFaultForTest (after the rename) and
// fileutil.SetUnlockFaultForTest (at the release of the sidecar lock). The
// stored bytes, the temp files, the Error lines of the production logger and
// the number of writes come from the real files and the real seams. The spec's
// seam fileutil.SetDirSyncFaultForTest does not reach WriteFileAtomic and is not
// used. No expected value is read off the code.
//
// Mutation targets (CHECK): report Committed true for a fault before the rename;
// report Committed false for a fault after the rename or a failed release;
// return created false when the release fails after the rename; write when the
// document is unchanged; skip a BeforeRename step when the document is
// unchanged; run a step before change or after the rename; undo what a step
// wrote; run change before the locks are taken; read the file before taking the
// locks in CreateConfigFileIfAbsent; decode bytes the load did not read; write
// the file in a load that cannot take its locks; fail a load that cannot take its
// locks because of a SearXNG repair the file does not need (BE-21-1).

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	_ "github.com/elicify-ai/omnipus/pkg/skillperm" // registers the self-heal with pkg/config: the load row needs a load that writes
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigWrite_CommitPoint(t *testing.T) {
	t.Run("instrument: the write seam records every write of one path", cpInstrumentWrites)
	t.Run("instrument: the log reader sees an Error line and only an Error line", cpInstrumentLog)
	t.Run("instrument: the lock-wait observer sees a waiter only when there is one", cpInstrumentWaiter)
	t.Run("W-01 a fault before the rename: not saved", cpRowBeforeRename)
	t.Run("W-01 a fault after the rename: saved", cpRowAfterRename)
	t.Run("W-01 the lock release failing after the rename: saved and logged at Error", cpRowUnlockAfterRename)
	t.Run("W-01 the document needs no write", cpRowNoWrite)
	t.Run("W-01 a refusal and a failing step: not saved, and a step is never undone", cpRowRefusals)
	t.Run("W-01 the locks cannot be taken by an update: not saved", cpRowLocksUntakenUpdate)
	t.Run("W-01 the locks cannot be taken during a load: the stored bytes decoded, no write, an Error naming the file", cpRowLoadWithoutLocks)
	t.Run("C-2 a load whose config.json cannot be written: the stored values, the heal in memory, one Error naming the file", cpRowLoadWriteFails)
	t.Run("create-if-absent: two creators, one rename", cpRowTwoCreators)
	t.Run("create-if-absent: a creator first, then an updater", cpRowCreatorThenUpdater)
	t.Run("create-if-absent: an updater first, then a creator", cpRowUpdaterThenCreator)
	t.Run("create-if-absent: created follows the rename", cpRowCreateFollowsTheRename)
}

// ---------------------------------------------------------------------------
// Instruments: each shows that the reading tool can see what the rows read.

func cpInstrumentWrites(t *testing.T) {
	path, before := cpSettled(t, cpSeed)
	other := filepath.Join(filepath.Dir(path), "other.json")
	w := cpWatchWrites(t, nil)
	require.NoError(t, fileutil.WriteFileAtomic(other, []byte(`{}`), 0o600))
	_, err := config.UpdateConfigFile(path, cpSetMaxResults(8))
	require.NoError(t, err)
	got := w.Of(path)
	require.Len(t, got, 1, "one update that changes the document writes config.json once")
	assert.Equal(t, cpRead(t, path), got[0].Data, "the recorded bytes are the stored bytes")
	assert.NotEqual(t, before, got[0].Data, "and they are not the old bytes")
	assert.Len(t, w.Of(other), 1, "the recorder keeps the writes of other paths apart")
}

func cpInstrumentLog(t *testing.T) {
	logPath := cpLog(t)
	logger.ErrorCF("config", "cp instrument: an error line the reader must see", map[string]any{"marker": "cp-marker"})
	logger.WarnCF("config", "cp instrument: a warning line the reader must not count as an error", map[string]any{"marker": "cp-marker"})
	assert.Len(t, upgradefix.ReadLogFile(t, logPath), 2, "both lines reached the file sink")
	assert.Len(t, cpErrors(t, logPath, "cp-marker"), 1, "only the Error line counts")
	assert.Empty(t, cpErrors(t, logPath, "a word no line holds"), "a word no line holds matches nothing")
}

func cpInstrumentWaiter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	pk := cpParkFirstWrite(t, path)
	create := func(r *cpRun) { r.created, r.err = config.CreateConfigFileIfAbsent(path, []byte(cpSeed)) }
	holder := pk.track(cpGo(create))
	cpWaitParked(t, pk, holder, "the first creator")
	assert.Zero(t, cpLockWaiters("pkg/config."),
		"only the holder exists and it waits on a channel inside the seam: no waiter may be counted")
	second := pk.track(cpGo(create))
	cpWaitLockWaiter(t, "a second creator", second, "pkg/config.")
	assert.Equal(t, 1, cpLockWaiters("pkg/config."), "the second creator is the one waiter")
	pk.Release()
	holder.wait(t, "the first creator")
	second.wait(t, "the second creator")
}

// ---------------------------------------------------------------------------
// The outcomes of the commit-point paragraph.

// cpRowBeforeRename: a fault before the rename is Committed false with an error:
// not saved, the stored bytes unchanged, and no lock left behind.
func cpRowBeforeRename(t *testing.T) {
	path, before := cpSettled(t, cpSeed)
	injected := errors.New("cp injected fault before the rename")
	w := cpWatchWrites(t, func(p string, _ []byte) error {
		if cpSame(p, path) {
			return injected
		}
		return nil
	})
	res, err := config.UpdateConfigFile(path, cpSetMaxResults(7))
	require.Error(t, err, "the rename never happened, so the update failed")
	assert.False(t, res.Committed, "a fault before the rename is Committed false with an error: not saved")
	assert.NotErrorIs(t, err, fileutil.ErrAfterCommit, "the error is not an after-commit error")
	assert.Contains(t, err.Error(), injected.Error(), "the injected fault is the cause the writer reports")
	assert.GreaterOrEqual(t, len(w.Of(path)), 1, "instrument: the fault was consulted")
	assert.Equal(t, before, cpRead(t, path), "the stored bytes are unchanged")
	assert.Empty(t, cpTemps(t, filepath.Dir(path)), "nothing was created beside the file")

	// Not saved also means the writer's locks were released: the next update,
	// with the fault gone, is saved.
	w.SetFail(nil)
	res, err = config.UpdateConfigFile(path, cpSetMaxResults(7))
	require.NoError(t, err, "the lock is free after a failed update")
	assert.True(t, res.Committed)
	assert.EqualValues(t, 7, cpMaxResults(t, cpRead(t, path)))
}

// cpRowAfterRename: a fault after the rename is Committed true with an error:
// saved, the new bytes stored, errors.Is(err, fileutil.ErrAfterCommit) holds.
func cpRowAfterRename(t *testing.T) {
	path, before := cpSettled(t, cpSeed)
	injected := errors.New("cp injected fault after the rename")
	consulted := 0
	cpAfterRename(t, func(p string) error {
		if cpSame(p, path) {
			consulted++
			return injected
		}
		return nil
	})
	res, err := config.UpdateConfigFile(path, cpSetMaxResults(7))
	require.Error(t, err, "the injected fault is returned")
	assert.Equal(t, 1, consulted, "instrument: the after-the-rename seam was consulted once")
	assert.True(t, res.Committed, "after the rename the result is Committed true with an error: saved")
	assert.ErrorIs(t, err, fileutil.ErrAfterCommit, "the seam's error is wrapped so that errors.Is(err, fileutil.ErrAfterCommit) holds")
	assert.Contains(t, err.Error(), injected.Error())
	stored := cpRead(t, path)
	assert.EqualValues(t, 7, cpMaxResults(t, stored), "the new bytes are stored")
	want := upgradefix.Clone(t, cpDecode(t, before))
	upgradefix.Set(want, float64(7), cpMaxResultsKeys...)
	assert.Equal(t, want, cpDecode(t, stored), "the update applied its own change and nothing else")
	assert.Empty(t, cpTemps(t, filepath.Dir(path)))
}

// cpRowUnlockAfterRename: a failure releasing the sidecar lock after the rename
// is saved and logged at Error; so is the same failure after a no-write result
// that a BeforeRename step completed (revision 9, W7-01).
func cpRowUnlockAfterRename(t *testing.T) {
	path, _ := cpSettled(t, cpSeed)
	lock := fileutil.SidecarLockPath(path)
	injected := errors.New("cp injected failure releasing the writer lock")
	released := 0
	cpUnlockFault(t, func(lp string) error {
		if cpSame(lp, lock) {
			released++
			return injected
		}
		return nil
	})
	logPath := cpLog(t)
	res, err := config.UpdateConfigFile(path, cpSetMaxResults(7))
	require.Error(t, err, "the failed release is reported")
	assert.Equal(t, 1, released, "instrument: the release seam was consulted for the sidecar lock")
	assert.Contains(t, err.Error(), injected.Error())
	assert.True(t, res.Committed, "the rename had happened: Committed true with an error: saved")
	stored := cpRead(t, path)
	assert.EqualValues(t, 7, cpMaxResults(t, stored), "the new bytes are stored")
	first := len(cpErrors(t, logPath, injected.Error()))
	assert.GreaterOrEqual(t, first, 1, "the error is logged at Error")

	// A secret-only change keeps the document byte-identical; a step completed.
	w := cpWatchWrites(t, nil)
	steps := 0
	res, err = config.UpdateConfigFile(path, func(map[string]any) error { return nil },
		config.BeforeRename(func(map[string]any) error { steps++; return nil }))
	require.Error(t, err, "the failed release is reported here too")
	assert.Equal(t, 1, steps, "the step ran once")
	assert.True(t, res.Committed, "a completed step on an unchanged document is a commit; the failed release leaves it saved")
	assert.Empty(t, w.Of(path), "no rename follows a step on an unchanged document")
	assert.Equal(t, stored, cpRead(t, path), "the stored bytes are the same")
	assert.Greater(t, len(cpErrors(t, logPath, injected.Error())), first, "this error is logged at Error as well")
}

// cpRowNoWrite: Committed false and no error when nothing changed; Committed
// true, still without a rename, once a BeforeRename step has completed.
func cpRowNoWrite(t *testing.T) {
	path, before := cpSettled(t, cpSeed)
	w := cpWatchWrites(t, nil)
	noop := func(map[string]any) error { return nil }

	// The spec's result line is "Committed false and no error — nothing changed".
	res, err := config.UpdateConfigFile(path, noop)
	require.NoError(t, err)
	assert.False(t, res.Committed, "a change that changes nothing is Committed false")
	assert.Empty(t, w.Of(path), "no rename")
	assert.Equal(t, before, cpRead(t, path))

	// A change that stores the value already there leaves the same document.
	res, err = config.UpdateConfigFile(path, cpSetMaxResults(5))
	require.NoError(t, err)
	assert.False(t, res.Committed, "storing the value already there changes nothing")
	assert.Empty(t, w.Of(path), "the writer writes only when the bytes differ")
	assert.Equal(t, before, cpRead(t, path))

	// A BeforeRename step runs also when the document is unchanged.
	steps := 0
	res, err = config.UpdateConfigFile(path, noop, config.BeforeRename(func(final map[string]any) error {
		steps++
		// The writer decodes numbers exactly (brief F1: numbers exact), so the
		// document holds json.Number, not a Go int — compare the number's
		// value, never its Go type (spec: change gets the document as
		// map[string]any; the number type is not fixed).
		num, ok := upgradefix.Path(final, cpMaxResultsKeys...).(json.Number)
		require.True(t, ok, "the writer document decodes numbers exactly: want json.Number for max_results, got %T", upgradefix.Path(final, cpMaxResultsKeys...))
		assert.Equal(t, "5", num.String(), "the step is given the final document")
		return nil
	}))
	require.NoError(t, err)
	assert.Equal(t, 1, steps, "the step runs also when the document is unchanged")
	assert.True(t, res.Committed, "once a BeforeRename step has completed, the document that needed no write is Committed")
	assert.Empty(t, w.Of(path), "and no rename follows")
	assert.Equal(t, before, cpRead(t, path))
}

// cpRowRefusals: a change's own refusal and a failing BeforeRename step are not
// saved; a step runs only after change passed, before the temp file, and what
// it wrote stays.
func cpRowRefusals(t *testing.T) {
	path, before := cpSettled(t, cpSeed)
	dir := filepath.Dir(path)
	w := cpWatchWrites(t, nil)

	refusal := errors.New("cp the operation refuses this change")
	steps := 0
	res, err := config.UpdateConfigFile(path, func(m map[string]any) error {
		upgradefix.Set(m, float64(9), cpMaxResultsKeys...)
		return refusal
	}, config.BeforeRename(func(map[string]any) error { steps++; return nil }))
	require.ErrorIs(t, err, refusal, "the operation's own refusal is returned as it is")
	assert.False(t, res.Committed, "a change that refuses is not saved")
	assert.Zero(t, steps, "a step runs only after change has passed")
	assert.Empty(t, w.Of(path))
	assert.Equal(t, before, cpRead(t, path))

	stepErr := errors.New("cp the step fails")
	marker := filepath.Join(dir, "cp-step-effect")
	res, err = config.UpdateConfigFile(path, cpSetMaxResults(9), config.BeforeRename(func(final map[string]any) error {
		assert.EqualValues(t, 9, upgradefix.Path(final, cpMaxResultsKeys...), "the step is given the final document")
		assert.Equal(t, before, cpRead(t, path), "the file is not replaced when the step runs")
		assert.Empty(t, cpTemps(t, dir), "no temp file exists when the step runs")
		require.NoError(t, os.WriteFile(marker, []byte("written by the step"), 0o600))
		return stepErr
	}))
	require.ErrorIs(t, err, stepErr, "the step's error is returned as it is")
	assert.False(t, res.Committed, "an error of a BeforeRename step means not saved")
	assert.Empty(t, w.Of(path), "no write follows a failing step")
	assert.Equal(t, before, cpRead(t, path))
	assert.FileExists(t, marker, "UpdateConfigFile never undoes anything a step wrote")
}

// cpBlockLock puts a folder where the sidecar lock file belongs, so the writer's
// locks cannot be taken: a folder cannot be opened as the lock file. A lock file
// that an earlier update left behind is removed first; nothing holds it.
func cpBlockLock(t *testing.T, path string) {
	t.Helper()
	lock := fileutil.SidecarLockPath(path)
	if err := os.Remove(lock); err != nil && !errors.Is(err, os.ErrNotExist) {
		require.NoError(t, err, "fixture: remove the lock file an earlier update left")
	}
	require.NoError(t, os.Mkdir(lock, 0o700),
		"fixture: a folder where the sidecar lock file belongs, so the lock cannot be opened")
}

// cpRowLocksUntakenUpdate: when the writer's locks cannot be taken the update is
// Committed false with an error, and change never ran (it runs inside the locks).
func cpRowLocksUntakenUpdate(t *testing.T) {
	path, before := cpSettled(t, cpSeed)
	cpBlockLock(t, path)
	w := cpWatchWrites(t, nil)
	ran := 0
	res, err := config.UpdateConfigFile(path, func(m map[string]any) error {
		ran++
		return cpSetMaxResults(7)(m)
	})
	require.Error(t, err, "the locks could not be taken")
	assert.False(t, res.Committed, "locks that could not be taken: Committed false with an error")
	assert.Zero(t, ran, "change runs inside the locks, so it never ran")
	assert.Empty(t, w.Of(path))
	assert.Equal(t, before, cpRead(t, path))
}

// cpLoadSeed is a current-shape document that a load with its locks changes and
// that holds no SearXNG setting: the self-heal gives every tool the starting level
// a fresh install has (C-2, Dataset D7 row 18), and nothing else of the load
// touches it. Its one setting is 11, not the shipped 5, so a load that decodes
// the defaults instead of the stored bytes shows.
const cpLoadSeed = `{"version":1,"tools":{"web":{"duckduckgo":{"max_results":11}}}}`

// cpRawHome writes seed as the config.json of a fresh data folder, exactly as it
// is, and returns its path. cpSettled would run the writer over it first; the load
// row needs the document unsettled, so that a write of the load is visible.
func cpRawHome(t *testing.T, seed string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	path := filepath.Join(dir, "config.json")
	require.NoError(t, os.WriteFile(path, []byte(seed), 0o600))
	return path
}

// cpRowLoadWithoutLocks is the Commit point sentence "If the locks cannot be taken
// during a load, the load reads the stored bytes without them, decodes them, writes
// nothing, and logs an Error naming the file; it never decodes bytes it did not
// read" (row 74: "the load decodes the stored bytes, writes nothing, logs an
// Error"), on a file that holds no SearXNG setting. BE-21-1 adds that the start
// continues: the SearXNG repair writes only when a SearXNG setting is present, so
// a file without one never turns an unwritable config.json into a failed load.
//
// The control shows that the row's instruments can see what the sentence is
// about: a load with its locks writes the heal's result (the stored bytes change
// and the write seam records the write) and logs no Error naming config.json.
// The same seed with its locks blocked then shows the four facts of the sentence
// against that background.
func cpRowLoadWithoutLocks(t *testing.T) {
	logPath := cpLog(t)
	w := cpWatchWrites(t, nil)

	control := cpRawHome(t, cpLoadSeed)
	controlCfg, err := config.LoadConfig(control)
	require.NoError(t, err, "control: a load with its locks")
	require.NotNil(t, controlCfg, "control: a load with its locks returns a config")
	assert.NotEqual(t, cpLoadSeed, string(cpRead(t, control)),
		"control: a load with its locks writes the heal's result, so a write is visible to this row")
	assert.NotEmpty(t, w.Of(control), "control: the write seam records the write of the load")
	assert.Equal(t, 11, controlCfg.Tools.Web.DuckDuckGo.MaxResults, "control: the load decodes the stored setting")
	controlLines := len(cpErrors(t, logPath, "config.json"))
	assert.Zero(t, controlLines, "control: a load with its locks logs no Error naming config.json")

	path := cpRawHome(t, cpLoadSeed)
	cpBlockLock(t, path)
	before := cpRead(t, path)
	cfg, err := config.LoadConfig(path)
	assert.NoError(t, err, "the load goes on with the stored bytes it read without the locks (BE-21-1: the file holds no SearXNG setting)")
	assert.Equal(t, before, cpRead(t, path), "the load wrote nothing: the stored bytes are the seed")
	assert.Empty(t, w.Of(path), "no write of config.json was attempted")
	assert.Empty(t, cpTemps(t, filepath.Dir(path)), "no temp file was created")
	assert.Greater(t, len(cpErrors(t, logPath, "config.json")), controlLines, "the load logs an Error naming the file")
	if assert.NotNil(t, cfg, "the load returned a config") {
		assert.Equal(t, 11, cfg.Tools.Web.DuckDuckGo.MaxResults,
			"the load decodes the stored bytes it read: the stored setting, not the shipped default")
	}
}

// cpStartingLevels are the starting levels of three tools on a fresh install,
// literal from Dataset D7 rows 1 to 3: read_file is one of the 36 full-list
// tools, serve_web is previewed, browser_evaluate is every other static tool.
var cpStartingLevels = map[string]string{
	"read_file":        "full",
	"serve_web":        "name_and_description",
	"browser_evaluate": "hidden",
}

// cpRowLoadWriteFails is the load rule for "A config.json that cannot be written"
// (the atomic write fails): "nothing is committed, Omnipus logs one Error line
// naming the file, and the load goes on with the stored values and the heal's
// result in memory (C-2); the heal is recomputed from disk at every load". It is
// an addition beyond the literal text of row 74, which names no row for it: the
// Chief Architect's answer 4 and the round-21 rider BE-21-1 ("a failed heal write
// logs one Error line") own it, and test 75's start-entry row leaves what the
// load reports about a failed write to test 74.
//
// The fault is the write seam failing every write of config.json before the
// rename. The control is the same seed loaded with its write allowed: it shows
// that the starting levels are what the loaded config reads for those tools, so
// the failed load is compared with levels that this reader can see. The heal's
// result is read through config.ResolveToolVisibility over the loaded config's
// stored map, so the row holds whether the heal's levels are filled into the
// loaded map or read as the default of a missing key ("a missing key means the
// fresh-install default").
func cpRowLoadWriteFails(t *testing.T) {
	logPath := cpLog(t)

	control := cpRawHome(t, cpLoadSeed)
	controlCfg, err := config.LoadConfig(control)
	require.NoError(t, err, "control: a load whose write is allowed")
	require.NotNil(t, controlCfg, "control: a load whose write is allowed returns a config")
	for tool, want := range cpStartingLevels {
		assert.Equal(t, want, config.ResolveToolVisibility(tool, controlCfg.Sandbox.ToolVisibility),
			"control: the level a loaded config reads for %s is its starting level (Dataset D7)", tool)
	}
	controlLines := len(cpErrors(t, logPath, "config.json"))
	assert.Zero(t, controlLines, "control: a load whose write is allowed logs no Error naming config.json")

	path := cpRawHome(t, cpLoadSeed)
	injected := errors.New("cp injected fault: config.json cannot be written")
	w := cpWatchWrites(t, func(p string, _ []byte) error {
		if cpSame(p, path) {
			return injected
		}
		return nil
	})
	before := cpRead(t, path)
	cfg, err := config.LoadConfig(path)
	assert.NotEmpty(t, w.Of(path), "instrument: the load tried to write config.json, so the fault was reached")
	assert.NoError(t, err, "the load goes on with the stored values (BE-21-1: the file holds no SearXNG setting)")
	assert.Equal(t, before, cpRead(t, path), "nothing is committed: the stored bytes are the seed")
	assert.Empty(t, cpTemps(t, filepath.Dir(path)), "no temp file was left")
	assert.Len(t, cpErrors(t, logPath, "config.json"), controlLines+1, "one Error line names the file")
	if assert.NotNil(t, cfg, "the load returned a config") {
		assert.Equal(t, 11, cfg.Tools.Web.DuckDuckGo.MaxResults, "the stored values: the stored setting, not the shipped default")
		for tool, want := range cpStartingLevels {
			assert.Equal(t, want, config.ResolveToolVisibility(tool, cfg.Sandbox.ToolVisibility),
				"the heal's result is in memory: the level of %s is its starting level (Dataset D7)", tool)
		}
	}
}

// ---------------------------------------------------------------------------
// CreateConfigFileIfAbsent.

// cpRowTwoCreators: with two creators the first holds the locks inside its write;
// the second waits, then re-checks absence inside the locks and finds the file.
func cpRowTwoCreators(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	first := []byte(`{"version":1,"cp":"first creator"}`)
	second := []byte(`{"version":1,"cp":"second creator"}`)
	pk := cpParkFirstWrite(t, path)
	a := pk.track(cpGo(func(r *cpRun) { r.created, r.err = config.CreateConfigFileIfAbsent(path, first) }))
	cpWaitParked(t, pk, a, "the first creator")
	b := pk.track(cpGo(func(r *cpRun) { r.created, r.err = config.CreateConfigFileIfAbsent(path, second) }))
	cpWaitLockWaiter(t, "the second creator", b, "pkg/config.")
	_, statErr := os.Stat(path)
	assert.ErrorIs(t, statErr, os.ErrNotExist, "the file does not exist while the first creator holds the locks inside its write")
	pk.Release()
	a.wait(t, "the first creator")
	b.wait(t, "the second creator")
	require.NoError(t, a.err)
	require.NoError(t, b.err, "the second creator finds the file and creates nothing: no error")
	assert.True(t, a.created, "the first creator's rename happened")
	assert.False(t, b.created, "the second creator re-checks absence inside the locks and finds the file")
	assert.Equal(t, first, cpRead(t, path), "the file holds the first creator's bytes, exactly")
	assert.Equal(t, [][]byte{first}, pk.Writes(), "exactly one write of the file was ever made")
}

// cpRowCreatorThenUpdater: an updater that arrives while a creator is inside its
// write reads the created file inside the locks and applies its change on it.
func cpRowCreatorThenUpdater(t *testing.T) {
	_, settled := cpSettled(t, cpSeed)
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	path := filepath.Join(dir, "config.json")
	pk := cpParkFirstWrite(t, path)
	creator := pk.track(cpGo(func(r *cpRun) { r.created, r.err = config.CreateConfigFileIfAbsent(path, settled) }))
	cpWaitParked(t, pk, creator, "the creator")
	updater := pk.track(cpGo(func(r *cpRun) { r.write, r.err = config.UpdateConfigFile(path, cpSetMaxResults(9)) }))
	cpWaitLockWaiter(t, "the updater", updater, "pkg/config.")
	pk.Release()
	creator.wait(t, "the creator")
	updater.wait(t, "the updater")
	require.NoError(t, creator.err)
	require.NoError(t, updater.err)
	assert.True(t, creator.created)
	assert.True(t, updater.write.Committed, "the updater changed the created file")
	want := upgradefix.Clone(t, cpDecode(t, settled))
	upgradefix.Set(want, float64(9), cpMaxResultsKeys...)
	assert.Equal(t, want, cpDecode(t, cpRead(t, path)),
		"the updater read the creator's file inside the locks and applied its change on it: neither is lost")
	writes := pk.Writes()
	require.Len(t, writes, 2, "the creator's write and the updater's write")
	assert.Equal(t, settled, writes[0], "the creator's bytes were written first")
}

// cpRowUpdaterThenCreator: a creator that arrives while an updater is inside its
// write finds the file inside the locks and replaces nothing.
func cpRowUpdaterThenCreator(t *testing.T) {
	path, _ := cpSettled(t, cpSeed)
	pk := cpParkFirstWrite(t, path)
	updater := pk.track(cpGo(func(r *cpRun) { r.write, r.err = config.UpdateConfigFile(path, cpSetMaxResults(9)) }))
	cpWaitParked(t, pk, updater, "the updater")
	creator := pk.track(cpGo(func(r *cpRun) {
		r.created, r.err = config.CreateConfigFileIfAbsent(path, []byte(`{"version":1,"cp":"must not replace"}`))
	}))
	cpWaitLockWaiter(t, "the creator", creator, "pkg/config.")
	pk.Release()
	updater.wait(t, "the updater")
	creator.wait(t, "the creator")
	require.NoError(t, updater.err)
	require.NoError(t, creator.err, "the creator finds the file: no error")
	assert.True(t, updater.write.Committed)
	assert.False(t, creator.created, "the file exists: nothing was created")
	assert.EqualValues(t, 9, cpMaxResults(t, cpRead(t, path)), "the update stands")
	assert.Nil(t, upgradefix.Path(cpDecode(t, cpRead(t, path)), "cp"), "the creator's data is not in the file")
	assert.Len(t, pk.Writes(), 1, "the creator wrote nothing")
}

// cpRowCreateFollowsTheRename: the spec says "reports created true whenever its
// rename happened, even if releasing the lock then fails". A fault after the
// rename is created true too; a fault before it is created false and no file.
func cpRowCreateFollowsTheRename(t *testing.T) {
	dir := t.TempDir()
	released := filepath.Join(dir, "released", "config.json")
	renamed := filepath.Join(dir, "renamed", "config.json")
	refused := filepath.Join(dir, "refused", "config.json")
	releaseErr := errors.New("cp injected failure releasing the writer lock")
	cpUnlockFault(t, func(lp string) error {
		if cpSame(lp, fileutil.SidecarLockPath(released)) {
			return releaseErr
		}
		return nil
	})
	cpAfterRename(t, func(p string) error {
		if cpSame(p, renamed) {
			return errors.New("cp injected fault after the rename")
		}
		return nil
	})
	cpWatchWrites(t, func(p string, _ []byte) error {
		if cpSame(p, refused) {
			return errors.New("cp injected fault before the rename")
		}
		return nil
	})

	created, err := config.CreateConfigFileIfAbsent(released, []byte(cpSeed))
	require.Error(t, err, "the failed release is reported")
	assert.Contains(t, err.Error(), releaseErr.Error())
	assert.True(t, created, "the rename happened, so created is true although the release failed")
	assert.Equal(t, []byte(cpSeed), cpRead(t, released), "the file holds the creator's bytes")

	created, err = config.CreateConfigFileIfAbsent(renamed, []byte(cpSeed))
	require.ErrorIs(t, err, fileutil.ErrAfterCommit)
	assert.True(t, created, "a fault after the rename is a created file")
	assert.Equal(t, []byte(cpSeed), cpRead(t, renamed))

	created, err = config.CreateConfigFileIfAbsent(refused, []byte(cpSeed))
	require.Error(t, err)
	assert.NotErrorIs(t, err, fileutil.ErrAfterCommit)
	assert.False(t, created, "a fault before the rename created nothing")
	assert.NoFileExists(t, refused)
	assert.Empty(t, cpTemps(t, filepath.Dir(refused)))
}

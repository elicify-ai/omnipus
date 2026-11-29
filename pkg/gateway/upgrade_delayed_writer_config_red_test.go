package gateway

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

// Test 72, group C: the delayed writers of config.json (items (a), (b) and (e)
// of the row, plus the named-change twin (a2)). Spec: NM-01 (line 412) "every
// write of config.json ... is one read-convert-change-replace cycle held under
// that file's ordinary writer lock ... each writer hands in only its own
// intended change, applied to the document read inside the lock"; the
// writer-lock table (the process-wide path-keyed mutex, then the sidecar
// config.json.lock, both taken inside UpdateConfigFile); C-19 (the old-shape
// table and "each file is converted in one atomic write ... that adds the new
// values and removes the old ones"); C-3 (warn_unverified becomes ask); row 72
// items (a), (b), (e).
//
// How a delayed writer is made: fileutil.SetWriteFaultForTest, the seam the row
// names, parks the FIRST write of config.json at the top of WriteFileAtomic, so
// writer 1 sits inside the in-process mutex and the sidecar flock with the file
// on disk still untouched. The second writer is then seen waiting on a lock by
// the goroutine-stack barrier of the kit (upgrade_delayed_writer_kit_red_test.go)
// BEFORE writer 1 is released; a second writer that answered while writer 1 was
// parked fails the row with a goroutine dump. Every write of config.json is
// recorded (order, bytes): the count is the oracle for "exactly two writes" and
// for "writes nothing".
//
// The old file is a hand-written JSON string. It carries NO old global Skill
// value on purpose: a Skill: deny would convert to deny for every skill and the
// PATCH of plan to deny would change nothing. Writer 1's conversion is observed
// as the bytes writer 1 itself handed to WriteFileAtomic; the row first
// requires (C-19, C-3) that those bytes carry none of the old members and the
// trust word ask, and only then compares the final file with them.
//
// Mutations for CHECK (listed, not run by the author):
//  1. read the stored bytes before taking the locks: (a2) red (writer 1's port
//     change is lost) and (b) red (a second write); (a) alone stays green, the
//     conversion being deterministic (Q-72-MUT);
//  2. no lock at all: (a), (a2), (b), (e) red;
//  3. the in-process mutex moved out of UpdateConfigFile (R2-01): (e) red, the
//     others stay green because the sidecar flock still excludes the PATCH's
//     separate file handle (the barrier accepts a flock wait).
//
// Expected GREEN on arrival (the writer lock exists): a conformance guard, not a
// RED test; its proof of failability is the mutation list above and the two
// instrument rows.

const (
	// dwConfigFrame is the frame of every goroutine inside the one config writer.
	dwConfigFrame = "pkg/config.updateConfigFile("
	// dwPatchFrame is the REST handler of the PATCH under test.
	dwPatchFrame = "patchPermissionSettings"
	// dwPatchBody is the gateway PATCH of the row: plan to Deny.
	dwPatchBody = `{"skill_policies":{"plan":"deny"}}`
)

// dwOldShapeMembers are the C-19 triggers the fixture's old file holds besides
// the trust word.
var dwOldShapeMembers = [][]string{
	{"tools", "manifest", "compressed"},
	{"tools", "manifest", "preview_all_lazy"},
	{"tools", "mcp", "servers", "github", "deferred"},
}

// dwOldShapeSkips are the dotted paths whose old value is rightly gone or
// translated after the conversion.
var dwOldShapeSkips = []string{
	"tools.manifest.compressed",
	"tools.manifest.preview_all_lazy",
	"tools.mcp.servers.github.deferred",
	"sandbox.skill_trust",
}

func dwConfigGroup(t *testing.T) {
	t.Run("instrument_barrier_counts_a_waiter_and_not_the_parked_holder", dwInstrumentWaiter)
	t.Run("instrument_a_writer_of_another_file_finishes_while_the_holder_is_parked", dwInstrumentOtherFile)
	t.Run("instrument_lost_leaf_finder_names_a_lost_change", dwInstrumentLostLeaves)
	t.Run("instrument_conversion_gap_finder_names_an_unconverted_file", dwInstrumentConversionGaps)
	t.Run("a_patch_of_plan_waits_for_a_parked_config_load_and_lands_on_its_file", dwConfigPatchAfterLoad)
	t.Run("a2_patch_keeps_the_change_of_a_parked_named_writer", dwConfigPatchAfterNamedWriter)
	t.Run("b_second_converter_waits_rereads_and_writes_nothing", dwConfigSecondConverter)
	t.Run("b0_second_load_after_the_first_finished_writes_nothing", dwConfigSecondLoadSequential)
	t.Run("e_without_the_file_lock_a_parked_reload_holds_the_patch_back", dwConfigReloadVsPatch)
}

// dwOldConfig is the config.json of an install from before the upgrade: the two
// manifest switches, the MCP server's deferred member and the old trust word are
// the old-shape values (C-19); the gateway host and port, a web-search setting,
// the server's other members and an unknown top-level member are unrelated.
func dwOldConfig() string {
	return fmt.Sprintf(`{
  "version": %d,
  "gateway": {"host": "127.0.0.1", "port": 8123},
  "sandbox": {"skill_trust": "warn_unverified"},
  "tools": {
    "manifest": {"compressed": true, "preview_all_lazy": true},
    "mcp": {"enabled": true, "servers": {"github": {"enabled": true, "type": "stdio", "command": "/bin/true", "deferred": true}}},
    "web": {"duckduckgo": {"max_results": 7}}
  },
  "dw_unknown_member": {"kept": "exactly as stored", "n": 3}
}`, config.CurrentVersion)
}

// dwCfgFix is a gateway REST API whose data folder holds the old-shape file.
type dwCfgFix struct {
	api     *restAPI
	routes  routeTable
	home    string
	cfgPath string
	old     []byte // the old file as written
}

func dwNewConfigFixture(t *testing.T) *dwCfgFix {
	t.Helper()
	api, routes := newPermissionsAPI(t) // installs the plan skill (C-23 known key)
	fx := &dwCfgFix{api: api, routes: routes, home: api.homePath, cfgPath: api.configPath(), old: []byte(dwOldConfig())}
	require.NoError(t, os.WriteFile(fx.cfgPath, fx.old, 0o600), "setup: the old install's config.json")
	return fx
}

// dwConversionGaps lists what a converted file still gets wrong (C-19, C-3).
func dwConversionGaps(doc map[string]any) []string {
	var gaps []string
	for _, p := range dwOldShapeMembers {
		if _, present := dwAt(doc, p...); present {
			gaps = append(gaps, strings.Join(p, ".")+" is still stored (C-19 removes it in the converting write)")
		}
	}
	if trust, _ := dwAt(doc, "sandbox", "skill_trust"); trust != "ask" {
		gaps = append(gaps, fmt.Sprintf("sandbox.skill_trust is %v, want ask (C-3: warn_unverified becomes ask)", trust))
	}
	return gaps
}

// dwPatchWaits starts the PATCH of plan to deny and proves, while writer 1 is
// parked, that it waits: seen on a lock inside the config writer, not
// answered, nothing replaced, and one write at the seam.
func dwPatchWaits(t *testing.T, fx *dwCfgFix, pk *dwParker, writer string) *dwPatch {
	t.Helper()
	patch := dwStartPatch(t, fx.api, fx.routes, dwPatchBody)
	pk.Track(patch.run)
	dwWaitLockWaiter(t, "the PATCH of plan to deny", patch.run, patch.outcome, dwConfigFrame, dwPatchFrame)
	assert.False(t, patch.run.finished(),
		"NM-01: the PATCH must not answer while %s is parked inside the config.json writer lock", writer)
	assert.True(t, bytes.Equal(fx.old, dwFileBytes(t, fx.cfgPath)),
		"while %s is parked before its rename, config.json still holds the old bytes: the PATCH replaced nothing", writer)
	assert.Len(t, pk.Writes(), 1, "only %s has reached the write: the PATCH has not written", writer)
	return patch
}

// dwFinish releases writer 1 and waits for both writers.
func dwFinish(t *testing.T, pk *dwParker, writer1 *dwRun, what string, patch *dwPatch) {
	t.Helper()
	pk.Release()
	writer1.wait(t, what)
	patch.run.wait(t, "the PATCH")
	require.NoError(t, writer1.err, "%s must end without an error", what)
	require.Equal(t, http.StatusOK, patch.rec.Code,
		"the PATCH answers 200 once writer 1 released the lock: %s", patch.rec.Body.String())
}

// dwAssertLanded checks the end state of an (a)-shaped row: the PATCH landed on
// writer 1's file.
func dwAssertLanded(t *testing.T, fx *dwCfgFix, writes [][]byte, extraSkip ...string) map[string]any {
	t.Helper()
	require.Len(t, writes, 2,
		"NM-01: two replaces of config.json in all, writer 1's write and the PATCH's own save (a third is a write nobody asked for)")
	w1doc := dwDecode(t, writes[0])
	require.Empty(t, dwConversionGaps(w1doc), "instrument: writer 1's own write is the conversion of the old file")
	plan1, _ := dwAt(w1doc, "sandbox", "skill_policies", "plan")
	require.NotEqual(t, "deny", plan1, "instrument: writer 1's file does not already hold deny, so the PATCH's change is observable")

	finalBytes := dwFileBytes(t, fx.cfgPath)
	final := dwDecode(t, finalBytes)
	assert.True(t, bytes.Equal(writes[1], finalBytes), "the PATCH's write is the file that stays: nothing wrote after it")
	plan, _ := dwAt(final, "sandbox", "skill_policies", "plan")
	assert.Equal(t, "deny", plan, "the PATCH's value survives: sandbox.skill_policies.plan is deny")
	assert.Empty(t, dwLostLeaves(w1doc, final, "sandbox.skill_policies.plan"),
		"the PATCH lands on writer 1's converted file: nothing writer 1 wrote is lost")
	assert.Empty(t, dwLostLeaves(dwDecode(t, fx.old), final, append(append([]string(nil), dwOldShapeSkips...), extraSkip...)...),
		"every unrelated setting of the old file, and its unknown member, is still stored")
	assert.Empty(t, dwConversionGaps(final), "the old members stay gone and the trust word stays translated")
	return final
}

// (a): writer 1 is a command-line config load converting the old file.
func dwConfigPatchAfterLoad(t *testing.T) {
	fx := dwNewConfigFixture(t)
	pk := dwParkFirstWrite(t, fx.cfgPath)
	w1 := pk.Track(dwGo(func() error { _, err := config.LoadConfig(fx.cfgPath); return err }))
	dwWaitWriteParked(t, pk, w1, "writer 1 (a command-line config load of the old file)")

	patch := dwPatchWaits(t, fx, pk, "writer 1")
	dwFinish(t, pk, w1, "writer 1", patch)
	dwAssertLanded(t, fx, pk.Writes())
}

// (a2): writer 1 is a named-change writer (its own change plus the conversion),
// the case the "read before the lock" mutation turns red.
func dwConfigPatchAfterNamedWriter(t *testing.T) {
	const writer1Port = float64(9001)
	fx := dwNewConfigFixture(t)
	pk := dwParkFirstWrite(t, fx.cfgPath)
	w1 := pk.Track(dwGo(func() error {
		_, err := config.UpdateConfigFile(fx.cfgPath, func(m map[string]any) error {
			dwSection(m, "gateway")["port"] = writer1Port
			return nil
		})
		return err
	}))
	dwWaitWriteParked(t, pk, w1, "writer 1 (a named change of gateway.port)")

	patch := dwPatchWaits(t, fx, pk, "writer 1")
	dwFinish(t, pk, w1, "writer 1", patch)
	final := dwAssertLanded(t, fx, pk.Writes(), "gateway.port")

	w1doc := dwDecode(t, pk.Writes()[0])
	port1, _ := dwAt(w1doc, "gateway", "port")
	require.Equal(t, writer1Port, port1, "instrument: writer 1's own write carries its own change")
	port, _ := dwAt(final, "gateway", "port")
	assert.Equal(t, writer1Port, port,
		"NM-01: writer 1's own change survives the PATCH, which read its document inside the lock and applied only its own change")
}

// (b): a second converter started from the old bytes.
func dwConfigSecondConverter(t *testing.T) {
	fx := dwNewConfigFixture(t)
	pk := dwParkFirstWrite(t, fx.cfgPath)
	w1 := pk.Track(dwGo(func() error { _, err := config.LoadConfig(fx.cfgPath); return err }))
	dwWaitWriteParked(t, pk, w1, "writer 1 (a config load of the old file)")

	require.True(t, bytes.Equal(fx.old, dwFileBytes(t, fx.cfgPath)),
		"instrument: the second converter starts while config.json still holds the old bytes")
	var second *config.Config
	w2 := pk.Track(dwGo(func() error {
		var err error
		second, err = config.LoadConfig(fx.cfgPath)
		return err
	}))
	dwWaitLockWaiter(t, "the second converter", w2, func() string { return fmt.Sprintf("error %v", w2.err) }, dwConfigFrame)

	pk.Release()
	w1.wait(t, "writer 1")
	w2.wait(t, "the second converter")
	require.NoError(t, w1.err, "writer 1 must end without an error")
	require.NoError(t, w2.err, "the second converter must end without an error")
	require.NotNil(t, second, "the second load returns a config")

	writes := pk.Writes()
	require.NotEmpty(t, writes, "instrument: writer 1 wrote")
	assert.Len(t, writes, 1,
		"row 72 (b): the second converter re-reads inside the lock, finds the converted file and writes nothing: one replace of config.json in all")
	final := dwFileBytes(t, fx.cfgPath)
	assert.True(t, bytes.Equal(writes[0], final), "config.json is still writer 1's file, byte for byte")
	assert.Empty(t, dwConversionGaps(dwDecode(t, final)), "the file is converted")
}

// (b0): the sequential control, writer 1 finished before the second load.
func dwConfigSecondLoadSequential(t *testing.T) {
	fx := dwNewConfigFixture(t)
	pk := dwWatchWrites(t, fx.cfgPath)

	_, err := config.LoadConfig(fx.cfgPath)
	require.NoError(t, err, "the first load converts the old file")
	require.Len(t, pk.Writes(), 1, "instrument: the first load replaced config.json once")
	first := dwFileBytes(t, fx.cfgPath)

	_, err = config.LoadConfig(fx.cfgPath)
	require.NoError(t, err, "the second load")
	assert.Len(t, pk.Writes(), 1, "founder rule 2026-11-28: a second start finds no old-shape value and writes nothing")
	assert.True(t, bytes.Equal(first, dwFileBytes(t, fx.cfgPath)), "config.json is unchanged by the second load")
}

// (e): one process, the sidecar flock turned into a no-op (as on Windows), so
// only the in-process mutex excludes writers. Writer 1 is the real reload loader.
func dwConfigReloadVsPatch(t *testing.T) {
	t.Cleanup(fileutil.SetFlockNoopForTest())
	fx := dwNewConfigFixture(t)
	creds := newUnlockedStore(t, fx.home)
	rs := &services{homePath: fx.home, reloadOutcome: &reloadOutcomeTracker{}}
	load := newReloadConfigLoader(fx.cfgPath, fx.home, creds, rs)

	pk := dwParkFirstWrite(t, fx.cfgPath)
	w1 := pk.Track(dwGo(func() error { _, err := load(); return err }))
	dwWaitWriteParked(t, pk, w1, "writer 1 (the reload loader, newReloadConfigLoader)")

	patch := dwPatchWaits(t, fx, pk, "the reload")
	dwFinish(t, pk, w1, "the reload loader", patch)
	dwAssertLanded(t, fx, pk.Writes())
}

// dwWatchWrites records every write of path and parks none.
func dwWatchWrites(t *testing.T, path string) *dwParker {
	t.Helper()
	pk := dwParkFirstWrite(t, path)
	pk.Release()
	return pk
}

// dwSeedConfig writes a minimal current-version config.json and returns its path.
func dwSeedConfig(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	require.NoError(t, os.WriteFile(path, []byte(fmt.Sprintf(`{"version": %d}`, config.CurrentVersion)), 0o600))
	return path
}

// dwSetFlag is a named change that sets one top-level member.
func dwSetFlag(path, name string) func() error {
	return func() error {
		_, err := config.UpdateConfigFile(path, func(m map[string]any) error { m[name] = true; return nil })
		return err
	}
}

// Instrument: the barrier counts a real lock waiter and not the parked holder.
func dwInstrumentWaiter(t *testing.T) {
	path := dwSeedConfig(t)
	pk := dwParkFirstWrite(t, path)
	holder := pk.Track(dwGo(dwSetFlag(path, "dw_holder")))
	dwWaitWriteParked(t, pk, holder, "the holder")
	assert.Zero(t, dwLockWaiters(dwConfigFrame),
		"instrument: the parked holder is inside the config writer but waits on a channel, so it is not counted as a waiter")

	waiter := pk.Track(dwGo(dwSetFlag(path, "dw_waiter")))
	dwWaitLockWaiter(t, "the second writer", waiter, func() string { return fmt.Sprintf("error %v", waiter.err) }, dwConfigFrame)
	assert.Equal(t, 1, dwLockWaiters(dwConfigFrame), "instrument: the second writer, and only it, is seen waiting on the lock")
	assert.False(t, waiter.finished(), "instrument: the waiting writer has not finished")

	pk.Release()
	holder.wait(t, "the holder")
	waiter.wait(t, "the second writer")
	require.NoError(t, holder.err)
	require.NoError(t, waiter.err)
	doc := dwReadDoc(t, path)
	assert.Equal(t, true, doc["dw_holder"], "the holder's change is stored")
	assert.Equal(t, true, doc["dw_waiter"], "the waiter's change is stored too: it read inside the lock")
	assert.Len(t, pk.Writes(), 2, "two writes of the file")
}

// Instrument: a writer that is not excluded is seen finishing while the holder
// is parked, so "answered while parked" is detectable by this harness.
func dwInstrumentOtherFile(t *testing.T) {
	pathA, pathB := dwSeedConfig(t), dwSeedConfig(t)
	pk := dwParkFirstWrite(t, pathA)
	holder := pk.Track(dwGo(dwSetFlag(pathA, "dw_holder")))
	dwWaitWriteParked(t, pk, holder, "the holder")

	other := pk.Track(dwGo(dwSetFlag(pathB, "dw_other")))
	select {
	case <-other.done:
	case <-time.After(dwBarrierWait):
		t.Fatalf("a writer of another file did not finish while the holder was parked: the seam holds more than its own path.\n%s", dwDump())
	}
	require.NoError(t, other.err)
	assert.False(t, holder.finished(), "instrument: the holder is still parked while the other writer is done")
	assert.Equal(t, true, dwReadDoc(t, pathB)["dw_other"], "the other file holds its writer's change")
	assert.Len(t, pk.Writes(), 1, "only the holder's write was recorded for the watched path")
	pk.Release()
	holder.wait(t, "the holder")
	require.NoError(t, holder.err)
}

// Instrument: the lost-leaf finder names a changed value, an absent member and a
// member that stopped being an object, honours the skip paths, ignores what a
// writer ADDED, and finds nothing when a document is compared with itself. The
// end-state checks of rows (a), (a2), (b) and (e) rest on it, so it must be able
// to say "lost".
func dwInstrumentLostLeaves(t *testing.T) {
	before := map[string]any{
		"a": map[string]any{"b": float64(1), "c": float64(2)},
		"d": []any{"x"},
		"e": map[string]any{},
		"f": "kept",
	}
	after := map[string]any{
		"a": map[string]any{"b": float64(1), "c": float64(3)},
		"e": "no longer an object",
		"f": "kept",
		"g": "added by the writer",
	}
	assert.Equal(t,
		[]string{"a.c (was 2, now 3)", "d (absent now)", "e (no longer an object)"},
		dwLostLeaves(before, after),
		"instrument: a changed value, an absent member and a member that stopped being an object are all named, an added member is not")
	assert.Equal(t, []string{"d (absent now)"}, dwLostLeaves(before, after, "a.c", "e"),
		"instrument: a skipped path (and everything under it) is not named")
	assert.Empty(t, dwLostLeaves(before, before), "instrument: a document loses nothing against itself")
}

// Instrument: the conversion-gap finder reports every old member and the old
// trust word of the fixture's old file, and reports nothing for a converted one,
// so "the file is converted" in the rows above is a check that could say no.
func dwInstrumentConversionGaps(t *testing.T) {
	gaps := dwConversionGaps(dwDecode(t, []byte(dwOldConfig())))
	assert.Len(t, gaps, 4, "instrument: the old file holds three old members and the old trust word: %v", gaps)

	converted := dwDecode(t, []byte(`{"sandbox": {"skill_trust": "ask"}, "tools": {"manifest": {}, "mcp": {"servers": {"github": {"enabled": true}}}}}`))
	assert.Empty(t, dwConversionGaps(converted), "instrument: a converted file has no gap")

	untranslated := dwDecode(t, []byte(`{"sandbox": {"skill_trust": "allow"}}`))
	gaps = dwConversionGaps(untranslated)
	require.Len(t, gaps, 1, "instrument: a trust word other than ask is the one gap: %v", gaps)
	assert.Contains(t, gaps[0], "sandbox.skill_trust is allow, want ask", "instrument: the gap names the stored word")
}

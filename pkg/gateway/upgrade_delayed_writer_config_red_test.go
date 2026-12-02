package gateway

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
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

// Test 72, group C: the delayed writers of config.json (items (e) of the row and
// the named-change row (a2)). Spec: NM-01 (line 413): every write of config.json
// is "one read–change–replace cycle held under that file's ordinary writer lock"
// and each writer hands in only "its own intended change, applied to the document
// read inside the lock"; the writer-lock table (the process-wide
// path-keyed mutex, then the sidecar config.json.lock, both taken inside
// UpdateConfigFile); row 72 items (a2), (e).
//
// Removed with the start-up upgrade path (founder decision Q39 A, 2026-11-30,
// the greenfield rule: no install holds an old-shape file, nothing converts one):
// row (a) (a parked config load that converts the old file), row (b) (a second
// converter that finds the converted file and writes nothing), row (b0) (the
// sequential control of (b)), the instrument that named an unconverted file, and
// the C-19 / C-3 assertions that writer 1's write is the conversion of the old
// file. Rows (a2) and (e) are kept and re-seeded from a file in the current
// shape: their oracle is NM-01, which never needed the old shape. Row (a2) takes
// its writer 1 from a real, settled start of the current-shape folder of the
// provider rows (dwsStart): the real configure_provider tool, as row 72 (a) names
// it (team-lead ruling on test 72 (a), option B). Row (e) keeps the hand-written
// seed below.
//
// How a delayed writer is made: fileutil.SetWriteFaultForTest, the seam the row
// names, parks the FIRST write of config.json at the top of WriteFileAtomic, so
// writer 1 sits inside the in-process mutex and the sidecar flock with the file
// on disk still untouched. The second writer is then seen waiting on a lock by
// the goroutine-stack barrier of the kit (upgrade_delayed_writer_kit_red_test.go)
// BEFORE writer 1 is released; a second writer that answered while writer 1 was
// parked fails the row with a goroutine dump. Every write of config.json is
// recorded (order, bytes): the count is the oracle that exactly two writes happen,
// writer 1's and the PATCH's (dwAssertLanded).
//
// The PATCH of row (a2) goes through a second REST handler object over the same
// folder and agent loop (dwsSecondAPI), not through the started gateway's own
// object. The spec's test table (row 72, line 2718 of the spec frozen at a6fff3715)
// asks for "two writers with separate store instances and file handles (the
// sidecar flock excludes separate open files in one process as across processes)",
// and the lock that row (a) is about is the config.json writer lock. The system
// tools take the gateway object's config write lock (restAPI.configMu) first
// (pkg/sysagent/tools/shared_revision.go::withSharedResourceWrite, wired to
// pkg/gateway/gateway_reload.go::lockConfigWrites), and
// pkg/gateway/rest_permissions.go::patchPermissionSettings takes the same lock
// before it reaches config.UpdateConfigFile. A PATCH through the gateway's own
// object therefore waits on that mutex, with no frame of pkg/config.updateConfigFile
// on its stack, and never reaches the file lock; a mutation of the writer lock
// could not turn the row red. Through the second object (row (a2)) the configMu
// of the started gateway is not taken, but the D12 write path holds the
// agent-loop lock across the parked write (lock order configMu, agent-loop
// lock, config.json lock, spec line 437), so the PATCH is seen waiting there
// (dwAgentLoopLockFrame) instead of inside the config writer.
//
// The seed of row (e) is a hand-written JSON string in the current shape. It
// carries no skill map on purpose: the plan skill the fixture installs has no
// stored value, so the C-2 self-heal adds it inside the first writer's cycle
// (that is what makes a config reload a writer in row (e)), and it holds no
// Skill: deny, so the PATCH of plan to deny changes the stored value and the row
// can see it. Writer 1's write is observed as the bytes writer 1 itself handed
// to WriteFileAtomic, and the final file is compared with them.
//
// Mutations for CHECK (listed, not run by the author):
//  1. read the stored bytes before taking the locks: (a2) red (writer 1's
//     endpoint change is lost);
//  2. no lock at all: (a2), (e) red;
//  3. the in-process mutex moved out of UpdateConfigFile (R2-01): (e) red, the
//     others stay green because the sidecar flock still excludes the PATCH's
//     separate file handle (the barrier accepts a flock wait).
//
// Expected GREEN on arrival (the writer lock exists): a conformance guard, not a
// RED test; its proof of failability is the mutation list above and the three
// instrument rows.

const (
	// dwConfigFrame is the frame of every goroutine inside the one config writer.
	dwConfigFrame = "pkg/config.updateConfigFile("
	// dwAgentLoopLockFrame is the frame of a writer waiting at the agent-loop
	// lock: the D12 write path takes the agent-loop lock before the config.json
	// writer lock (spec line 437's order: configMu, agent-loop lock, config.json
	// lock), and the parked system-tool write holds it for its whole write, so
	// the PATCH of row (a2) waits inside AgentLoop.GetConfig's RLock — the
	// published read of rest_config.go::writeConfigJSONLocked — with no
	// pkg/config.updateConfigFile frame on its stack yet.
	dwAgentLoopLockFrame = "pkg/agent.(*AgentLoop).GetConfig("
	// dwPatchFrame is the REST handler of the PATCH under test.
	dwPatchFrame = "patchPermissionSettings"
	// dwPatchBody is the gateway PATCH of the row: plan to Deny.
	dwPatchBody = `{"skill_policies":{"plan":"deny"}}`
)

func dwConfigGroup(t *testing.T) {
	t.Run("instrument_barrier_counts_a_waiter_and_not_the_parked_holder", dwInstrumentWaiter)
	t.Run("instrument_a_writer_of_another_file_finishes_while_the_holder_is_parked", dwInstrumentOtherFile)
	t.Run("instrument_lost_leaf_finder_names_a_lost_change", dwInstrumentLostLeaves)
	t.Run("a2_patch_keeps_the_change_of_a_parked_named_writer", dwConfigPatchAfterNamedWriter)
	t.Run("e_without_the_file_lock_a_parked_reload_holds_the_patch_back", dwConfigReloadVsPatch)
}

// dwConfigSeed is the config.json of the group's fixture, in the current shape: the gateway host
// and port, a web-search setting, an MCP server's members and an unknown top-level member. It
// holds no skill map, so the first write after it is seeded is the C-2 self-heal adding the
// installed plan skill.
func dwConfigSeed() string {
	return fmt.Sprintf(`{
  "version": %d,
  "gateway": {"host": "127.0.0.1", "port": 8123},
  "tools": {
    "mcp": {"enabled": true, "servers": {"github": {"enabled": true, "type": "stdio", "command": "/bin/true"}}},
    "web": {"duckduckgo": {"max_results": 7}}
  },
  "dw_unknown_member": {"kept": "exactly as stored", "n": 3}
}`, config.CurrentVersion)
}

// dwCfgFix is a gateway REST API whose data folder holds the seeded file.
type dwCfgFix struct {
	api     *restAPI
	routes  routeTable
	home    string
	cfgPath string
	seed    []byte // the seeded file as written
}

func dwNewConfigFixture(t *testing.T) *dwCfgFix {
	t.Helper()
	api, routes := newPermissionsAPI(t) // installs the plan skill (C-23 known key)
	fx := &dwCfgFix{api: api, routes: routes, home: api.homePath, cfgPath: api.configPath(), seed: []byte(dwConfigSeed())}
	require.NoError(t, os.WriteFile(fx.cfgPath, fx.seed, 0o600), "setup: the install's config.json")
	return fx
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
	assert.True(t, bytes.Equal(fx.seed, dwFileBytes(t, fx.cfgPath)),
		"while %s is parked before its rename, config.json still holds the seeded bytes: the PATCH replaced nothing", writer)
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

// dwAssertLanded checks the end state of row (e): the PATCH landed on writer 1's
// file (row (a2) reads its own end state, over the provider rows of its folder,
// in dwConfigPatchAfterNamedWriter). The two assertions that named the old-shape
// conversion (writer 1's own write is the converted file; the old members stay
// gone) went with the start-up upgrade path (Q39 A); the seeded file has no old
// member.
func dwAssertLanded(t *testing.T, fx *dwCfgFix, writes [][]byte) {
	t.Helper()
	require.Len(t, writes, 2,
		"NM-01: two replaces of config.json in all, writer 1's write and the PATCH's own save (a third is a write nobody asked for)")
	w1doc := dwDecode(t, writes[0])
	plan1, _ := dwAt(w1doc, "sandbox", "skill_policies", "plan")
	require.NotEqual(t, "deny", plan1, "instrument: writer 1's file does not already hold deny, so the PATCH's change is observable")

	finalBytes := dwFileBytes(t, fx.cfgPath)
	final := dwDecode(t, finalBytes)
	assert.True(t, bytes.Equal(writes[1], finalBytes), "the PATCH's write is the file that stays: nothing wrote after it")
	plan, _ := dwAt(final, "sandbox", "skill_policies", "plan")
	assert.Equal(t, "deny", plan, "the PATCH's value survives: sandbox.skill_policies.plan is deny")
	assert.Empty(t, dwLostLeaves(w1doc, final, "sandbox.skill_policies.plan"),
		"the PATCH lands on writer 1's file: nothing writer 1 wrote is lost")
	assert.Empty(t, dwLostLeaves(dwDecode(t, fx.seed), final),
		"every setting of the seeded file, and its unknown member, is still stored")
}

// (a2): row 72 (a). Writer 1 is the real configure_provider tool, a named writer
// (its own change of one provider's endpoint, handed to config.UpdateConfigFile),
// parked inside the lock. The PATCH of plan to Deny, through a second REST object
// over the folder (dwsSecondAPI, see the header), must wait for it and, once
// writer 1 resumes, land on writer 1's file: the result holds plan: deny, writer
// 1's change and every unrelated setting. This is the case the read-before-the-lock
// mutation turns red.
//
// Where the wait is seen (developer's D12 stack): writer 1's ordered write takes
// the agent-loop lock before the config.json writer lock (spec line 437's lock
// order), so while it sits parked the PATCH blocks inside
// AgentLoop.GetConfig's RLock — the published read of
// writeConfigJSONLocked — before it reaches the file's writer lock. The
// barrier therefore looks for the agent-loop frames, not dwConfigFrame. The
// row's promise is unchanged: the PATCH answers only after writer 1 released
// the lock, and the later change survives on writer 1's file.
func dwConfigPatchAfterNamedWriter(t *testing.T) {
	const why = "row 72 (a): the PATCH of plan to deny while configure_provider is parked inside the config.json writer lock"
	fx := dwsStart(t, dwsCurrentHome(t), true)
	revision := dwsProviderRevision(t, fx, "ollama") // read before anything is parked
	storedBytes := dwFileBytes(t, fx.cfgPath)
	storedBefore := dwDecode(t, storedBytes)
	rowsBefore := dwsProviders(t, storedBefore)

	pk := dwParkFirstWrite(t, fx.cfgPath)
	w1 := dwsStartTool(fx, pk, "configure_provider",
		map[string]any{"name": "ollama", "api_base": dwsNewEndpointA, "expected_revision": revision})
	dwWaitWriteParked(t, pk, w1.run, "writer 1 (configure_provider for ollama)")

	patch := dwsStartPatch(pk, dwsSecondAPI(fx), dwPatchBody)
	// Re-aimed to the agent-loop lock frames (D12): writer 1's ordered write
	// holds the agent-loop lock through its parked config.json write (lock
	// order configMu, agent-loop lock, config.json lock, spec line 437), so
	// the PATCH waits at AgentLoop.GetConfig before any updateConfigFile
	// frame exists. Row (e)'s writer 1 holds no agent-loop lock, so
	// dwPatchWaits still sees the config-writer frames there.
	dwWaitLockWaiter(t, "the PATCH of plan to deny", patch.run, patch.outcome, dwAgentLoopLockFrame, dwPatchFrame)
	dwsHeldBack(t, fx, pk, storedBytes, patch.run, "writer 1", "the PATCH")
	dwsFinish(t, pk, w1.run, patch.run, "writer 1", "the PATCH")
	require.Equal(t, http.StatusOK, patch.rec.Code,
		"%s: the PATCH answers 200 once writer 1 released the lock: %s", why, patch.rec.Body.String())

	writes := pk.Writes()
	require.Len(t, writes, 2,
		"%s: two replaces of config.json in all, writer 1's and the PATCH's own save (a third is a write nobody asked for)", why)
	w1doc := dwDecode(t, writes[0])
	require.Equal(t, dwsNewEndpointA, dwsProviders(t, w1doc)[0]["api_base"], "instrument: writer 1's own write carries its own change")
	plan1, _ := dwAt(w1doc, "sandbox", "skill_policies", "plan")
	require.NotEqual(t, "deny", plan1, "instrument: writer 1's file does not already hold deny, so the PATCH's change is observable")

	finalBytes := dwFileBytes(t, fx.cfgPath)
	assert.True(t, bytes.Equal(writes[1], finalBytes), "%s: the PATCH's write is the file that stays, nothing wrote after it", why)
	final := dwDecode(t, finalBytes)
	plan, _ := dwAt(final, "sandbox", "skill_policies", "plan")
	assert.Equal(t, "deny", plan, "%s: the PATCH's value survives: sandbox.skill_policies.plan is deny", why)
	rows := dwsProviders(t, final)
	require.Len(t, rows, 2, "%s: both provider rows are stored", why)
	assert.Equal(t, dwsNewEndpointA, rows[0]["api_base"],
		"NM-01: writer 1's own change survives the PATCH, which read its document inside the lock and applied only its own change")
	assert.Empty(t, dwsDiff(rowsBefore[0], rows[0], "api_base"), "%s: every other member of the changed provider row stays as stored", why)
	assert.Empty(t, dwsDiff(rowsBefore[1], rows[1]), "%s: the other provider row stays as stored", why)
	assert.Empty(t, dwLostLeaves(storedBefore, final, "providers", "sandbox.skill_policies.plan"),
		"%s: every other setting of the stored file, and its unknown member, is still stored", why)
}

// dwsSecondAPI is a second REST handler object over the started folder and its
// agent loop, built the way nsBootWith builds the first one. It has its own config
// write lock (restAPI.configMu), so a request through it meets a parked writer at
// the config.json writer lock and not at the gateway object's configMu, which the
// system tools hold first (see the header).
func dwsSecondAPI(fx *dwsFixture) *restAPI {
	return &restAPI{agentLoop: fx.st.api.agentLoop, homePath: fx.st.api.homePath}
}

// dwsStartPatch starts the PATCH of dwPatchBody against a REST object, in its
// own goroutine, through the handler itself with the administrator role the REST
// tests give a request. The route table's sign-in and bearer are not what NM-01
// is about, so no route table is built for a folder that has none.
func dwsStartPatch(pk *dwParker, api *restAPI, body string) *dwPatch {
	r := httptest.NewRequest(http.MethodPatch, "/api/v1/security/permissions", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	p := &dwPatch{rec: httptest.NewRecorder()}
	p.run = pk.Track(dwGo(func() error {
		api.HandlePermissionSettings(p.rec, withAdminRole(r))
		return nil
	}))
	return p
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
// is parked, so a writer that answered while parked is detectable by this harness.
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
// end-state checks of rows (a2) and (e) rest on it, so it must be able to say
// "lost".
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

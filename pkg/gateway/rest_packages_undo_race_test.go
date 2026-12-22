package gateway

// TA-UNDO (#1094), CA223/224 as quoted in the lead's 9 Dec 2026 brief.
// Independent oracles: spec-b8 D8-11 (line 145), base U2f, and the brief's
// immediate delete-equivalence requirement. GREEN and mutation proof belong
// to a fresh CHECK instance, not this RED author. No parallel tests: seams
// are process-wide. The reload edge uses real entity loading/registry swaps.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// undoRaceReload supplies the external reload dispatcher, NOT the undo or its
// stores. It reads disk with the production roster regression guard intact,
// then runs the actual AgentLoop registry swap. No delay or post-Undo refresh.
func undoRaceReload(t *testing.T, api *restAPI) *int {
	t.Helper()
	api.agentLoop.GetConfig().Version = config.CurrentVersion
	cfgBytes, marshalErr := json.Marshal(api.agentLoop.GetConfig())
	require.NoError(t, marshalErr)
	require.NoError(t, os.WriteFile(api.configPath(), cfgBytes, 0o600))
	calls := new(int)
	reload := func() error {
		(*calls)++
		cfg, loadErr := config.LoadConfig(api.configPath())
		if loadErr != nil {
			return loadErr
		}
		if rosterErr := populateAgentsListFromEntityStoreStrict(cfg, api.homePath); rosterErr != nil {
			return rosterErr
		}
		// A real reload may remove managers from the loop's current map.
		// Retain the fixture's exact handles before that swap so cleanup can
		// stop/join even a removed manager's live-view sweeper.
		for _, manager := range api.agentLoop.BrowserManagers() {
			t.Cleanup(manager.Shutdown)
		}
		return api.agentLoop.ReloadProviderAndConfig(context.Background(), &restMockProvider{}, cfg)
	}
	api.agentLoop.SetReloadFunc(reload)
	packageT5.Reload = func() (bool, error) {
		reloadErr := reload()
		return reloadErr == nil, reloadErr
	}
	return calls
}

func undoRaceCall(t *testing.T, f *b8GatewayFixture, method, path string, body []byte) packageHTTP {
	t.Helper()
	return b8SessionCall(t, f.chain, f.first, method, path, "application/json", body)
}

func undoRaceImported(t *testing.T) (*b8GatewayFixture, string, *int) {
	t.Helper()
	f := newB8GatewayFixture(t, false)
	calls := undoRaceReload(t, f.api)
	got := b8Apply(t, f, f.first, "new", nil, nil)
	require.Equal(t, http.StatusOK, got.Code, "fixture: actual Add as new must succeed; body=%s", got.Body)
	result := decodeApplyResult(t, got)
	require.Len(t, result.Created, 1)
	id := result.Created[0].NewId
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"))
	require.Contains(t, undoRaceListed(t, f), id, "instrument: GET list sees imported ID before Undo")
	detail := undoRaceCall(t, f, http.MethodGet, "/api/v1/agents/"+id, nil)
	require.Equal(t, http.StatusOK, detail.Code, "instrument: detail works before Undo; body=%s", detail.Body)
	_, registered := f.api.agentLoop.GetRegistry().GetAgent(id)
	require.True(t, registered, "instrument: imported agent really entered the in-memory registry")
	return f, id, calls
}

func undoRaceListed(t *testing.T, f *b8GatewayFixture) []string {
	t.Helper()
	got := undoRaceCall(t, f, http.MethodGet, "/api/v1/agents/", nil)
	require.Equal(t, http.StatusOK, got.Code, "real agent list; body=%s", got.Body)
	var rows []gen.Agent
	require.NoError(t, json.Unmarshal(got.Body, &rows))
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.Id)
	}
	return ids
}

func undoRaceAnswer(t *testing.T, got packageHTTP) gen.PackageImportUndoResult {
	t.Helper()
	require.Equal(t, http.StatusOK, got.Code, "actual Undo, not a setup refusal; body=%s", got.Body)
	var answer gen.PackageImportUndoResult
	require.NoError(t, json.Unmarshal(got.Body, &answer))
	require.NotNil(t, answer.RemovedItems)
	require.NotNil(t, answer.KeptItems)
	return answer
}

func undoRaceAbsent(t *testing.T, f *b8GatewayFixture, id string) {
	t.Helper()
	// Non-fatal assertions expose all three independent ghosts in one RED run.
	assert.NotContains(t, undoRaceListed(t, f), id, "CA223: immediate agent list must omit the undone agent")
	got := undoRaceCall(t, f, http.MethodGet, "/api/v1/agents/"+id, nil)
	assert.Equal(t, http.StatusNotFound, got.Code, "CA223: immediate GET of undone agent must be 404, never 500; body=%s", got.Body)
	_, registered := f.api.agentLoop.GetRegistry().GetAgent(id)
	assert.False(t, registered, "CA223: the in-memory registry must no longer serve the undone agent")
}

func TestPackageUndoRace_T1LiveUndoImmediatelyForgetsAgent(t *testing.T) {
	f, id, calls := undoRaceImported(t)
	before := *calls
	answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
	require.Empty(t, answer.KeptItems, "CA223: untouched imported agent is removed")
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"), "control: durable agent record really removed")
	undoRaceAbsent(t, f, id)
	assert.Equal(t, before+1, *calls, "CA223: one live reload for the whole undo before answering")
}

func TestPackageUndoRace_T2StartupRecoveryImmediatelyForgetsAgent(t *testing.T) {
	f, id, calls := undoRaceImported(t)
	// There is no recovery REST endpoint. Interrupt the actual handler's shared
	// phases after durable reverse intent, then use the real before-listener
	// recovery entry point (pass 2 has a running gateway and loaded roster).
	u := &packageUndoRun{a: f.api, ctx: packageCtx(t), id: f.id, actor: "b8-first-person"}
	require.NoError(t, u.load())
	require.NoError(t, u.decide())
	require.Len(t, u.agents, 1)
	require.Empty(t, u.agents[0].kept, "fixture: untouched agent approved for recovery")
	require.NoError(t, u.writeIntent())
	dir := u.dir
	u.close()
	j, journalErr := omnpkg.ReadJournal(dir)
	require.NoError(t, journalErr)
	require.Equal(t, omnpkg.JournalRollingBack, j.State)
	require.Equal(t, omnpkg.UndoPerson, j.UndoPolicy)
	before := *calls
	f.api.recoverImportsBeforeListener(packageCtx(t))
	// Start-up recovery retires a settled staging (base J3); unlike a live
	// person Undo it does not retain a rolled_back journal for readback.
	require.NoDirExists(t, dir, "J3: completed recovery retires its staging")
	entries := b2RecoveryAudit(t, f.api.homePath)
	require.Len(t, entries, 1, "control: real recovery audit proves the reverse operation ran")
	require.Equal(t, "rolled_back", entries[0].Details["outcome"])
	require.Equal(t, f.id, entries[0].Details["staging_id"])
	require.NotContains(t, entries[0].Details, "leftovers", "control: recovery did not keep the untouched agent")
	require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"), "control: recovery really removed the record")
	undoRaceAbsent(t, f, id)
	assert.Equal(t, before+1, *calls, "CA223: one runtime reload after recovery removes agents")
}

// not-wire-format: a comparison of observable deletion outcomes, not an API carrier.
type undoRaceEndState struct {
	listed, registered, allowed, folder bool
	detailStatus                        int
}

func undoRaceEnd(t *testing.T, f *b8GatewayFixture, id string) undoRaceEndState {
	t.Helper()
	state := undoRaceEndState{}
	for _, listedID := range undoRaceListed(t, f) {
		state.listed = state.listed || listedID == id
	}
	state.detailStatus = undoRaceCall(t, f, http.MethodGet, "/api/v1/agents/"+id, nil).Code
	_, state.registered = f.api.agentLoop.GetRegistry().GetAgent(id)
	state.allowed = f.api.agentLoop.ApprovalGrants().IsAllowed("undo-race-chat", id, "delete_task", map[string]any{"task_id": "undo-race-task"})
	_, statErr := os.Stat(filepath.Join(f.api.homePath, "agents", id))
	if statErr == nil {
		state.folder = true
	} else {
		require.ErrorIs(t, statErr, os.ErrNotExist, "folder probe must not treat a read error as absence")
	}
	return state
}

func TestPackageUndoRace_T3UndoEqualsNormalDelete(t *testing.T) {
	// Always build and check the normal-delete reference in this test's main
	// body, so a subtest filter can never skip the reference operation.
	f, id, calls := undoRaceImported(t)
	undoRaceAllowance(t, f, id)
	before := *calls
	revision, revisionErr := agentstore.New(f.api.homePath).PeekRevision(id)
	require.NoError(t, revisionErr)
	got := undoRaceCall(t, f, http.MethodDelete, "/api/v1/agents/"+id+"?revision="+revision, nil)
	require.Equal(t, http.StatusOK, got.Code, "control: normal REST DELETE succeeds; body=%s", got.Body)
	normal := undoRaceEnd(t, f, id)
	assert.Equal(t, undoRaceEndState{detailStatus: http.StatusNotFound, folder: normal.folder}, normal, "normal delete must end allowances and runtime visibility")
	assert.Equal(t, before+1, *calls, "one reload for normal deletion")
	t.Logf("normal DELETE leaves agent home folder=%v (CA debt if true)", normal.folder)

	twin, twinID, twinCalls := undoRaceImported(t)
	undoRaceAllowance(t, twin, twinID)
	beforeUndo := *twinCalls
	answer := undoRaceAnswer(t, undoRaceCall(t, twin, http.MethodPost, "/api/v1/packages/import/"+twin.id+"/undo", nil))
	require.Empty(t, answer.KeptItems)
	assert.Equal(t, normal, undoRaceEnd(t, twin, twinID), "CA223: Undo must have the same list, GET, registry, allowances and folder end state as normal DELETE")
	assert.Equal(t, beforeUndo+1, *twinCalls, "one reload for complete Undo")
}

func undoRaceAllowance(t *testing.T, f *b8GatewayFixture, id string) {
	t.Helper()
	end, recorded := f.api.agentLoop.ApprovalGrants().RecordFor(id, "delete_task", map[string]any{"task_id": "undo-race-task"}, time.Hour)
	require.True(t, recorded, "fixture: imported agent has an active allowance")
	require.False(t, end.IsZero())
	require.True(t, undoRaceEnd(t, f, id).allowed, "instrument: allowance lookup sees the grant before deletion")
}

// Ruling 225 (lead's 9 Dec message) supplies the exact warning oracle.
// OpenAPI: PackageImportUndoResult.warnings[].code and .message, both strings;
// backend owns the missing description amendment, not this test author.
func TestPackageUndoRace_T4ReloadFailureAppearsInUndoAnswer(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		unconfirmed   bool
	}{
		{"failed", "agent was deleted from storage but runtime activation failed; retry reload before treating it as inactive", false},
		{"unconfirmed", "agent was deleted from storage but runtime activation was not confirmed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, id, _ := undoRaceImported(t)
			fault := errors.New("synthetic undo reload failure")
			if tc.unconfirmed {
				fault = nil
				previous := reloadWaitTimeout
				reloadWaitTimeout = 0
				t.Cleanup(func() {
					reloadWaitTimeout = previous
					f.api.agentLoop.ClearReloadPending()
				})
			}
			// The same failure is supplied on both existing activation edges:
			// SetReloadFunc (normal delete) and packageT5.Reload (package apply).
			f.api.agentLoop.SetReloadFunc(func() error {
				if tc.unconfirmed {
					f.api.agentLoop.MarkReloadPending()
				}
				return fault
			})
			packageT5.Reload = func() (bool, error) { return false, fault }
			answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
			require.Empty(t, answer.KeptItems)
			require.Len(t, answer.RemovedItems, 1, "CA225: deletion succeeded on disk despite failed activation")
			require.Equal(t, "agent:"+specSourceID, answer.RemovedItems[0].Ref)
			require.Equal(t, gen.PackageItemRowActionRemoved, answer.RemovedItems[0].Action)
			require.NotNil(t, answer.RemovedItems[0].NewId)
			require.Equal(t, id, *answer.RemovedItems[0].NewId)
			require.NotNil(t, answer.Warnings, "CA225: a clean 200 must not hide failed or unconfirmed reload")
			require.Len(t, *answer.Warnings, 1, "CA225: exactly one reload warning, no duplicate/audit warnings")
			warning := (*answer.Warnings)[0]
			assert.Equal(t, "reload_failed", warning.Code)
			assert.Equal(t, tc.message, warning.Message)
			assert.Nil(t, warning.ElementSourceId)
			assert.Nil(t, warning.Items)
		})
	}
}

const undoRaceSkill = "undo-notes"

// Grant/connector construction uses independently authored archive records.
// A positive grant-generation check prevents a false green from a dropped skill.
func undoRaceWithKinds(t *testing.T, withSkill, withConnector bool) (*b8GatewayFixture, string) {
	t.Helper()
	f := newB8GatewayFixture(t, false)
	extra := []b8BundleElement{}
	record := mainRecord(specSourceID, "Undo Writer", "Uses imported tools")
	if withConnector {
		// The real planner enumerates stored credential names even for a
		// connector without secret fields. Supply an actual unlocked store.
		f.api.credStore = credentials.NewStore(filepath.Join(f.api.homePath, "credentials.json"))
		require.NoError(t, f.api.credStore.UnlockWithKey(make([]byte, 32)))
		t.Cleanup(f.api.credStore.Close)
		f.api.agentLoop.GetConfig().Version = config.CurrentVersion
		require.NoError(t, os.WriteFile(f.api.configPath(), b8JSON(t, f.api.agentLoop.GetConfig()), 0o600))
		connectorID := omnpkg.ConnectorSourceID("undo-mcp")
		connector := omnpkg.ConnectorRecord{Schema: 1, Name: "undo-mcp", Type: "sse", URL: "https://mcp.example.invalid/sse", EnvNames: []string{}, HeaderNames: []string{}}
		extra = append(extra, b8BundleElement{Element: omnpkg.ManifestElement{Type: "connector", SourceID: connectorID, Name: "undo-mcp"},
			Files: map[string][]byte{"omnipus/connectors/" + connectorID + ".json": b8JSON(t, connector)}})
		record["tools"] = map[string]any{"mcp": map[string]any{"servers": []map[string]any{{"id": "undo-mcp"}}}}
	}
	if withSkill {
		extra = append(extra, b8BundleElement{Element: omnpkg.ManifestElement{Type: "skill", SourceID: undoRaceSkill, Name: undoRaceSkill},
			Files: map[string][]byte{"omnipus/skills/" + undoRaceSkill + "/SKILL.md": []byte("---\nname: undo-notes\ndescription: Keeps notes for an import.\n---\n# Notes\n")}})
		record["skills"] = []string{undoRaceSkill}
	}
	b8UploadBundle(t, f, b8AgentRecordBundle(t, record, extra...))
	preview := b8Preview(t, b8Replan(t, f, f.first, "new", nil))
	if withSkill {
		require.Equal(t, gen.PackageItemRowActionAdd, b8Row(t, preview.Items, "skill:"+undoRaceSkill).Action, "fixture: same import ADDS the granted skill")
	}
	got := b8Apply(t, f, f.first, "new", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, got.Code, "fixture: real agent + connector (+ skill) apply; body=%s", got.Body)
	result := decodeApplyResult(t, got)
	require.Len(t, result.Created, 1)
	id := result.Created[0].NewId
	created, readErr := agentstore.New(f.api.homePath).Get(id)
	require.NoError(t, readErr)
	assignments := []string{}
	if created.Tools != nil {
		for _, binding := range created.Tools.MCP.Servers {
			assignments = append(assignments, binding.ID)
		}
	}
	require.Empty(t, assignments, "lead-confirmed design limitation: MCP assignments are not imported; do not make a person edit to attach one")
	if withConnector {
		require.Contains(t, resultWarningCodes(result), "mcp_binding_dropped", "known importer limitation is disclosed, never silently treated as an assigned connector")
		require.Equal(t, "https://mcp.example.invalid/sse", readPersistedMCPServer(t, f.api.homePath, "undo-mcp")["url"], "instrument: the connector itself really was imported")
	} else {
		require.Empty(t, f.api.agentLoop.GetConfig().Tools.MCP.Servers, "instrument: skill-only case does not depend on a connector")
	}
	if withSkill {
		generation, generationErr := skills.ReadGeneration(filepath.Join(f.api.homePath, "skills", undoRaceSkill))
		require.NoError(t, generationErr)
		require.NotEmpty(t, generation)
		require.Equal(t, []string{undoRaceSkill}, created.Skills)
		require.Equal(t, map[string]string{undoRaceSkill: generation}, created.SkillGrants, "instrument: imported agent HOLDS the newly imported skill incarnation")
	} else {
		require.Empty(t, created.Skills)
		require.Empty(t, created.SkillGrants)
	}
	return f, id
}

func undoRaceUnchangedRemoved(t *testing.T, f *b8GatewayFixture, id string, withSkill, withConnector bool) {
	t.Helper()
	answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
	assert.Empty(t, answer.KeptItems, "CA224/D8-11/U2f: own skill-grant removal is NOT a person's change; untouched agent must go")
	wantRefs := []string{"agent:" + specSourceID}
	if withConnector {
		wantRefs = append(wantRefs, "connector:"+omnpkg.ConnectorSourceID("undo-mcp"))
	}
	if withSkill {
		wantRefs = append(wantRefs, "skill:"+undoRaceSkill)
	}
	refs := make([]string, 0, len(answer.RemovedItems))
	for _, row := range answer.RemovedItems {
		refs = append(refs, row.Ref)
		assert.Equal(t, gen.PackageItemRowActionRemoved, row.Action)
	}
	assert.ElementsMatch(t, wantRefs, refs, "every imported item removed, without extras or missing agent")
	assert.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"), "CA224: agent record gone, not merely an optimistic answer")
	stateHTTP := undoRaceCall(t, f, http.MethodGet, "/api/v1/packages/import/"+f.id, nil)
	require.Equal(t, http.StatusOK, stateHTTP.Code)
	var state gen.PackageImportState
	require.NoError(t, json.Unmarshal(stateHTTP.Body, &state))
	assert.Equal(t, gen.PackageImportStateStateUndone, state.State, "CA224: outcome undone every time, never partly_undone")
}

func undoRaceTwenty(t *testing.T, withConnector bool) {
	t.Helper()
	rounds := 20 // CA224: keep 20 immediate rounds for the connector variant.
	if !withConnector {
		rounds = 3 // Lead's 9 Dec amendment: skill-only coverage needs 3 rounds.
	}
	failures := 0
	for round := 1; round <= rounds; round++ {
		if !t.Run(fmt.Sprintf("round_%02d", round), func(t *testing.T) {
			f, id := undoRaceWithKinds(t, true, withConnector)
			undoRaceUnchangedRemoved(t, f, id, true, withConnector)
		}) {
			failures++
		}
	}
	t.Logf("CA224 connector=%v rounds=%d failing_rounds=%d", withConnector, rounds, failures)
	assert.Zero(t, failures, "CA224: all 20 untouched imports must be completely undone")
}

func TestPackageUndoRace_T5ThreeUntouchedGrantedAgentsAreUndone(t *testing.T) {
	undoRaceTwenty(t, false)
}

func TestPackageUndoRace_T5TwentyUntouchedGrantedAgentsWithConnectorAreUndone(t *testing.T) {
	undoRaceTwenty(t, true)
}

func TestPackageUndoRace_T5ConnectorWithoutSkillGrantIsUndone(t *testing.T) {
	f, id := undoRaceWithKinds(t, false, true)
	undoRaceUnchangedRemoved(t, f, id, false, true)
}

func TestPackageUndoRace_T5RecoveryUntouchedGrantedAgentIsUndone(t *testing.T) {
	f, id := undoRaceWithKinds(t, true, false)
	u := &packageUndoRun{a: f.api, ctx: packageCtx(t), id: f.id, actor: "b8-first-person"}
	require.NoError(t, u.load())
	require.NoError(t, u.decide())
	require.Len(t, u.agents, 1)
	require.Empty(t, u.agents[0].kept, "fixture: granted agent unchanged at decision")
	require.NoError(t, u.writeIntent())
	dir := u.dir
	u.close()
	f.api.recoverImportsBeforeListener(packageCtx(t))
	require.NoDirExists(t, dir, "J3: settled recovery retires its staging")
	entries := b2RecoveryAudit(t, f.api.homePath)
	require.Len(t, entries, 1, "instrument: read real recovery audit after staging retirement")
	assert.Equal(t, "rolled_back", entries[0].Details["outcome"])
	assert.Equal(t, f.id, entries[0].Details["staging_id"])
	assert.NotContains(t, entries[0].Details, "leftovers", "D8-11/U2f: recovery must not keep an untouched agent as changed_during_undo")
	assert.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"), "CA224: recovery also removes the untouched granted agent")
}

func undoRaceKept(t *testing.T, f *b8GatewayFixture, id, reason string, got packageHTTP) {
	t.Helper()
	answer := undoRaceAnswer(t, got)
	require.Empty(t, answer.RemovedItems, "D8-11: changed agent must not be reported removed")
	require.Len(t, answer.KeptItems, 1)
	row := answer.KeptItems[0]
	assert.Equal(t, "agent:"+specSourceID, row.Ref)
	assert.Equal(t, "agent", row.Kind)
	require.NotNil(t, row.TargetId)
	assert.Equal(t, id, *row.TargetId)
	assert.Equal(t, reason, string(row.Reason), "person's real change retains the exact time-specific reason")
	require.FileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"))
	detail := undoRaceCall(t, f, http.MethodGet, "/api/v1/agents/"+id, nil)
	assert.Equal(t, http.StatusOK, detail.Code, "kept agent remains usable immediately; body=%s", detail.Body)
}

func TestPackageUndoRace_T6PersonChangesStillKeepAgent(t *testing.T) {
	t.Run("SOUL_edit_between_decide_and_removal", func(t *testing.T) {
		f, id, _ := undoRaceImported(t)
		dir := filepath.Dir(b2JournalPath(f.api.homePath, f.id))
		path := filepath.Join(f.api.homePath, "agents", id, "SOUL.md")
		const soul = "The person changed this soul after deciding Undo.\n"
		calls := 0
		t.Cleanup(fileutil.SetDirSyncFaultForTest(func(syncDir string) error {
			if syncDir != dir || calls != 0 {
				return nil
			}
			j, journalErr := omnpkg.ReadJournal(dir)
			if journalErr != nil {
				return journalErr
			}
			if j.State != omnpkg.JournalRollingBack || j.UndoPolicy != omnpkg.UndoPerson || len(j.UndoMarks) != 0 {
				return nil
			}
			calls++
			return os.WriteFile(path, []byte(soul), 0o600)
		}))
		got := undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil)
		require.Equal(t, 1, calls, "instrument: real HTTP undo reached the durable intent seam after deciding and before removal")
		undoRaceKept(t, f, id, "changed_during_undo", got)
		assert.Equal(t, soul, string(fileBytes(t, path)), "person's late SOUL edit survives byte-for-byte")
	})
	t.Run("revision_edit_via_REST_after_import", func(t *testing.T) {
		f, id, _ := undoRaceImported(t)
		before, revisionErr := agentstore.New(f.api.homePath).PeekRevision(id)
		require.NoError(t, revisionErr)
		got := undoRaceCall(t, f, http.MethodPut, "/api/v1/agents/"+id, b8JSON(t, gen.AgentUpdateRequest{Revision: before, Description: strPtr("person's later description")}))
		require.Equal(t, http.StatusOK, got.Code, "person's actual REST edit must succeed; body=%s", got.Body)
		after, readErr := agentstore.New(f.api.homePath).ReadState(id)
		require.NoError(t, readErr)
		require.NotEqual(t, before, after.Revision, "instrument: REST edit really changed revision")
		undoRaceKept(t, f, id, "changed_since_import", undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
		retained, retainedErr := agentstore.New(f.api.homePath).ReadState(id)
		require.NoError(t, retainedErr)
		assert.Equal(t, after.Revision, retained.Revision, "person's REST-edited revision survives unchanged")
	})
	t.Run("person_started_sole_agent_session", func(t *testing.T) {
		f, id, _ := undoRaceImported(t)
		store := f.api.agentLoop.GetSessionStore()
		meta, sessionErr := store.NewSession(session.SessionTypeChat, "web", id)
		require.NoError(t, sessionErr)
		require.Equal(t, []string{id}, meta.AgentIDs)
		const message = "Keep the conversation the person started after import."
		require.NoError(t, store.AppendTranscriptStrict(meta.ID, session.TranscriptEntry{ID: "undo-person-message", Role: "user", AgentID: id, Content: message, Timestamp: time.Now().UTC(), Tokens: 8}))
		require.NoError(t, store.FlushSessionStats(meta.ID))
		undoRaceKept(t, f, id, "changed_since_import", undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
		entries, transcriptErr := store.ReadTranscript(meta.ID)
		require.NoError(t, transcriptErr)
		require.Len(t, entries, 1)
		assert.Equal(t, message, entries[0].Content)
		require.DirExists(t, filepath.Join(store.BaseDir(), meta.ID), "person's sole-agent session is kept")
	})
}

func TestPackageUndoRace_T6PersonGrantEditStillKeepsAgent(t *testing.T) {
	f, id := undoRaceWithKinds(t, true, false)
	undoRaceReload(t, f.api)
	confirmed, reloadErr := f.api.triggerReloadAndWaitOutcome()
	require.NoError(t, reloadErr)
	require.True(t, confirmed, "fixture: load imported agent before person's REST edit")
	before, revisionErr := agentstore.New(f.api.homePath).PeekRevision(id)
	require.NoError(t, revisionErr)
	emptySkills := []string{}
	got := undoRaceCall(t, f, http.MethodPut, "/api/v1/agents/"+id, b8JSON(t, gen.AgentUpdateRequest{Revision: before, Skills: &emptySkills}))
	require.Equal(t, http.StatusOK, got.Code, "person's actual skill-grant edit succeeds; body=%s", got.Body)
	after, readErr := agentstore.New(f.api.homePath).ReadState(id)
	require.NoError(t, readErr)
	require.NotEqual(t, before, after.Revision, "instrument: person's grant edit really moved agent revision")
	updated, agentErr := agentstore.New(f.api.homePath).Get(id)
	require.NoError(t, agentErr)
	require.Empty(t, updated.SkillGrants, "instrument: person actually removed the imported skill grant")
	answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
	require.Len(t, answer.KeptItems, 1)
	assert.Equal(t, "agent:"+specSourceID, answer.KeptItems[0].Ref)
	assert.Equal(t, "changed_since_import", string(answer.KeptItems[0].Reason), "CA224: excluding own progress must never exclude a person's grant edit")
	require.Len(t, answer.RemovedItems, 1)
	assert.Equal(t, "skill:"+undoRaceSkill, answer.RemovedItems[0].Ref)
	assert.Equal(t, gen.PackageItemRowActionRemoved, answer.RemovedItems[0].Action)
	retained, retainedErr := agentstore.New(f.api.homePath).ReadState(id)
	require.NoError(t, retainedErr)
	assert.Equal(t, after.Revision, retained.Revision, "person-edited record is kept unchanged, never laundered into own progress")
}

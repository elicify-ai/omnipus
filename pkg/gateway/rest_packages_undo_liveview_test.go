package gateway

// #1094 live-view regression: CA223/224/226 and the lead's 9 Dec 2026
// TA-LIVEVIEW brief (confirmed by CA229). Undo must expose the final disk
// state through BOTH agent GET routes, without a restart or a manual reload.
// Expectations come from the brief, not the backend's scratch probe.
// The only reload injection is the existing real roster/registry dispatcher,
// installed before import. Tests are serial because its seams are global.
// GREEN and mutation proof are deferred to a separate CHECK instance.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func undoLiveViewSkills(row gen.Agent) []string {
	if row.Skills == nil {
		return nil // Agent contract: omitted and [] both mean no skills.
	}
	return *row.Skills
}

// Read the actual signed-in HTTP surfaces, not GetConfig or a store adapter.
// Selecting exactly one row prevents an unrelated agent from satisfying a check.
func undoLiveViewRead(t *testing.T, f *b8GatewayFixture, id string) (gen.Agent, gen.Agent) {
	t.Helper()
	got := undoRaceCall(t, f, http.MethodGet, "/api/v1/agents/"+id, nil)
	require.Equal(t, http.StatusOK, got.Code, "GET detail must serve the retained/restored agent; body=%s", got.Body)
	var detail gen.Agent
	require.NoError(t, json.Unmarshal(got.Body, &detail))
	require.Equal(t, id, detail.Id, "GET detail must identify the requested agent")

	got = undoRaceCall(t, f, http.MethodGet, "/api/v1/agents/", nil)
	require.Equal(t, http.StatusOK, got.Code, "GET list must succeed; body=%s", got.Body)
	var listed []gen.Agent
	require.NoError(t, json.Unmarshal(got.Body, &listed))
	var matches []gen.Agent
	for _, row := range listed {
		if row.Id == id {
			matches = append(matches, row)
		}
	}
	require.Len(t, matches, 1, "GET list must contain exactly one row for %s", id)
	return detail, matches[0]
}

func undoLiveViewSkillIDs(t *testing.T, f *b8GatewayFixture) []string {
	t.Helper()
	got := undoRaceCall(t, f, http.MethodGet, "/api/v1/skills/", nil)
	require.Equal(t, http.StatusOK, got.Code, "GET installed skills must succeed; body=%s", got.Body)
	var listed []gen.Skill
	require.NoError(t, json.Unmarshal(got.Body, &listed))
	ids := make([]string, 0, len(listed))
	for _, row := range listed {
		ids = append(ids, row.Id)
	}
	return ids
}

// Install before apply: the import itself must populate the real live roster.
// Never repair the test by loading the roster after apply or after Undo.
func undoLiveViewImport(t *testing.T, f *b8GatewayFixture, mode string) string {
	t.Helper()
	// Skills are mounted by gateway_boot.go, not registerAdditionalEndpoints.
	// Add those exact real, authenticated handlers to the package fixture;
	// neither the skill inventory nor its state is mocked.
	mux := packageRouteMux(t, f.api)
	registrar := &testMuxRegistrar{mux: mux}
	registrar.RegisterHTTPHandler("/api/v1/skills", f.api.withAuth(f.api.HandleSkills))
	registrar.RegisterHTTPHandler("/api/v1/skills/", f.api.withAuth(f.api.HandleSkills))
	f.chain = buildProductionMiddlewareChain(f.api, mux)
	reloads := undoRaceReload(t, f.api)
	record := mainRecord(specSourceID, "Writer", "Uses the skill supplied by this import")
	record["skills"] = []string{undoRaceSkill}
	skill := b8BundleElement{
		Element: omnpkg.ManifestElement{Type: "skill", SourceID: undoRaceSkill, Name: undoRaceSkill},
		Files: map[string][]byte{
			"omnipus/skills/" + undoRaceSkill + "/SKILL.md": []byte("---\nname: undo-notes\ndescription: Notes supplied by this import.\n---\n# Imported notes\n"),
		},
	}
	b8UploadBundle(t, f, b8AgentRecordBundle(t, record, skill))
	preview := b8Preview(t, b8Replan(t, f, f.first, mode, nil))
	agentRow := b8Row(t, preview.Items, "agent:"+specSourceID)
	wantAction := gen.PackageItemRowActionAdd
	if mode == "replace" {
		wantAction = gen.PackageItemRowActionReplace
		require.NotNil(t, agentRow.TargetId)
		require.Equal(t, b8LiveAgentID, *agentRow.TargetId, "fixture: Replace targets the original agent")
	}
	require.Equal(t, wantAction, agentRow.Action)
	require.Equal(t, gen.PackageItemRowActionAdd, b8Row(t, preview.Items, "skill:"+undoRaceSkill).Action)
	got := b8Apply(t, f, f.first, mode, preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, got.Code, "fixture: real import must succeed; body=%s", got.Body)
	result := decodeApplyResult(t, got)
	id := b8LiveAgentID
	if mode == "new" {
		require.Len(t, result.Created, 1, "fixture: one newly added agent")
		id = result.Created[0].NewId
	}
	require.Positive(t, *reloads, "instrument: apply invoked the real reload dispatcher")
	_, registered := f.api.agentLoop.GetRegistry().GetAgent(id)
	require.True(t, registered, "instrument: import populated the actual in-memory registry")
	require.Contains(t, undoLiveViewSkillIDs(t, f), undoRaceSkill, "instrument: the new skill is really installed")
	return id
}

func undoLiveViewLoaded(t *testing.T, f *b8GatewayFixture, id string, wantSkills []string) {
	t.Helper()
	detail, row := undoLiveViewRead(t, f, id)
	require.ElementsMatch(t, wantSkills, undoLiveViewSkills(detail), "instrument: GET detail sees the full imported skill set before Undo")
	require.ElementsMatch(t, wantSkills, undoLiveViewSkills(row), "instrument: GET list sees the full imported skill set before Undo")
	revision, err := agentstore.New(f.api.homePath).PeekRevision(id)
	require.NoError(t, err)
	require.Equal(t, revision, detail.Revision, "instrument: pre-Undo detail revision is current")
	require.Equal(t, revision, row.Revision, "instrument: pre-Undo list revision is current")
}

func undoLiveViewKept(t *testing.T, answer gen.PackageImportUndoResult, id, reason string) {
	t.Helper()
	require.Len(t, answer.KeptItems, 1, "person's edited agent must be kept")
	kept := answer.KeptItems[0]
	require.Equal(t, "agent:"+specSourceID, kept.Ref)
	require.Equal(t, "agent", kept.Kind)
	require.NotNil(t, kept.TargetId)
	require.Equal(t, id, *kept.TargetId)
	require.Equal(t, reason, string(kept.Reason), "Undo must give the exact time-specific reason")
	require.Len(t, answer.RemovedItems, 1, "the independent skill, not the edited agent, is removed")
	require.Equal(t, "skill:"+undoRaceSkill, answer.RemovedItems[0].Ref)
	require.Equal(t, gen.PackageItemRowActionRemoved, answer.RemovedItems[0].Action)
}

// Establish the independently specified durable outcome BEFORE checking GET.
// Revision equality is a specified relationship, not an oracle learned from GET.
// Use non-fatal live assertions so one RED run exposes both stale HTTP surfaces.
func undoLiveViewFinal(t *testing.T, f *b8GatewayFixture, id string, wantSkills []string, wantSoul, wantRevision string) {
	t.Helper()
	store := agentstore.New(f.api.homePath)
	disk, err := store.ReadState(id)
	require.NoError(t, err, "durable control: retained/restored agent exists")
	require.ElementsMatch(t, wantSkills, disk.Agent.Skills, "durable control: disk has exactly the specified final skills")
	require.NotContains(t, disk.Agent.SkillGrants, undoRaceSkill, "durable control: disk has no grant to the removed skill")
	require.Equal(t, wantSoul, disk.Soul, "durable control: the correct instructions survive")
	revision, err := store.PeekRevision(id)
	require.NoError(t, err)
	require.NotEmpty(t, revision)
	require.Equal(t, disk.Revision, revision, "durable control: ReadState and PeekRevision agree")
	if wantRevision != "" {
		require.Equal(t, wantRevision, revision, "Replace Undo restores the exact pre-import revision R on disk")
	}

	detail, row := undoLiveViewRead(t, f, id)
	assert.ElementsMatch(t, wantSkills, undoLiveViewSkills(detail), "CA226/229: GET detail must show exactly the final skills, never the removed skill's grant")
	assert.ElementsMatch(t, wantSkills, undoLiveViewSkills(row), "CA226/229: GET list row must show exactly the final skills, never the replace-time skills")
	assert.Equal(t, revision, detail.Revision, "CA229: GET detail revision must equal the final disk revision")
	assert.Equal(t, revision, row.Revision, "CA229: GET list revision must equal the final disk revision")
	assert.Equal(t, wantSoul, detail.Soul, "GET detail retains the specified instructions")
	assert.Equal(t, wantSoul, row.Soul, "GET list retains the specified instructions")
	// Read skills last so even a permissions reconciliation cannot refresh the
	// roster before the agent visibility assertions above.
	assert.NotContains(t, undoLiveViewSkillIDs(t, f), undoRaceSkill, "Undo removes the skill from the installed-skills GET as well")
}

func TestPackageUndoLiveView(t *testing.T) {
	t.Run("s5_edit_then_undo", testUndoLiveViewEdited)
	t.Run("late_soul_edit_during_undo", testUndoLiveViewLateEdit)
	t.Run("s6_replace_then_undo", testUndoLiveViewReplaced)
	t.Run("control_removed_agent_still_gone", testUndoLiveViewRemoved)
}

func testUndoLiveViewEdited(t *testing.T) {
	f := newB8GatewayFixture(t, false)
	id := undoLiveViewImport(t, f, "new")
	undoLiveViewLoaded(t, f, id, []string{undoRaceSkill})
	before, err := agentstore.New(f.api.homePath).PeekRevision(id)
	require.NoError(t, err)
	const soul = "The person changed these instructions in the Personality tab.\n"
	// This is the UI's autosave route, not a direct entity mutation.
	got := undoRaceCall(t, f, http.MethodPut, "/api/v1/agents/"+id, b8JSON(t, gen.AgentUpdateRequest{Revision: before, Soul: strPtr(soul)}))
	require.Equal(t, http.StatusOK, got.Code, "fixture: current-revision UI-style SOUL edit succeeds; body=%s", got.Body)
	edited, err := agentstore.New(f.api.homePath).ReadState(id)
	require.NoError(t, err)
	require.NotEqual(t, before, edited.Revision, "instrument: REST PUT really changed the revision")
	require.Equal(t, soul, edited.Soul, "instrument: REST PUT really saved the person's instructions")
	undoLiveViewLoaded(t, f, id, []string{undoRaceSkill})

	answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
	undoLiveViewKept(t, answer, id, "changed_since_import")
	undoLiveViewFinal(t, f, id, []string{}, soul, "")
}

func testUndoLiveViewLateEdit(t *testing.T) {
	f := newB8GatewayFixture(t, false)
	id := undoLiveViewImport(t, f, "new")
	undoLiveViewLoaded(t, f, id, []string{undoRaceSkill})
	const soul = "The person changed these instructions while Undo was running.\n"
	calls := undoObligationsAtIntent(t, f, func() {
		require.NoError(t, os.WriteFile(filepath.Join(f.api.homePath, "agents", id, "SOUL.md"), []byte(soul), 0o600))
	})
	answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
	require.Equal(t, 1, *calls, "instrument: actual SOUL edit occurred after durable intent and before removal")
	undoLiveViewKept(t, answer, id, "changed_during_undo")
	undoLiveViewFinal(t, f, id, []string{}, soul, "")
}

// Seed A/B through the actual skill publisher, with actual generation-bound
// grants. These are independent fixture inputs, not learned from a GET result.
func undoLiveViewSeedSkills(t *testing.T, home string, names []string) map[string]string {
	t.Helper()
	grants := make(map[string]string, len(names))
	for _, name := range names {
		stage := t.TempDir()
		md := "---\nname: " + name + "\ndescription: A skill installed before the import.\n---\n# Original skill\n"
		require.NoError(t, os.WriteFile(filepath.Join(stage, "SKILL.md"), []byte(md), 0o600))
		out, err := skills.ApplyChange(filepath.Join(home, "skills"), skills.ChangeRequest{
			Kind: skills.KindInstall, Slug: name, StagedDir: stage,
			Expect: skills.Expectation{Absent: true},
			Actor:  skills.ChangeActor{Kind: "person", Tool: "undo-liveview-original-install"},
		})
		require.NoError(t, err)
		require.Equal(t, skills.PersistenceComplete, out.PersistenceStatus)
		generation, err := skills.ReadGeneration(filepath.Join(home, "skills", name))
		require.NoError(t, err)
		require.NotEmpty(t, generation)
		grants[name] = generation
	}
	return grants
}

func testUndoLiveViewReplaced(t *testing.T) {
	f := newB8GatewayFixture(t, false)
	originalSkills := []string{"liveview-a", "liveview-b"} // Brief's skills A and B.
	grants := undoLiveViewSeedSkills(t, f.api.homePath, originalSkills)
	seedListedAgent(t, f.api, config.AgentConfig{
		ID: b8LiveAgentID, Name: "Writer", Type: "custom",
		Skills: originalSkills, SkillGrants: grants,
	})
	const soul = "These instructions existed before the package replaced the agent.\n"
	require.NoError(t, os.WriteFile(filepath.Join(f.api.homePath, "agents", b8LiveAgentID, "SOUL.md"), []byte(soul), 0o600))
	before, err := agentstore.New(f.api.homePath).ReadState(b8LiveAgentID)
	require.NoError(t, err)
	require.ElementsMatch(t, originalSkills, before.Agent.Skills)
	require.Equal(t, grants, before.Agent.SkillGrants)
	require.Equal(t, soul, before.Soul)
	require.NotEmpty(t, before.Revision, "fixture: capture pre-import revision R")

	id := undoLiveViewImport(t, f, "replace")
	undoLiveViewLoaded(t, f, id, []string{"liveview-a", "liveview-b", undoRaceSkill})
	replaced, err := agentstore.New(f.api.homePath).PeekRevision(id)
	require.NoError(t, err)
	require.NotEqual(t, before.Revision, replaced, "instrument: Replace changed the original revision")
	answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
	require.Empty(t, answer.KeptItems, "untouched replacement must be put back, not kept")
	require.Len(t, answer.RemovedItems, 2, "exactly the agent restored and the new skill removed")
	rows := &answer.RemovedItems
	require.Equal(t, gen.PackageItemRowActionRestore, b8Row(t, rows, "agent:"+specSourceID).Action)
	require.Equal(t, gen.PackageItemRowActionRemoved, b8Row(t, rows, "skill:"+undoRaceSkill).Action)
	undoLiveViewFinal(t, f, id, originalSkills, soul, before.Revision)
}

func testUndoLiveViewRemoved(t *testing.T) {
	f, id, _ := undoRaceImported(t)
	answer := undoRaceAnswer(t, undoRaceCall(t, f, http.MethodPost, "/api/v1/packages/import/"+f.id+"/undo", nil))
	require.Empty(t, answer.KeptItems, "CA223 control: untouched added agent is removed")
	require.Len(t, answer.RemovedItems, 1)
	require.Equal(t, "agent:"+specSourceID, answer.RemovedItems[0].Ref)
	require.Equal(t, gen.PackageItemRowActionRemoved, answer.RemovedItems[0].Action)
	assert.NoFileExists(t, filepath.Join(agentstore.RecordsDir(f.api.homePath), id+".json"), "control: durable agent record is gone")
	got := undoRaceCall(t, f, http.MethodGet, "/api/v1/agents/"+id, nil)
	assert.Equal(t, http.StatusNotFound, got.Code, "CA223 control: immediate GET detail returns 404; body=%s", got.Body)
	assert.NotContains(t, undoRaceListed(t, f), id, "CA223 control: immediate GET list has no row for the removed agent")
	_, registered := f.api.agentLoop.GetRegistry().GetAgent(id)
	assert.False(t, registered, "control: removed agent is no longer in the live registry")
}

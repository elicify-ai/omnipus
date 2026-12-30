package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// FR-14, row 10: drive the real catalog selection; export its reviewed bytes;
// upload them to a new installation and read through the runtime recall adapter.
func TestExportMemoryRoundTrip_CatalogSelectionRestoresBothFactsOnEmptyInstall(t *testing.T) {
	source := newExportMemoryServer(t)
	home := source.seedAgent(t, specSourceID, "Recall writer", "")
	room := memrooms.ResolveAgentPrivateRoom(home)
	first := seedExportMemoryNote(t, room, specSourceID, exportMemoryFactOne)
	second := seedExportMemoryNote(t, room, specSourceID, exportMemoryFactTwo)
	wantFacts := []string{exportMemoryFactOne.body, exportMemoryFactTwo.body}
	require.ElementsMatch(t, wantFacts, recallExportMemory(t, source, specSourceID, "private", ""),
		"source oracle: the same runtime reader sees both seeded facts")

	catalog, _ := source.catalog(t)
	assert.Len(t, exportMemoryRows(catalog, "agent:"+specSourceID), 1,
		"the real route must offer the memory row the person would select")
	plan := source.review(t, exportMemoryPick(t, catalog, specSourceID))
	bundle := source.download(t, plan)
	_, files := decodePackageBytes(t, bundle)
	assert.Equal(t, map[string][]byte{
		exportMemoryArchiveNote("agent", specSourceID, exportMemoryFactOne): first,
		exportMemoryArchiveNote("agent", specSourceID, exportMemoryFactTwo): second,
	}, exportMemoryArchiveFiles(files), "real catalog-derived export must contain both notes")

	dest, fallbackWS := emptyExportMemoryDestination(t, source)
	result := dest.restore(t, fallbackWS, bundle)
	importedID := importedExportMemoryAgent(t, result, "Recall writer")
	assert.Equal(t, fallbackWS, result.Created[0].WorkspaceId)
	require.ElementsMatch(t, wantFacts, recallExportMemory(t, dest, importedID, "private", ""),
		"after the real import, the tools' reader must recall both exact facts")
}

// FR-14, row 10 and ADR D9: both kinds of memory, knowledge and work files
// all travel in Everything and arrive in the imported workspace and agent.
func TestExportMemoryRoundTrip_EverythingRestoresAllPartsOnEmptyInstall(t *testing.T) {
	source := newExportMemoryServer(t)
	fixture := seedExportMemoryBackup(t, source)
	plan := source.review(t, exportMemoryEverything())
	bundle := source.download(t, plan)
	_, files := decodePackageBytes(t, bundle)
	assert.Equal(t, fixture.memory, exportMemoryArchiveFiles(files), "backup carries all private and shared notes")
	assert.Equal(t, exportMemoryKB, string(files[fixture.workPrefix+"knowledge/Observatory.md"]))
	assert.Equal(t, exportMemoryWork, string(files[fixture.workPrefix+"field-draft.txt"]))

	dest, fallbackWS := emptyExportMemoryDestination(t, source)
	result := dest.restore(t, fallbackWS, bundle)
	importedID := importedExportMemoryAgent(t, result, "Backup writer")
	importedWS := result.Created[0].WorkspaceId
	require.NotEmpty(t, importedWS, "the restored agent must belong to a workspace")
	require.NotEqual(t, fallbackWS, importedWS, "the bundled workspace, not the import fallback, owns the restored agent")
	ws, err := readWorkspaceFile(dest.api.homePath, importedWS)
	require.NoError(t, err)
	require.Equal(t, "Cedarwatch workspace", ws.Name)
	assert.ElementsMatch(t, []string{exportMemoryFactOne.body, exportMemoryFactTwo.body},
		recallExportMemory(t, dest, importedID, "private", ""))
	assert.Equal(t, []string{exportMemorySharedFact.body}, recallExportMemory(t, dest, importedID, "shared", importedWS))
	work := workspace.WorkDir(dest.api.homePath, importedWS)
	kb, err := os.ReadFile(filepath.Join(work, "knowledge", "Observatory.md"))
	require.NoError(t, err)
	assert.Equal(t, exportMemoryKB, string(kb))
	assert.DirExists(t, filepath.Join(work, "knowledge", knowledge.MarkerDirName), "restored knowledge is still a knowledge base")
	draft, err := os.ReadFile(filepath.Join(work, "field-draft.txt"))
	require.NoError(t, err)
	assert.Equal(t, exportMemoryWork, string(draft))
}

// FR-10, row 7 server half: each omitted class is absent from the actual
// package, while both other classes are still carried (not an empty backup).
func TestExportMemoryRoundTrip_EverythingExcludesOnlyTheOmittedPart(t *testing.T) {
	source := newExportMemoryServer(t)
	fixture := seedExportMemoryBackup(t, source)
	for _, tc := range []struct {
		omit string
		keep []gen.PackageExportPlanRequestTypes
	}{
		{"memory", []gen.PackageExportPlanRequestTypes{"knowledge", "files"}},
		{"knowledge", []gen.PackageExportPlanRequestTypes{"memory", "files"}},
		{"files", []gen.PackageExportPlanRequestTypes{"memory", "knowledge"}},
	} {
		t.Run(tc.omit, func(t *testing.T) {
			req := exportMemoryEverything()
			req.Types = exportMemoryTypes(tc.keep...)
			plan := source.review(t, req)
			manifest, files := decodePackageBytes(t, source.download(t, plan))
			counts, ok := manifest["counts"].(map[string]any)
			require.True(t, ok, "the bundle manifest has per-kind counts")
			if tc.omit == "memory" {
				assert.Empty(t, exportMemoryArchiveFiles(files), "no agent or shared notes after excluding memory")
			} else {
				assert.Equal(t, fixture.memory, exportMemoryArchiveFiles(files))
			}
			// B6: a knowledge note also lives under work/. Assert that excluding
			// Knowledge removes the knowledge-base part, not a byte that the
			// explicitly retained Work files part can also own.
			if tc.omit == "knowledge" {
				assert.NotContains(t, counts, "knowledge", "no knowledge base in the manifest")
			} else {
				assert.Equal(t, float64(1), counts["knowledge"], "the retained knowledge base is in the manifest")
				assert.Equal(t, exportMemoryKB, string(files[fixture.workPrefix+"knowledge/Observatory.md"]))
			}
			draft := fixture.workPrefix + "field-draft.txt"
			if tc.omit == "files" {
				assert.NotContains(t, counts, "work_files", "no work-files part in the manifest")
				assert.NotContains(t, files, draft, "an ordinary work file must disappear")
			} else {
				assert.Equal(t, float64(1), counts["work_files"], "the retained work-files part is in the manifest")
				assert.Equal(t, exportMemoryWork, string(files[draft]))
			}
		})
	}
}

// FR-14, row 12: literal format 1 archive with only the S1 agent files, not
// this build's exporter asked to produce a memoryless modern archive.
func TestExportMemoryRoundTrip_LegacyMemorylessPackageStillImports(t *testing.T) {
	const soul = "Answer in rhyme."
	bundle := buildAgentPackage(t, specSourceID, "Legacy writer", nil, []byte(soul), nil, 1)
	manifest, files := decodePackageBytes(t, bundle)
	require.Equal(t, float64(1), manifest["format_version"], "fixture genuinely predates the backup format")
	require.Empty(t, exportMemoryArchiveFiles(files))
	dest, fallbackWS := emptyExportMemoryDestination(t, exportMemoryServer{})
	result := dest.restore(t, fallbackWS, bundle)
	importedID := importedExportMemoryAgent(t, result, "Legacy writer")
	require.Equal(t, fallbackWS, result.Created[0].WorkspaceId)
	prompt, err := os.ReadFile(filepath.Join(dest.api.homePath, "agents", importedID, "SOUL.md"))
	require.NoError(t, err)
	assert.Equal(t, soul, string(prompt), "the legacy bundle's prompt still arrives")
	assert.Empty(t, recallExportMemory(t, dest, importedID, "private", ""), "an old package does not manufacture memory")
}

const (
	exportMemoryKB   = "# Observatory knowledge\n\nThe roof rotates clockwise.\n"
	exportMemoryWork = "Field draft: mention the red telescope.\n"
)

type exportMemoryBackupFixture struct {
	workPrefix string
	memory     map[string][]byte
}

func seedExportMemoryBackup(t *testing.T, s exportMemoryServer) exportMemoryBackupFixture {
	t.Helper()
	const wsID = "cedarwatch-backup"
	home := s.seedAgent(t, specSourceID, "Backup writer", "")
	require.NoError(t, workspace.SaveRecord(s.api.homePath, workspace.Workspace{
		ID: wsID, Name: "Cedarwatch workspace", Status: "active", CoreTeam: []string{specSourceID},
	}))
	reviewWriteFile(t, filepath.Join(workspace.WorkspaceDir(s.api.homePath, wsID), "AGENT.md"), "Workspace instructions.\n")
	work := workspace.WorkDir(s.api.homePath, wsID)
	reviewWriteFile(t, filepath.Join(work, "knowledge", "Observatory.md"), exportMemoryKB)
	reviewWriteFile(t, filepath.Join(work, "field-draft.txt"), exportMemoryWork)
	require.NoError(t, os.MkdirAll(filepath.Join(work, "knowledge", knowledge.MarkerDirName), 0o700))
	private := memrooms.ResolveAgentPrivateRoom(home)
	shared := memrooms.ResolveWorkspaceSharedRoom(s.api.homePath, wsID)
	return exportMemoryBackupFixture{
		workPrefix: "omnipus/workspaces/" + wsID + "/work/",
		memory: map[string][]byte{
			exportMemoryArchiveNote("agent", specSourceID, exportMemoryFactOne): seedExportMemoryNote(t, private, specSourceID, exportMemoryFactOne),
			exportMemoryArchiveNote("agent", specSourceID, exportMemoryFactTwo): seedExportMemoryNote(t, private, specSourceID, exportMemoryFactTwo),
			exportMemoryArchiveNote("workspace", wsID, exportMemorySharedFact):  seedExportMemoryNote(t, shared, specSourceID, exportMemorySharedFact),
		},
	}
}

func emptyExportMemoryDestination(t *testing.T, source exportMemoryServer) (exportMemoryServer, string) {
	t.Helper()
	dest := newExportMemoryServer(t)
	if source.api != nil {
		require.NotEqual(t, source.api.homePath, dest.api.homePath, "different installation data roots")
		require.NotEqual(t, source.server.URL, dest.server.URL, "different HTTP servers")
	}
	catalog, _ := dest.catalog(t)
	for _, item := range catalog.Items {
		require.NotContains(t, []string{"agent", "workspace", "agent_memory"}, item.Kind, "destination starts empty: %s", item.Ref)
	}
	// The import contract requires a destination workspace. Create the empty
	// landing workspace only after verifying no user data was preinstalled.
	return dest, createWorkspaceViaAPI(t, dest.api, "Empty destination", "")
}

func (s exportMemoryServer) restore(t *testing.T, workspaceID string, bundle []byte) gen.PackageImportResult {
	t.Helper()
	got := s.call(t, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", bundle)
	require.Equal(t, http.StatusCreated, got.Code, "upload the exact downloaded bytes; body=%s", got.Body)
	var preview gen.PackageImportPreview
	require.NoError(t, json.Unmarshal(got.Body, &preview))
	require.NotEmpty(t, preview.StagingId, "upload must produce an applicable staging ID")
	apply := gen.PackageImportApplyRequest{Mode: "new", WorkspaceId: &workspaceID}
	got = s.call(t, http.MethodPost, "/api/v1/packages/import/"+preview.StagingId+"/apply", "application/json", b8JSON(t, apply))
	require.Equal(t, http.StatusOK, got.Code, "apply to the second installation; body=%s", got.Body)
	var result gen.PackageImportResult
	require.NoError(t, json.Unmarshal(got.Body, &result))
	return result
}

func importedExportMemoryAgent(t *testing.T, result gen.PackageImportResult, name string) string {
	t.Helper()
	require.Len(t, result.Created, 1, "exactly the one eligible source agent was imported")
	a := result.Created[0]
	require.Equal(t, "agent", a.Type)
	require.Equal(t, specSourceID, a.SourceId)
	require.Equal(t, name, a.Name)
	require.True(t, isUUID(a.NewId), "the destination must assign a real new agent UUID, got %q", a.NewId)
	require.NotEqual(t, specSourceID, a.NewId, "do not accidentally read the source agent's room")
	return a.NewId
}

func recallExportMemory(t *testing.T, s exportMemoryServer, id, scope, ws string) []string {
	t.Helper()
	store := agent.NewMemoryStore(filepath.Join(s.api.homePath, "agents", id), s.api.homePath)
	defer store.Close()
	store.SetAgentID(id)
	// RecallMemoryTool calls this exact adapter method for explicit room queries.
	entries, err := agent.NewMemoryStoreAdapter(store).SearchEntriesInRoom("Cedarwatch", 10, scope, ws)
	require.NoError(t, err, "memory tools' room reader must be able to read restored notes")
	facts := make([]string, 0, len(entries))
	for _, e := range entries {
		facts = append(facts, e.Content)
	}
	return facts
}

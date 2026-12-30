package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only owners with memory get a row, not one row per note.
func TestExportMemoryCatalog_AgentRowOnlyForPopulatedOwner(t *testing.T) {
	s := newExportMemoryServer(t)
	populated := s.seedAgent(t, specSourceID, "Agent with notes", "")
	const emptyID = "670461cc-15de-4e8d-90f4-847eb5d78efb"
	empty := s.seedAgent(t, emptyID, "Agent without notes", "")
	seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(populated), specSourceID, exportMemoryFactOne)
	seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(populated), specSourceID, exportMemoryFactTwo)
	_, err := memrooms.EnsureRoom(memrooms.ResolveAgentPrivateRoom(empty))
	require.NoError(t, err, "fixture: an existing but empty room is not memory")

	catalog, _ := s.catalog(t)
	exportMemoryRoot(t, catalog, "agent", specSourceID)
	exportMemoryRoot(t, catalog, "agent", emptyID)
	assert.Empty(t, exportMemoryRows(catalog, "agent:"+emptyID), "an empty agent room must not be offered")
	expectExportMemoryRow(t, catalog, "agent:"+specSourceID, "Agent memory", true)
}

// Shared room rows are owned by the workspace.
func TestExportMemoryCatalog_SharedRowOnlyForPopulatedWorkspace(t *testing.T) {
	s := newExportMemoryServer(t)
	populated := createWorkspaceViaAPI(t, s.api, "Workspace with shared notes", "")
	empty := createWorkspaceViaAPI(t, s.api, "Workspace without shared notes", "")
	s.seedAgent(t, specSourceID, "Shared note author", "")
	seedExportMemoryNote(t, memrooms.ResolveWorkspaceSharedRoom(s.api.homePath, populated), specSourceID, exportMemoryFactOne)
	seedExportMemoryNote(t, memrooms.ResolveWorkspaceSharedRoom(s.api.homePath, populated), specSourceID, exportMemoryFactTwo)

	catalog, _ := s.catalog(t)
	exportMemoryRoot(t, catalog, "workspace", populated)
	exportMemoryRoot(t, catalog, "workspace", empty)
	assert.Empty(t, exportMemoryRows(catalog, "workspace:"+empty), "a workspace with no shared memory must not have a row")
	expectExportMemoryRow(t, catalog, "workspace:"+populated, "Shared memory", true)
}

// Both catalog and export use the runtime's custom home, not a fallback directory.
func TestExportMemoryCatalog_CustomHomeIsSourceForRowAndBytes(t *testing.T) {
	s := newExportMemoryServer(t)
	customHome := filepath.Join(s.api.homePath, "separate-agent-homes", "writer")
	s.seedAgent(t, specSourceID, "Custom home writer", customHome)
	defaultHome := filepath.Join(s.api.homePath, "agents", specSourceID)
	want := seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(customHome), specSourceID, exportMemoryFactOne)
	seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(defaultHome), specSourceID, exportMemoryFactTwo)

	const emptyID = "670461cc-15de-4e8d-90f4-847eb5d78efb"
	s.seedAgent(t, emptyID, "Empty custom home", filepath.Join(s.api.homePath, "separate-agent-homes", "empty"))
	seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(filepath.Join(s.api.homePath, "agents", emptyID)), emptyID, exportMemoryFactTwo)

	catalog, _ := s.catalog(t)
	exportMemoryRoot(t, catalog, "agent", emptyID)
	assert.Empty(t, exportMemoryRows(catalog, "agent:"+emptyID), "memory in a stale default home does not create a row")
	// Use the documented Include option independently of the catalog assertion,
	// so a missing row does not hide a second fault in actual capture.
	root := exportMemoryRoot(t, catalog, "agent", specSourceID)
	req := gen.PackageExportPlanRequest{Scope: "pick", AgentIds: []string{root.Id}, Types: exportMemoryTypes("memory")}
	plan := s.review(t, req)
	_, files := decodePackageBytes(t, s.download(t, plan))
	assert.Equal(t, map[string][]byte{exportMemoryArchiveNote("agent", specSourceID, exportMemoryFactOne): want},
		exportMemoryArchiveFiles(files), "capture must use the custom-home note and never the default-home decoy")
	expectExportMemoryRow(t, catalog, "agent:"+specSourceID, "Agent memory", true)
}

// FR-16 and FR-18: the catalog lists built-in memory separately from the agent.
// Only a full backup with the memory part includes it; the agent never travels.
func TestExportMemoryCatalog_BuiltInMemoryListedWithoutAgentAndBundledOnlyInEverything(t *testing.T) {
	s := newExportMemoryServer(t)
	s.seedAgent(t, specSourceID, "Own writer", "")
	createWorkspaceViaAPI(t, s.api, "Workspace for non-memory parts", "")
	own := seedExportMemoryNote(t, builtInRoom(s, specSourceID), specSourceID, exportMemoryFactOne)
	builtInSeedAgent(t, s, builtInMiaID, builtInFirst)
	mia := fileBytes(t, filepath.Join(builtInRoom(s, builtInMiaID).MemoriesDir, builtInFirst.id+".md"))
	catalog, _ := s.catalog(t)
	builtInCatalogMemory(t, catalog, builtInMiaID, "Memory of Mia", true)
	root := exportMemoryRoot(t, catalog, "agent", specSourceID)
	ownPath := exportMemoryArchiveNote("agent", specSourceID, exportMemoryFactOne)
	miaPath := exportMemoryArchiveNote("agent", builtInMiaID, builtInFirst)

	for _, tc := range []struct {
		name    string
		request gen.PackageExportPlanRequest
		version int
		want    map[string][]byte
	}{
		{"single", gen.PackageExportPlanRequest{Scope: "agents", AgentIds: []string{root.Id}, Types: exportMemoryTypes("memory")}, 3, map[string][]byte{ownPath: own}},
		{"chosen", gen.PackageExportPlanRequest{Scope: "pick", AgentIds: []string{root.Id}, Types: exportMemoryTypes("memory")}, 3, map[string][]byte{ownPath: own}},
		{"everything", exportMemoryEverything(), 4, map[string][]byte{ownPath: own, miaPath: mia}},
		{"everything_without_memory", gen.PackageExportPlanRequest{Scope: "everything", AgentIds: []string{}, Types: exportMemoryTypes("knowledge", "files")}, 3, map[string][]byte{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			manifest, files := builtInInspectDownload(t, s.download(t, s.review(t, tc.request)))
			require.Equal(t, tc.version, manifest.FormatVersion)
			require.Equal(t, tc.want, exportMemoryArchiveFiles(files))
			require.Contains(t, files, agentRecordPath(specSourceID))
			require.NotContains(t, files, agentRecordPath(builtInMiaID))
		})
	}
}

// One bad owner does not break other rows or expose content.
func TestExportMemoryCatalog_UnreadableRoomHasSafeReasonAndKeepsOtherRows(t *testing.T) {
	s := newExportMemoryServer(t)
	bad := s.seedAgent(t, specSourceID, "Writer with unavailable memory", "")
	const goodID = "670461cc-15de-4e8d-90f4-847eb5d78efb"
	good := s.seedAgent(t, goodID, "Writer with readable memory", "")
	want := seedExportMemoryNote(t, memrooms.ResolveAgentPrivateRoom(good), goodID, exportMemoryFactOne)
	logPath := b5GatewayLogCapture(t, s.api.homePath)

	const content = "Synthetic unreadable memory body."
	const secret = "SYNTHETIC_TEST_SECRET_DO_NOT_DISPLAY"
	room := memrooms.ResolveAgentPrivateRoom(bad)
	// A regular file where the directory belongs makes traversal fail even as root.
	reviewWriteFile(t, room.MemoriesDir, content+"\n"+secret)
	_, err := os.ReadDir(room.MemoriesDir)
	require.Error(t, err, "fixture must actually refuse to list the memory directory")

	catalog, raw := s.catalog(t)
	exportMemoryRoot(t, catalog, "agent", goodID)
	exportMemoryRoot(t, catalog, "agent", specSourceID)
	assert.NotContains(t, string(raw), content)
	assert.NotContains(t, string(raw), secret)
	t.Run("catalog", func(t *testing.T) {
		assert.Len(t, exportMemoryRows(catalog, "agent:"+goodID), 1, "the healthy owner's memory row must remain")
		expectExportMemoryRow(t, catalog, "agent:"+specSourceID, "Agent memory", false)
		rows := exportMemoryRows(catalog, "agent:"+specSourceID)
		require.Len(t, rows, 1)
		require.NotNil(t, rows[0].reason)
		assert.NotContains(t, *rows[0].reason, s.api.homePath,
			"#1094 FR-3: the catalog reason must not expose a host absolute path")
		assert.NotContains(t, *rows[0].reason, room.MemoriesDir,
			"#1094 FR-3: the catalog reason must not expose the memory room's host path")
	})
	t.Run("pick_healthy_agent", func(t *testing.T) {
		root := exportMemoryRoot(t, catalog, "agent", goodID)
		req := gen.PackageExportPlanRequest{Scope: "pick", AgentIds: []string{root.Id}, Types: exportMemoryTypes("memory")}
		_, files := decodePackageBytes(t, s.download(t, s.review(t, req)))
		require.Equal(t, map[string][]byte{exportMemoryArchiveNote("agent", goodID, exportMemoryFactOne): want},
			exportMemoryArchiveFiles(files), "one unreadable room must not block a healthy owner's export")
	})
	t.Run("requested_unreadable_is_refused", func(t *testing.T) {
		// FR-3: without the catalog-based exclusion, do not silently make a
		// successful but incomplete package.
		request := gen.PackageExportPlanRequest{Scope: "pick", AgentIds: []string{specSourceID}, Types: exportMemoryTypes("memory")}
		got := s.call(t, http.MethodPost, "/api/v1/packages/export/plan", "application/json", b8JSON(t, request))
		er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "memory_not_exportable")
		require.NotNil(t, er.Details)
		assert.Equal(t, "agent:"+specSourceID, (*er.Details)["owner"])
		assert.Equal(t, "folder_unreadable", (*er.Details)["reason"])
		refusalText := make([]string, 0, 1+len(*er.Details))
		refusalText = append(refusalText, er.Error)
		for _, value := range *er.Details {
			refusalText = append(refusalText, decodedDetailStrings(value)...)
		}
		for _, text := range refusalText {
			assert.NotContains(t, text, content,
				"#1094 FR-3: the decoded refusal message and details must not expose unreadable memory content")
			assert.NotContains(t, text, secret,
				"#1094 FR-3: the decoded refusal message and details must not expose a secret from unreadable memory")
			assert.NotContains(t, text, s.api.homePath,
				"#1094 FR-3: the decoded refusal message and details must not expose a host absolute path")
			assert.NotContains(t, text, room.MemoriesDir,
				"#1094 FR-3: the decoded refusal message and details must not expose the memory room's host path")
		}
	})
	t.Run("backup", func(t *testing.T) {
		request := exportMemoryEverything()
		request.Exclude = exportMemoryUnavailable(catalog, "agent_memory")
		plan := s.review(t, request)
		_, files := decodePackageBytes(t, s.download(t, plan))
		require.Contains(t, files, agentSoulPath(specSourceID), "an exportable agent is not dropped just because its memory is unreadable")
		require.Contains(t, files, agentSoulPath(goodID))
		require.Equal(t, map[string][]byte{exportMemoryArchiveNote("agent", goodID, exportMemoryFactOne): want},
			exportMemoryArchiveFiles(files), "backup keeps healthy memory and excludes the unreadable room")
		assert.Contains(t, strings.Join(exportMemoryOmissionText(plan), " "), "Writer with unavailable memory",
			"a full backup names the owner whose unreadable memory was left out")
	})
	logged, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(logged), "B5_NATIVE_READER_CONTROL", "prove the log capture can see native logger output")
	require.Contains(t, string(logged), "B5_SLOG_READER_CONTROL", "prove the log capture can see slog output")
	assert.NotContains(t, string(logged), content, "memory body must not enter the gateway log")
	assert.NotContains(t, string(logged), secret, "a synthetic secret in unreadable memory must not enter the gateway log")
}

// Catalog has an inline generated item type. These helpers retain its wire
// fields through a tiny test-only projection rather than redeclaring the API.
type exportMemoryCatalogRow struct {
	ref, id, name string
	exportable    bool
	reason        *string
}

func exportMemoryRows(catalog gen.PackageCatalog, owner string) []exportMemoryCatalogRow {
	var rows []exportMemoryCatalogRow
	for _, item := range catalog.Items {
		if item.Owner != nil && *item.Owner == owner && item.Kind == "agent_memory" {
			rows = append(rows, exportMemoryCatalogRow{item.Ref, item.Id, item.Name, item.Exportable, item.Reason})
		}
	}
	return rows
}

func expectExportMemoryRow(t *testing.T, catalog gen.PackageCatalog, owner, name string, exportable bool) {
	t.Helper()
	rows := exportMemoryRows(catalog, owner)
	require.Len(t, rows, 1, "#1094 catalog must list one %q row owned by %q", name, owner)
	assert.Equal(t, name, rows[0].name, "server-supplied memory row label (C-4)")
	assert.Equal(t, owner, rows[0].id, "the memory ID identifies its qualified owner (B5-01)")
	assert.Equal(t, "agent_memory:"+owner, rows[0].ref)
	assert.Equal(t, exportable, rows[0].exportable)
	if !exportable {
		require.NotNil(t, rows[0].reason, "unreadable memory must have a reason")
		assert.Regexp(t, `(?i)\b(read\w*|access\w*)\b`, *rows[0].reason, "the reason must identify the memory read/access problem")
	}
}

func (s exportMemoryServer) catalog(t *testing.T) (gen.PackageCatalog, []byte) {
	t.Helper()
	got := s.call(t, http.MethodGet, "/api/v1/packages/catalog", "", nil)
	require.Equal(t, http.StatusOK, got.Code, "real package list must answer 200; body=%s", got.Body)
	var catalog gen.PackageCatalog
	require.NoError(t, json.Unmarshal(got.Body, &catalog))
	return catalog, got.Body
}

// decodedDetailStrings returns every string inside a decoded error-detail
// value, so leak checks inspect the semantic message and details rather than
// a raw JSON body.
func decodedDetailStrings(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, decodedDetailStrings(item)...)
		}
		return out
	case map[string]any:
		var out []string
		for _, item := range v {
			out = append(out, decodedDetailStrings(item)...)
		}
		return out
	default:
		return nil
	}
}

func exportMemoryRoot(t *testing.T, catalog gen.PackageCatalog, kind, id string) gen.PackageElementRef {
	t.Helper()
	var matches []gen.PackageElementRef
	for _, item := range catalog.Items {
		if item.Ref == kind+":"+id {
			require.Equal(t, kind, item.Kind)
			require.Equal(t, id, item.Id)
			require.True(t, item.Exportable, "selection owner %q must be exportable", item.Ref)
			matches = append(matches, gen.PackageElementRef{Type: item.Kind, Id: item.Id})
		}
	}
	require.Len(t, matches, 1, "fixture owner %s:%s must be offered exactly once", kind, id)
	return matches[0]
}

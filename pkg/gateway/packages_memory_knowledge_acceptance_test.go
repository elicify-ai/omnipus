package gateway

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// FR-3/9: the catalog and the Everything request share the exact owner-qualified placeholder.
func TestMemoryBackupUnreadableKnowledgeNamesTheExactWireRef(t *testing.T) {
	s := newExportMemoryServer(t)
	const id = "blocked-workspace"
	seedMemoryBackupWorkspace(t, s, id, "Blocked Observatory")
	reviewWriteFile(t, workspace.WorkDir(s.api.homePath, id), "This is a file, not a work folder.\n")
	catalog, _ := s.catalog(t)
	var matching []string
	for _, row := range catalog.Items {
		if row.Kind == "knowledge" {
			matching = append(matching, row.Ref)
			require.Equal(t, "blocked-workspace/", row.Id)
			require.Equal(t, "Knowledge bases of Blocked Observatory", row.Name)
			require.False(t, row.Exportable)
		}
	}
	require.Equal(t, []string{"knowledge:blocked-workspace/"}, matching)
	excluded := exportMemoryUnavailable(catalog, "knowledge")
	require.NotNil(t, excluded)
	require.Equal(t, []gen.PackageElementRef{{Type: "knowledge", Id: "blocked-workspace/"}}, *excluded)
}

// FR-3: Collect receives the exact selection the earlier catalog offered, even if its knowledge base is no longer there.
func TestMemoryBackupKnowledgeCollectRefusesWhenSelectedBaseDisappears(t *testing.T) {
	s := newExportMemoryServer(t)
	const id, folder = "late-knowledge", "knowledge"
	seedMemoryBackupWorkspace(t, s, id, "Late knowledge observatory")
	work := workspace.WorkDir(s.api.homePath, id)
	reviewWriteFile(t, filepath.Join(work, folder, "Observatory.md"), "Observatory note.\n")
	require.NoError(t, os.MkdirAll(filepath.Join(work, folder, knowledge.MarkerDirName), 0o700))
	catalog, _ := s.catalog(t)
	selected := exportMemoryRoot(t, catalog, "knowledge", "late-knowledge/knowledge")
	// Keep the files on disk while taking the listed base out of this workspace.
	require.NoError(t, os.Rename(filepath.Join(work, folder), filepath.Join(workspace.WorkspaceDir(s.api.homePath, id), "held-knowledge")))
	kind, ok := omnpkg.KindOf("knowledge")
	require.True(t, ok, "knowledge is a registered bundle kind")
	got, err := kind.Collect(packageCtx(t), s.api.newPackageHost("export-memory-owner", nil), []omnpkg.ElementRef{{Type: selected.Type, ID: selected.Id}})
	var pe *omnpkg.PackageError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, "workspace_not_exportable", pe.Code)
	require.Equal(t, "file_changed", pe.Detail["reason"])
	require.Equal(t, folder, pe.Detail["file"])
	require.Empty(t, got.Elements, "never emit an archive missing the chosen base")
}

func TestMemoryBackupKnowledgeReadFailureAfterChoosingIsRefused(t *testing.T) {
	s := newExportMemoryServer(t)
	const id = "late-blocked-knowledge"
	seedMemoryBackupWorkspace(t, s, id, "Late blocked observatory")
	work := workspace.WorkDir(s.api.homePath, id)
	reviewWriteFile(t, filepath.Join(work, "knowledge", "Observatory.md"), "Observatory note.\n")
	require.NoError(t, os.MkdirAll(filepath.Join(work, "knowledge", knowledge.MarkerDirName), 0o700))
	catalog, _ := s.catalog(t)
	root := exportMemoryRoot(t, catalog, "workspace", id)
	exportMemoryRoot(t, catalog, "knowledge", id+"/knowledge")
	require.NoError(t, os.Rename(work, work+".held"))
	reviewWriteFile(t, work, "A file blocks the work folder.\n")
	req := gen.PackageExportPlanRequest{Scope: "workspace", AgentIds: []string{}, Roots: &[]gen.PackageElementRef{root}, Types: exportMemoryTypes("knowledge")}
	got := s.call(t, http.MethodPost, "/api/v1/packages/export/plan", "application/json", b8JSON(t, req))
	er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "workspace_not_exportable")
	require.NotNil(t, er.Details)
	require.Equal(t, "unreadable", (*er.Details)["check"])
}

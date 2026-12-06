package omnpkg_test

// Oracle: CA ruling 134 in
// /workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md:
// one element has one name on the export review and import preview. Compare
// against the real export-plan label, not a copied import string or new wording.
// GREEN and mutation proof belong to the independent CHECK instance.

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func ruling134PlanRows(t *testing.T, source *fakeHost, include string, el omnpkg.ManifestElement, payload omnpkg.PayloadSource) (omnpkg.ItemRow, omnpkg.ItemRow) {
	t.Helper()
	plan, err := omnpkg.BuildExportPlan(source, newFakeSource(), omnpkg.Selection{
		Scope:      omnpkg.ScopeWorkspace,
		Roots:      []omnpkg.ElementRef{{Type: omnpkg.ElementTypeWorkspace, ID: wiSrc}},
		Types:      []string{include},
		TypesGiven: true,
	}, time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err, "ruling 134: build the real export review")
	require.NotNil(t, plan, "ruling 134: export review exists")

	var matching []omnpkg.ItemRow
	for _, row := range plan.Items {
		if row.Ref == el.Ref {
			matching = append(matching, row)
		}
	}
	require.Len(t, matching, 1, "ruling 134: exactly one export row for the same element %s", el.Ref)
	exportRow := matching[0]
	require.Equal(t, el.Type, exportRow.Kind, "ruling 134: export element kind")
	require.Equal(t, el.SourceID, exportRow.SourceID, "ruling 134: export element source")
	require.Equal(t, el.Owner, exportRow.Owner, "ruling 134: export element owner")
	require.Equal(t, omnpkg.RowActionExport, exportRow.Action, "ruling 134: row is from export review")
	require.NotEmpty(t, exportRow.KindLabel, "ruling 134: export label must not be empty")

	_, previewRow := wiPlanOne(t, wiHost(t, "wsN"), el.Type, el, payload, true)
	require.Equal(t, exportRow.Ref, previewRow.Ref, "ruling 134: preview is for the same element")
	require.Equal(t, exportRow.Kind, previewRow.Kind, "ruling 134: preview element kind")
	require.Equal(t, exportRow.SourceID, previewRow.SourceID, "ruling 134: preview element source")
	require.Equal(t, exportRow.Owner, previewRow.Owner, "ruling 134: preview element owner")
	require.Equal(t, omnpkg.RowActionAdd, previewRow.Action, "ruling 134: new-workspace import preview")
	return exportRow, previewRow
}

func TestRuling134WorkFilesKindLabelMatchesExportPlan(t *testing.T) {
	source := newFakeHost(t)
	require.NoError(t, workspace.SaveRecord(source.Home(), workspace.Workspace{ID: wiSrc, Name: "Label source", Status: "active"}))
	files := map[string]string{"notes/a.md": "A workspace note"}
	el, payload := wiFilesElement(files)
	for rel, body := range files {
		wiPut(t, source.Home(), wiSrc, rel, body)
	}

	exportRow, previewRow := ruling134PlanRows(t, source, omnpkg.IncludeFiles, el, payload)
	require.Equal(t, exportRow.KindLabel, previewRow.KindLabel,
		"ruling 134: work-files import preview KindLabel must equal the same element's export-plan KindLabel")
}

func TestRuling134KnowledgeKindLabelMatchesExportPlan(t *testing.T) {
	source := newFakeHost(t)
	require.NoError(t, workspace.SaveRecord(source.Home(), workspace.Workspace{ID: wiSrc, Name: "Label source", Status: "active"}))
	require.NoError(t, os.MkdirAll(filepath.Join(workspace.WorkDir(source.Home(), wiSrc), "kb", ".obsidian"), 0o700))
	notes := map[string]string{"n1.md": "A knowledge note"}
	el, payload := wiKBElement("kb", []string{".obsidian"}, notes)
	for rel, body := range notes {
		wiPut(t, source.Home(), wiSrc, "kb/"+rel, body)
	}

	exportRow, previewRow := ruling134PlanRows(t, source, omnpkg.IncludeKnowledge, el, payload)
	require.Equal(t, exportRow.KindLabel, previewRow.KindLabel,
		"ruling 134: knowledge-base import preview KindLabel must equal the same element's export-plan KindLabel")
}

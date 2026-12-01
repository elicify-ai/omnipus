package tools

// Epic #2035 (epic #2034 landing 2) RED test T-05 — the three document
// tools' descriptions name each other and carry the Chief Architect brief's
// content.
//
// Spec: docs/internal/specs/office-preview-agent-setup-spec.md §4 item 2
// ("Descriptions (Chief Architect brief)"), §5 T-05, FR-001 ("Every text in
// §4 is replaced exactly as written there"). The asserted phrases are the
// brief's own words:
//
//	read_file       reads a file's content (a PDF goes to the model as a
//	                PDF where the model supports it)
//	preview_document checks how a .docx, .xlsx, .pptx or .pdf looks,
//	                page by page
//	show_to_user    shows a file to the person
//
// and "each names the other two in one line".
//
// RED reason (2026-12-01, baseline e04061b4c): today none of the three
// descriptions names either of the other two tools (preview_document's
// description is still the §18 W4 placeholder), and no description carries
// the brief's phrases. The tests fail on those content assertions, not on a
// missing symbol.

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func descriptionNames(t *testing.T, description string, mustName []string) {
	t.Helper()
	for _, name := range mustName {
		require.Contains(t, description, name,
			"each description must name the other two tools in one line (spec §4 item 2); missing %q in:\n%s", name, description)
	}
}

func TestPreviewDocumentDescription_NamesReaderAndShower(t *testing.T) {
	description := NewPreviewDocumentTool("", false).Description()
	descriptionNames(t, description, []string{"read_file", "show_to_user"})
	require.Contains(t, description, "checks how a .docx, .xlsx, .pptx or .pdf looks, page by page",
		"preview_document must describe what the Chief Architect brief says it does (spec §4 item 2):\n%s", description)
}

func TestShowToUserDescription_NamesReaderAndPreviewer(t *testing.T) {
	description := NewShowToUserTool("", false, nil).Description()
	descriptionNames(t, description, []string{"read_file", "preview_document"})
	require.Contains(t, description, "shows a file to the person",
		"show_to_user must describe what the Chief Architect brief says it does (spec §4 item 2):\n%s", description)
}

func TestReadFileDescription_NamesPreviewerAndShower(t *testing.T) {
	description := (&ReadFileTool{}).Description()
	descriptionNames(t, description, []string{"preview_document", "show_to_user"})
	require.Contains(t, description, "reads a file's content",
		"read_file must describe what the Chief Architect brief says it does (spec §4 item 2):\n%s", description)
	require.True(t, strings.Contains(description, "as a PDF where the model supports it"),
		"read_file must carry the PDF-as-PDF clause of the brief (spec §4 item 2):\n%s", description)
}

package omnpkg_test

// b6_catalog_test.go — the catalogs of the two file kinds of a workspace
// (CA ruling 56): a workspace whose files cannot be listed marks only its own
// row (exportable false with a plain reason) and never fails the whole kind;
// the knowledge base at the work-folder root has a label that cannot be
// mistaken for the work files item.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// catHost has workspaces ws1 "Acme" and ws2 "Beta", each with one work
// file and a knowledge base folder kb; every listing under ws2 fails.
func catHost(t *testing.T) *fakeHost {
	t.Helper()
	capture := b6NoFollow(t)
	list := capture.ListDir
	capture.ListDir = func(h omnpkg.Host, rel string) ([]fs.DirEntry, error) {
		if strings.HasPrefix(rel, "workspaces/ws2/") || rel == "workspaces/ws2" {
			return nil, errors.New("listing refused")
		}
		return list(h, rel)
	}
	omnpkg.SetB6CaptureForTest(t, capture)
	h := newFakeHost(t)
	for id, name := range map[string]string{"ws1": "Acme", "ws2": "Beta"} {
		require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: id, Name: name, Status: "active"}))
		work := filepath.Join(h.Home(), "workspaces", id, "work")
		require.NoError(t, os.MkdirAll(filepath.Join(work, "kb", ".obsidian"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(work, "kb", "a.md"), []byte("A"), 0o600))
	}
	return h
}

func catItems(t *testing.T, h *fakeHost, typ string) []omnpkg.CatalogItem {
	t.Helper()
	items, err := wiKind(t, typ).Catalog(h)
	require.NoError(t, err, "one broken workspace never fails the whole kind")
	return items
}

func catByOwner(items []omnpkg.CatalogItem, owner string) []omnpkg.CatalogItem {
	var out []omnpkg.CatalogItem
	for _, it := range items {
		if it.Owner == owner {
			out = append(out, it)
		}
	}
	return out
}

func TestB6WorkFilesCatalog_BrokenWorkspaceMarkedOnly(t *testing.T) {
	h := catHost(t)
	items := catItems(t, h, omnpkg.ElementTypeWorkFiles)

	good := catByOwner(items, "workspace:ws1")
	require.Len(t, good, 1)
	assert.True(t, good[0].Exportable)
	assert.Equal(t, "work_files:ws1/work", good[0].Ref)

	bad := catByOwner(items, "workspace:ws2")
	require.Len(t, bad, 1, "the broken workspace keeps its row")
	assert.Equal(t, "work_files:ws2/work", bad[0].Ref)
	assert.False(t, bad[0].Exportable)
	assert.NotEmpty(t, bad[0].Reason)
	assert.Contains(t, bad[0].Reason, " ", "a plain sentence, not a code")
}

func TestB6KnowledgeCatalog_BrokenWorkspaceMarkedOnly(t *testing.T) {
	h := catHost(t)
	items := catItems(t, h, omnpkg.ElementTypeKnowledge)

	good := catByOwner(items, "workspace:ws1")
	require.Len(t, good, 1)
	assert.True(t, good[0].Exportable)
	assert.Equal(t, "knowledge:ws1/kb", good[0].Ref)

	bad := catByOwner(items, "workspace:ws2")
	require.Len(t, bad, 1, "one row stands for the bases that could not be listed")
	assert.False(t, bad[0].Exportable)
	assert.NotEmpty(t, bad[0].Reason)
	assert.Contains(t, bad[0].Reason, " ", "a plain sentence, not a code")
	assert.Contains(t, bad[0].Name, "Beta")
}

// A workspace whose instructions are over the 256 KB limit is listed, not
// exportable, with the UI text's plain sentence (B6 UI text, Refusals).
func TestB6WorkspaceCatalog_PlainReasonForTooLargeInstructions(t *testing.T) {
	h := b6Host(t)
	b6Team(t, h.Home())
	big := strings.Repeat("a", 262145)
	require.NoError(t, os.WriteFile(filepath.Join(h.Home(), "workspaces", "ws1", "AGENT.md"), []byte(big), 0o600))
	items := catItems(t, h, omnpkg.ElementTypeWorkspace)
	require.Len(t, items, 1)
	assert.False(t, items[0].Exportable)
	assert.Equal(t, "The workspace instructions are larger than 256 KB. Shorten them, then try again.", items[0].Reason)
}

// The base at the work-folder root and the work files item of the same
// workspace have labels that differ in more than one word.
func TestB6KnowledgeCatalog_RootBaseLabel(t *testing.T) {
	omnpkg.SetB6CaptureForTest(t, b6NoFollow(t))
	h := newFakeHost(t)
	require.NoError(t, workspace.SaveRecord(h.Home(), workspace.Workspace{ID: "ws1", Name: "Acme", Status: "active"}))
	work := filepath.Join(h.Home(), "workspaces", "ws1", "work")
	require.NoError(t, os.MkdirAll(filepath.Join(work, ".obsidian"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(work, "a.md"), []byte("A"), 0o600))

	kb := catByOwner(catItems(t, h, omnpkg.ElementTypeKnowledge), "workspace:ws1")
	require.Len(t, kb, 1)
	files := catByOwner(catItems(t, h, omnpkg.ElementTypeWorkFiles), "workspace:ws1")
	require.Len(t, files, 1)
	assert.Equal(t, "Knowledge base of Acme (whole work folder)", kb[0].Name)
	assert.Equal(t, "Work files of Acme", files[0].Name)
}

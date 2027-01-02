package gateway

// Tests for #1094, docs/internal/specs/export-memory-and-full-backup-spec.md
// FR-21: a refused note "is refused and names the note". The sentence the
// person gets names it, not only the details. Here a real export of a person's
// own agent is uploaded into a second, empty install.

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/stretchr/testify/require"
)

func TestPackageImportUploadSentenceNamesTheRefusedMemoryNote1094(t *testing.T) {
	source := newExportMemoryServer(t)
	seedExportMemoryBackup(t, source)
	room := memrooms.ResolveAgentPrivateRoom(filepath.Join(source.api.homePath, "agents", specSourceID))
	reviewWriteFile(t, filepath.Join(room.MemoriesDir, "no-way-note.md"), "---\nid: no-way-note\ntitle: Odd\n"+
		"type: fact\ntags:\n  - alpha\n author: x\n  - beta\nconfidence: 0.9000\nstatus: active\n"+
		"supersedes: \"\"\nborn_in: \"\"\n---\n\nCANARY_NO_WAY_1094 body.\n")
	bundle := source.download(t, source.review(t, exportMemoryEverything()))
	_, files := decodePackageBytes(t, bundle)
	require.Contains(t, string(files[exportMemoryArchiveNote("agent", specSourceID, exportMemoryFact{id: "no-way-note"})]),
		"  - beta\n", "control: the odd note travels in the file")
	dest, _ := emptyExportMemoryDestination(t, source)

	got := dest.call(t, http.MethodPost, "/api/v1/packages/import", "application/octet-stream", bundle)

	er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "invalid_element")
	require.Contains(t, er.Error, "no-way-note.md", "FR-21: the sentence names the refused note")
	require.NotContains(t, string(got.Body), "CANARY_NO_WAY_1094", "the answer does not carry note text")
}

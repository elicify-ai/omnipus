package gateway

// Tests for #1094, docs/internal/specs/export-memory-and-full-backup-spec.md
// FR-21 with the wording of the #1094 ruling on notes with an odd header: a note
// that can be neither marked nor written without author and origin with its
// header unchanged "is refused and names the note". The preview already says so.

import (
	"net/http"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/require"
)

func TestPackageImportPreviewNamesTheRefusedMemoryNote1094(t *testing.T) {
	s := newExportMemoryServer(t)
	builtInSeedAgent(t, s, builtInMiaID)
	note := exportMemoryFact{id: "odd-header-note", body: "unused"}
	el := builtInMemoryElement(builtInMiaID, "Memory of Mia", note)
	// The author line stands between two tags. A new header would lose "- beta",
	// and taking only the author line out would turn it into a second tag.
	el.Files[exportMemoryArchiveNote("agent", builtInMiaID, note)] = []byte("---\nid: odd-header-note\ntitle: Odd\n" +
		"type: fact\ntags:\n  - alpha\n author: x\n  - beta\nconfidence: 0.9000\nstatus: active\n" +
		"supersedes: \"\"\nborn_in: \"\"\n---\n\nCANARY_ODD_1094 body.\n")
	upload := builtInUpload(t, s, builtInBundle(t, 4, el))

	got := s.call(t, http.MethodPost, builtInImportRoute+"/"+upload.StagingId+"/preview", "application/json",
		b8JSON(t, gen.PackageImportPlanRequest{Mode: gen.PackageImportPlanRequestMode("merge")}))

	er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "invalid_element")
	require.Contains(t, er.Error, "odd-header-note.md", "FR-21: the sentence names the refused note")
	require.NotContains(t, string(got.Body), "CANARY_ODD_1094", "the answer does not carry note text")
	require.Empty(t, builtInRoomBytes(t, builtInRoom(s, builtInMiaID)), "nothing was written")
}

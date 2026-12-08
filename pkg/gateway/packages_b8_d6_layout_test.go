package gateway

import (
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// D6-3 / B6W-05 / CA179: work_files, when present for this workspace,
// carries all note payloads. No physical file is duplicated in any case here,
// so the negative row cannot pass merely because archive names were repeated.
func TestB8Check_KnowledgeNotesBelongToWorkFiles(t *testing.T) {
	for _, tc := range []struct {
		name        string
		workFiles   bool
		inKnowledge bool
		status      int
	}{
		{"metadata_only_with_work_files_accepted", true, false, http.StatusCreated},
		{"note_in_knowledge_with_work_files_refused", true, true, http.StatusUnprocessableEntity},
		{"note_in_knowledge_without_work_files_accepted", false, true, http.StatusCreated},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			const owner = "b8-layout"
			knowledge := b8KnowledgeElement(owner)
			if tc.inKnowledge {
				knowledge.Files["omnipus/workspaces/"+owner+"/work/kb/note.md"] = []byte("layout note\n")
			}
			elements := []b8BundleElement{b8WorkspaceElement(t, owner, "Layout Studio", []string{specSourceID}), knowledge}
			if tc.workFiles {
				elements = append(elements, b8WorkElement(owner, map[string][]byte{"work.txt": []byte("layout work\n")}))
			}
			before := b2WriteImage(t, f.api.homePath)
			got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/import", "application/octet-stream",
				b8ExtendedBundle(t, []string{specSourceID}, []string{"Layout Writer"}, elements...))
			if tc.status == http.StatusUnprocessableEntity {
				requirePackageStatus(t, got, tc.status, omnpkg.CodeInvalidElement)
			} else {
				require.Equal(t, tc.status, got.Code, "D6-3 valid layout must pass real upload Check; body=%s", got.Body)
			}
			require.Equal(t, before, b2WriteImage(t, f.api.homePath), "upload Check never changes targets")
		})
	}
}

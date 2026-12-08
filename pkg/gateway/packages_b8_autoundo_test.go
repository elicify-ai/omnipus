package gateway

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B8T-08 / B8R-12a / S-09. Real raw APIs now exist; the old absence claim
// is not retained. The gateway must actually call the exact inverse after an
// owned Replace, a later outside edit, and a still-later kind failure.
func TestB8AutoUndo_ExactRawRestoreRequired(t *testing.T) {
	for _, name := range []string{"noncanonical_entity", "absent_agent_md", "empty_agent_md", "incomplete"} {
		t.Run(name, func(t *testing.T) {
			if name == "incomplete" {
				// Store-level partial publication has a real test. No gateway
				// seam exposes that filesystem edge; do not pretend its presence
				// proves a gateway restore-failure outcome or text.
				t.Fatal("BLOCKED: gateway exact-agent-restore publication fault control not implemented - required by B8T-08 / B8R-12 / DB8-5; ReadRaw and RestoreExact themselves now exist")
			}
			f := newB8GatewayFixture(t, true)
			record := filepath.Join(agentstore.RecordsDir(f.api.homePath), b8LiveAgentID+".json")
			home := filepath.Join(f.api.homePath, "agents", b8LiveAgentID)
			beforeJSON := fmt.Sprintf("{ \"id\" : %q, \"name\" : \" writer \", \"type\" : \"custom\", \"description\" : \"before\" }\n", b8LiveAgentID)
			require.NoError(t, os.WriteFile(record, []byte(beforeJSON), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(home, "SOUL.md"), []byte("before soul\n"), 0o600))
			if name == "empty_agent_md" {
				require.NoError(t, os.WriteFile(filepath.Join(home, "AGENT.md"), nil, 0o600))
			}
			store := agentstore.New(f.api.homePath)
			before, err := store.ReadRaw(b8LiveAgentID)
			require.NoError(t, err)
			require.Equal(t, name == "empty_agent_md", before.AgentMD.Present, "independent absent/empty fixture")
			fault := newGWLoopKind(packagePhaseWorkspace)
			fault.writeErr = errors.New("b8 test: later kind failed")
			packageT5.Kinds = []omnpkg.ItemKind{fault}
			bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Writer"}, b8BundleElement{
				Element: omnpkg.ManifestElement{Type: loopKindType, SourceID: "writing", Name: "writing"},
				Files:   map[string][]byte{"widgets/writing/WIDGET.md": []byte("later phase input\n")},
			})
			b8UploadBundle(t, f, bundle)
			preview, _ := b8AgentRow(t, b8Replan(t, f, f.first, "replace", nil))
			require.NotNil(t, preview.PlanDigest)
			observed := false
			fault.at = func(*omnpkg.JournalItem) {
				live, readErr := store.ReadRaw(b8LiveAgentID)
				require.NoError(t, readErr)
				require.NotEqual(t, before.Revision, live.Revision, "positive control: an owned replacement really happened before failure")
				observed = true
				require.NoError(t, os.WriteFile(record, []byte(fmt.Sprintf(`{"id":%q,"name":" writer ","type":"custom","description":"outside later edit"}`, b8LiveAgentID)), 0o600))
				require.NoError(t, os.WriteFile(filepath.Join(home, "SOUL.md"), []byte("outside later soul\n"), 0o600))
				require.NoError(t, os.WriteFile(filepath.Join(home, "AGENT.md"), []byte("outside later instructions\n"), 0o600))
			}
			got := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
			requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRolledBack)
			require.True(t, observed, "must reach the real later phase, not a pre-write refusal")
			after, err := store.ReadRaw(b8LiveAgentID)
			require.NoError(t, err)
			require.Equal(t, before, after, "automatic policy overwrites later edits only for an owned item; restores exact JSON/SOUL/AGENT presence and bytes")
			require.Equal(t, loopItemRef, undoneDetails(t, got)["failed_ref"])
		})
	}
}

package gateway

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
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
			// CA175 row 12 / CA171 Q3: fault only at the extension edge;
			// the real agent kind must perform Replace before this failure.
			packageT5.Kinds = append(append([]omnpkg.ItemKind{}, omnpkg.Kinds()...), fault)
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
			if name == "incomplete" {
				b8AssertIncompleteExactRestore(t, f, store, before, preview.PlanDigest)
				require.True(t, observed, "the failure must follow a real owned Replace and outside edit")
				return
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

// CA175 row 15 permits only setup: fault the real store between entity and
// SOUL publication. Reflection keeps a missing production hook a loud test
// failure instead of preventing the other gateway rows from compiling.
func b8AssertIncompleteExactRestore(t *testing.T, f *b8GatewayFixture, store *agentstore.Store, before agentstore.RawState, digest *string) {
	t.Helper()
	field := reflect.ValueOf(&packageT5).Elem().FieldByName("RestoreExactBeforeWrite")
	if !field.IsValid() {
		t.Fatal("BLOCKED: packageT5Seams.RestoreExactBeforeWrite func(id, file string, live agentstore.RawState) error not implemented — required by B8T-08 / B8R-12 / DB8-5 and CA175 row 15")
	}
	var calls []string
	hook := func(id, file string, live agentstore.RawState) error {
		require.Equal(t, b8LiveAgentID, id)
		calls = append(calls, file)
		if file == "soul" {
			require.Equal(t, before.Entity, live.Entity, "DB8-5: entity already restored before SOUL publication fails")
			require.Equal(t, "outside later soul\n", string(live.Soul.Bytes))
			return errors.New("CANARY_EXACT_RESTORE_PUBLICATION")
		}
		return nil
	}
	require.True(t, field.CanSet(), "fault hook must be settable by this package's test")
	require.Equal(t, reflect.TypeOf(hook), field.Type(), "the agreed nil-default production fault-hook signature")
	field.Set(reflect.ValueOf(hook))
	got := b8Apply(t, f, f.first, "replace", digest, nil)
	requirePackageStatus(t, got, http.StatusInternalServerError, omnpkg.CodeImportRollbackIncomplete)
	require.Equal(t, []string{"entity", "soul"}, calls, "real exact restore stops before SOUL and never publishes AGENT.md")
	details := undoneDetails(t, got)
	require.Equal(t, "agent:"+specSourceID, details["failed_ref"], "failed_ref names the incomplete inverse, not the later triggering fault")
	require.Equal(t, "agent", details["failed_step"])
	require.Contains(t, details["leftovers"], "agent:"+b8LiveAgentID)
	require.NotContains(t, string(got.Body), "CANARY_EXACT_RESTORE_PUBLICATION", "B8R-30: internal fault text never appears in HTTP")
	after, err := store.ReadRaw(b8LiveAgentID)
	require.NoError(t, err)
	require.Equal(t, before.Entity, after.Entity)
	require.Equal(t, "outside later soul\n", string(after.Soul.Bytes))
	require.Equal(t, "outside later instructions\n", string(after.AgentMD.Bytes))
	journal, err := omnpkg.ReadJournal(filepath.Dir(b2JournalPath(f.api.homePath, f.id)))
	require.NoError(t, err)
	require.Equal(t, omnpkg.JournalRollbackIncomplete, journal.State, "B8R-12: unresolved restore stays durable for start-up recovery")
}

package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const pgCustomGuardPayload = `{"display_name":"Guard Probe","program_words":["guardprobe"],"token_variables":["GUARD_PROBE_TOKEN"],"network_sites":["api.guardprobe.invalid"]}`
const pgCustomGuardSection = `{"programs":{"entries":[{"id":"guardprobe","kind":"custom","display_name":"Guard Probe","program_words":["guardprobe"],"token_variables":["GUARD_PROBE_TOKEN"],"network_sites":["api.guardprobe.invalid"]}]}}`

func pgProgramGuardFixture(t *testing.T, present bool) (*pgGateFixture, string) {
	t.Helper()
	f := pgConfigRegressionFixture(t)
	if !present {
		return f, ""
	}
	w := pgProgramsSessionCall(t, f, http.MethodPost, pgListRoute, pgCustomGuardPayload)
	require.Equal(t, http.StatusCreated, w.Code, "instrument: person can create the guarded custom entry: %s", w.Body.String())
	var entry gen.ProgramEntry
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &entry))
	require.NotEmpty(t, entry.Id)
	loaded, err := config.LoadConfig(f.api.configPath())
	require.NoError(t, err)
	require.Len(t, loaded.Programs.Entries, 1)
	require.Equal(t, entry.Id, loaded.Programs.Entries[0].ID)
	return f, entry.Id
}

func TestS1Round2ProgramsGuardBearerUsesLoaderDefaults(t *testing.T) {
	for _, row := range []struct {
		name    string
		present bool
		body    string
	}{
		{"null_section_would_remove_entry", true, `{"programs":null}`},
		{"absent_section_would_gain_entry", false, pgCustomGuardSection},
	} {
		t.Run(row.name, func(t *testing.T) {
			f, id := pgProgramGuardFixture(t, row.present)
			// A successful unrelated save proves this bearer can authenticate
			// and reach this exact config-write path; 403 must be policy-specific.
			control, _ := pgServe(t, f, http.MethodPut, "/api/v1/config", []byte(`{"tools":{"filter_min_length":37}}`), f.token, false, false)
			require.Equal(t, http.StatusOK, control.Code, "valid bearer control: %s", control.Body.String())
			before, err := os.ReadFile(f.api.configPath())
			require.NoError(t, err)
			w, _ := pgServe(t, f, http.MethodPut, "/api/v1/config", []byte(row.body), f.token, false, false)
			after, err := os.ReadFile(f.api.configPath())
			require.NoError(t, err)
			// Nonfatal assertions expose both the access and atomicity failures.
			assert.Equal(t, http.StatusForbidden, w.Code, "E / FR-009: bearer cannot change effective Programs policy: %s", w.Body.String())
			assert.Equal(t, before, after, "E: refused generic save must leave config.json byte-for-byte unchanged")
			if w.Code == http.StatusForbidden {
				var refusal gen.ErrorResponse
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &refusal))
				require.Contains(t, refusal.Error, "programs")
				require.Contains(t, refusal.Error, "signed-in person", "E: the policy guard, not generic auth, refuses this write")
			}
			loaded, err := config.LoadConfig(f.api.configPath())
			require.NoError(t, err)
			if row.present {
				require.Len(t, loaded.Programs.Entries, 1)
				assert.Equal(t, id, loaded.Programs.Entries[0].ID, "loader still reads the original entry")
			} else {
				assert.Empty(t, loaded.Programs.Entries, "loader must not see the refused entry")
			}
		})
	}
}

func TestS1Round2ProgramsGuardSectionReplacementUsesLoaderDefaults(t *testing.T) {
	f, id := pgProgramGuardFixture(t, true)
	before, err := os.ReadFile(f.api.configPath())
	require.NoError(t, err)
	err = f.api.safeUpdateConfigJSON(func(doc map[string]any) error {
		doc["programs"] = map[string]any{} // full replacement, unlike HTTP's field merge
		return nil
	})
	var refusal *programsProtectedError
	assert.ErrorAs(t, err, &refusal, "a generic raw-document writer cannot remove a configured entry")
	after, readErr := os.ReadFile(f.api.configPath())
	require.NoError(t, readErr)
	assert.Equal(t, before, after, "E: rejected section replacement writes nothing")
	loaded, loadErr := config.LoadConfig(f.api.configPath())
	require.NoError(t, loadErr)
	require.Len(t, loaded.Programs.Entries, 1)
	assert.Equal(t, id, loaded.Programs.Entries[0].ID, "loader still reads the original entry")
}

func TestS1Round2ProgramsGuardPersonWriterCanChangeBothWays(t *testing.T) {
	f, id := pgProgramGuardFixture(t, true) // exercises absent -> present
	w := pgProgramsSessionCall(t, f, http.MethodDelete, pgListRoute+"/"+id, "")
	require.Equal(t, http.StatusNoContent, w.Code, "authorized removal: %s", w.Body.String())
	loaded, err := config.LoadConfig(f.api.configPath())
	require.NoError(t, err)
	require.Empty(t, loaded.Programs.Entries, "authorized removal survives a reload")
}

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

// Oracle: #1960 RED round 2, E; CA ruling
// /workspace/omnipus-coordination/decisions/2026-11-29-ca-s1-programs-guard-defaults.md.
// FR-009: guard and loader must mean the same by "absent" (web chat on).
// updateConfig merges an object into the existing section, so programs:{}
// does NOT drop a stored key. Team-lead clarified E(1): programs:null is
// the real HTTP replacement that drops the effective key. A direct section
// replacement below separately tests the guard's other raw-document callers.
func s1Round2PolicyFixture(t *testing.T, savedOff bool) *pgGateFixture {
	t.Helper()
	f := pgConfigRegressionFixture(t)
	require.NoError(t, f.api.safeUpdateProgramsConfigJSON(func(doc map[string]any) error {
		section := map[string]any{}
		if savedOff {
			section["web_chat_allowed"] = false
		}
		doc["programs"] = section
		return nil
	}))
	loaded, err := config.LoadConfig(f.api.configPath())
	require.NoError(t, err)
	require.Equal(t, !savedOff, loaded.Programs.WebChatAllowed, "Given: loader reads absent as on, explicit false as off")
	raw, err := os.ReadFile(f.api.configPath())
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	section := pgRegressionObject(t, doc["programs"])
	if savedOff {
		require.Equal(t, false, section["web_chat_allowed"], "Given: false is actually stored")
	} else {
		require.NotContains(t, section, "web_chat_allowed", "Given: key is actually absent, not explicit true")
	}
	return f
}

func TestS1Round2ProgramsGuardBearerUsesLoaderDefaults(t *testing.T) {
	for _, row := range []struct {
		name     string
		savedOff bool
		body     string
	}{
		{"saved_false_null_section_would_enable", true, `{"programs":null}`},
		{"absent_key_false_would_disable", false, `{"programs":{"web_chat_allowed":false}}`},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := s1Round2PolicyFixture(t, row.savedOff)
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
			assert.Equal(t, !row.savedOff, loaded.Programs.WebChatAllowed, "E: loader must still read the original setting")
		})
	}
}

func TestS1Round2ProgramsGuardSectionReplacementUsesLoaderDefaults(t *testing.T) {
	f := s1Round2PolicyFixture(t, true)
	before, err := os.ReadFile(f.api.configPath())
	require.NoError(t, err)
	err = f.api.safeUpdateConfigJSON(func(doc map[string]any) error {
		doc["programs"] = map[string]any{} // full replacement, unlike HTTP's field merge
		return nil
	})
	var refusal *programsProtectedError
	assert.ErrorAs(t, err, &refusal, "E: a generic raw-document writer cannot replace false with omitted/default-on")
	after, readErr := os.ReadFile(f.api.configPath())
	require.NoError(t, readErr)
	assert.Equal(t, before, after, "E: rejected section replacement writes nothing")
	loaded, loadErr := config.LoadConfig(f.api.configPath())
	require.NoError(t, loadErr)
	assert.False(t, loaded.Programs.WebChatAllowed, "E: loader still reads saved off after rejection")
}

func TestS1Round2ProgramsGuardPersonWriterCanChangeBothWays(t *testing.T) {
	for _, savedOff := range []bool{true, false} {
		name := "absent_on_to_saved_off"
		if savedOff {
			name = "saved_off_to_on"
		}
		t.Run(name, func(t *testing.T) {
			f := s1Round2PolicyFixture(t, savedOff)
			list := pgProgramsSessionCall(t, f, http.MethodGet, "/api/v1/programs", "")
			require.Equal(t, http.StatusOK, list.Code)
			var current gen.ProgramList
			require.NoError(t, json.Unmarshal(list.Body.Bytes(), &current))
			require.Equal(t, !savedOff, current.WebChatAllowed)
			body, err := json.Marshal(gen.ProgramSettingsUpdate{Revision: current.Revision, WebChatAllowed: savedOff})
			require.NoError(t, err)
			w := pgProgramsSessionCall(t, f, http.MethodPut, "/api/v1/programs/settings", string(body))
			require.Equal(t, http.StatusOK, w.Code, "E: signed-in person keeps the dedicated writer: %s", w.Body.String())
			var updated gen.ProgramList
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &updated))
			require.Equal(t, savedOff, updated.WebChatAllowed)
			loaded, err := config.LoadConfig(f.api.configPath())
			require.NoError(t, err)
			require.Equal(t, savedOff, loaded.Programs.WebChatAllowed, "E: authorized change survives actual load in both directions")
		})
	}
}

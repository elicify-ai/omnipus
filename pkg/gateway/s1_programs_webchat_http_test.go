package gateway

// FR-009/S-41/S-42: real first-run config persistence and the actual
// authenticated settings writer; responses alone cannot prove restart safety.
import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestS1ProgramsWebChat_FreshOnboarding(t *testing.T) {
	for _, edition := range []string{config.EditionCore, config.EditionHosted} {
		t.Run(edition, func(t *testing.T) {
			withEdition(t, edition)
			home := t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			t.Setenv("OMNIPUS_BEARER_TOKEN", "")
			path := filepath.Join(home, "config.json")
			_, err := os.Stat(path)
			require.ErrorIs(t, err, os.ErrNotExist, "instrument: start with no config.json")
			fresh, err := config.LoadConfig(path)
			require.NoError(t, err)
			// Same first-run default snapshot that is persisted before the
			// onboarding handler edits it. Never assign WebChatAllowed here.
			require.NoError(t, cfgfile.Save(path, fresh))
			messages := bus.NewMessageBus()
			t.Cleanup(messages.Close)
			loop := mustAgentLoop(t, fresh, messages, &restMockProvider{})
			api := newOnboardingTestAPI(t, home, loop)
			t.Cleanup(api.credStore.Close)
			require.False(t, api.onboardingMgr.IsComplete())
			// Local onboarding creates a person; hosted onboarding already has
			// one and expressly rejects a local-admin block.
			admin := ""
			if edition == config.EditionCore {
				admin = `"admin":{"username":"s1-person","password":"s1-onboarding-password"},`
			}
			body := withProviderEndpoint(`{"provider":{"auth_method":"api_key","id":"openai","model":"gpt-4o-mini","api_key":"sk-test"},`+
				admin+`"preferences":{"name":"S1 Person","tone":"direct","detail":"brief"}}`, startFakeProviderUpstream(t))
			req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/complete", strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			if edition == config.EditionHosted {
				req = signedIn(req) // only the external person-identity edge is supplied
			}
			w := httptest.NewRecorder()
			api.HandleCompleteOnboarding(w, req)
			require.Equal(t, http.StatusOK, w.Code, "instrument: actual onboarding must complete, not fail an unrelated gate: %s", w.Body.String())
			require.True(t, api.onboardingMgr.IsComplete())
			raw, loaded := readOnboardedConfig(t, home)
			providerRow(t, raw, "openai", "gpt-4o-mini")
			assert.True(t, loaded.Programs.WebChatAllowed, "FR-009/S-41: freshly onboarded config.json must reload with web programs ON, not an off fixture")
			// Opt one probe agent into a connected preset, without changing the
			// origin setting inherited from the real onboarding disk snapshot.
			loaded.Agents.List = append(loaded.Agents.List, config.AgentConfig{ID: "s1-origin-probe", Programs: []string{"github"}})
			const token = "s1-probe-token"
			ref := programs.TokenReference("github")
			_, err = api.credStore.CommitProgramCredential(ref, token, nil)
			require.NoError(t, err)
			saved, err := api.credStore.Get(ref)
			require.NoError(t, err)
			require.Equal(t, token, saved, "instrument: the probe's connected program credential really exists")
			for _, origin := range []bus.Origin{bus.OriginWeb, bus.OriginIndependent} {
				t.Run(string(origin), func(t *testing.T) {
					resolved, err := programs.Resolve(loaded, api.credStore, nil, programs.TurnRequest{
						AgentID: "s1-origin-probe", Provenance: bus.NewProvenance(origin),
					})
					require.NoError(t, err)
					assert.Empty(t, resolved.Notices, "S-41/Q1 A: actual allowedOrigin must not withhold a never-changed onboarded %q origin", origin)
					require.Len(t, resolved.Entries, 1, "S-41/Q1 A: the real resolver must admit the connected program for onboarded %q", origin)
					assert.Equal(t, "github", resolved.Entries[0].ID)
				})
			}
		})
	}
}

func TestS1ProgramsWebChat_PutOffPersists(t *testing.T) {
	withEdition(t, config.EditionCore)
	f := pgPersonAPI(t) // real person login, route mux, CSRF and config writer
	var list gen.ProgramList
	get := pgProgramsSessionCall(t, f, http.MethodGet, "/api/v1/programs", "")
	require.Equal(t, http.StatusOK, get.Code, "instrument: authenticated Programs GET: %s", get.Body.String())
	require.NoError(t, json.Unmarshal(get.Body.Bytes(), &list))
	for _, allowed := range []bool{true, false} {
		body, err := json.Marshal(gen.ProgramSettingsUpdate{Revision: list.Revision, WebChatAllowed: allowed})
		require.NoError(t, err)
		response := pgProgramsSessionCall(t, f, http.MethodPut, "/api/v1/programs/settings", string(body))
		require.Equal(t, http.StatusOK, response.Code, "instrument: actual person-only settings PUT allowed=%t: %s", allowed, response.Body.String())
		require.NoError(t, json.Unmarshal(response.Body.Bytes(), &list))
		require.Equal(t, allowed, list.WebChatAllowed, "the response must reflect the person's write")
		loaded, err := config.LoadConfig(f.api.configPath())
		require.NoError(t, err)
		assert.Equal(t, allowed, loaded.Programs.WebChatAllowed, "S-42: reload from disk, not GET or the in-memory response, must preserve allowed=%t", allowed)
	}
	raw, err := os.ReadFile(f.api.configPath())
	require.NoError(t, err)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	section, present := doc["programs"].(map[string]any)
	assert.True(t, present, "S-42: the settings writer must persist the explicit off programs section")
	assert.Equal(t, false, section["web_chat_allowed"], "S-42/S-123: PUT off must write false, not omit it and inherit ON at restart")
}

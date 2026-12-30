package gateway

// Exercise the real first-run config and resolver for web-origin work.
import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/joborigin"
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
			// onboarding handler edits it.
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
			// Opt one probe agent into a connected preset.
			loaded.Agents.List = append(loaded.Agents.List, config.AgentConfig{ID: "s1-origin-probe", Programs: []string{"github"}})
			const token = "s1-probe-token"
			ref := programs.TokenReference("github")
			_, err = api.credStore.CommitProgramCredential(ref, token, nil)
			require.NoError(t, err)
			saved, err := api.credStore.Get(ref)
			require.NoError(t, err)
			require.Equal(t, token, saved, "instrument: the probe's connected program credential really exists")
			resolved, err := programs.Resolve(loaded, api.credStore, nil, programs.TurnRequest{
				AgentID: "s1-origin-probe", Provenance: joborigin.Web,
			})
			require.NoError(t, err)
			assert.Empty(t, resolved.Notices, "web jobs do not get a refusal notice")
			require.Len(t, resolved.Entries, 1, "the real resolver admits an enabled preset for web work")
			assert.Equal(t, "github", resolved.Entries[0].ID)
		})
	}
}

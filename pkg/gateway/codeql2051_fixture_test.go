package gateway

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/stretchr/testify/require"
)

// Shared fixtures for the #2051 (Skills & Tools #1963 CodeQL clean-up) test
// rows. Every expected value lives in the tests; these only assemble real
// components: a real temp home with a real config.json, a real agent loop and
// a real unlocked credential store.

// codeQL2051WriteConfigJSON writes the minimal v1 config.json a fixture home
// needs (the one-writer config path refuses a missing file).
func codeQL2051WriteConfigJSON(t *testing.T, home string) {
	t.Helper()
	minimal := []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`)
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), minimal, 0o600))
}

// codeQL2051LoopAPI builds a restAPI over a real agent loop and a real fixture
// home — the shape addMCPServer and the config-write handlers need.
func codeQL2051LoopAPI(t *testing.T) (*restAPI, string) {
	t.Helper()
	home := t.TempDir()
	codeQL2051WriteConfigJSON(t, home)
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = home
	al := mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		homePath:      home,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(home),
		credStore:     codeQL2051CredStore(t, home),
	}
	return api, api.configPath()
}

// codeQL2051BareAPI builds a restAPI without an agent loop for handlers whose
// #2051 refusal fires before any config or agent access.
func codeQL2051BareAPI(t *testing.T) (*restAPI, string) {
	t.Helper()
	home := t.TempDir()
	codeQL2051WriteConfigJSON(t, home)
	return &restAPI{homePath: home}, filepath.Join(home, "config.json")
}

// codeQL2051CredStore returns a real unlocked credential store in home.
func codeQL2051CredStore(t *testing.T, home string) *credentials.Store {
	t.Helper()
	t.Setenv("OMNIPUS_MASTER_KEY", "0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20")
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, credentials.Unlock(store))
	t.Cleanup(store.Close)
	return store
}

// codeQL2051WithUser puts an authenticated principal in the request context,
// the same shape every settings handler reads.
func codeQL2051WithUser(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), UserContextKey{},
		&config.UserConfig{Username: "codeql2051-fixture-user"}))
}

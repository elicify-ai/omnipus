package gateway

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// T-06 (S-31 / ADR D3): old inputs must not reappear as settings that use a
// provider. The ordinary recap dependency must still be found by the same reader.
func TestImage2310LoadedLegacySettingsDoNotCreateProviderDependents(t *testing.T) {
	t.Setenv(config.EnvHome, t.TempDir())
	t.Setenv("OMNIPUS_AGENTS_DEFAULTS_RECAP_MODEL", "kept-recap")
	const oldEnv = "OMNIPUS_AGENTS_DEFAULTS_IMAGE_MODEL"
	load := func(t *testing.T, fields string) *config.Config {
		t.Helper()
		path := filepath.Join(t.TempDir(), "config.json")
		body := fmt.Sprintf(`{"version":1,"providers":[{"provider":"openrouter","model":"kept-recap","api_key_ref":"TEST_IMAGE_2310_PROVIDER"}],"agents":{"defaults":{"recap_model":"kept-recap"%s}}}`, fields)
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		cfg, err := config.LoadConfig(path)
		require.NoError(t, err, "S-31: real config loader must accept this legacy file")
		return cfg
	}
	want := []gen.ProviderDependent{{Id: "agents.defaults.recap_model", Name: "Recap model", Role: gen.ProviderDependentRoleRecap}}
	t.Setenv(oldEnv, "")
	require.Equal(t, want, computeProviderDependents(load(t, ""), "openrouter"), "control: ordinary dependency reaches the same provider reader")
	for _, tc := range []struct{ name, fields string }{
		{"text", `,"image_model":"old-model","image_model_fallbacks":"old-two"`},
		{"list", `,"image_model":["old-model"],"image_model_fallbacks":["old-two"]`},
		{"original file shape", `,"image_model":"old-model","image_model_fallbacks":["old-two"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(oldEnv, "old-env-model")
			got := computeProviderDependents(load(t, tc.fields), "openrouter")
			assert.Equal(t, want, got, "FR-06: the old file keys and environment override are not active provider dependencies")
		})
	}
}

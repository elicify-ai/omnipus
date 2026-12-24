package systools_test

// Failing-first tests for epic #1459: model_chain reader units and the nil
// config rule. Spec: docs/internal/specs/agent-definition-read-1459-spec.md
// section 9 tests 6-10 and 39; FR-003, FR-016; BDD-07, BDD-08, BDD-09, BDD-06,
// BDD-21; section 4 edge rows; contract-settled: provider_configured:false
// kept, model_offered/accepts_images stay unknown (null), no panic.
// Oracle values come from the spec's phrases, never from the output.
//
// Guard label: spec test 8 (TestModelChain_ProviderPinNoModel)
// was already green before the failing-first work and pins shipped reader
// behaviour — it is a labelled regression guard here, never counted toward
// the failing-first proof. (Spec test 5,
// TestGetAgent_ExactId, lives in the pre-existing t8_agent_parity_test.go and
// is keep-unchanged regression per the spec's own row; no file in this
// epic's tests carries it.)
import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func chainFixture(t *testing.T, a config.AgentConfig, rows ...*config.ModelConfig) (*systools.Deps, *config.Config) {
	t.Helper()
	d, cfg := newTestDeps(t)
	cfg.Providers = append(cfg.Providers, rows...)
	s := agentstore.New(d.Home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)
	return d, cfg
}

func chainRow(provider, model string, models ...string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Models: models}
}

func readChain(t *testing.T, d *systools.Deps, id string, fields ...string) []map[string]any {
	t.Helper()
	if len(fields) == 0 {
		fields = []string{"model_chain"}
	}
	anyFields := make([]any, len(fields))
	for i, f := range fields {
		anyFields[i] = f
	}
	got := t8Read(t, d, map[string]any{"id": id, "fields": anyFields})
	raw, ok := got["model_chain"].([]any)
	require.True(t, ok, "model_chain must be an array, output keys: %v", t8ReadKeys(got))
	rows := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		m, isMap := item.(map[string]any)
		require.True(t, isMap, "chain row is an object")
		rows = append(rows, m)
	}
	return rows
}

func TestModelChain_NoFallbacks(t *testing.T) {
	// Spec test 6 (BDD-07): no fallbacks -> exactly one row, fallback_models [].
	a := config.AgentConfig{ID: "solo1", Name: "Solo", Type: config.AgentTypeCustom,
		Model: &config.AgentModelConfig{Primary: "m1", Provider: "anthropic"}}
	d, _ := chainFixture(t, a, chainRow("anthropic", "m1"))
	rows := readChain(t, d, "solo1", "model_chain", "fallback_models")
	require.Len(t, rows, 1, "one row when there are no fallbacks")
	assert.Equal(t, "anthropic", rows[0]["provider"])
	assert.Equal(t, "m1", rows[0]["model"])
	assert.Equal(t, true, rows[0]["provider_configured"])
	assert.Equal(t, true, rows[0]["model_offered"])
	assert.Equal(t, "primary", rows[0]["position"])
	fbs, ok := t8Read(t, d, map[string]any{"id": "solo1", "fields": []any{"fallback_models"}})["fallback_models"].([]any)
	require.True(t, ok)
	assert.Empty(t, fbs, "fallback_models is [] when none")
}

func TestModelChain_ProviderPinNoModel(t *testing.T) {
	// Spec test 7 (BDD-08): provider pin set, model empty, no default model ->
	// the primary row warns "no model set" and nothing is guessed or routed.
	a := config.AgentConfig{ID: "pin1", Name: "Pin No Model", Type: config.AgentTypeCustom,
		Model: &config.AgentModelConfig{Provider: "openai"}}
	d, _ := chainFixture(t, a, chainRow("openai", "m2"))
	rows := readChain(t, d, "pin1")
	require.Len(t, rows, 1, "nothing is routed when the primary has no model")
	assert.Equal(t, "", rows[0]["model"])
	w, _ := rows[0]["warning"].(string)
	assert.Contains(t, w, "no model set")
}

func TestModelChain_UnknownModelConfiguredProvider(t *testing.T) {
	// Spec test 8 (BDD-09): a configured provider that does not offer the
	// model -> model_offered:false and a warning; no network call.
	a := config.AgentConfig{ID: "unk1", Name: "Unknown Model", Type: config.AgentTypeCustom,
		Model: &config.AgentModelConfig{Primary: "no-such-model", Provider: "openai"}}
	d, _ := chainFixture(t, a, chainRow("openai", "m2"))
	rows := readChain(t, d, "unk1")
	require.Len(t, rows, 1)
	assert.Equal(t, false, rows[0]["model_offered"])
	assert.Equal(t, true, rows[0]["provider_configured"])
	w, _ := rows[0]["warning"].(string)
	assert.Contains(t, w, "no-such-model", "the warning carries the model string as stored")
}

func TestModelChain_FallbackProviderNotConfigured(t *testing.T) {
	// Spec test 9 (BDD-06): a fallback whose provider is not configured stays
	// in the chain as a labelled diagnostic row — present, never hidden.
	a := config.AgentConfig{ID: "acme1", Name: "Acme Fallback", Type: config.AgentTypeCustom,
		Model:          &config.AgentModelConfig{Primary: "m1", Provider: "anthropic"},
		FallbackModels: config.FallbackModelSlice{{Provider: "acme", Model: "m2"}}}
	d, _ := chainFixture(t, a, chainRow("anthropic", "m1"))
	rows := readChain(t, d, "acme1")
	require.Len(t, rows, 2, "the diagnostic fallback row is present")
	last := rows[1]
	assert.Equal(t, "acme", last["provider"])
	assert.Equal(t, "m2", last["model"])
	assert.Equal(t, false, last["provider_configured"])
	w, _ := last["warning"].(string)
	assert.Contains(t, w, "no configured provider")
}

func TestModelChain_CfgNil_ReaderOnly(t *testing.T) {
	// Spec test 10 (BDD-21, FR-016, O-10 A): with a nil config the reader
	// reports provider_configured:false and leaves model_offered and
	// accepts_images unknown (null); no panic. Outside the parity domain.
	a := config.AgentConfig{ID: "nilcfg1", Name: "Nil Cfg", Type: config.AgentTypeCustom,
		Model:          &config.AgentModelConfig{Primary: "m1", Provider: "anthropic"},
		FallbackModels: config.FallbackModelSlice{{Provider: "openai", Model: "m2"}}}
	home := t.TempDir()
	s := agentstore.New(home)
	_, err := s.CreateState(a.ID, &a, "")
	require.NoError(t, err)

	t.Run("GetCfg missing", func(t *testing.T) {
		d := &systools.Deps{Home: home}
		rows := readChain(t, d, a.ID)
		require.Len(t, rows, 2)
		for i, row := range rows {
			assert.Equal(t, false, row["provider_configured"], "row %d: provider not configured", i)
			// The nullable cells are contract-REQUIRED keys: the key must be
			// present and then exactly null — a bare Nil also accepts the
			// key's omission as the JSON null.
			require.Contains(t, row, "model_offered", "row %d: model_offered key present (contract: required)", i)
			assert.Nil(t, row["model_offered"], "row %d: offered stays unknown", i)
			require.Contains(t, row, "accepts_images", "row %d: accepts_images key present (contract: required)", i)
			assert.Nil(t, row["accepts_images"], "row %d: images stays unknown", i)
		}
	})
	t.Run("GetCfg returns nil", func(t *testing.T) {
		d := &systools.Deps{Home: home, GetCfg: func() *config.Config { return nil }}
		rows := readChain(t, d, a.ID)
		require.Len(t, rows, 2)
		for _, row := range rows {
			assert.Equal(t, false, row["provider_configured"])
			require.Contains(t, row, "model_offered", "model_offered key present (contract: required)")
			assert.Nil(t, row["model_offered"])
			require.Contains(t, row, "accepts_images", "accepts_images key present (contract: required)")
			assert.Nil(t, row["accepts_images"])
		}
	})
	t.Run("non-nil empty config", func(t *testing.T) {
		d := &systools.Deps{Home: home, GetCfg: func() *config.Config { return &config.Config{} }}
		rows := readChain(t, d, a.ID)
		require.Len(t, rows, 2)
		for _, row := range rows {
			assert.Equal(t, false, row["provider_configured"])
			require.Contains(t, row, "model_offered", "model_offered key present (contract: required)")
			assert.Nil(t, row["model_offered"])
			require.Contains(t, row, "accepts_images", "accepts_images key present (contract: required)")
			assert.Nil(t, row["accepts_images"])
		}
	})
}

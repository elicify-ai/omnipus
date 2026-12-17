//go:build chainreadback1459

// RED tests for epic #1459 lane C: update_agent's chain read-back failure
// paths. Spec: docs/internal/specs/agent-definition-read-1459-spec.md
// section 9 tests 15, 43, 44; FR-008; BDD-12, BDD-22; dataset D-3 rows 8-10.
//
// CA ruling 17:55Z 17 Dec (decisions record in the coordination repo): these
// three tests (15, 43, 44) are held behind the build tag chainreadback1459 and
// are listed OPEN "not yet seen red". GREEN order: (1) the backend owner adds
// ONLY the variable readAgentChainBack, wired to the REAL chain read (the
// signature below is a guess to be matched to the real read, not a stub);
// (2) remove the build tag; (3) run tests 15, 43 and 44: each must fail for the
// right reason, with a log kept in the evidence; (4) only then write the
// partial-outcome logic. A test that goes green when the tag comes off is a
// finding. Owner of the variable: the GREEN-lane backend developer, never the
// author of these tests.
//
// OPEN-HOLD (documented, expected): these tests are written against ONE
// package variable the backend owner adds in the update flow —
//
//	var readAgentChainBack = func(st *agentstore.Store, id string) (*agentstore.State, error) { return st.ReadState(id) }
//
// read in the same position as addStoredEffort's saved-state read (after the
// durable write, before the reply is built), mirroring the existing
// readAgentMetadataBack var and its FailAgentMetadataReadBackForTest seam
// (export_test.go). Until that variable exists this file does not compile
// under its tag; `heavy go vet -tags goolm,stdjson,chainreadback1459
// ./pkg/sysagent/tools/` is EXPECTED to fail on the undefined
// readAgentChainBack symbol and on nothing else. That vet run is the OPEN-HOLD
// evidence; the tests themselves cannot run yet.
//
// The D-3 fixture facts are the same as update_chain_1459_red_test.go's
// (D-3a catalogue membership installed in-process); the helpers here are this
// file's own copies so the tagged file is self-contained — it lives in
// package systools because it must set the unexported hook variable, while
// the untagged round-1 files are package systools_test.
//
// Round 2 notes (checker R7, hold unchanged): st_revision fails loudly
// instead of returning ""; the injection seams return controls —
// FailAgentChainReadBackForTest a hook-hit counter (exactly one attempt, and
// the injected error text must be the reported reason) and
// ChainReadBackInterleaved an accessor to the SAVED state captured inside the
// read-back window, so the envelope revision is asserted against the exact
// captured r2 while the store's final revision proves the competing write
// landed after the save; the provider-config row publishes its competing
// change through the real stored-view path (locked updater for the durable
// file AND MutateConfig for the live view, both asserted before the update).
package systools

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	d3rbM1 = "claude-fable-5"
	d3rbM2 = "gpt-3.5-turbo"
	d3rbM3 = "or3-unknown"
)

func d3rbRow(provider, model string, models ...string) *config.ModelConfig {
	return &config.ModelConfig{Provider: provider, Model: model, Models: models}
}

// d3rbInstallCatalog installs the D-3a catalogue (same membership as the
// untagged file's d3InstallCatalog), restored by t.Cleanup.
func d3rbInstallCatalog(t *testing.T) {
	t.Helper()
	model := func(id string, image bool, levels ...string) map[string]any {
		mods := []string{"text"}
		if image {
			mods = append(mods, "image")
		}
		m := map[string]any{"id": id, "name": id, "context_window": 200000, "max_output_tokens": 8192,
			"input_modalities": mods, "tool_call": true, "status": "active"}
		// Same fixture family as update_chain_1459_red_test.go: anthropic's
		// m1 publishes effort levels so a D-3 row-5-style update is accepted
		// (catalogue effort source, effort-levels FR-049).
		if len(levels) > 0 {
			m["reasoning"] = map[string]any{"levels": levels, "switch": false}
		}
		return m
	}
	raw, err := json.Marshal(map[string]any{
		"schema_version": "2.0.0", "version": "v2026.12.17.5", "updated_at": "2026-12-17T00:00:00Z", "source": "test-d3rb",
		"default_resize_limits": map[string]any{"long_edge_px": 2048, "max_bytes": 10485760},
		"providers": []any{
			map[string]any{"id": "anthropic", "name": "Anthropic", "company": "Anthropic", "api": "https://d3rb.invalid/anthropic",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d3rb.invalid/anthropic"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{model(d3rbM1, true, "low", "high")}},
			map[string]any{"id": "openai", "name": "OpenAI", "company": "OpenAI", "api": "https://d3rb.invalid/openai",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d3rb.invalid/openai"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{model(d3rbM1, false), model(d3rbM2, false)}},
			map[string]any{"id": "openrouter", "name": "OpenRouter", "company": "OpenRouter", "api": "https://d3rb.invalid/openrouter",
				"protocol": "openai-compatible", "protocols": []any{map[string]any{"protocol": "openai-compatible", "api": "https://d3rb.invalid/openrouter"}},
				"tier": "popular", "auth_methods": []string{"api_key"}, "aliases": []string{}, "models": []any{}},
		},
	})
	require.NoError(t, err)
	cat, err := catalog.NewCatalog(raw)
	require.NoError(t, err)
	old := providers.ProviderCatalog()
	providers.SetCatalog(cat)
	t.Cleanup(func() { providers.SetCatalog(old) })
}

// d3rbFixture is the D-3 before-state with the same Deps wiring newTestDeps
// uses (in-place MutateConfig plus the locked config updater), so the
// interleaved provider-config change is visible to the read-back.
func d3rbFixture(t *testing.T) (*Deps, *agentstore.Store, string) {
	t.Helper()
	d3rbInstallCatalog(t)
	cfg := config.DefaultConfig()
	cfg.Providers = append(cfg.Providers,
		d3rbRow("anthropic", "", d3rbM1),
		d3rbRow("openai", d3rbM2, d3rbM1),
		d3rbRow("openrouter", d3rbM3),
	)
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Provider: "openai", Model: d3rbM2}
	home := t.TempDir()
	configPath := filepath.Join(home, "config.json")
	getCfg := func() *config.Config { return cfg }
	deps := &Deps{
		Home:               home,
		ConfigPath:         configPath,
		GetCfg:             getCfg,
		MutateConfig:       func(fn func(*config.Config) error) error { return fn(cfg) },
		UpdateConfigLocked: cfgfile.UpdateLocked(configPath, getCfg),
	}
	jim := config.AgentConfig{ID: "d3worker", Name: "Jim", Type: config.AgentTypeCustom,
		Model:          &config.AgentModelConfig{Primary: d3rbM1, Provider: "anthropic"},
		FallbackModels: config.FallbackModelSlice{{Provider: "openai", Model: d3rbM2}}}
	s := agentstore.New(home)
	_, err := s.CreateState("d3worker", &jim, "Jim soul")
	require.NoError(t, err)
	return deps, s, st_revision(t, s)
}

// d3rbStoredHasProvider asserts the stored config file on disk carries a
// provider row with the given id — the durable side of the competing-change
// publication control (the live in-memory view is asserted separately).
func d3rbStoredHasProvider(t *testing.T, d *Deps, id string) {
	t.Helper()
	raw, err := os.ReadFile(d.ConfigPath)
	require.NoError(t, err, "the stored config file exists")
	var stored map[string]any
	require.NoError(t, json.Unmarshal(raw, &stored), "the stored config file decodes")
	rows, ok := stored["providers"].([]any)
	require.True(t, ok, "the stored config carries providers")
	for _, row := range rows {
		m, _ := row.(map[string]any)
		if mID, _ := m["provider"].(string); mID == id {
			return
		}
	}
	t.Fatalf("the stored config file does not carry the competing provider row %q — the competing change never reached the stored view", id)
}

// st_revision reads the fixture's starting revision (r1), failing loudly: a
// silent "" return (the round-1 shape) would let a later assert compare
// against an empty revision and pass or fail for the wrong reason.
func st_revision(t *testing.T, s *agentstore.Store) string {
	t.Helper()
	st, err := s.ReadState("d3worker")
	require.NoError(t, err, "fixture: the starting state must be readable")
	require.NotEmpty(t, st.Revision, "fixture: the starting revision is set")
	return st.Revision
}

// FailAgentChainReadBackForTest points readAgentChainBack at a stub that
// returns err — the same seam shape as FailAgentMetadataReadBackForTest —
// and restores the real reader via t.Cleanup. The returned counter is the
// hook-hit control: the tests assert it was hit exactly once, so a result
// produced by some other failure cannot pass for the injected one.
func FailAgentChainReadBackForTest(t *testing.T, err error) func() int {
	t.Helper()
	old := readAgentChainBack
	hits := 0
	readAgentChainBack = func(_ *agentstore.Store, _ string) (*agentstore.State, error) {
		hits++
		return nil, err
	}
	t.Cleanup(func() { readAgentChainBack = old })
	return func() int { return hits }
}

// ChainReadBackInterleaved points readAgentChainBack at a stub that calls the
// real reader FIRST and then makes the competing change (spec BDD-22: an
// agent or provider-config change between update_agent's save and its chain
// read-back), restoring the real reader via t.Cleanup. The state the real
// reader returned is kept: the returned accessor hands the test the SAVED
// post-write state (revision r2 and the new fallbacks), captured inside the
// read-back window BEFORE the competing write bumps the revision — the
// deterministic capture the exact envelope asserts compare against. A nil
// capture after the run means the hook never ran.
func ChainReadBackInterleaved(t *testing.T, compete func()) func() *agentstore.State {
	t.Helper()
	old := readAgentChainBack
	var saved *agentstore.State
	readAgentChainBack = func(st *agentstore.Store, id string) (*agentstore.State, error) {
		got, err := old(st, id)
		if err == nil {
			saved = got
		}
		compete()
		return got, err
	}
	t.Cleanup(func() { readAgentChainBack = old })
	return func() *agentstore.State { return saved }
}

func d3rbUpdate(t *testing.T, d *Deps, revision string) *tools.ToolResult {
	t.Helper()
	return NewAgentUpdateTool(d).Execute(tools.WithAgentID(context.Background(), "omnipus"),
		map[string]any{"id": "d3worker", "revision": revision, "fallback_models": []any{
			map[string]any{"provider": "openai", "model": d3rbM2},
			map[string]any{"provider": "openrouter", "model": d3rbM3},
		}})
}

func d3rbMap(t *testing.T, r *tools.ToolResult) map[string]any {
	t.Helper()
	var out map[string]any
	require.NoError(t, json.Unmarshal([]byte(r.ForLLM), &out), "%s", r.ForLLM)
	return out
}

// TestUpdateAgent_ReadBackFailure_Partial is spec test 15 (BDD-12, FR-008):
// when the chain read-back fails after a saved write, the final public result
// is the explicit partial envelope — saved id and revision, persistence
// status, activation status, changed fields, an explicit partial outcome and
// the missing verification — and is NEVER "failed: nothing saved".
func TestUpdateAgent_ReadBackFailure_Partial(t *testing.T) {
	d, s, r1 := d3rbFixture(t)
	hits := FailAgentChainReadBackForTest(t, errors.New("chain read-back unavailable"))
	res := d3rbUpdate(t, d, r1)
	require.True(t, res.IsError, "a failed read-back after the save is an error result")
	m := d3rbMap(t, res)
	assert.Equal(t, 1, hits(), "hook-hit control: exactly one chain read-back attempt, so this failure is the injected one")
	assert.Contains(t, res.ForLLM, "chain read-back unavailable",
		"fixture-read-failure control: the result's reason is the injected read failure, not some other error")
	assert.Equal(t, "d3worker", m["id"], "the envelope carries the saved id")
	rev, _ := m["revision"].(string)
	require.NotEmpty(t, rev, "the envelope carries the saved revision")
	// The exact saved revision: the save itself completed, so the store's
	// current revision IS the saved r2 the envelope must report.
	final, err := s.ReadState("d3worker")
	require.NoError(t, err, "fixture read-back: the saved state is readable after the failed read-back")
	assert.Equal(t, final.Revision, rev, "the envelope revision is exactly the saved r2 (the store's current revision)")
	require.NotEqual(t, r1, rev, "the revision is the saved r2, not the request's r1")
	assert.Len(t, final.Agent.FallbackModels, 2, "the model change itself is durable: the new fallback pair is stored")
	assert.Equal(t, string(agentstore.PersistenceComplete), m["persistence_status"],
		"the envelope carries the exact persistence status of the completed save")
	assert.NotEmpty(t, m["activation_status"], "the envelope carries the actual activation status")
	changed, ok := m["changed_fields"].([]any)
	require.True(t, ok, "changed_fields is a list")
	assert.Equal(t, []any{"fallback_models"}, changed, "changed_fields names exactly the changed field")
	assert.NotEqual(t, tools.OutcomeFailedNothingSaved, m["outcome"],
		"FR-030: a failure after a side effect is never 'failed: nothing saved'")
	assert.NotEmpty(t, m["missing_parts"], "the envelope names what was not verified (BDD-12)")
}

// TestUpdateAgent_ReadBackError_PartialEnvelope is spec test 43 (BDD-12): the
// exact FR-030 envelope keys on the final public error result, through
// ChangeErrorResult (outcome, reason, check_scope, not_tested, missing_parts
// beside the structured change fields).
func TestUpdateAgent_ReadBackError_PartialEnvelope(t *testing.T) {
	d, s, r1 := d3rbFixture(t)
	hits := FailAgentChainReadBackForTest(t, errors.New("chain read-back unavailable"))
	res := d3rbUpdate(t, d, r1)
	require.True(t, res.IsError)
	m := d3rbMap(t, res)
	for _, key := range []string{"id", "revision", "persistence_status", "activation_status",
		"changed_fields", "outcome", "reason", "check_scope", "not_tested", "missing_parts"} {
		require.Contains(t, m, key, "the FR-030 partial envelope carries %s", key)
	}
	assert.Equal(t, 1, hits(), "hook-hit control: exactly one chain read-back attempt, so this failure is the injected one")
	assert.Equal(t, tools.OutcomePartlySaved, m["outcome"],
		"the explicit partial outcome for a saved change whose verification failed")
	assert.Contains(t, m["reason"], "chain read-back unavailable",
		"fixture-read-failure control: the reason is the injected read failure, not some other error")
	missing, ok := m["missing_parts"].([]any)
	require.True(t, ok, "missing_parts is a list")
	require.NotEmpty(t, missing, "missing_parts names the unverified chain (never null)")
	nt, ok := m["not_tested"].([]any)
	require.True(t, ok, "not_tested is a list (never null)")
	assert.NotEmpty(t, nt, "not_tested names what the check did not prove")
	rev, _ := m["revision"].(string)
	// The exact saved revision: the store's current revision is the saved r2.
	final, err := s.ReadState("d3worker")
	require.NoError(t, err, "fixture read-back: the saved state is readable after the failed read-back")
	assert.Equal(t, final.Revision, rev, "the envelope revision is exactly the saved r2 (the store's current revision)")
	require.NotEqual(t, r1, rev, "the envelope revision is the saved r2")
}

// TestUpdateAgent_InterleavedChange_VerificationIncomplete is spec test 44
// (BDD-22, FR-006; D-3 rows 9-10): an agent-record change or a provider-config
// change between update_agent's save and its chain read-back is answered with
// "verification incomplete" and the saved revision, deterministically (the
// hook, no sleeps).
func TestUpdateAgent_InterleavedChange_VerificationIncomplete(t *testing.T) {
	t.Run("agent changed between save and read-back", func(t *testing.T) {
		// D-3 row 9: a competing agent-record write lands inside the
		// read-back window, through the store's own write API. The capture
		// accessor hands back the SAVED state read inside that window (r2 and
		// the new fallbacks), so the envelope's revision is asserted against
		// the exact captured r2 — not merely "not r1" — while the store's
		// final revision (r3, carrying the competing description) proves the
		// competing write really landed after the save and before the
		// read-back.
		d, s, r1 := d3rbFixture(t)
		var competeErr error
		capture := ChainReadBackInterleaved(t, func() {
			_, competeErr = s.Update("d3worker", func(a *config.AgentConfig) error {
				a.Description = "competing change between save and read-back"
				return nil
			})
		})
		res := d3rbUpdate(t, d, r1)
		require.NoError(t, competeErr, "the interleaved agent change must apply cleanly")
		saved := capture()
		require.NotNil(t, saved, "hook-hit control: the chain read-back ran and the saved state was captured")
		require.True(t, res.IsError, "BDD-22: the interleaved read-back is answered as an error result")
		assert.Contains(t, res.ForLLM, "verification incomplete",
			"BDD-22: the answer says verification incomplete")
		m := d3rbMap(t, res)
		assert.Equal(t, "d3worker", m["id"], "the envelope carries the saved id")
		rev, _ := m["revision"].(string)
		require.NotEmpty(t, rev, "the saved revision is reported")
		assert.Equal(t, saved.Revision, rev, "the envelope revision is exactly the captured saved r2")
		require.NotEqual(t, r1, rev, "the revision is the saved r2, not the request's r1")
		assert.Len(t, saved.Agent.FallbackModels, 2, "the update's own write is durable in the captured state")
		final, err := s.ReadState("d3worker")
		require.NoError(t, err, "fixture read-back: the final state is readable")
		assert.NotEqual(t, saved.Revision, final.Revision,
			"the competing write really landed after the save: the store's revision moved past the captured r2")
		assert.Equal(t, "competing change between save and read-back", final.Agent.Description,
			"the store's final state carries the competing change")
	})

	t.Run("provider config changed between save and read-back", func(t *testing.T) {
		// D-3 row 10: the competing change is a provider-config write
		// published through the real stored-view path — the locked updater
		// makes it durable in config.json AND MutateConfig publishes it into
		// the live in-memory view the read-back actually reads. Both sides
		// are asserted before the update runs, so the read-back provably sees
		// a different config. (UpdateLocked alone only writes the file: a
		// live view left stale would make this row pass without any reader
		// ever seeing the change.)
		d, _, r1 := d3rbFixture(t)
		var competeErr error
		capture := ChainReadBackInterleaved(t, func() {
			_, competeErr = d.UpdateConfigLocked(func(m map[string]any) error {
				rows, _ := m["providers"].([]any)
				m["providers"] = append(rows, map[string]any{
					"provider": "acme-d3rb", "model": d3rbM2, "custom": true,
					"protocol": "openai-compatible", "api_base": "https://d3rb-interleave.invalid"})
				return nil
			})
			if competeErr == nil {
				competeErr = d.MutateConfig(func(cfg *config.Config) error {
					cfg.Providers = append(cfg.Providers, &config.ModelConfig{Provider: "acme-d3rb",
						Custom: true, Protocol: "openai-compatible", APIBase: "https://d3rb-interleave.invalid", Model: d3rbM2})
					return nil
				})
			}
		})
		res := d3rbUpdate(t, d, r1)
		require.NoError(t, competeErr, "the interleaved config change must apply cleanly")
		d3rbStoredHasProvider(t, d, "acme-d3rb")
		liveHas := false
		for _, row := range d.GetCfg().Providers {
			if row.Provider == "acme-d3rb" {
				liveHas = true
			}
		}
		require.True(t, liveHas, "publication control: the live config view the read-back reads carries the competing provider row")
		saved := capture()
		require.NotNil(t, saved, "hook-hit control: the chain read-back ran and the saved state was captured")
		require.True(t, res.IsError, "BDD-22: the interleaved read-back is answered as an error result")
		assert.Contains(t, res.ForLLM, "verification incomplete",
			"BDD-22: the answer says verification incomplete")
		m := d3rbMap(t, res)
		rev, _ := m["revision"].(string)
		require.NotEmpty(t, rev, "the saved revision is reported")
		assert.Equal(t, saved.Revision, rev, "the envelope revision is exactly the captured saved r2")
		require.NotEqual(t, r1, rev, "the revision is the saved r2")
	})
}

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
// Round 3 notes (checker R7, hold unchanged): the interleave wrapper was
// rewritten for the REQUIRED window — the round-2 wrapper read the state
// first and published the competing change second, so the read-back returned
// the old captured r2 and a correct revision check could have seen no
// mismatch. Now the hook captures the saved r2 first (the independent
// capture, inside the window), publishes the competing change second (still
// inside the window), and performs the real read-back last, so the read-back
// provably sees the competing version; the tests assert the hook hit, the
// read-back's post-compete state, and the envelope revision against the
// exact captured r2, plus the exact statuses and durable changed values.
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

// ChainReadBackInterleaved points readAgentChainBack at a stub that publishes
// the competing change INSIDE the hook window — between the update's durable
// save and the read-back the hook performs (spec BDD-22; D-3 rows 9-10) —
// restoring the real reader via t.Cleanup. The order inside the hook is the
// required window, and the tests assert each step through the returned
// accessors:
//
//  1. the SAVED post-write state is captured (the independent capture of the
//     exact saved r2: the hook only runs after the durable write, so this
//     read is inside the window, before the read-back);
//  2. compete() publishes the competing change — still inside the window;
//  3. the REAL read-back runs LAST and sees the competing version: its
//     result is what the hook returns, so a correct implementation's
//     saved-versus-read-back comparison sees the mismatch, never "no
//     mismatch".
//
// saved() hands back the captured saved state, readBack() the state the
// read-back saw, hits() the hook-hit count (a nil saved after the run means
// the hook never ran). Round 3 (checker R7): the round-2 wrapper read first
// and competed second, so the read-back returned the OLD captured state and a
// correct revision check could see no mismatch — the wrong window.
func ChainReadBackInterleaved(t *testing.T, compete func()) (saved, readBack func() *agentstore.State, hits func() int) {
	t.Helper()
	old := readAgentChainBack
	var savedState, readBackState *agentstore.State
	hitsN := 0
	readAgentChainBack = func(st *agentstore.Store, id string) (*agentstore.State, error) {
		hitsN++
		captured, err := old(st, id)
		if err == nil {
			savedState = captured
		}
		compete()
		got, err2 := old(st, id)
		readBackState = got
		return got, err2
	}
	t.Cleanup(func() { readAgentChainBack = old })
	return func() *agentstore.State { return savedState },
		func() *agentstore.State { return readBackState },
		func() int { return hitsN }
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
	// Exact fallback pairs (checker R7: never a bare Len — the submitted
	// pair, from d3rbUpdate's arguments, is the oracle).
	assert.Equal(t, config.FallbackModelSlice{
		{Provider: "openai", Model: d3rbM2},
		{Provider: "openrouter", Model: d3rbM3},
	}, final.Agent.FallbackModels, "the model change itself is durable: exactly the submitted fallback pair is stored")
	// Persistence literal (checker N4 round 5, from the contract not the
	// constant): "complete" — ConfigurationPersistenceStatus.yaml enum
	// [complete, partial, none]; the fixture's save completes every component
	// (FR-007 / ADR-090 spec line 206, persistence_status
	// complete|partial|none).
	assert.Equal(t, "complete", m["persistence_status"],
		"the envelope carries the exact persistence status of the completed save")
	// Activation literal (checker N4 round 5): "not_attempted" —
	// ConfigurationActivationStatus.yaml enum [active, failed, not_attempted];
	// the fixture wires neither live-reload func, so nothing was attempted
	// (ADR-090 spec line 206, activation_status active|failed|not_attempted)
	// — never just "nonempty".
	assert.Equal(t, "not_attempted", m["activation_status"],
		"the envelope carries the exact activation status")
	changed, ok := m["changed_fields"].([]any)
	require.True(t, ok, "changed_fields is a list")
	assert.Equal(t, []any{"fallback_models"}, changed, "changed_fields names exactly the changed field")
	// SPEC GAP-2: outcome word for complete save + activation not attempted is not specified; CA ruling 18 Dec; to be added to the spec after landing.
	// The CA-ordered removal drops the word comparison (docs/tools.md's
	// outcome table defines "partly saved" as some parts saved and others
	// not, which a completed save cannot be). What stays required: the
	// outcome key present and a non-empty string — never a guessed word.
	outcomeWord, hasOutcome := m["outcome"].(string)
	require.True(t, hasOutcome, "the FR-030 envelope's outcome key is present and a string")
	assert.NotEmpty(t, outcomeWord, "the outcome word is non-empty; which word applies here is the SPEC GAP-2 above")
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
	// SPEC GAP-2: outcome word for complete save + activation not attempted is not specified; CA ruling 18 Dec; to be added to the spec after landing.
	// The CA-ordered removal drops the word comparison (a completed save
	// cannot be the table's "partly saved"); the outcome key stays required
	// present and a non-empty string, never a guessed word.
	outcomeWord, hasOutcome := m["outcome"].(string)
	require.True(t, hasOutcome, "the FR-030 envelope's outcome key is present and a string")
	assert.NotEmpty(t, outcomeWord, "the outcome word is non-empty; which word applies here is the SPEC GAP-2 above")
	// Every structured envelope key's exact value (checker R7: test 43 pins
	// id, persistence, activation and changed fields, not only their
	// presence). Persistence and activation literals are the contract's enum
	// words (ConfigurationPersistenceStatus.yaml [complete, partial, none];
	// ConfigurationActivationStatus.yaml [active, failed, not_attempted]):
	// the save completes, and the fixture wires no live-reload func, so
	// nothing was attempted.
	assert.Equal(t, "d3worker", m["id"], "the envelope carries the saved id's exact value")
	assert.Equal(t, "complete", m["persistence_status"],
		"the envelope carries the exact persistence status of the completed save")
	assert.Equal(t, "not_attempted", m["activation_status"],
		"the envelope carries the exact activation status")
	assert.Equal(t, []any{"fallback_models"}, m["changed_fields"],
		"changed_fields names exactly the changed field")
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
		// D-3 row 9: the competing agent-record write lands INSIDE the hook
		// window — after the update's save, before the read-back the hook
		// performs — so the read-back provably sees the competing version
		// (its revision moved past r2 and it carries the competing
		// description), while the captured saved state pins the exact r2 the
		// envelope must report (checker R7: the round-2 wrapper read before
		// it competed, stimulating the wrong window).
		d, s, r1 := d3rbFixture(t)
		var competeErr error
		saved, readBack, hits := ChainReadBackInterleaved(t, func() {
			_, competeErr = s.Update("d3worker", func(a *config.AgentConfig) error {
				a.Description = "competing change between save and read-back"
				return nil
			})
		})
		res := d3rbUpdate(t, d, r1)
		require.Equal(t, 1, hits(), "hook-hit control: exactly one read-back attempt")
		require.NoError(t, competeErr, "the interleaved agent change must apply cleanly")
		captured := saved()
		require.NotNil(t, captured, "the saved state was captured inside the window")
		require.NotEqual(t, r1, captured.Revision, "the captured saved state is the post-save r2, not the request's r1")
		require.True(t, res.IsError, "BDD-22: the interleaved read-back is answered as an error result")
		assert.Contains(t, res.ForLLM, "verification incomplete",
			"BDD-22: the answer says verification incomplete")
		m := d3rbMap(t, res)
		assert.Equal(t, "d3worker", m["id"], "the envelope carries the saved id")
		rev, _ := m["revision"].(string)
		require.NotEmpty(t, rev, "the saved revision is reported")
		assert.Equal(t, captured.Revision, rev, "the envelope revision is exactly the captured saved r2")
		// Exact fallback pairs on the captured saved state (checker R7:
		// never a bare Len — d3rbUpdate's submitted pair is the oracle).
		assert.Equal(t, config.FallbackModelSlice{
			{Provider: "openai", Model: d3rbM2},
			{Provider: "openrouter", Model: d3rbM3},
		}, captured.Agent.FallbackModels, "the update's own write is durable in the captured saved state: exactly the submitted pair")
		// The read-back saw the COMPETING version: the hook's read ran after
		// the competing write, so a correct saved-versus-read-back comparison
		// cannot see "no mismatch".
		saw := readBack()
		require.NotNil(t, saw, "the read-back ran inside the hook, after the competing write")
		assert.NotEqual(t, captured.Revision, saw.Revision,
			"the read-back saw the competing version: its revision moved past the saved r2")
		assert.Equal(t, "competing change between save and read-back", saw.Agent.Description,
			"the read-back's state carries the competing change")
		// Exact statuses and durable changed values (checker held-test row).
		// Persistence literal "complete": ConfigurationPersistenceStatus.yaml
		// enum [complete, partial, none] — the save completed.
		assert.Equal(t, "complete", m["persistence_status"],
			"the save completed, so the exact persistence status")
		// Activation literal "not_attempted" (checker N4 round 5):
		// ConfigurationActivationStatus.yaml enum [active, failed,
		// not_attempted]; no live-reload func is wired in the fixture, so
		// nothing was attempted — never just "nonempty".
		assert.Equal(t, "not_attempted", m["activation_status"],
			"the envelope carries the exact activation status (BDD-22)")
		changed, ok := m["changed_fields"].([]any)
		require.True(t, ok, "changed_fields is a list")
		assert.Equal(t, []any{"fallback_models"}, changed, "changed_fields names exactly the update's own change")
		// SPEC GAP-2: outcome word for complete save + activation not attempted is not specified; CA ruling 18 Dec; to be added to the spec after landing.
		// The CA-ordered removal drops the word comparison; the outcome key
		// stays required present and a non-empty string, never a guessed word.
		outcomeWord, hasOutcome := m["outcome"].(string)
		require.True(t, hasOutcome, "the FR-030 envelope's outcome key is present and a string")
		assert.NotEmpty(t, outcomeWord, "the outcome word is non-empty; which word applies here is the SPEC GAP-2 above")
		final, err := s.ReadState("d3worker")
		require.NoError(t, err, "fixture read-back: the final state is readable")
		assert.Equal(t, config.FallbackModelSlice{
			{Provider: "openai", Model: d3rbM2},
			{Provider: "openrouter", Model: d3rbM3},
		}, final.Agent.FallbackModels,
			"the update's fallbacks stay durable alongside the competing change: exactly the submitted pair")
		assert.Equal(t, "competing change between save and read-back", final.Agent.Description,
			"the store's final state carries the competing change")
		// The final-store revision observation (checker N1: this predicate was
		// in the round-2 baseline and dropped in round 3; restored here against
		// the captured saved state at the FINAL read, with the repaired
		// read-back window and both earlier observations kept): the competing
		// write really landed after the save — the store's revision moved past
		// the captured r2. The hook comparison above observes the read-back;
		// this one observes the store's final state, independently.
		assert.NotEqual(t, captured.Revision, final.Revision,
			"the competing write really landed after the save: the store's revision moved past the captured r2")
	})

	t.Run("provider config changed between save and read-back", func(t *testing.T) {
		// D-3 row 10: the competing provider-config write is published INSIDE
		// the hook window, through the real stored-view path — the locked
		// updater makes it durable in config.json AND MutateConfig publishes
		// it into the live in-memory view — and the hook's real read-back
		// runs only AFTER the publication (wrapper order), so the chain the
		// reply is built from reads the new config. The revision does NOT
		// move (the spec: the revision hashes only record and instruction
		// files, not provider config), which is exactly why the verification
		// must compare the CONFIG itself, not only revisions.
		d, _, r1 := d3rbFixture(t)
		var competeErr error
		saved, readBack, hits := ChainReadBackInterleaved(t, func() {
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
		require.Equal(t, 1, hits(), "hook-hit control: exactly one read-back attempt")
		require.NoError(t, competeErr, "the interleaved config change must apply cleanly")
		d3rbStoredHasProvider(t, d, "acme-d3rb")
		liveHas := false
		for _, row := range d.GetCfg().Providers {
			if row.Provider == "acme-d3rb" {
				liveHas = true
			}
		}
		require.True(t, liveHas, "publication control: the live config view the read-back reads carries the competing provider row")
		captured := saved()
		require.NotNil(t, captured, "the saved state was captured inside the window")
		saw := readBack()
		require.NotNil(t, saw, "the read-back ran inside the hook, after the config publication")
		assert.Equal(t, captured.Revision, saw.Revision,
			"the config change does not move the revision (record and instruction files only) — the mismatch the read-back must catch is in the config the reply is built from")
		require.True(t, res.IsError, "BDD-22: the interleaved read-back is answered as an error result")
		assert.Contains(t, res.ForLLM, "verification incomplete",
			"BDD-22: the answer says verification incomplete")
		m := d3rbMap(t, res)
		rev, _ := m["revision"].(string)
		require.NotEmpty(t, rev, "the saved revision is reported")
		assert.Equal(t, captured.Revision, rev, "the envelope revision is exactly the captured saved r2")
		require.NotEqual(t, r1, rev, "the envelope revision is the saved r2")
		// Persistence literal "complete" (checker N4 round 5):
		// ConfigurationPersistenceStatus.yaml enum [complete, partial, none]
		// — the save completed.
		assert.Equal(t, "complete", m["persistence_status"],
			"the save completed, so the exact persistence status")
		// Activation literal "not_attempted": ConfigurationActivationStatus.yaml
		// enum [active, failed, not_attempted]; no live-reload func is wired in
		// the fixture, so nothing was attempted — never just "nonempty".
		assert.Equal(t, "not_attempted", m["activation_status"],
			"the envelope carries the exact activation status (BDD-22)")
		changed, ok := m["changed_fields"].([]any)
		require.True(t, ok, "changed_fields is a list")
		assert.Equal(t, []any{"fallback_models"}, changed, "changed_fields names exactly the update's own change")
		// SPEC GAP-2: outcome word for complete save + activation not attempted is not specified; CA ruling 18 Dec; to be added to the spec after landing.
		// The CA-ordered removal drops the word comparison; the outcome key
		// stays required present and a non-empty string, never a guessed word.
		outcomeWord, hasOutcome := m["outcome"].(string)
		require.True(t, hasOutcome, "the FR-030 envelope's outcome key is present and a string")
		assert.NotEmpty(t, outcomeWord, "the outcome word is non-empty; which word applies here is the SPEC GAP-2 above")
	})
}

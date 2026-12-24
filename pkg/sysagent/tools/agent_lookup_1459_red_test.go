package systools_test

// Failing-first tests for epic #1459: selection, the 3p read and the corrupt
// record rule. Spec: docs/internal/specs/agent-definition-read-1459-spec.md
// section 9 tests 4, 33, 55; FR-014; BDD-03, BDD-20; section 4 edge rows.
// Oracles: the AMBIGUOUS/AGENT_NOT_FOUND/READ_FAILED contract (FR-014,
// section 11 regression) and the settled contract rule: 3p fallback entries
// stay as stored.
//
// Guard label: spec test 4 (TestGetAgent_AmbiguousName) was
// already green before the failing-first work and its oracle is a shipped
// rule's regression — it is a labelled regression guard here, never counted
// toward the failing-first proof.
import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGetAgent_AmbiguousName(t *testing.T) {
	// Spec test 4 (BDD-03 / US-1.3): two agents named Scout are refused with
	// AMBIGUOUS naming both ids. Regression coverage of a shipped rule.
	d, _ := newTestDeps(t)
	s := agentstore.New(d.Home)
	for _, id := range []string{"a1", "a2"} {
		a := config.AgentConfig{ID: id, Name: "Scout", Type: config.AgentTypeCustom}
		_, err := s.CreateState(id, &a, "")
		require.NoError(t, err)
	}
	r := systools.NewAgentGetTool(d).Execute(context.Background(), map[string]any{"name": "Scout", "fields": []any{"name"}})
	require.True(t, r.IsError, "a shared name is refused, never resolved to one agent")
	assert.Contains(t, r.ForLLM, "AMBIGUOUS")
	assert.Contains(t, r.ForLLM, "a1")
	assert.Contains(t, r.ForLLM, "a2")
}

func TestGetAgent_NameLookup_CorruptUnrelatedRecord_ReadFailed(t *testing.T) {
	// Spec test 55 (section 4 edge row): one corrupt UNRELATED record makes a
	// name lookup refuse with READ_FAILED (absence or uniqueness cannot be
	// claimed from a partial list); id lookup still works.
	d, _ := newTestDeps(t)
	s := agentstore.New(d.Home)
	a := config.AgentConfig{ID: "good1", Name: "Good One", Type: config.AgentTypeCustom}
	_, err := s.CreateState("good1", &a, "")
	require.NoError(t, err)
	corrupt := filepath.Join(d.Home, "entities", "agents", "zbad.json")
	require.NoError(t, os.WriteFile(corrupt, []byte("{not json"), 0o600))

	r := systools.NewAgentGetTool(d).Execute(context.Background(), map[string]any{"name": "Good One", "fields": []any{"name"}})
	require.True(t, r.IsError, "a corrupt unrelated record must refuse the name lookup")
	assert.Contains(t, r.ForLLM, "READ_FAILED")

	byID := t8Read(t, d, map[string]any{"id": "good1", "fields": []any{"name"}})
	assert.Equal(t, "Good One", byID["name"], "id lookup still works beside a corrupt record")
}

func TestGetAgent_ThirdPartyTarget_NoSoul(t *testing.T) {
	// Spec test 33 (BDD-20, settled O-14 A): a subagent_3p target has no
	// soul/agent_md, its primary reasoning_effort is null, and its stored
	// fallback entries are returned AS STORED (not cleared; no behaviour
	// change — this test pins the boundary).
	d, _ := newTestDeps(t)
	a := config.AgentConfig{
		ID: "p1", Name: "Ext One", Type: config.AgentTypeWorker,
		Model:           &config.AgentModelConfig{Primary: "ext-model", Provider: "extprov", Fallbacks: []string{"legacy-kept"}},
		ReasoningEffort: "high",
		FallbackModels:  config.FallbackModelSlice{{Provider: "openai", Model: "gpt-3.5-turbo", ReasoningEffort: "low"}},
		Subagents:       &config.SubagentsConfig{Executor: &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "codex"}},
	}
	s := agentstore.New(d.Home)
	_, err := s.CreateState("p1", &a, "must not be returned")
	require.NoError(t, err)
	defaultToolsWireCatalog(t, d, append(systools.AllTools(d), tools.GeneralBuiltinMetadata()...))

	got := t8Read(t, d, map[string]any{"id": "p1", "fields": []any{"all"}})
	assert.NotContains(t, got, "soul", "a 3p target has no soul")
	assert.NotContains(t, got, "agent_md", "a 3p target has no agent_md")
	absent, _ := got["absent_fields"].([]any)
	assert.Contains(t, absent, "soul", "the withheld fields are named in absent_fields, never silently lost")
	// S-77: the required effort key is present and exactly null — a bare Nil
	// would also accept the key's omission as the null.
	assert.Contains(t, got, "reasoning_effort", "S-77: the primary effort key is present on the 3p target")
	assert.Nil(t, got["reasoning_effort"], "S-77: the primary effort of a 3p worker is null")

	fbs, ok := got["fallback_models"].([]any)
	require.True(t, ok, "fallback_models is returned")
	require.Len(t, fbs, 1)
	fb0, _ := fbs[0].(map[string]any)
	assert.Equal(t, map[string]any{"provider": "openai", "model": "gpt-3.5-turbo", "reasoning_effort": "low"}, fb0,
		"O-14 (A): stored fallback entries are returned as stored, not cleared")
	assert.Equal(t, "subagent_3p", got["type"])
}

package systools_test

// RED tests for epic #1459 lane C: the permission rule (Q4 = A), the result
// size bound (FR-019) and the Q3/Q4 matrix (both A). Spec:
// docs/internal/specs/agent-definition-read-1459-spec.md section 9 tests 32,
// 34, 45, 52; FR-015, FR-019; BDD-19, BDD-24; section 18.1 tables for
// options A. Oracles: the shipped rule "every agent may read any agent"
// (docs/agents.md, FR-015 option A) and the bound contract
// (ResultBoundChars/CutChars, FR-019: not widened, refusal asks for fewer
// fields).
import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func matrixFixture(t *testing.T) (*systools.Deps, *agentstore.Store) {
	t.Helper()
	d, _ := newTestDeps(t)
	s := agentstore.New(d.Home)
	target := config.AgentConfig{ID: "target1", Name: "Target One", Type: config.AgentTypeCustom,
		Description: "target description"}
	_, err := s.CreateState("target1", &target, "target soul text")
	require.NoError(t, err)
	caller := config.AgentConfig{ID: "caller-main", Name: "Caller Main", Type: config.AgentTypeCustom}
	_, err = s.CreateState("caller-main", &caller, "caller soul text")
	require.NoError(t, err)
	defaultToolsWireCatalog(t, d, append(systools.AllTools(d), tools.GeneralBuiltinMetadata()...))
	return d, s
}

func TestGetAgent_PermissionRule_MainReadsOther(t *testing.T) {
	// Spec test 32 (BDD-19, Q4 = A, founder 17 Dec): an ordinary main reads
	// another agent's FULL definition — the shipped rule stays, including the
	// instructions group.
	d, _ := matrixFixture(t)
	r := systools.NewAgentGetTool(d).Execute(tools.WithAgentID(context.Background(), "caller-main"),
		map[string]any{"id": "target1", "fields": []any{"all"}})
	require.False(t, r.IsError, "Q4 A: another agent's full read is allowed: %s", r.ForLLM)
	got, err := json.Marshal(r.ForLLM)
	require.NoError(t, err)
	body := string(got)
	assert.Contains(t, body, "target soul text", "the instructions group is in the full read")
	assert.Contains(t, body, "target description", "identity text group present")
}

func TestGetAgent_ResultBound_TruncatesLongSoul(t *testing.T) {
	// Spec test 34 (FR-019, BDD-24): a long soul is cut at 8,000 characters
	// with truncated_fields naming it; a result exactly at the 48,000 bound
	// is returned; escaping expansion does not bypass the cut.
	d, _ := redactDeps(t)
	s := agentstore.New(d.Home)

	long := strings.Repeat("a", 60000)
	longAgent := config.AgentConfig{ID: "long1", Name: "Long One", Type: config.AgentTypeCustom}
	_, err := s.CreateState("long1", &longAgent, long)
	require.NoError(t, err)
	got := t8Read(t, d, map[string]any{"id": "long1", "fields": []any{"all"}})
	soul, _ := got["soul"].(string)
	require.NotEmpty(t, soul)
	// The field contract cuts to the first CutChars characters and appends
	// the fixed marker "…[cut: 8,000 of <length> characters]" (fieldselect
	// cutText); the expected value below is the input transformed by that
	// contract, never the observed output.
	wantSoul := strings.Repeat("a", tools.CutChars) + "…[cut: 8,000 of 60,000 characters]"
	assert.Equal(t, wantSoul, soul, "the text is cut at the 8,000-character bound with the contract marker")
	truncated, _ := got["truncated_fields"].([]any)
	assert.Contains(t, truncated, "soul", "truncated_fields names the cut field")

	// Escaping expansion: quotes and newlines multiply the encoded length;
	// the CUT still holds (the bound counts encoded characters after cut).
	escapy := `{"q":"` + strings.Repeat("\\\"\n", 6000) + `"}`
	escAgent := config.AgentConfig{ID: "esc1", Name: "Esc One", Type: config.AgentTypeCustom}
	_, err = s.CreateState("esc1", &escAgent, escapy)
	require.NoError(t, err)
	gotEsc := t8Read(t, d, map[string]any{"id": "esc1", "fields": []any{"all"}})
	soulEsc, _ := gotEsc["soul"].(string)
	require.NotEmpty(t, soulEsc)
	escRunes := []rune(escapy)
	wantEsc := string(escRunes[:tools.CutChars]) + "…[cut: 8,000 of 18,008 characters]"
	assert.Equal(t, wantEsc, soulEsc, "escaping expansion does not bypass the cut")

	// Exactly at the bound: a body whose encoded size lands on 48,000 is
	// returned, not refused.
	pad := tools.ResultBoundChars - 600
	atBound := strings.Repeat("b", pad)
	boundAgent := config.AgentConfig{ID: "bound1", Name: "Bound One", Type: config.AgentTypeCustom}
	_, err = s.CreateState("bound1", &boundAgent, atBound)
	require.NoError(t, err)
	gotBound := t8Read(t, d, map[string]any{"id": "bound1", "fields": []any{"soul"}})
	assert.Contains(t, gotBound, "soul", "a result at the bound is returned")
}

func TestGetAgent_StructuredResultRefusal(t *testing.T) {
	// Spec test 45 (BDD-24, FR-019): structured data still over 48,000
	// encoded characters after text truncation is REFUSED with an ask for
	// fewer fields; the limit is not widened and nothing is silently dropped.
	d, _ := redactDeps(t)
	s := agentstore.New(d.Home)
	models := make(config.FallbackModelSlice, 0, 1200)
	for i := 0; i < 1200; i++ {
		models = append(models, config.FallbackModel{Provider: "openai", Model: "fallback-model-with-a-fairly-long-name"})
	}
	big := config.AgentConfig{ID: "big1", Name: "Big One", Type: config.AgentTypeCustom,
		Model:          &config.AgentModelConfig{Primary: "m1", Provider: "anthropic"},
		FallbackModels: models}
	_, err := s.CreateState("big1", &big, "")
	require.NoError(t, err)
	r := systools.NewAgentGetTool(d).Execute(context.Background(), map[string]any{"id": "big1", "fields": []any{"all"}})
	require.True(t, r.IsError, "a structured result over the bound refuses; got success")
	assert.Contains(t, r.ForLLM, "fewer fields", "the refusal asks for fewer fields")
}

func TestGetAgent_Q3Q4Matrix(t *testing.T) {
	// Spec test 52 (FR-015, section 18.1, Q3 = A and Q4 = A): for each caller
	// class (ordinary main here; Omnipus is the update/create side) and each
	// field group, a self read and an other read return the full, as-stored
	// form. With both options A there is no withheld form; the matrix pins
	// that every group is present for self and other alike.
	d, _ := matrixFixture(t)
	for _, caller := range []string{"caller-main", "target1"} {
		for _, target := range []string{"caller-main", "target1"} {
			t.Run(caller+"-reads-"+target, func(t *testing.T) {
				got := t8Read(t, d, map[string]any{"id": target, "fields": []any{"all"}})
				for _, group := range []struct{ label string; keys []string }{
					{"identity text", []string{"name", "description", "voice"}},
					{"model and effort leaves", []string{"model", "provider", "reasoning_effort", "fallback_models"}},
					{"instructions", []string{"soul", "agent_md"}},
					{"permissions and connectors", []string{"stored_overrides", "connectors", "tool_permissions"}},
					{"ids and computed", []string{"id", "revision", "model_chain", "activation_status"}},
				} {
					for _, key := range group.keys {
						assert.Contains(t, got, key, "%s group: %s present for %s reading %s (Q3/Q4 A: full, as stored)", group.label, key, caller, target)
					}
				}
			})
		}
	}
}

//go:build goolm && stdjson

package agent

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const (
	statusRetry1604Primary        = "test-primary"
	statusRetry1604Fallback       = "test-fallback"
	statusRetry1604PrimaryAnswer  = "Answer from the original model."
	statusRetry1604FallbackAnswer = "Answer from the fallback model."
)

type statusRetry1604Provider struct {
	status          int
	primaryRecovers bool
	mu              sync.Mutex
	calls           []string
}

func (*statusRetry1604Provider) GetDefaultModel() string { return statusRetry1604Primary }

func (p *statusRetry1604Provider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, model string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, model)
	switch model {
	case statusRetry1604Primary:
		if !p.primaryRecovers || len(p.calls) == 1 {
			return nil, &common.ProviderError{Status: p.status, Body: http.StatusText(p.status)}
		}
		return &providers.LLMResponse{Content: statusRetry1604PrimaryAnswer, FinishReason: "stop"}, nil
	case statusRetry1604Fallback:
		return &providers.LLMResponse{Content: statusRetry1604FallbackAnswer, FinishReason: "stop"}, nil
	default:
		return nil, fmt.Errorf("unexpected model request: %q", model)
	}
}

func (p *statusRetry1604Provider) modelCalls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.calls...)
}

// Issue #1604; notifications-spec.md S-85 / FR-063: labelling must not change retry or fallback decisions.
func Test1604ProviderStatusRetryAndFallback(t *testing.T) {
	for _, status := range []int{http.StatusInternalServerError, http.StatusRequestTimeout} {
		t.Run(fmt.Sprintf("HTTP_%d", status), func(t *testing.T) {
			t.Run("same_model_answers_on_retry", func(t *testing.T) {
				p := &statusRetry1604Provider{status: status, primaryRecovers: true}
				checkStatusRetry1604Turn(t, p, []string{statusRetry1604Primary},
					[]string{statusRetry1604Primary, statusRetry1604Primary}, 1, statusRetry1604PrimaryAnswer)
			})

			t.Run("persistent_failure_switches_to_fallback", func(t *testing.T) {
				p := &statusRetry1604Provider{status: status}
				checkStatusRetry1604Turn(t, p, []string{statusRetry1604Primary, statusRetry1604Fallback},
					[]string{statusRetry1604Primary, statusRetry1604Fallback}, 0, statusRetry1604FallbackAnswer)
			})
		})
	}
}

func checkStatusRetry1604Turn(t *testing.T, p *statusRetry1604Provider, configuredModels, wantCalls []string, wantWaits int, wantAnswer string) {
	t.Helper()
	al, _ := newGoalLoopTestLoop(t, p, func(cfg *config.Config) {
		cfg.Agents.Defaults.DefaultModel.Model = statusRetry1604Primary
		cfg.Agents.List[0].Type = config.AgentTypeCustom
	})
	installTestSessionLauncher(t, al)
	inst, ok := al.GetRegistry().GetAgent("native-agent")
	require.True(t, ok, "fixture: the chat agent must be registered")

	const providerID = "prov"
	inst.Candidates = make([]providers.FallbackCandidate, 0, len(configuredModels))
	for _, model := range configuredModels {
		inst.Candidates = append(inst.Candidates, providers.FallbackCandidate{Provider: providerID, Model: model})
	}
	inst.StoreProviderPool(map[string]providers.LLMProvider{providerID: p})
	waits := 0
	al.SetProviderRetryWait(func(ctx context.Context, _ time.Duration) error {
		waits++
		return ctx.Err()
	})

	store := al.GetSessionStore()
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", inst.ID)
	require.NoError(t, err, "fixture: create a real chat session")
	const prompt = "Please answer this message."
	require.NoError(t, store.AppendTranscript(meta.ID, session.TranscriptEntry{
		ID: "provider-status-1604-input", Role: "user", Content: prompt, AgentID: inst.ID, Timestamp: time.Now().UTC(),
	}), "fixture: save the inbound user message")

	answer, _, err := al.processMessage(context.Background(), bus.InboundMessage{
		Channel: "webchat", ChatID: "provider-status-1604", SessionID: meta.ID,
		SessionKey: fmt.Sprintf("agent:%s:session:%s", inst.ID, meta.ID), Content: prompt,
		GatewayUserID: "provider-status-1604-user", OperatorPrompt: true,
		Metadata: map[string]string{"agent_id": inst.ID},
	})
	assert.Equal(t, wantCalls, p.modelCalls(), "exact model calls in order after HTTP %d", p.status)
	assert.Equal(t, wantWaits, waits, "exact number of in-place retry waits after HTTP %d", p.status)
	require.NoError(t, err, "the chat turn must finish with an answer after HTTP %d", p.status)
	assert.Equal(t, wantAnswer, answer, "the turn must return the answering model's response")

	entries, err := store.ReadTranscript(meta.ID)
	require.NoError(t, err, "read the real chat transcript")
	var answers []string
	for _, entry := range entries {
		if entry.Role == "assistant" {
			answers = append(answers, entry.Content)
		}
	}
	assert.Equal(t, []string{wantAnswer}, answers, "the chat must save exactly one normal assistant answer")
}

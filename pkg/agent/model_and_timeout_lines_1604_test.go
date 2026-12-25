//go:build goolm && stdjson

package agent

// Notifications spec §13.7 (2026-12-24) and §13.8 row B17a. One test per place
// that reports model_unavailable or turn_timed_out: a refused provider and model
// pair, a model switch that fails while the reply continues, a provider call
// that times out, and an external program's run that times out. Each checks the
// live line and the stored chat line that is shown after a reload.

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// countingProvider1604 counts provider calls and fails them with err when set.
type countingProvider1604 struct {
	mockProvider
	calls atomic.Int32
	err   error
}

func (p *countingProvider1604) Chat(
	ctx context.Context,
	messages []providers.Message,
	toolDefs []providers.ToolDefinition,
	model string,
	opts map[string]any,
) (*providers.LLMResponse, error) {
	p.calls.Add(1)
	if p.err != nil {
		return nil, p.err
	}
	return p.mockProvider.Chat(ctx, messages, toolDefs, model, opts)
}

// chatTurn1604 runs one web chat turn whose message carries metadata, with
// provider as the only provider client. It returns the live error events, the
// stored chat entries, the model the agent had before the turn and the turn's
// error.
func chatTurn1604(
	t *testing.T,
	provider providers.LLMProvider,
	metadata map[string]string,
) ([]ErrorPayload, []session.TranscriptEntry, string, error) {
	t.Helper()
	al, _, cleanup := newSwitchTestAgentLoop(t, "test-model")
	t.Cleanup(cleanup)
	agent := al.GetRegistry().primaryChatAgentForTest()
	require.NotNil(t, agent)
	agent.Provider = provider
	agent.StoreProviderPool(map[string]providers.LLMProvider{"openai": provider})
	model := agent.Model

	store := al.GetSessionStore()
	require.NotNil(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "web", agent.ID)
	require.NoError(t, err)
	collector := &test1857ErrorEvents{}
	al.SetEventSyncTap(collector.tap)
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	_, runErr := al.runAgentLoop(context.Background(), agent, processOptions{
		SessionKey:          "lines-1604-" + meta.ID,
		Channel:             "web",
		ChatID:              meta.ID,
		UserMessage:         "hello",
		DefaultResponse:     defaultResponse,
		SendResponse:        false,
		TranscriptSessionID: meta.ID,
		TranscriptStore:     store,
		Metadata:            metadata,
	})
	return collector.errorPayloads(), readTranscriptEntries(t, store, meta.ID), model, runErr
}

// assertLine1604 checks every live event and every stored entry of code with
// check, and that both exist. The stored line must be the live line.
func assertLine1604(
	t *testing.T,
	live []ErrorPayload,
	stored []session.TranscriptEntry,
	code string,
	check func(t *testing.T, line, where string),
) {
	t.Helper()
	var liveLines, storedLines []string
	for _, payload := range live {
		if payload.Code == code {
			liveLines = append(liveLines, wordingQuotes.Replace(payload.Message))
		}
	}
	for _, entry := range stored {
		if entry.ErrorCode == code {
			storedLines = append(storedLines, wordingQuotes.Replace(entry.Content))
		}
	}
	require.NotEmpty(t, liveLines, "no live %s line; live events: %+v", code, live)
	require.NotEmpty(t, storedLines, "no stored %s line, so nothing is shown after a reload", code)
	for _, line := range liveLines {
		check(t, line, "live")
	}
	for _, line := range storedLines {
		check(t, line, "after a reload")
		assert.Equal(t, liveLines[0], line, "after a reload the line is the live line")
	}
}

func TestModelUnavailableRefusedPairSaysNothingWasSent(t *testing.T) {
	provider := &countingProvider1604{}
	live, stored, _, runErr := chatTurn1604(t, provider, map[string]string{
		"model_name":     "refused-model-1604",
		frameProviderKey: "anthropic",
	})
	require.Error(t, runErr, "setup: an unconfigured provider and model pair is refused")
	assert.Zero(t, provider.calls.Load(), "a refused pair makes no provider call")

	assertLine1604(t, live, stored, "model_unavailable", func(t *testing.T, line, where string) {
		t.Helper()
		assert.True(t, strings.HasPrefix(line, "refused-model-1604 from "), "%s: %s", where, line)
		assert.Contains(t, strings.ToLower(line), "anthropic", "%s names the provider", where)
		assert.True(t, strings.HasSuffix(line,
			" isn't available, so I didn't answer. Pick a new model in the agent's settings and send your message again."),
			"%s: %s", where, line)
		assert.NotContains(t, line, "this reply used", "%s: there is no reply", where)
		assert.NotContains(t, line, "{", "%s has no unfilled slot", where)
	})
}

func TestModelUnavailableFailedSwitchNamesBothModels(t *testing.T) {
	provider := &countingProvider1604{}
	live, stored, usedModel, runErr := chatTurn1604(t, provider,
		map[string]string{"model_name": "not-a-real-model-1604"})
	require.NoError(t, runErr, "setup: a failed switch continues on the current model")
	require.Positive(t, provider.calls.Load(), "setup: the reply ran on the current model")
	require.NotEmpty(t, usedModel)

	want := "not-a-real-model-1604 isn't available right now, so this reply used " + usedModel +
		". Check the model in the agent's settings."
	assertLine1604(t, live, stored, "model_unavailable", func(t *testing.T, line, where string) {
		t.Helper()
		assert.Equal(t, want, line, "%s", where)
	})
}

func TestTurnTimedOutFromProviderCallNamesTheProvider(t *testing.T) {
	provider := &countingProvider1604{err: context.DeadlineExceeded}
	live, stored, _, runErr := chatTurn1604(t, provider, nil)
	require.Error(t, runErr, "setup: a call that never answers ends the turn")
	require.Positive(t, provider.calls.Load())

	assertLine1604(t, live, stored, "turn_timed_out", func(t *testing.T, line, where string) {
		t.Helper()
		assert.True(t, strings.HasSuffix(line,
			" didn't answer in time, so I ended the call. Retry; if it repeats, try another model."),
			"%s: %s", where, line)
		assert.Contains(t, strings.ToLower(line), "openai", "%s names the provider", where)
		assert.NotContains(t, line, "{", "%s has no unfilled slot", where)
	})
}

func TestTurnTimedOutFromExternalProgramKeepsItsOwnText(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	al, ts := newExternalTestLoop(t, "codex", "")
	store, sessionID := new1857ExternalStore(t, home)
	ts.transcriptStore = store
	ts.transcriptSessionID = sessionID
	collector := &test1857ErrorEvents{}
	al.SetEventSyncTap(collector.tap)
	t.Cleanup(func() { al.SetEventSyncTap(nil) })

	driver, restore := withFakeDriver(t)
	defer restore()
	go func() {
		assert.NoError(t, driver.InjectEvent(runner.RunEvent{
			Kind: runner.EventKindError,
			Err:  &runner.ErrorEvent{Message: "run exceeded timeout (FR-5.4)", Fatal: true},
		}))
		driver.Cancel()
	}()

	_, err := runExternalCLISubTurn(context.Background(), al, ts, "task")
	require.Error(t, err, "setup: a run time-out fails the run")
	require.NoError(t, store.Close())
	stored, err := store.ReadTranscript(sessionID)
	require.NoError(t, err)

	assertLine1604(t, collector.errorPayloads(), stored, "turn_timed_out", func(t *testing.T, line, where string) {
		t.Helper()
		assert.Contains(t, line, "Codex", "%s names the program", where)
		assert.NotContains(t, line, "{", "%s has no unfilled slot, {provider} included", where)
		assert.NotContains(t, line, "didn't answer in time, so I ended the call",
			"%s: an external program's time-out keeps its own text", where)
	})
}

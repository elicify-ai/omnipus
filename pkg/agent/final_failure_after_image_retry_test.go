package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/session"
)

var (
	errSchemaReply = &common.StreamProviderError{
		Code: common.StreamCodeSchemaEnforcementFailed, Message: "none of its tool calls ran and it is not added to the agent's conversation history",
	}
	errUnclearRejection = &common.ProviderError{Status: 418, Body: "endpoint retired without a pinned phrase"}
)

// finalFailureFixture has a provider that refuses the image once, answers the
// retry without it, and then fails every call with later. Only the provider and
// the waiting clock are replaced.
func finalFailureFixture(t *testing.T, later error, imageRetried bool) *routing1340ReviewFixture {
	t.Helper()
	client := &test1857StripSeqProvider{third: later}
	a := &AgentInstance{ID: "final-failure", Model: "m", Candidates: []providers.FallbackCandidate{{Provider: "openrouter", Model: "m"}}}
	a.StoreProviderPool(map[string]providers.LLMProvider{"openrouter": client})
	f := newRouting1340ReviewFixture(t, nil, a)
	f.al.fallback = f.al.fallback.WithRetryWait(func(ctx context.Context, _ time.Duration) error { return ctx.Err() })
	f.selectProvider(t)
	if !imageRetried {
		client.calls = 2
		return f
	}
	f.rf.callMessages = []providers.Message{{Role: "user", Content: "inspect this", Media: []string{"data:image/png;base64,iVBORw0KGgo="}}}
	f.ri.messages = f.rf.callMessages
	require.Equal(t, agentLoopRunTurnResponseNext, f.rr.callLLMWithRetries())
	require.NoError(t, f.rf.err)
	require.Equal(t, [][]int{{1}, {0}}, client.mediaSeen, "SETUP: refused with the image, answered without it")
	require.Equal(t, CodeMediaUnsupported, f.rt.ts.outcomeRelabel, "SETUP: the retry must leave its stamp")
	return f
}

// providerAnswerSentence is the provider_error line that names openrouter and
// repeats its words, with no known host, written out from the notifications
// spec (§13.2).
func providerAnswerSentence(words string) string {
	return `OpenRouter answered with an error: "` + words + `". Fix: retry in a moment; if it repeats, switch model.`
}

// requireFinalFailure asserts that the live error and the saved entry both
// carry want and its sentence, and returns them.
func requireFinalFailure(t *testing.T, f *routing1340ReviewFixture, want LLMErrorCode) (ErrorPayload, session.TranscriptEntry) {
	t.Helper()
	return requireFinalFailureSentence(t, f, want, generated.LLMErrorUserMessages[string(want)])
}

// requireFinalFailureSentence is requireFinalFailure for a given sentence.
func requireFinalFailureSentence(t *testing.T, f *routing1340ReviewFixture, want LLMErrorCode, sentence string) (ErrorPayload, session.TranscriptEntry) {
	t.Helper()
	live, saved := f.errorPayload(t), f.errorEntry(t)
	require.NotEmpty(t, sentence)
	assert.Equal(t, string(want), live.Code, "live code")
	assert.Equal(t, sentence, live.Message, "live text")
	assert.Equal(t, string(want), saved.ErrorCode, "saved code")
	assert.Equal(t, sentence, saved.Content, "saved text")
	return live, saved
}

// The sentence follows the last failure. An earlier successful retry without
// the image names it only when the provider again refused the request without
// a clear reason.
func TestFinalFailure_FollowsTheLastFailureNotAnEarlierImageRetry(t *testing.T) {
	for _, tc := range []struct {
		name         string
		imageRetried bool
		later        error
		want         LLMErrorCode
		detail       string
		sentence     string // empty: the catalogue sentence of want
	}{
		{"format failure, no image retry", false, errSchemaReply, CodeProviderError, "schema_enforcement_failed: none of its tool calls ran and it is not added to the agent's conversation history", ""},
		{"format failure", true, errSchemaReply, CodeProviderError, "schema_enforcement_failed: none of its tool calls ran and it is not added to the agent's conversation history", ""},
		// A type the kind table does not know still names the provider and quotes
		// its words (notifications spec §13.8 row A3).
		{"unknown stream code", true, &common.StreamProviderError{Code: "some_new_code", Message: "odd"}, CodeProviderError, "some_new_code", providerAnswerSentence("odd")},
		{"overload, HTTP 529", true, &common.ProviderError{Status: 529, Body: "Overloaded"}, CodeProviderError, "529", providerAnswerSentence("Overloaded")},
		{"overload in the stream", true, &common.StreamProviderError{Code: "overloaded_error", Message: "Overloaded"}, CodeProviderError, "overloaded_error", providerAnswerSentence("Overloaded")},
		{"connection dropped before the reply", true, &url.Error{Op: "Post", URL: "https://x", Err: io.EOF}, CodeNetwork, "EOF", "I couldn't reach OpenRouter (x): the connection dropped. Fix: check your network or proxy."},
		{"connection dropped in the reply", true, errors.Join(io.ErrUnexpectedEOF, &common.StreamProviderError{Code: "error", Message: "unexpected EOF"}), CodeNetwork, "unexpected EOF", ""},
		{"network timeout", true, errors.New("dial tcp: lookup openrouter.ai: i/o timeout"), CodeNetwork, "i/o timeout", ""},
		{"provider went silent", true, fmt.Errorf("x: %w", common.ErrStreamStalled), CodeProviderStalled, "", ""},
		{"unclear rejection", true, errUnclearRejection, CodeMediaUnsupported, "418", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := finalFailureFixture(t, tc.later, tc.imageRetried)
			f.rr.callLLMWithRetries()
			require.Error(t, f.rf.err)
			require.Equal(t, agentLoopRunTurnResponseReturn, f.rr.handleProviderResponse())
			sentence := tc.sentence
			if sentence == "" {
				sentence = generated.LLMErrorUserMessages[string(tc.want)]
			}
			live, _ := requireFinalFailureSentence(t, f, tc.want, sentence)
			assert.Contains(t, live.Detail, tc.detail)
		})
	}
}

// The provider's words can repeat a credential. A registered one is shown as
// [redacted] in the live error and in the saved entry, and appears nowhere else.
func TestFinalFailure_ProviderWordsHideARegisteredSecret(t *testing.T) {
	// Made up, and no shape rule matches it: only its registration can hide it.
	const secret = "harbor-lantern-violet"
	// Registered the way the configuration publishes a credential.
	t.Cleanup(logger.SetSensitiveValueReplacer(strings.NewReplacer(secret, "[FILTERED]")))
	t.Cleanup(logger.SetSensitiveMaskValues([]string{secret}))

	f := finalFailureFixture(t, &common.StreamProviderError{Code: "overloaded_error", Message: "upstream refused " + secret}, false)
	f.rr.callLLMWithRetries()
	require.Error(t, f.rf.err)
	require.Equal(t, agentLoopRunTurnResponseReturn, f.rr.handleProviderResponse())
	require.Error(t, f.rr.ret1)

	live, saved := requireFinalFailureSentence(t, f, CodeProviderError, providerAnswerSentence("upstream refused [redacted]"))
	wire := WireLLMError(live)
	require.NotNil(t, wire.Detail)
	assert.Contains(t, *wire.Detail, "[redacted]", "Verbose chat")

	entries, err := f.store.ReadTranscript(f.sessionID)
	require.NoError(t, err)
	turn := TranslateTurnError(f.rr.ret1)
	// Only what leaves the process: the live frames, what is saved, and the
	// text a connector chat or a task gets.
	surfaces := map[string]any{
		"live text": live.Message, "live wire": wire,
		"live replay error": live.ErrorNotice, "live chat notice": live.ChatNotice,
		"saved entry": saved, "transcript": entries,
		"connector text": userVisibleTurnError(f.rr.ret1), "task result": []string{turn.Message, turn.Detail},
	}
	retryFrames := 0
	f.mu.Lock()
	for i, e := range f.events {
		if retry, ok := e.Payload.(LLMRetryPayload); ok {
			retryFrames++
			surfaces[fmt.Sprintf("retry frame %d", i)] = retry.FrameText()
		}
	}
	f.mu.Unlock()
	require.Positive(t, retryFrames, "SETUP: retry frames also repeat the provider words")
	for name, surface := range surfaces {
		raw, err := json.Marshal(surface)
		require.NoError(t, err, name)
		assert.NotContains(t, string(raw), secret, name)
	}
}

// The retry after an empty reply ends the turn at its own place; the same rule
// holds there. A chain is judged by the last model that was really called.
func TestFinalFailure_AfterEmptyRetryAndFallbackChain(t *testing.T) {
	chain := func(attempts ...providers.FallbackAttempt) error {
		return &providers.FallbackExhaustedError{Attempts: attempts}
	}
	called := func(err error) providers.FallbackAttempt {
		return providers.FallbackAttempt{Provider: "openrouter", Model: "m", Error: err, Calls: 1}
	}
	cooldown := providers.FallbackAttempt{Provider: "openrouter", Model: "n", Error: errors.New("in cooldown"), Skipped: true}
	for _, tc := range []struct {
		name string
		err  error
		want LLMErrorCode
	}{
		{"format failure", errSchemaReply, CodeProviderError},
		{"unclear rejection", errUnclearRejection, CodeMediaUnsupported},
		{"chain ends with the format failure", chain(called(errUnclearRejection), called(errSchemaReply)), CodeProviderError},
		{"chain ends with the unclear rejection", chain(called(errSchemaReply), called(errUnclearRejection)), CodeMediaUnsupported},
		{"last model skipped in cooldown", chain(called(errUnclearRejection), called(errSchemaReply), cooldown), CodeProviderError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := finalFailureFixture(t, tc.err, true)
			f.rf.err = tc.err
			cn := &agentLoopRunTurnConductorRunIterations{rc: f.rc}
			require.Equal(t, agentLoopRunTurnConductorRunIterationsReturn, cn.surfaceEmptyRetryOutcome())
			requireFinalFailure(t, f, tc.want)
		})
	}
}

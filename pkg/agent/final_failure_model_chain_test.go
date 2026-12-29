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
)

var (
	errChainOverload = &common.StreamProviderError{Code: "overloaded_error", Message: "chain-overload"}
	errChainAuth     = &common.ProviderError{Status: 401, Body: `{"error":{"message":"chain-bad-key"}}`}
)

// chainFailureProvider answers per model; the chain itself is real.
type chainFailureProvider struct {
	first, last error
	onLast      func()
	called      []string
}

func (*chainFailureProvider) GetDefaultModel() string { return "first" }

func (p *chainFailureProvider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, model string, _ map[string]any) (*providers.LLMResponse, error) {
	p.called = append(p.called, model)
	switch model {
	case "first":
		return nil, p.first
	case "last":
		if p.onLast != nil {
			p.onLast()
		}
		return nil, p.last
	}
	return nil, fmt.Errorf("model %q must not be called", model)
}

// chainFailureFixture runs a turn whose first model (at anthropic) fails with
// p.first and whose last model (at openrouter) fails with p.last. A third model
// is in cooldown and is never called.
func chainFailureFixture(t *testing.T, p *chainFailureProvider, imageRetried bool) *routing1340ReviewFixture {
	t.Helper()
	f := finalFailureFixture(t, p.last, imageRetried)
	f.rt.ts.agent.StoreProviderPool(map[string]providers.LLMProvider{"anthropic": p, "openrouter": p})
	f.rt.activeCandidates = []providers.FallbackCandidate{
		{Provider: "anthropic", Model: "first"}, {Provider: "openrouter", Model: "last"}, {Provider: "openrouter", Model: "cooled"},
	}
	cooldown := providers.NewCooldownTracker()
	cooldown.MarkFailure(providers.ModelKey("openrouter", "cooled"), providers.FailoverRateLimit)
	f.al.fallback = providers.NewFallbackChain(cooldown).WithRetryWait(func(ctx context.Context, _ time.Duration) error { return ctx.Err() })
	return f
}

// callChain calls the models and checks that the chain ran as described.
func callChain(t *testing.T, f *routing1340ReviewFixture, p *chainFailureProvider) {
	t.Helper()
	f.rr.callLLMWithRetries()
	var exhausted *providers.FallbackExhaustedError
	require.ErrorAs(t, f.rf.err, &exhausted)
	require.Len(t, exhausted.Attempts, 3)
	require.Positive(t, exhausted.Attempts[0].Calls)
	require.Positive(t, exhausted.Attempts[1].Calls)
	require.True(t, exhausted.Attempts[2].Skipped)
	require.Zero(t, exhausted.Attempts[2].Calls)
	require.Equal(t, "first", p.called[0])
	require.Equal(t, "last", p.called[len(p.called)-1])
}

// endTurn ends the turn at one of the two places that report a failed call and
// returns the turn's error, which every other surface reads.
func endTurn(t *testing.T, f *routing1340ReviewFixture, afterEmptyReply bool) error {
	t.Helper()
	if afterEmptyReply {
		cn := &agentLoopRunTurnConductorRunIterations{rc: f.rc}
		require.Equal(t, agentLoopRunTurnConductorRunIterationsReturn, cn.surfaceEmptyRetryOutcome())
		require.Error(t, f.rc.ret1)
		f.rt.ts.flushExitNotice()
		return f.rc.ret1
	}
	require.Equal(t, agentLoopRunTurnResponseReturn, f.rr.handleProviderResponse())
	require.Error(t, f.rr.ret1)
	f.rt.ts.flushExitNotice()
	return f.rr.ret1
}

// Lines for openrouter, written out from the notifications spec (§13.2).
const (
	openRouterTimedOut = "OpenRouter didn't answer in time, so I ended the call. Retry; if it repeats, try another model."
	openRouterBadKey   = `OpenRouter rejected the API key: "chain-bad-key". Update the key in Settings → Providers.`
)

// With several models, every surface names the failure of the last model that
// was called. Verbose chat still shows why the earlier one failed.
func TestFinalFailure_ModelChainNamesTheLastModelCalled(t *testing.T) {
	timeout := errors.New("dial tcp: lookup chain-host: i/o timeout")
	dropped := &url.Error{Op: "Post", URL: "https://chain-host", Err: io.EOF}
	unclear400 := &common.ProviderError{Status: 400, Body: "chain-odd-400"}
	overload529 := &common.ProviderError{Status: 529, Body: "chain-529"}
	for _, tc := range []struct {
		name         string
		imageRetried bool
		first, last  error
		want         LLMErrorCode
		sentence     string   // empty: the catalogue sentence of want
		detail       []string // what Verbose chat names
	}{
		{"format failure, then overload", true, errSchemaReply, overload529, CodeProviderError, providerAnswerSentence("chain-529"), []string{"schema_enforcement_failed", "chain-529"}},
		{"format failure, then dropped connection", true, errSchemaReply, dropped, CodeNetwork, "", []string{"schema_enforcement_failed", "EOF"}},
		{"format failure, then network timeout", true, errSchemaReply, timeout, CodeNetwork, "", []string{"schema_enforcement_failed", "i/o timeout"}},
		{"format failure, then no answer in time", true, errSchemaReply, context.DeadlineExceeded, CodeTurnTimedOut, openRouterTimedOut, nil},
		{"format failure, then unclear rejection", true, errSchemaReply, unclear400, CodeMediaUnsupported, "", []string{"schema_enforcement_failed", "chain-odd-400"}},
		{"overload, then format failure", true, errChainOverload, errSchemaReply, CodeProviderError, "", []string{"chain-overload", "schema_enforcement_failed"}},
		{"broken-off reply, then bad key", false, errChainOverload, errChainAuth, CodeProviderAuthFailed, openRouterBadKey, []string{"chain-overload", "chain-bad-key"}},
		{"bad key, then broken-off reply", false, errChainAuth, errChainOverload, CodeProviderError, providerAnswerSentence("chain-overload"), []string{"chain-bad-key", "chain-overload"}},
		{"overload status, then format failure", false, overload529, errSchemaReply, CodeProviderError, "", []string{"chain-529", "schema_enforcement_failed"}},
		{"no answer in time, then bad key", false, context.DeadlineExceeded, errChainAuth, CodeProviderAuthFailed, openRouterBadKey, []string{"deadline exceeded", "chain-bad-key"}},
	} {
		for _, afterEmptyReply := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/after empty reply %t", tc.name, afterEmptyReply), func(t *testing.T) {
				p := &chainFailureProvider{first: tc.first, last: tc.last}
				f := chainFailureFixture(t, p, tc.imageRetried)
				callChain(t, f, p)
				turnErr := endTurn(t, f, afterEmptyReply)

				sentence := tc.sentence
				if sentence == "" {
					sentence = generated.LLMErrorUserMessages[string(tc.want)]
				}
				require.NotEmpty(t, sentence)
				live, saved := f.errorPayload(t), f.errorEntry(t)
				assert.Equal(t, string(tc.want), live.Code, "live code")
				assert.Equal(t, sentence, live.Message, "live text")
				assert.Equal(t, string(tc.want), saved.ErrorCode, "saved code")
				assert.Equal(t, sentence, saved.Content, "saved text")

				wire := WireLLMError(live)
				require.NotNil(t, wire.Detail)
				for _, part := range tc.detail {
					assert.Contains(t, *wire.Detail, part, "Verbose chat")
				}
				// The first entry of detail is the earlier model's failure: the
				// saved line may repeat only the words of the last model called.
				if len(tc.detail) > 0 {
					assert.NotContains(t, saved.Content, tc.detail[0], "the earlier model's words")
				}
				// The technical detail is not saved.
				stored, err := json.Marshal(saved)
				require.NoError(t, err)
				for _, line := range strings.Split(*wire.Detail, "\n") {
					if line == "" || line == sentence {
						continue // a time limit has no detail of its own
					}
					escaped, err := json.Marshal(line)
					require.NoError(t, err)
					assert.NotContains(t, string(stored), string(escaped[1:len(escaped)-1]), "the detail is live only")
				}
				// The image sentence is known to this turn only.
				if tc.want != CodeMediaUnsupported {
					assert.Equal(t, sentence, userVisibleTurnError(turnErr), "a connector chat reads the same sentence")
					assert.Equal(t, tc.want, TranslateTurnError(turnErr).Code, "task and helper results use the same code")
				}
			})
		}
	}
}

// A task that only a person can fix names the provider that refused last.
func TestFinalFailure_ModelChainTaskNamesTheLastProvider(t *testing.T) {
	p := &chainFailureProvider{first: &common.ProviderError{Status: 403, Body: "first-key"}, last: errChainAuth}
	f := chainFailureFixture(t, p, false)
	callChain(t, f, p)
	turnErr := endTurn(t, f, false)
	code, cause := classifyOperatorOnlyTurnError(turnErr)
	require.Equal(t, CodeProviderAuthFailed, code)
	require.Equal(t, operatorFixCredentialsRejected, cause)
	assert.Equal(t, "The task could not run: the provider key for openrouter was rejected. Fix it in Settings → Providers, then run the task again.",
		(&TaskExecutor{}).taskOperatorFixReason("mia", turnErr, cause))
	facts := WireLLMError(f.errorPayload(t)).Facts
	require.NotNil(t, facts)
	assert.Equal(t, "openrouter", *facts.Provider)
	assert.Equal(t, "last", *facts.Model)
}

// The live facts belong to the same failure as the sentence, also when the last
// model was given up without waiting for its retry.
func TestFinalFailure_ModelChainFactsFollowTheSentence(t *testing.T) {
	f := newRouting1340ReviewFixture(t, nil, &AgentInstance{ID: "chain-facts"})
	f.rf.err = &providers.FallbackExhaustedError{Attempts: []providers.FallbackAttempt{
		{Provider: "anthropic", Model: "first", Calls: 1, Error: &providers.FailoverError{Reason: providers.FailoverAuth, Provider: "anthropic", Model: "first", Status: 401, Wrapped: errChainAuth}},
		{Provider: "openrouter", Model: "last", Calls: 1, Skipped: true, Error: &common.StreamProviderError{Code: "rate_limit_error", Message: "chain-last-limit"}},
	}}
	endTurn(t, f, false)
	live, _ := requireFinalFailure(t, f, CodeRateLimited)
	wire := WireLLMError(live)
	assert.Nil(t, wire.Facts, "the first model's name must not stand beside the last model's failure")
	require.NotNil(t, wire.Detail)
	assert.Contains(t, *wire.Detail, "chain-last-limit")
	assert.Contains(t, *wire.Detail, "chain-bad-key")
}

// A stopped turn stays stopped, and the Judge's own time limit stays its own,
// whatever the models answered.
func TestFinalFailure_ModelChainKeepsStopAndJudgeLimit(t *testing.T) {
	for _, afterEmptyReply := range []bool{false, true} {
		t.Run(fmt.Sprintf("stopped during the last call/after empty reply %t", afterEmptyReply), func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			defer stop()
			p := &chainFailureProvider{first: errChainOverload, last: errChainAuth, onLast: stop}
			f := chainFailureFixture(t, p, false)
			f.rt.turnCtx = ctx
			f.rr.callLLMWithRetries()
			require.Equal(t, []string{"first", "last"}, p.called)
			turnErr := endTurn(t, f, afterEmptyReply)
			requireFinalFailure(t, f, CodeTurnCanceled)
			assert.Equal(t, CodeTurnCanceled, TranslateTurnError(turnErr).Code)
		})
	}
	attempts := []providers.FallbackAttempt{
		{Provider: "anthropic", Model: "first", Error: context.DeadlineExceeded, Calls: 1},
		{Provider: "openrouter", Model: "last", Error: errChainAuth, Calls: 1},
	}
	chain := &providers.FallbackExhaustedError{Attempts: attempts}
	for want, err := range map[LLMErrorCode]error{
		CodeTurnCanceled:   fmt.Errorf("%w: %w", ErrTurnCanceled, chain),
		CodeJudgeTimeLimit: fmt.Errorf("%w: %w", ErrJudgeTimeLimit, chain),
		CodeTurnTimedOut:   fmt.Errorf("%w: %w", ErrTurnTimedOut, chain),
	} {
		assert.Equal(t, want, TranslateTurnError(err).Code)
	}
	stoppedInside := &providers.FallbackExhaustedError{Attempts: []providers.FallbackAttempt{
		{Provider: "anthropic", Model: "first", Error: context.Canceled, Calls: 1}, attempts[1],
	}}
	assert.Equal(t, CodeTurnCanceled, TranslateTurnError(stoppedInside).Code)

	t.Run("Judge limit reached before the last model answered", func(t *testing.T) {
		ctx, cancel := context.WithTimeoutCause(context.Background(), time.Nanosecond, ErrJudgeTimeLimit)
		defer cancel()
		<-ctx.Done()
		f := newRouting1340ReviewFixture(t, nil, &AgentInstance{ID: "chain-judge"})
		f.rt.ts.causeCtx = ctx
		f.rf.err = chain
		turnErr := endTurn(t, f, false)
		requireFinalFailure(t, f, CodeJudgeTimeLimit)
		assert.Equal(t, CodeJudgeTimeLimit, TranslateTurnError(turnErr).Code)
	})
}

// Without a counted call there is no last model: the result is as before.
func TestFinalFailure_ModelChainWithoutCountedCalls(t *testing.T) {
	cooled := providers.FallbackAttempt{Provider: "openrouter", Model: "m", Skipped: true, Error: errors.New("openrouter/m in cooldown (30s remaining)")}
	uncounted := func(err error) providers.FallbackAttempt {
		return providers.FallbackAttempt{Provider: "openrouter", Model: "m", Error: err}
	}
	for _, tc := range []struct {
		name     string
		attempts []providers.FallbackAttempt
		want     LLMErrorCode
	}{
		{"no model called", []providers.FallbackAttempt{cooled, cooled}, CodeUnknown},
		{"broken-off reply first, calls not counted", []providers.FallbackAttempt{uncounted(errChainOverload), uncounted(errChainAuth)}, CodeProviderError},
		{"broken-off reply last, calls not counted", []providers.FallbackAttempt{uncounted(errChainAuth), uncounted(errChainOverload)}, CodeProviderError},
		{"rejections, calls not counted", []providers.FallbackAttempt{uncounted(errChainAuth), uncounted(errUnclearRejection)}, CodeProviderError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := &providers.FallbackExhaustedError{Attempts: tc.attempts}
			got := TranslateTurnError(err)
			assert.Equal(t, tc.want, got.Code)
			assert.Equal(t, generated.LLMErrorUserMessages[string(tc.want)], got.Message)
		})
	}
}

// longBodyAttempt is a rejection whose body is longer than its preview.
func longBodyAttempt(provider, model string, calls int, body string) providers.FallbackAttempt {
	return providers.FallbackAttempt{Provider: provider, Model: model, Calls: calls, Error: &providers.FailoverError{
		Reason: providers.FailoverAuth, Provider: provider, Model: model, Status: 401,
		Wrapped: &common.ProviderError{Status: 401, Body: body, BodyPreview: common.ResponsePreview([]byte(body), 512)},
	}}
}

// The chain part is cleaned before it is cut, wherever a chain reaches the detail.
func TestFinalFailure_ModelChainPartIsCleanedBeforeItIsCut(t *testing.T) {
	timedOut := &providers.FailoverError{Reason: providers.FailoverTimeout, Provider: "openrouter", Model: "last", Wrapped: context.DeadlineExceeded}
	plain := &providers.FailoverError{Reason: providers.FailoverUnknown, Provider: "openrouter", Model: "last", Wrapped: errors.New("chain-last-plain")}
	overload := &common.ProviderError{Status: 529, Body: "chain-last-529"}
	for valueName, value := range map[string]string{
		"plain value":        "made-up-value-" + strings.Repeat("Q7", 20),
		"value with a quote": `made-up-va"lue"-` + strings.Repeat("Q7", 20),
	} {
		for _, offset := range []int{100, 490} {
			for _, tc := range []struct {
				name     string
				last     error
				calls    int
				lastText string
			}{
				{"last model rejected", overload, 1, "chain-last-529"},
				{"last reply broken off", errChainOverload, 1, "chain-overload"},
				{"last model did not answer in time", timedOut, 1, "deadline exceeded"},
				{"last model unreachable", plain, 1, "chain-last-plain"},
				{"last reply broken off, calls not counted", errChainOverload, 0, "chain-overload"},
				{"last model unreachable, calls not counted", plain, 0, "chain-last-plain"},
				{"sign-in needed last, calls not counted", providers.ErrProviderNeedsSignIn, 0, providers.ErrProviderNeedsSignIn.Error()},
			} {
				t.Run(fmt.Sprintf("%s/%s at %d", tc.name, valueName, offset), func(t *testing.T) {
					t.Cleanup(logger.SetSensitiveValueReplacer(strings.NewReplacer(value, "[x]")))
					body := "chain-first" + strings.Repeat("a", offset-len("chain-first")) + value + strings.Repeat("b", 100)
					err := &providers.FallbackExhaustedError{Attempts: []providers.FallbackAttempt{
						longBodyAttempt("anthropic", "first", tc.calls, body),
						{Provider: "openrouter", Model: "last", Calls: tc.calls, Error: tc.last},
					}}
					f := newRouting1340ReviewFixture(t, nil, &AgentInstance{ID: "chain-clean"})
					f.rf.err = err
					endTurn(t, f, false)
					wire := WireLLMError(f.errorPayload(t))
					require.NotNil(t, wire.Detail)
					details := map[string]string{"live": *wire.Detail, "turn error": TranslateTurnError(err).Detail}
					if errors.Is(tc.last, context.DeadlineExceeded) {
						// The live frame of a time limit carries no detail of its own.
						assert.Equal(t, openRouterTimedOut, details["live"])
						delete(details, "live")
					}
					for surface, detail := range details {
						assert.NotContains(t, detail, value[:10], surface)
						assert.Contains(t, detail, tc.lastText, surface)
						assert.Contains(t, detail, "anthropic/first: status=401 body=chain-first", surface)
						assert.Contains(t, detail, "[x]", surface)
					}
				})
			}
		}
	}
}

// Long failures still leave both named inside the limit, the last one first and
// once; a model in cooldown is marked.
func TestFinalFailure_ModelChainDetailKeepsTheLastFailureInTheLimit(t *testing.T) {
	long := strings.Repeat("z", 700)
	first := longBodyAttempt("anthropic", "first", 1, "chain-first"+long)
	last := longBodyAttempt("openrouter", "last", 1, "chain-last"+long)
	cooled := providers.FallbackAttempt{Provider: "openrouter", Model: "cooled", Skipped: true, Error: errors.New("in cooldown")}
	detailOf := func(attempts ...providers.FallbackAttempt) string {
		f := newRouting1340ReviewFixture(t, nil, &AgentInstance{ID: "chain-limit"})
		f.rf.err = &providers.FallbackExhaustedError{Attempts: attempts}
		endTurn(t, f, false)
		wire := WireLLMError(f.errorPayload(t))
		require.NotNil(t, wire.Detail)
		return *wire.Detail
	}
	detail := detailOf(first, last, cooled)
	assert.True(t, strings.HasPrefix(detail, "openrouter/last: status=401 body=chain-last"), detail)
	assert.Equal(t, 1, strings.Count(detail, "chain-last"), "the last failure is shown once")
	assert.Contains(t, detail, "\nanthropic/first: status=401 body=chain-first")
	assert.Contains(t, detail, "\nopenrouter/cooled: skipped (cooldown)")
	assert.LessOrEqual(t, len(detail), wireDetailMaxBytes)

	detail = detailOf(first, first, first, first, last)
	assert.True(t, strings.HasPrefix(detail, "openrouter/last: status=401 body=chain-last"), detail)
	assert.Contains(t, detail, "\nanthropic/first: status=401 body=chain-first")
	assert.Contains(t, detail, "[truncated]")
	assert.LessOrEqual(t, len(detail), 2048, "the limit of the contract")
}

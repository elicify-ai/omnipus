// n2_line_variants_1604_test.go — the provider_error and provider_stalled
// lines of notifications spec §13.2 over every combination of a known or
// unknown host and known or unknown provider words.
//
// A slot whose fact is unknown is left out of the sentence (§11.4), and every
// form is a variant of the catalogue entry under the key §13.2 names: no clause
// is cut by code. So each row checks two things: the line the product writes is
// the spec's sentence with the known facts filled in, and the catalogue holds
// that sentence under that variant key.
package agent

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// The sentences of §13.2, one per combination of known facts.
const (
	n2APIRetrying        = `{provider} answered with an error: "{provider_says}".`
	n2APIRetryingNoQuote = `{provider} answered with an error.`
	n2APIFinal           = `{provider} ({host}) answered with an error: "{provider_says}". Fix: retry in a moment; if it repeats, switch model.`
	n2APIFinalNoQuote    = `{provider} ({host}) answered with an error. Fix: retry in a moment; if it repeats, switch model.`
	n2APIFinalNoHost     = `{provider} answered with an error: "{provider_says}". Fix: retry in a moment; if it repeats, switch model.`
	n2APIFinalNeither    = `{provider} answered with an error. Fix: retry in a moment; if it repeats, switch model.`
	n2Stalled            = `{provider} ({host}) stopped sending data for {minutes} min, so I ended the call. Fix: retry; if it happens again, switch model.`
	n2StalledNoHost      = `{provider} stopped sending data for {minutes} min, so I ended the call. Fix: retry; if it happens again, switch model.`
)

func TestN2Lines_EveryKnownAndUnknownFact(t *testing.T) {
	rows := []struct {
		code        LLMErrorCode
		line        string // "retrying" or "final"
		host, words bool   // which facts the failure carries
		key         string // the variant key §13.2 names
		sentence    string
	}{
		{CodeProviderError, "retrying", true, true, "retrying", n2APIRetrying},
		{CodeProviderError, "retrying", true, false, "retrying_no_quote", n2APIRetryingNoQuote},
		{CodeProviderError, "retrying", false, true, "retrying", n2APIRetrying},
		{CodeProviderError, "retrying", false, false, "retrying_no_quote", n2APIRetryingNoQuote},
		{CodeProviderError, "final", true, true, "final", n2APIFinal},
		{CodeProviderError, "final", true, false, "final_no_quote", n2APIFinalNoQuote},
		{CodeProviderError, "final", false, true, "final_no_host", n2APIFinalNoHost},
		{CodeProviderError, "final", false, false, "final_no_host_no_quote", n2APIFinalNeither},
		{CodeProviderStalled, "final", true, true, "final", n2Stalled},
		{CodeProviderStalled, "final", true, false, "final", n2Stalled},
		{CodeProviderStalled, "final", false, true, "final_no_host", n2StalledNoHost},
		{CodeProviderStalled, "final", false, false, "final_no_host", n2StalledNoHost},
	}
	known := map[bool]string{true: "known", false: "unknown"}
	for _, row := range rows {
		t.Run(fmt.Sprintf("%s %s, host %s, words %s", row.code, row.line, known[row.host], known[row.words]), func(t *testing.T) {
			got := wordingQuotes.Replace(n2ProductLine(t, row.code, row.line, row.host, row.words))

			require.NotEmpty(t, got, "the line must never be empty")
			assert.NotRegexp(t, `\{[^{}]*\}`, got, "no slot may be left unfilled")
			assert.NotContains(t, got, `""`, "no empty quotes")
			assert.NotContains(t, got, "()", "no empty brackets")
			want := strings.NewReplacer(
				"{provider}", providers.DisplayName("anthropic"),
				"{host}", "api.example.com",
				"{provider_says}", "upstream overloaded",
				"{minutes}", "5",
			).Replace(row.sentence)
			assert.Equal(t, want, got)

			variant := generated.LLMErrorMessageVariants[string(row.code)][row.key]
			assert.Equal(t, row.sentence, wordingQuotes.Replace(variant),
				"%s variant %q: the sentence must be its own variant, not a cut of another one (§13.2)", row.code, row.key)
		})
	}
}

// n2ProductLine is the line the product writes for one failure of the
// anthropic provider, with or without a known host and provider words.
func n2ProductLine(t *testing.T, code LLMErrorCode, line string, host, words bool) string {
	t.Helper()
	body := `{}`
	if words {
		body = `{"error":{"message":"upstream overloaded"}}`
	}

	if code == CodeProviderStalled {
		stalled := &ProviderError{Provider: "anthropic", Model: "claude-x", Body: body, Err: common.NewStallError(5 * time.Minute)}
		if host {
			stalled.Host = "api.example.com"
		}
		llm := TranslateTurnError(stalled)
		require.Equal(t, code, llm.Code)
		return llm.Message
	}

	apiBase := ""
	if host {
		apiBase = "https://api.example.com/v1"
	}
	boundary := common.HandleErrorResponse(&http.Response{
		StatusCode: http.StatusInternalServerError,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}, apiBase)
	require.Error(t, boundary)

	if line == "retrying" {
		return providerRetryText("anthropic", boundary)
	}
	llm := TranslateTurnError(&providers.FailoverError{
		Reason: providers.FailoverUnknown, Provider: "anthropic", Model: "claude-x",
		Status: http.StatusInternalServerError, Wrapped: boundary,
	})
	require.Equal(t, code, llm.Code)
	return llm.Message
}

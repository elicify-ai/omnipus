// translate_stalled_turn_test.go — brief 13 addition (team-lead): §13.2's
// stalled FINAL row assembled by the separate stalled path of
// TranslateTurnError (§13.7). RED before e4f48444e: the ErrStreamStalled
// branch returned the default catalogue message, so the N2 sentence with
// {minutes} (plus {host} when known) was never assembled.
//
// Oracles (frozen spec a97d2d388): §13.2 stalled final row —
// "{provider} ({host}) stopped sending data for {minutes} min, so I ended
// the call. Fix: {fix}" (no-host form drops "({host})"); {fix} stalled =
// "retry; if it happens again, switch model."; a stall with no attempt
// identity keeps the catalogue copy (§13.2 no-facts rule). The spec states
// no rounding rule for {minutes} ("the provider's silence limit in
// effect"), so the tests assert only that a minutes number ≥ 1 appears —
// never a specific rounding.
package agent

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

// stalledTurnFixture builds the stall the loop surfaces: the typed
// StallError (errors.Is → ErrStreamStalled) stamped the way the chain
// stamps it — pkg/providers/error_classifier.go::ClassifyError wraps a
// stall in a FailoverTimeout FailoverError carrying the failing attempt's
// identity (§13.7: facts come from the attempt, never inferred).
func stalledTurnFixture(provider, model string, silentFor time.Duration) error {
	stall := common.NewStallError(silentFor)
	if provider == "" {
		return stall
	}
	return &providers.FailoverError{
		Reason: providers.FailoverTimeout, Provider: provider, Model: model, Wrapped: stall,
	}
}

// stalledExpected renders a §13.2 stalled template with the facts the test
// fixed, leaving {minutes} as the captured number.
func stalledExpected(t *testing.T, variant, providerID string, minutes int) string {
	t.Helper()
	tmpl := generated.LLMErrorMessageVariants["provider_stalled"][variant]
	require.NotEmpty(t, tmpl, "SETUP: the §13.2 stalled %s row exists in the catalogue", variant)
	repl := map[string]string{
		"{provider}": providers.DisplayName(providerID),
		"{minutes}":  strconv.Itoa(minutes),
		"{fix}":      generated.LLMErrorFixes["stalled_final"],
	}
	if variant == "final" {
		base := providers.APIBaseFor(providerID)
		require.NotEmpty(t, base, "SETUP: %s has a catalog API base", providerID)
		host, err := url.Parse(base)
		require.NoError(t, err)
		repl["{host}"] = host.Hostname()
	}
	for slot, value := range repl {
		tmpl = regexp.MustCompile(regexp.QuoteMeta(slot)).ReplaceAllString(tmpl, value)
	}
	return tmpl
}

// requireStalledMinutes asserts the {minutes} fact per the spec's silence
// limit: a number of at least 1 appears (no rounding rule is stated — none
// is pinned), and returns the sentence with the number filled so the exact
// §13.2 sentence can be compared.
func requireStalledMinutes(t *testing.T, got string) (int, string) {
	t.Helper()
	m := regexp.MustCompile(`stopped sending data for (\d+) min`).FindStringSubmatch(got)
	require.NotNil(t, m, "§13.2: the stalled final line carries a minutes number, got %q", got)
	n, err := strconv.Atoi(m[1])
	require.NoError(t, err)
	require.GreaterOrEqual(t, n, 1, "§13.2: {minutes} is the silence limit in effect — at least 1")
	return n, m[0]
}

func TestStalledTurnError_AssemblesN2FinalLineWithHost(t *testing.T) {
	// §13.2 stalled final, host known: the failing attempt's provider has a
	// catalog base, so the line names provider, host and the silence limit.
	llm := TranslateTurnError(stalledTurnFixture("openrouter", "primary-m", 90*time.Second))
	assert.Equal(t, CodeProviderStalled, llm.Code, "§13.7: the stall keeps its typed code")
	n, _ := requireStalledMinutes(t, llm.Message)
	assert.Equal(t, stalledExpected(t, "final", "openrouter", n), llm.Message,
		"§13.2: the final line reads '{provider} ({host}) stopped sending data for {minutes} min, so I ended the call. Fix: {fix}' with the attempt's host")
}

func TestStalledTurnError_NoHostFormDropsTheHostClause(t *testing.T) {
	// §13.2 stalled final, host unknown: a provider with no catalog base —
	// the no-host form drops "({host})" and everything else stands.
	llm := TranslateTurnError(stalledTurnFixture("selfhosted-no-catalog-base", "m", 90*time.Second))
	assert.Equal(t, CodeProviderStalled, llm.Code, "§13.7: the stall keeps its typed code")
	n, _ := requireStalledMinutes(t, llm.Message)
	assert.Equal(t, stalledExpected(t, "final_no_host", "selfhosted-no-catalog-base", n), llm.Message,
		"§13.2: the no-host form drops '({host})' — got %q", llm.Message)
}

func TestStalledTurnError_NoAttemptIdentityKeepsCatalogueCopy(t *testing.T) {
	// §13.2 no-facts rule: a stall with no attempt identity on the chain
	// names no provider — the catalogue copy stands.
	llm := TranslateTurnError(stalledTurnFixture("", "", 90*time.Second))
	require.True(t, errors.Is(stalledTurnFixture("", "", 90*time.Second), common.ErrStreamStalled), "fixture: the bare stall is ErrStreamStalled")
	assert.Equal(t, CodeProviderStalled, llm.Code, "§13.7: the stall keeps its typed code")
	assert.Equal(t, generated.LLMErrorUserMessages[string(CodeProviderStalled)], llm.Message,
		"§13.2: no attempt identity, no sentence — the catalogue copy stands, got %q", llm.Message)
	assert.NotContains(t, llm.Message, "stopped sending data for", "§13.2: the copy carries no assembled {minutes} clause")
}

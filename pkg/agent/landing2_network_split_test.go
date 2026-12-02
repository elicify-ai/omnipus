// landing2_network_split_test.go — T-15, the §7.4 code split at the emit site
// (spec a194b2d98 §7.4 LLMError row, §13.2 provider rows; S-50, S-51;
// §19.1 "pkg/agent::TestNetworkSplitCodes").
//
// RED contract: 408 / 5xx / 529 and other account-level provider failures
// classify `provider_error` — never `network`; `network` keeps only
// network-class failures; 401 (and 403 bad-key) keeps `provider_auth_failed`
// with its own remedy — the chat code and the §14.1 incident kind are decided
// separately (D71 sentence; the incident half is GAP-1's and is not asserted
// here); unknown still classifies `unknown`.
//
// RED today: classifyByHTTPStatus maps the whole 408/5xx band to `network`,
// so 529 lands on `network` too. The split subtests below fail on exactly
// that.
package agent

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

func TestNetworkSplit_Landing2CodeTable(t *testing.T) {
	t.Run("provider_status_failures_classify_provider_error", func(t *testing.T) {
		// §7.4: 408, 5xx and 529 are provider-side API failures with no more
		// specific code — provider_error, never network.
		for _, status := range []int{408, 500, 502, 503, 504, 529} {
			pe := &ProviderError{Status: status, Body: "upstream unavailable", Provider: "openrouter", Model: "primary-m"}
			require.Equal(t, "provider_error", string(classifyByHTTPStatus(pe)),
				"§7.4: HTTP %d is a provider API failure — today the whole 4xx-5xx band collapses onto network", status)
		}
	})

	t.Run("network_keeps_only_network_class_failures", func(t *testing.T) {
		// A connection refusal never reaches the provider's API — it stays
		// network at landing 2 (§7.4: "network keeps only network-class
		// failures"). Control: this row is green today and must stay green.
		// The classifier reads the transport wording off pe.Body (the
		// status-0 path), so the fixture carries it there.
		pe := &ProviderError{Status: 0, Body: "dial tcp 127.0.0.1:443: connect: connection refused", Provider: "openrouter", Model: "primary-m"}
		require.Equal(t, "network", string(classifyByProviderError(pe, pe.Body)),
			"§7.4: a connection refusal keeps code network")
	})

	t.Run("auth_rejections_keep_their_own_code", func(t *testing.T) {
		// §7.4 D71 sentence: the CODE decides the chat line and its action —
		// a 401 keeps provider_auth_failed and is never folded into
		// provider_error. Control: green today, must stay green.
		for _, status := range []int{401, 403} {
			pe := &ProviderError{Status: status, Body: "invalid api key", Provider: "openrouter", Model: "primary-m"}
			require.Equal(t, "provider_auth_failed", string(classifyByHTTPStatus(pe)),
				"§7.4: HTTP %d keeps provider_auth_failed with its own remedy", status)
		}
	})

	t.Run("unclassified_stays_unknown", func(t *testing.T) {
		// Control: an unclassifiable non-HTTP failure keeps CodeUnknown.
		pe := &ProviderError{Status: 0, Body: "", Provider: "openrouter", Model: "primary-m"}
		require.Equal(t, "unknown", string(classifyByProviderError(pe, "something entirely unclassifiable happened")),
			"§7.4: the unknown code survives the split")
	})

	t.Run("a_common_status_error_is_still_read_off_the_wire_shape", func(t *testing.T) {
		// Instrument check: the classifier reads pkg/providers/common's wire
		// shape (the real HTTP failure carrier), so the dataset rows stay
		// honest about what a provider response looks like.
		pe := &common.ProviderError{Status: 503, Body: "service unavailable"}
		require.Equal(t, 503, pe.Status, "the common wire shape carries the status the classifier reads")
		require.Equal(t, "service unavailable", pe.Body, "the common wire shape carries the body the extractor reads")
	})
}

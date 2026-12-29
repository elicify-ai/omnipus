package systools_test

import (
	"testing"

	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/require"
)

// Row 9 (#2305 package 1): set_channel_outbound's description no longer says
// a card is always shown; it states the Ask-only, no-Auto/no-God-Mode rule.
func TestP12305OutboundDescriptionNoAlwaysCardClaim(t *testing.T) {
	desc := systools.NewChannelOutboundTool(nil).Description()
	require.NotContains(t, desc, "It always shows an approval card, even in God Mode",
		"the retired always-card sentence is gone")
	require.NotContains(t, desc, "always shows an approval card",
		"the description no longer claims a card is always shown")
	require.Contains(t, desc,
		"When its permission is Ask and neither Auto-approve nor God Mode applies to this run, it shows an approval card with the exact change; where nobody can answer, it is refused instead.",
		"the exact conditional Ask sentence is present")
	require.Contains(t, desc,
		"Every approval applies to that one request only — it is never remembered.",
		"the one-request approval sentence stays")
}

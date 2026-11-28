package gateway

// #1931 T-22. Oracle: FR-015 / Scenario 14, not the current contract wording.
import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestSessionContract1931_ChannelDescribedAsPlace(t *testing.T) {
	authoritative, err := os.ReadFile("../../contracts/components/schemas/Session.yaml")
	require.NoError(t, err)
	inbound, err := os.ReadFile("inboundschemas/Session.yaml")
	require.NoError(t, err)
	require.Equal(t, authoritative, inbound, "FR-015: runtime validation and source contract stay byte-identical")
	var schema map[string]any
	require.NoError(t, yaml.Unmarshal(authoritative, &schema))
	require.Contains(t, schema["required"], "channel", "shape stays required, including when empty")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok)
	channel, ok := properties["channel"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "string", channel["type"])
	require.NotContains(t, channel, "enum", "connector places remain a free string")
	description, ok := channel["description"].(string)
	require.True(t, ok)
	for _, word := range []string{"webchat", "empty", "type"} {
		require.Contains(t, strings.ToLower(description), word, "FR-015: explain web place, no single place, and kind in type")
	}
	require.NotContains(t, description, "Channel identifier that initiated this session", "the old initiation-based description conflates place and kind")
}

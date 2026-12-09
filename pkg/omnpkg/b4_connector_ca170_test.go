package omnpkg_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// Ruling 170: an incoming connector.json may still carry deferred:true.
// The real reader accepts and ignores it; neither the actual written entry
// nor a cleaned record carries it. No strict unknown-field refusal is added.
func TestB4ConnectorLegacyDeferredIgnored(t *testing.T) {
	h := newCredHost(t)
	k := connectorKindUnderTest(t)
	p := memPayload{}
	el := connectorElement(t, p, stdioRecord("legacy", "API_KEY"))
	// Independently encoded input, not a marshalled production ConnectorRecord:
	// that record cannot represent the retired field on the coherent head.
	raw, err := json.Marshal(map[string]any{
		"schema": 1, "name": "legacy", "type": "stdio", "enabled_at_source": true,
		"command": "npx", "args": []string{"-y", "mcp-server-legacy"},
		"env_names": []string{"API_KEY"}, "header_names": []string{},
		"deferred": boolPtr(true),
	})
	require.NoError(t, err)
	require.Contains(t, string(raw), `"deferred":true`, "instrument: legacy key is really in the reader input")
	p[el.Files[0]], el.Bytes = raw, int64(len(raw))
	require.NoError(t, k.Check(el, nil, p), "Ruling 170: the real connector reader must not refuse the retired key")
	plan, err := k.Plan(context.Background(), h, []omnpkg.ManifestElement{el}, p, true)
	require.NoError(t, err)
	require.Len(t, plan.Items, 1)
	require.Equal(t, "legacy", plan.Items[0].Target)
	bw, ok := k.(omnpkg.BatchWriter)
	require.True(t, ok)
	require.NoError(t, bw.WriteBatch(context.Background(), h, []*omnpkg.JournalItem{&plan.Items[0]}, p))
	require.Equal(t, 1, h.ConfigUpdates, "instrument: actual connector batch writer reached the config edge")
	require.Equal(t, omnpkg.ItemStateWritten, plan.Items[0].State)
	wantEntry := config.MCPServerConfig{
		Enabled: false, Type: "stdio", Command: "npx", Args: []string{"-y", "mcp-server-legacy"},
		EnvRefs: map[string]string{"API_KEY": "mcp_legacy_API_KEY"},
	}
	require.Equal(t, map[string]config.MCPServerConfig{"legacy": wantEntry}, h.Config.Tools.MCP.Servers, "every surviving field is exact; retired key has no effect")
	writtenJSON, err := json.Marshal(h.Config.Tools.MCP.Servers["legacy"])
	require.NoError(t, err)
	require.NotContains(t, string(writtenJSON), `"deferred"`, "retired value is absent from the actual written entry")
	cleaned, cleaning := omnpkg.CleanConnector("legacy", h.Config.Tools.MCP.Servers["legacy"])
	require.False(t, cleaning.LeftOut, "legacy key does not turn the connector into a refusal")
	require.Equal(t, omnpkg.ConnectorRecord{
		Schema: 1, Name: "legacy", Type: "stdio", EnabledAtSource: false,
		Command: "npx", Args: []string{"-y", "mcp-server-legacy"},
		EnvNames: []string{"API_KEY"}, HeaderNames: []string{},
	}, cleaned, "cleaning preserves the exact supported record, not the retired setting")
	cleanedJSON, err := json.Marshal(cleaned)
	require.NoError(t, err)
	require.NotContains(t, string(cleanedJSON), `"deferred"`, "retired value is absent from the cleaned bundle record")
	require.Equal(t, raw, p[el.Files[0]], "the input really kept its legacy key throughout Check, Plan and Write")
}

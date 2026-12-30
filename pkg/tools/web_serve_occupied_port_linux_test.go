//go:build linux

package tools

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// A fresh registry cannot know who owns an existing listener. The preview
// contract must refuse the port, not treat its HTTP response as startup.
func TestPreviewStartup_ForeignListenerIsNotPublished(t *testing.T) {
	const body = "foreign listener from before this gateway started"
	foreign := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, body)
	}))
	t.Cleanup(foreign.Close)
	u, err := url.Parse(foreign.URL)
	require.NoError(t, err)
	n, err := strconv.ParseInt(u.Port(), 10, 32)
	require.NoError(t, err)
	port := int32(n)

	_, work, agentHome := cacheToolFixture(t)
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	const cmd = "sh must-not-start.sh"
	tool := NewWebServeTool(agentHome, "self", testGetConfig("http://127.0.0.1", nil), &stubServedSubdirs{}, reg,
		WebServeDevConfig{PortRange: [2]int32{port, port}, MaxConcurrent: 2, Tier3Commands: []string{cmd}}, nil, nil, 60, 86400)
	for _, tc := range []struct {
		name        string
		want        any
		model, card string
	}{
		{"chosen", float64(port), fmt.Sprintf("web_serve: dev_servers: port %d is not available", port),
			fmt.Sprintf("Port %d isn’t available for this preview.", port)},
		{"automatic", nil, fmt.Sprintf("web_serve: dev_servers: no free port available in range [%d, %d]", port, port),
			"I couldn’t reserve a port for the preview."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := tool.Execute(cacheToolContext(work), map[string]any{"path": ".", "command": cmd, "port": tc.want})
			require.True(t, out.IsError)
			require.Equal(t, tc.model, out.ForLLM)
			require.Equal(t, tc.card, out.ForUser)
			require.Zero(t, reg.Count(), "the unrelated listener must never acquire a preview token")
		})
	}
}

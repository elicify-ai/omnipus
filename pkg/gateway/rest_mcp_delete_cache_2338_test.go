package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
)

// #2338: a server deleted on the web page leaves no cache folder behind; the
// folder of another server stays.
func TestDeleteMCPServer_RemovesItsCacheFolder(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	cmd := "/nonexistent-mcp-test-bin"
	body, err := json.Marshal(gen.McpServerCreate{
		Name: "wiki", Transport: gen.McpServerCreateTransportStdio, Command: &cmd,
	})
	require.NoError(t, err)
	add := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/mcp-servers", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	serveMCPServersWithSnapshot(api, add, req)
	require.Equal(t, http.StatusCreated, add.Code, add.Body.String())
	own, err := environmentsetup.EnsureServerCache(api.homePath, "wiki")
	require.NoError(t, err)
	other, err := environmentsetup.EnsureServerCache(api.homePath, "database")
	require.NoError(t, err)

	del := httptest.NewRecorder()
	serveMCPServersWithSnapshot(api, del, httptest.NewRequest(http.MethodDelete, "/api/v1/mcp-servers/wiki", nil))

	require.Equal(t, http.StatusOK, del.Code, del.Body.String())
	require.NoDirExists(t, filepath.Dir(own.NPM))
	require.DirExists(t, other.NPM)
}

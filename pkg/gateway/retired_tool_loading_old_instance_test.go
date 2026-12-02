// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// Chief Architect ruling 2026-12-02 (decisions/
// 2026-12-02-ca-1963-retired-keys-and-skills-field.md §1), required test: a
// live old instance's config.json still holds a retired tool-loading key
// (`tools.manifest.compressed` — the field left pkg/config), and the
// whole-config round trip must still work for it: the file LOADS, GET /config
// does not return the key, and a PUT of exactly that GET body succeeds. Spec
// line 505: a body that names a retired key is refused by name; a body that
// does not name one is not.
//
// NOTE (round 25, test author): this test is EXPECTED TO FAIL until the
// developer's round 2 lands. It is written from the ruling, not from the
// current code.
func TestUpdateConfig_OldInstanceHoldingRetiredKey_RoundTrips(t *testing.T) {
	tmpDir := t.TempDir()
	path := filepath.Join(tmpDir, "config.json")
	minimal := `{"version":1,"agents":{"defaults":{},"list":[]},"providers":[],` +
		`"tools":{"manifest":{"compressed":false}}}`
	require.NoError(t, os.WriteFile(path, []byte(minimal), 0o600))

	// The old instance's file loads: the retired key is dropped on load (one
	// WARN per the ruling), never into the running config.
	loaded, loadErr := config.LoadConfig(path)
	require.NoError(t, loadErr)
	raw, err := json.Marshal(loaded)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "manifest",
		"the load of an old instance must drop tools.manifest.compressed, not carry it into the running config")

	// The API serves that loaded config, with its home at the same dir.
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, loaded, msgBus, &restMockProvider{})
	t.Cleanup(al.Close)
	api := &restAPI{agentLoop: al, homePath: tmpDir}

	// GET /config does not return the key.
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
	api.HandleConfig(w, r)
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	body := w.Body.String()
	require.NotContains(t, body, "compressed",
		"GET /config of an old instance must not return the retired tools.manifest.compressed key")

	// A PUT of exactly that GET body succeeds: it names no retired key.
	put := httptest.NewRequest(http.MethodPut, "/api/v1/config", strings.NewReader(body))
	put.Header.Set("Content-Type", "application/json")
	pw := httptest.NewRecorder()
	api.updateConfig(pw, put)
	require.Equal(t, http.StatusOK, pw.Code, "PUT of the GET body of an old-instance config must succeed: %s", rtlShort(pw.Body.String()))
}

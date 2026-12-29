// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	_ "embed"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

// The service removal and package undo UI tests consume these same payloads.
// Compare the actual HTTP answers, not the constants the handlers use.
//
//go:embed testdata/removal-undo-warnings.json
var removalUndoWarningsJSON []byte

func requireWarningFixture(t *testing.T, name string, actual []byte) {
	t.Helper()
	var cases map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(removalUndoWarningsJSON, &cases))
	require.Contains(t, cases, name)
	require.JSONEq(t, string(cases[name]), string(actual), "gateway answer differs from the shared screen fixture: %s", name)
}

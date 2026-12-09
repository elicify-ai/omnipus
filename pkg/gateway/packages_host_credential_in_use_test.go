// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// Oracle: epic #1094 B4 R4 / Host.CredentialInUse (keep credentials on error),
// plus the lead's 5 Dec fixture brief: without running config the answer is
// true with an error, never a silent "free". The obsolete not_built code is
// explicitly no longer required; no replacement error type or code is ruled.

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPackageHostCredentialInUseWithoutRunningConfigKeepsCredential(t *testing.T) {
	t.Log("oracle: lead's 5 Dec no-config fail-safe requirement + Host.CredentialInUse: true with error; no not_built requirement")
	var api *restAPI // The real request constructor builds the zero-data Host.
	h := api.newPackageHost("", nil)
	inUse, err := h.CredentialInUse("mcp_github_TOKEN")
	require.Error(t, err, "missing running config must be reported, not treated as an unreferenced credential")
	require.True(t, inUse, "a failed reference check must never report the credential as free")
}

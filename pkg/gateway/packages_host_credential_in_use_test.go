// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

// packages_host_credential_in_use_test.go — epic #1094 landing 1, B4 request
// R4 and Chief Architect ruling 51 (G1 A): Host.CredentialInUse exists on the
// gateway Host and, until the base logic is built, answers not_built: never a
// silent "not in use", which would let clean-up delete a referenced
// credential.

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestPackageHostCredentialInUseNotBuilt(t *testing.T) {
	h := &packageHost{}
	inUse, err := h.CredentialInUse("mcp_github_TOKEN")
	require.Error(t, err)
	var pe *omnpkg.PackageError
	require.True(t, errors.As(err, &pe), "error must be a PackageError, got %T", err)
	require.Equal(t, omnpkg.CodeNotBuilt, pe.Code)
	require.True(t, inUse, "an unbuilt check must never report the credential as free")
}

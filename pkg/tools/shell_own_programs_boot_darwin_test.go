//go:build darwin

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// startOwnProgramsSandbox applies the boot sandbox with folder open, as the
// gateway does at start. False means the host has none.
func startOwnProgramsSandbox(t *testing.T, folder string) bool {
	t.Helper()
	backend := sandbox.NewSeatbeltBackend()
	if !backend.Available() {
		return false
	}
	require.NoError(t, backend.Apply(
		sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, folder, nil, nil, nil, nil)))
	return true
}

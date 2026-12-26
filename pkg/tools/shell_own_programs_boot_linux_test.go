//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// startOwnProgramsSandbox puts this process under the boot sandbox, with folder
// open, as the gateway does at start. False means the host has none.
func startOwnProgramsSandbox(t *testing.T, folder string) bool {
	t.Helper()
	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		return false
	}
	runtime.LockOSThread() // the rules belong to this thread
	require.NoError(t, backend.Apply(
		sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, folder, nil, nil, nil, nil)))
	return true
}

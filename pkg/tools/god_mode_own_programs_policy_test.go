// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// The policy of a God Mode shell, composed from the bash tool's own steps, on
// every system: macOS closes the folder of all installed programs as a whole,
// and only the places listed in it stay writable.
func TestGodModePolicyOpensOnlyOwnCacheAndTempForWriting(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	t.Setenv(config.EnvHome, home)
	work := filepath.Join(home, "workspaces", "w1", "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	target, err := environmentsetup.BeginInstall(home, work, environmentsetup.ScopeWorkspace)
	require.NoError(t, err)
	require.NoError(t, target.Abort())
	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			sandbox.RegisterTurnPolicyBase(&old)
			return
		}
		sandbox.RegisterTurnPolicyBase(nil)
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})

	rt, err := runtimeEnvTurn(work)
	require.NoError(t, err)
	require.Len(t, rt.Writable, 2, "the installation has a cache and a temp folder")
	limits, err := sandbox.ResolveLimits(true, work, nil, 20, turnAllowRoots(rt, documentEnvLayer{}, nil)...)
	require.NoError(t, err)
	require.NotNil(t, limits.KernelPolicy)
	policy := withOwnProgramRules(*limits.KernelPolicy, rt)

	base := filepath.Join(home, filepath.FromSlash(fspolicy.InstalledProgramsRoot))
	env, err := filepath.Rel(base, target.Prefix())
	require.NoError(t, err)
	found := false
	for _, folder := range policy.ClosedFolders {
		if folder.Path != fspolicy.InstalledProgramsRoot {
			assert.Empty(t, folder.Writable, "%s", folder.Path)
			continue
		}
		found = true
		assert.Equal(t, []string{env}, folder.Readable)
		assert.Equal(t, []string{filepath.Join(env, "cache"), filepath.Join(env, "tmp")}, folder.Writable)
	}
	assert.True(t, found, "the folder of all installed programs is closed")
	assert.NotContains(t, policy.WriteDeniedPaths, target.Prefix(),
		"a deny without exceptions would also close the cache and temp folders")
}

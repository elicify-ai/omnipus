// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// Rule-level pins for the preview server's child policy. The closed-folder
// deny side of the preview child cannot be rendered here — the macOS profile
// renderer is unexported in pkg/sandbox — so it is proven through real
// children in pkg/sandbox (turn_places_closed_darwin_test.go carries the
// preview composition as a stand-in row), and through the Linux kernel rows
// for the linked cache (TestWebServeLinkedDocCacheLeftOutChildClosed and
// TestWebServeLinkedDocCacheToNeighbourInsideDataClosed). What CAN be pinned
// at the rule level in pkg/tools is the grant side: a preview child with no
// own places gets NO grant under either base folder, and its own places keep
// exactly today's rights.

// previewPinsHome builds the data-folder layout: two work folders, both base
// folders present, only the first work folder's places installed. The data
// folder is pinned for the turn, so the product reads exactly this layout.
func previewPinsHome(t *testing.T) (home, work string) {
	t.Helper()
	raw := t.TempDir()
	home, err := filepath.EvalSymlinks(raw)
	require.NoError(t, err)
	t.Setenv(config.EnvHome, home)
	work = filepath.Join(home, "workspaces", "w1", "work")
	require.NoError(t, os.MkdirAll(work, 0o750))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "toolchains", "environment", "local"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "cache", "documents"), 0o755))
	rel, err := filepath.Rel(home, work)
	require.NoError(t, err)
	env := filepath.Join(home, "toolchains", "environment", "local", rel, "env")
	require.NoError(t, os.MkdirAll(filepath.Join(env, "bin"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(env, "cache"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(env, "tmp"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "cache", "documents", rel), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(home, "workspaces", "w2", "work"), 0o750))
	return home, work
}

// previewRegisterBase pins the boot half of the per-turn kernel policy for
// these grant-side rows: the data folder under the open model. Own helper,
// so this file stays cross-platform (the link-rule helpers it used before
// are Linux-only).
func previewRegisterBase(t *testing.T, home string) {
	t.Helper()
	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
}

// TestPreviewChildWithoutOwnPlacesGetsNoGrantUnderBaseFolders: a preview
// server for a work folder with no installed programs and no document cache
// composes a policy that grants nothing under the two base folders — no
// filesystem rule, no allowance branch reaches into toolchains/ or cache/.
// This is the grant-side half of the closed-folder requirement and holds
// before and after the closed-folder rules exist.
func TestPreviewChildWithoutOwnPlacesGetsNoGrantUnderBaseFolders(t *testing.T) {
	home, work := previewPinsHome(t)
	previewRegisterBase(t, home)

	// Remove the work folder's own places: only the base folders remain.
	rel, err := filepath.Rel(home, work)
	require.NoError(t, err)
	require.NoError(t, os.RemoveAll(filepath.Join(home, "toolchains", "environment", "local", rel)))
	require.NoError(t, os.RemoveAll(filepath.Join(home, "cache", "documents", rel)))

	authored := fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined}
	policy, err := devServerKernelPolicy(authored, nil)
	require.NoError(t, err, "the dev-server policy must derive without own places")
	require.NotNil(t, policy, "a registered boot base must yield a dev-server policy")

	for _, rule := range policy.FilesystemRules {
		require.NotContains(t, filepath.Clean(rule.Path), filepath.Join(home, "toolchains"),
			"the preview child must get no filesystem rule under the programs base folder")
		require.NotContains(t, filepath.Clean(rule.Path), filepath.Join(home, "cache"),
			"the preview child must get no filesystem rule under the document base folder")
	}
	for _, branch := range policy.AllowedBranches {
		require.NotContains(t, filepath.Clean(branch.Path), filepath.Join(home, "toolchains"),
			"the preview child must get no allowance branch under the programs base folder")
		require.NotContains(t, filepath.Clean(branch.Path), filepath.Join(home, "cache"),
			"the preview child must get no allowance branch under the document base folder")
	}
}

// TestPreviewChildOwnPlacesKeepTodaysRights pins the rights the preview
// child keeps with own places present: its own document cache is a writable
// allowance, its own programs folder carries a read+execute rule, and the
// work folder stays the writable root — the rights a preview has today.
func TestPreviewChildOwnPlacesKeepTodaysRights(t *testing.T) {
	home, work := previewPinsHome(t)
	previewRegisterBase(t, home)

	rel, err := filepath.Rel(home, work)
	require.NoError(t, err)
	env := filepath.Join(home, "toolchains", "environment", "local", rel, "env")
	docCache := filepath.Join(home, "cache", "documents", rel)

	authored := fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined}
	policy, err := devServerKernelPolicy(authored, nil)
	require.NoError(t, err, "the dev-server policy must derive with own places")
	require.NotNil(t, policy, "a registered boot base must yield a dev-server policy")

	cacheGranted := false
	programsReadExec := false
	for _, branch := range policy.AllowedBranches {
		if filepath.Clean(branch.Path) == filepath.Clean(docCache) {
			cacheGranted = true
		}
	}
	for _, rule := range policy.FilesystemRules {
		if filepath.Clean(rule.Path) == filepath.Clean(env) {
			if rule.Access&sandbox.AccessRead != 0 && rule.Access&sandbox.AccessExecute != 0 {
				programsReadExec = true
			}
		}
	}
	require.True(t, cacheGranted, "the preview child's own document cache must be a granted allowance")
	require.True(t, programsReadExec, "the preview child's own programs folder must keep its read+execute rule")
	require.NotEmpty(t, policy.FilesystemRules, "the policy must carry the work folder's own rules")
}

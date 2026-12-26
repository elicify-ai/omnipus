// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// The per-turn document cache and the
// generic runtime view must follow the work folder's KEY — the work folder's
// real path relative to the data folder — instead of living inside the work
// folder:
//
//	document cache  <data>/cache/documents/<key>
//	workspace env   <data>/toolchains/environment/local/<key>/env
//
// and the tool text must describe the new place. Expected paths are derived
// from the rules above, never from the code under test. The key for the
// fixtures here is the work folder's path relative to OMNIPUS_HOME; for a
// work folder outside the data folder it is external/<sha256 of the real
// path> (covered by the storage-package key rows).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// turnPathsFixture builds a data folder with the turn's work folder inside it
// and registers the boot turn-policy base the derivation needs.
type turnPathsFixture struct {
	Home, AgentHome, Work string
	Key                   string
	CacheRoot, EnvRoot    string
}

func newTurnPathsFixture(t *testing.T) turnPathsFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	f := turnPathsFixture{
		Home:      filepath.Join(base, "data"),
		AgentHome: filepath.Join(base, "data", "agents", "self"),
	}
	f.Work = filepath.Join(f.Home, "workspaces", "w1", "work")
	require.NoError(t, os.MkdirAll(f.AgentHome, 0o700))
	require.NoError(t, os.MkdirAll(f.Work, 0o700))
	rel, err := filepath.Rel(f.Home, f.Work)
	require.NoError(t, err)
	f.Key = filepath.ToSlash(rel)
	f.CacheRoot = filepath.Join(f.Home, "cache", "documents", filepath.FromSlash(f.Key))
	f.EnvRoot = filepath.Join(f.Home, "toolchains", "environment", "local", filepath.FromSlash(f.Key), "env")
	t.Setenv(config.EnvHome, f.Home)

	old, present := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if present {
			sandbox.RegisterTurnPolicyBase(&old)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: f.Home, Model: sandbox.FilesystemModelOpen})
	return f
}

// The per-turn document cache follows the key: a wired runtime's turn layout
// points the cache at <data>/cache/documents/<key>, never inside the work
// folder. RED on the base: the cache lands at <work>/.omnipus-document-cache.
func TestTurnDocumentLayoutCacheFollowsWorkdirKey(t *testing.T) {
	f := newTurnPathsFixture(t)
	layout := provisionLayout(t, f.Home, "shared")
	tool, err := NewExecToolWithDeps(f.Work, true, nil, ExecToolDeps{GodMode: false})
	require.NoError(t, err)
	tool.SetDocumentRuntime(layout)

	turn := tool.turnDocumentLayout(f.Work)
	assert.Equal(t, f.CacheRoot, turn.Cache,
		"the turn cache must live at <data>/cache/documents/<key>")
	assert.NotEqual(t, filepath.Join(f.Work, ".omnipus-document-cache"), turn.Cache,
		"the cache must not sit inside the work folder any more")
}

// ensureTurnCache materialises the cache at the new place and leaves the top
// of the work folder clean: no .omnipus-document-cache is created there.
// RED on the base: the cache is created inside the work folder and the new
// place is never made.
func TestEnsureTurnCacheCreatesKeyedCacheOutsideWorkFolder(t *testing.T) {
	f := newTurnPathsFixture(t)

	require.NoError(t, ensureTurnCache(f.Work))

	info, err := os.Stat(f.CacheRoot)
	require.NoError(t, err, "the keyed cache directory must be created")
	assert.True(t, info.IsDir())
	_, err = os.Lstat(filepath.Join(f.Work, ".omnipus-document-cache"))
	assert.ErrorIs(t, err, os.ErrNotExist, "nothing may be created at the top of the work folder")
}

// The environment_setup tool text describes the new destination: the
// workspace scope's default place is the data folder's local store, and the
// old in-work place is named nowhere. RED on the base: both texts name
// <workspace>/.omnipus/env.
func TestEnvironmentSetupToolTextNamesTheNewPlace(t *testing.T) {
	tool := NewEnvironmentSetupTool(EnvironmentSetupToolDeps{})
	description := tool.Description()
	properties, ok := tool.Parameters()["properties"].(map[string]any)
	require.True(t, ok, "the tool schema must carry a properties map")
	scopeText, ok := properties["scope"].(map[string]any)
	require.True(t, ok, "the scope parameter description must exist")
	scopeDescription, ok := scopeText["description"].(string)
	require.True(t, ok, "the scope parameter description must be a string")

	for name, text := range map[string]string{"tool description": description, "scope description": scopeDescription} {
		assert.Containsf(t, text, "toolchains/environment/local",
			"%s must name the new data-folder local store", name)
		assert.NotContainsf(t, text, ".omnipus/env",
			"%s must not describe the old in-work place any more", name)
	}
}

// The per-turn kernel derivation, through the product wiring (document
// runtime wired, generic runtime resolved by storage, allowances riding the
// derivation), grants WRITE at the top of the work folder once nothing
// runtime-owned sits below it. RED on the base: the wired cache and the
// workspace env sit inside the work folder, the working folder lands on the
// denied-node chain, and the expansion enumerates its children instead of
// granting the folder itself — exactly the #2292 symptom this change removes
// by moving the folders, not by new stop-at rules.
func TestTurnKernelDerivationGrantsWriteAtWorkFolderTop(t *testing.T) {
	f := newTurnPathsFixture(t)
	layout := provisionLayout(t, f.Home, "shared")
	tool, err := NewExecToolWithDeps(f.Work, true, nil, ExecToolDeps{GodMode: false})
	require.NoError(t, err)
	tool.SetDocumentRuntime(layout)

	// The world after the move, planted at the new places, plus the old
	// in-work env a real upgraded instance still carries on disk (it must be
	// ignored, not read).
	bin := filepath.Join(f.EnvRoot, "bin")
	require.NoError(t, os.MkdirAll(bin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(bin, "tool"), []byte("new"), 0o755))
	oldBin := filepath.Join(f.Work, ".omnipus", "env", "bin")
	require.NoError(t, os.MkdirAll(oldBin, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(oldBin, "tool"), []byte("old"), 0o755))

	ctx := WithAgentID(WithToolContext(t.Context(), "cli", ""), "self")
	doc := tool.packagedWriterCheck(ctx, tool.documentEnvTurn(f.Work), nil)
	rt, rtErr := runtimeEnvTurn(f.Work)
	require.NoError(t, rtErr, "the generic runtime view must resolve")
	assert.Equal(t, f.EnvRoot, rt.WorkspacePrefix, "storage must surface the new place, never the old in-work env")
	roots := turnAllowRoots(rt, doc, nil)

	authored, err := ResolveTurnFSPolicy(ctx, f.Work, true, nil)
	require.NoError(t, err)
	policy, err := sandbox.KernelPolicyForTurn(authored, roots...)
	require.NoError(t, err)
	require.NotNil(t, policy, "the boot turn-policy base must be registered")
	expanded, err := sandbox.ExpandRulesExcluding(
		policy.FilesystemRules, policy.DeniedPaths, policy.DeniedNodes,
		policy.DeniedPathPrefixes, policy.AllowedBranches)
	require.NoError(t, err)

	workRule := false
	for _, r := range expanded {
		if filepath.Clean(r.Path) == filepath.Clean(f.Work) && r.Access&sandbox.AccessWrite != 0 {
			workRule = true
		}
	}
	assert.True(t, workRule, "no expanded rule carries write for the working folder itself; "+
		"the shell could not create anything at its top.\nexpanded rules: %+v", expanded)
	for _, r := range expanded {
		clean := filepath.Clean(r.Path)
		if strings.Contains(clean, filepath.Join("work", ".omnipus")) ||
			strings.Contains(clean, filepath.Join("work", ".omnipus-document-cache")) {
			t.Errorf("rule at %q still names an in-work runtime place: %+v", r.Path, r)
		}
	}
}

// Positive control: with no runtime layer below the work folder the same
// derivation already grants the top-level write. GREEN on the base; this is
// the row that proves the machinery — not the wiring — is already correct.
func TestTurnKernelDerivationWithoutRuntimeLayersGrantsWorkTopControl(t *testing.T) {
	f := newTurnPathsFixture(t)

	ctx := WithAgentID(WithToolContext(t.Context(), "cli", ""), "self")
	authored, err := ResolveTurnFSPolicy(ctx, f.Work, true, nil)
	require.NoError(t, err)
	policy, err := sandbox.KernelPolicyForTurn(authored)
	require.NoError(t, err)
	require.NotNil(t, policy)
	expanded, err := sandbox.ExpandRulesExcluding(
		policy.FilesystemRules, policy.DeniedPaths, policy.DeniedNodes,
		policy.DeniedPathPrefixes, policy.AllowedBranches)
	require.NoError(t, err)

	for _, r := range expanded {
		if filepath.Clean(r.Path) == filepath.Clean(f.Work) {
			if r.Access&sandbox.AccessWrite == 0 {
				t.Fatalf("control: the working folder itself must carry write when nothing lies below it; got %+v", r)
			}
			return
		}
	}
	t.Fatalf("control: no rule at the working folder %q in the expanded list:\n%+v", f.Work, expanded)
}

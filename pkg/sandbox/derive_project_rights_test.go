//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// Unit tests on DeriveKernelPolicy for the rule a CONNECTED PROJECT gets in
// the per-turn kernel policy. What the product must do:
//
//   - a connected project's own rule carries the run right, so programs
//     inside the project keep starting (also when the same folder is listed
//     in the operator's allowed paths, where the two renders meet in one
//     rule);
//   - an operator allowed-path alone keeps read and write, no run right;
//   - a project under a restricted system path gets read and run, never
//     write.
//
// The derivation is pure: every path here is a fixture string that never has
// to exist, and no kernel is involved. The first three tests fail on the base
// commit (mounts and operator paths render read+write there, restricted paths
// render read only) and pass once the project render carries the rights
// above. The read/write-only test passes today and must keep passing.

import (
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// deriveProjectRightsPolicy renders the per-turn kernel policy for a
// working-folder turn with the given operator allowed paths and connected
// project roots, under the given file model.
func deriveProjectRightsPolicy(t *testing.T, home string, model FilesystemModel, allowedPaths, roots []string) SandboxPolicy {
	t.Helper()
	return DeriveKernelPolicy(fspolicy.FSPolicy{
		WorkDir:      filepath.Join(home, "workspaces", "w1", "work"),
		AllowedRoots: roots,
	}, TurnPolicyInput{HomePath: home, Model: model, AllowedPaths: allowedPaths})
}

// deriveRuleFor returns the rendered rule for path, and whether one exists.
func deriveRuleFor(t *testing.T, p SandboxPolicy, path string) (PathRule, bool) {
	t.Helper()
	clean := filepath.Clean(path)
	for _, r := range p.FilesystemRules {
		if filepath.Clean(r.Path) == clean {
			return r, true
		}
	}
	return PathRule{}, false
}

func TestDeriveKernelPolicy_ProjectRootCarriesRunRight(t *testing.T) {
	home := t.TempDir()
	mount := filepath.Join(t.TempDir(), "project")
	policy := deriveProjectRightsPolicy(t, home, FilesystemModelOpen, nil, []string{mount})
	rule, ok := deriveRuleFor(t, policy, mount)
	if !ok {
		t.Fatalf("the connected project has no rule of its own in the per-turn policy (%+v)", policy.FilesystemRules)
	}
	const want = AccessRead | AccessWrite | AccessExecute
	if rule.Access != want {
		t.Fatalf("project rule access = %d, want %d (read+write+run): a connected project's own rule must carry the run right", rule.Access, want)
	}
}

func TestDeriveKernelPolicy_ProjectAlsoInAllowedPathsKeepsRunRight(t *testing.T) {
	home := t.TempDir()
	mount := filepath.Join(t.TempDir(), "project")
	policy := deriveProjectRightsPolicy(t, home, FilesystemModelOpen, []string{mount}, []string{mount})
	rule, ok := deriveRuleFor(t, policy, mount)
	if !ok {
		t.Fatalf("the project listed in both places has no rule (%+v)", policy.FilesystemRules)
	}
	const want = AccessRead | AccessWrite | AccessExecute
	if rule.Access != want {
		t.Fatalf("project rule access = %d, want %d: the run right must survive the folder also being an operator allowed path", rule.Access, want)
	}
}

func TestDeriveKernelPolicy_AllowedPathsFolderKeepsReadWriteOnly(t *testing.T) {
	home := t.TempDir()
	folder := filepath.Join(t.TempDir(), "operator-folder")
	policy := deriveProjectRightsPolicy(t, home, FilesystemModelOpen, []string{folder}, nil)
	rule, ok := deriveRuleFor(t, policy, folder)
	if !ok {
		t.Fatalf("the operator allowed path has no rule (%+v)", policy.FilesystemRules)
	}
	const want = AccessRead | AccessWrite
	if rule.Access != want {
		t.Fatalf("allowed-path rule access = %d, want %d (read+write, no run): the run right is for connected projects only", rule.Access, want)
	}
}

func TestDeriveKernelPolicy_ProjectUnderRestrictedPathReadAndRunNeverWrite(t *testing.T) {
	home := t.TempDir()
	mount := filepath.Join("/root", "project")
	policy := deriveProjectRightsPolicy(t, home, FilesystemModelOpen, nil, []string{mount})
	rule, ok := deriveRuleFor(t, policy, mount)
	if !ok {
		t.Fatalf("the project under the restricted path has no rule (%+v)", policy.FilesystemRules)
	}
	const want = AccessRead | AccessExecute
	if rule.Access != want {
		t.Fatalf("restricted-path project rule access = %d, want %d (read+run, never write)", rule.Access, want)
	}
}

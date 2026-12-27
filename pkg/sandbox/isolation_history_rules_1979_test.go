//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// The rules of a turn in an isolated copy for the project's history (#1979,
// spec delegation-isolated-workspace-spec.md FR-008 and FR-011): the helper may
// read the project's objects folder that the copy names, and nothing else of
// the project.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// historyRules1979 is a data folder that holds a project with its history
// folder, and the copy of a helper.
type historyRules1979 struct {
	base, home, work, project, objects, copyDir string
}

func newHistoryRules1979(t *testing.T) historyRules1979 {
	t.Helper()
	// Resolved, because a temporary folder can itself lie behind a link.
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	h := historyRules1979{base: base, home: filepath.Join(base, "data")}
	h.work = filepath.Join(h.home, "workspaces", "alpha", "work")
	h.project = filepath.Join(h.work, "history-proj-1979")
	h.objects = filepath.Join(h.project, ".git", "objects")
	h.copyDir = filepath.Join(h.home, "workspaces", "alpha", "children", "child-1979")
	require.NoError(t, os.MkdirAll(h.objects, 0o750))
	require.NoError(t, os.MkdirAll(h.copyDir, 0o750))
	return h
}

// policy is the policy of a turn rooted in the copy that names the project's
// history folder, to be opened from the folder root.
func (h historyRules1979) policy(root string, godMode bool) SandboxPolicy {
	return DeriveKernelPolicy(fspolicy.FSPolicy{WorkDir: h.copyDir}, TurnPolicyInput{
		HomePath: h.home, Model: FilesystemModelOpen, Floor: godMode,
		ProjectObjectsDir: h.objects, ProjectLinkRoot: root,
	})
}

// historyRules1979Inside returns the rules for folder and for paths inside it.
func historyRules1979Inside(rules []PathRule, folder string) []PathRule {
	var inside []PathRule
	for _, r := range rules {
		if r.Path == folder || strings.HasPrefix(r.Path, folder+string(filepath.Separator)) {
			inside = append(inside, r)
		}
	}
	return inside
}

// historyRules1979Closed reports whether p, or a folder above it, is denied.
func historyRules1979Closed(policy SandboxPolicy, p string) bool {
	for _, d := range policy.DeniedPaths {
		if p == d || strings.HasPrefix(p, d+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// The history folder gets its read rule only with a folder above it to open it
// from. Without a usable one the turn gets no rule and no allowed branch for
// anything in the project, and the history folder stays closed.
func TestIsolationHistoryRules1979_NoRuleWithoutAUsableFolderAbove(t *testing.T) {
	h := newHistoryRules1979(t)

	// The control: with the project folder, the checks below do see the rule.
	t.Run("the_project_folder", func(t *testing.T) {
		policy := h.policy(h.project, false)
		want := []PathRule{{Path: h.objects, Access: AccessRead}}
		assert.Equal(t, want, historyRules1979Inside(policy.FilesystemRules, h.project), "rules in the project")
		assert.Equal(t, want, historyRules1979Inside(policy.AllowedBranches, h.project), "allowed branches in the project")
		assert.False(t, historyRules1979Closed(policy, h.objects), "the history folder is closed")
	})

	for _, row := range []struct{ name, root string }{
		{"no_folder", ""},
		{"a_relative_path", filepath.Join("workspaces", "alpha", "work", "history-proj-1979")},
		{"another_folder", filepath.Join(h.work, "other-proj-1979")},
		// The project folder's path less its last two characters: the history
		// folder's path begins with it but does not lie inside it.
		{"the_start_of_the_name", strings.TrimSuffix(h.project, "79")},
	} {
		t.Run(row.name, func(t *testing.T) {
			policy := h.policy(row.root, false)

			assert.Empty(t, historyRules1979Inside(policy.FilesystemRules, h.project), "rules in the project")
			assert.Empty(t, historyRules1979Inside(policy.AllowedBranches, h.project), "allowed branches in the project")
			assert.True(t, historyRules1979Closed(policy, h.objects), "the history folder is closed")
		})
	}
}

// With the read rule the turn's denied paths name the project's other entries
// one by one. Those that are links are listed as such, so that the macOS rules
// deny them where they lie and not where they lead: a link out of the project
// does not take away what it points at.
func TestIsolationHistoryRules1979_ProjectLinksAreClosedWhereTheyLie(t *testing.T) {
	for _, row := range []struct {
		name    string
		godMode bool
	}{{"ordinary_turn", false}, {"god_mode", true}} {
		t.Run(row.name, func(t *testing.T) {
			h := newHistoryRules1979(t)
			// linkTo makes a link at path to a new folder outside the data folder.
			linkTo := func(path, folder string) string {
				target := filepath.Join(h.base, folder)
				require.NoError(t, os.Mkdir(target, 0o750))
				require.NoError(t, os.Symlink(target, path))
				return target
			}
			top := filepath.Join(h.project, "top-link-1979")
			topTarget := linkTo(top, "top-target-1979")
			deeper := filepath.Join(h.project, ".git", "deeper-link-1979")
			deeperTarget := linkTo(deeper, "deeper-target-1979")
			// A link beside the project is not one of the project's entries.
			beside := filepath.Join(h.work, "beside-link-1979")
			besideTarget := linkTo(beside, "beside-target-1979")
			plain := filepath.Join(h.project, "plain-1979.txt")
			require.NoError(t, os.WriteFile(plain, []byte("plain\n"), 0o600))

			policy := h.policy(h.project, row.godMode)

			for _, p := range []string{top, deeper, beside, plain} {
				assert.True(t, denied(policy, p), "%s is not denied", p)
			}
			assert.ElementsMatch(t, []string{top, deeper}, policy.DeniedLinkEntries,
				"the denied entries listed as links")

			out, err := renderSeatbeltProfile(policy)
			require.NoError(t, err)
			block := policyBlock(t, out)
			for _, access := range []string{"file-read*", "file-write*"} {
				deny := func(p string) string { return `(deny ` + access + ` (subpath "` + p + `"))` }
				assert.Contains(t, block, deny(top), "a project link is denied where it lies")
				assert.Contains(t, block, deny(deeper), "a project link is denied where it lies")
				assert.Contains(t, block, deny(besideTarget), "what another link leads to is denied")
			}
			assert.NotContains(t, block, `"`+topTarget+`"`, "what a project link leads to is not named")
			assert.NotContains(t, block, `"`+deeperTarget+`"`, "what a project link leads to is not named")
		})
	}
}

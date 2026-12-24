// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// #1979 God Mode rows (spec FR-010, FR-011): in
// God Mode an isolated helper's shell may write in its own copy only — the
// copy under workspaces/<id>/children/<child> must NOT be widened to the
// workspace's whole work tree, or the floor would open the source
// repository's .git (a project repository under work/) and a sibling's
// copy. These rows pin the two
// God-floor callers, deriveFloorPolicy (the enumeration's working branch)
// and kernelBranchSet (the widen step), plus the byte-identical control for
// a turn without isolation (a subfolder of work/ stays widened exactly as
// today, the environment-setup posture included).

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

const godRowWSID = "ws-godfloor"

type godRowHomePaths struct {
	home     string
	workTree string
	projGit  string
	copy     string
	sibling  string
	envSetup string
}

// godRowHome builds a fake $OMNIPUS_HOME with one workspace: a project
// repository under work/ (the source of the isolated copy), the isolated
// child's copy and a sibling copy under children/, and an environment-setup
// subfolder inside work/.
func godRowHome(t *testing.T) godRowHomePaths {
	t.Helper()
	home := t.TempDir()
	p := godRowHomePaths{
		home:     home,
		workTree: filepath.Join(home, "workspaces", godRowWSID, "work"),
		copy:     filepath.Join(home, "workspaces", godRowWSID, "children", "child-a"),
		sibling:  filepath.Join(home, "workspaces", godRowWSID, "children", "child-b"),
		envSetup: filepath.Join(home, "workspaces", godRowWSID, "work", ".env-setup", "prefix"),
	}
	p.projGit = filepath.Join(p.workTree, "proj", ".git")
	for _, dir := range []string{
		p.projGit,
		filepath.Join(p.copy, ".git"),
		filepath.Join(p.sibling, ".git"),
		p.envSetup,
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(p.projGit, "config"):      "[core]\n\trepositoryformatversion = 0\n",
		filepath.Join(p.copy, ".git", "config"): "[core]\n\trepositoryformatversion = 0\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// godRowWriteCoveredBy reports whether target is already unreachable or
// write-denied by the enumeration's deny set: an exact entry or any
// ancestor of it appears in denied (unreachable at all) or writeDenied
// (readable but not writable). Landlock-style deny sets name the nearest
// non-granted ancestor, so the prefix walk is the honest membership test.
func godRowWriteCoveredBy(denied, writeDenied []string, target string) bool {
	cleanTarget := filepath.Clean(target)
	for _, list := range [][]string{denied, writeDenied} {
		for _, p := range list {
			clean := filepath.Clean(p)
			rel, err := filepath.Rel(clean, cleanTarget)
			if err == nil && rel == "." || (err == nil && !filepath.IsAbs(rel) && !godRowHasDotDot(rel)) {
				return true
			}
		}
	}
	return false
}

func godRowHasDotDot(rel string) bool {
	return rel == ".." || len(rel) >= 3 && rel[:3] == ".."+string(filepath.Separator)
}

func godRowWritableBranchPresent(branches []fspolicy.KernelBranch, path string) bool {
	for _, b := range branches {
		if filepath.Clean(b.Path) == filepath.Clean(path) && b.Writable {
			return true
		}
	}
	return false
}

// --- God floor caller 1: deriveFloorPolicy's working branch ------------------

// TestGodModeFloor_IsolatedCopyNotWidenedToWorkTree proves the floor's
// enumeration keeps the isolated child's own copy as the working branch: the
// source repository's .git is on the write-denied side, the copy stays
// writable, and a sibling's copy under children/ stays closed.
func TestGodModeFloor_IsolatedCopyNotWidenedToWorkTree(t *testing.T) {
	p := godRowHome(t)
	in := TurnPolicyInput{HomePath: p.home, Model: FilesystemModelOpen}
	authored := fspolicy.FSPolicy{WorkDir: p.copy, AllowedRoots: []string{p.copy}}
	got := deriveFloorPolicy(authored, in, SandboxPolicy{}, nil)

	if !godRowWriteCoveredBy(got.DeniedPaths, got.WriteDeniedPaths, p.projGit) {
		t.Fatalf("God Mode floor: the source repository's .git (%s) is not on the write-denied side "+
			"(denied=%v writeDenied=%v); an isolated helper's copy must not be widened to the work tree", p.projGit, got.DeniedPaths, got.WriteDeniedPaths)
	}
	if godRowWriteCoveredBy(got.DeniedPaths, got.WriteDeniedPaths, p.copy) {
		t.Fatalf("God Mode floor: the helper's own copy (%s) is denied; the isolated helper must be able to write and commit in its own copy", p.copy)
	}
	if !godRowWriteCoveredBy(got.DeniedPaths, got.WriteDeniedPaths, p.sibling) {
		t.Fatalf("God Mode floor: a sibling copy (%s) is not closed; only the helper's own copy may be open", p.sibling)
	}
}

// --- God floor caller 2: kernelBranchSet's widen step ------------------------

// TestGodModeFloor_BranchWideningKeepsTheCopy proves the widen step used by
// the enumeration branches keeps the copy itself (never the work tree) as
// the branch an isolated God Mode turn opens.
func TestGodModeFloor_BranchWideningKeepsTheCopy(t *testing.T) {
	p := godRowHome(t)
	in := TurnPolicyInput{HomePath: p.home}
	authored := fspolicy.FSPolicy{WorkDir: p.copy, AllowedRoots: []string{p.copy}}
	branches := kernelBranchSet(authored, in, true)

	if !godRowWritableBranchPresent(branches, p.copy) {
		t.Fatalf("God Mode branches = %v; want the isolated helper's own copy %q as a writable branch", branches, p.copy)
	}
	if godRowWritableBranchPresent(branches, p.workTree) {
		t.Fatalf("God Mode branches = %v; the copy was widened to the whole work tree %q, which opens the source repository's .git (work/proj/.git)", branches, p.workTree)
	}
}

// --- byte-identical control: no isolation ------------------------------------

// TestGodModeFloor_NoIsolation_KeepsTodaysWorkTreeWidening proves the control
// column: without isolation the God Mode rules are byte-identical to today —
// a turn rooted in a subfolder of work/ (the environment-setup posture) keeps
// the whole work tree open, and the source repository's .git inside it stays
// open exactly as before.
func TestGodModeFloor_NoIsolation_KeepsTodaysWorkTreeWidening(t *testing.T) {
	p := godRowHome(t)

	in := TurnPolicyInput{HomePath: p.home}
	authored := fspolicy.FSPolicy{WorkDir: p.envSetup, AllowedRoots: []string{p.envSetup}}
	branches := kernelBranchSet(authored, in, true)
	if !godRowWritableBranchPresent(branches, p.workTree) {
		t.Fatalf("God Mode branches = %v; a work-tree subfolder must keep today's widening to the whole work tree %q", branches, p.workTree)
	}

	policy := deriveFloorPolicy(authored, in, SandboxPolicy{}, nil)
	if godRowWriteCoveredBy(policy.DeniedPaths, policy.WriteDeniedPaths, p.projGit) {
		t.Fatalf("non-isolated God Mode changed: the project repository's .git (%s) became write-denied; the rules without isolation must stay byte-identical", p.projGit)
	}
	if godRowWriteCoveredBy(policy.DeniedPaths, policy.WriteDeniedPaths, p.envSetup) {
		t.Fatalf("non-isolated God Mode changed: the environment-setup subfolder (%s) became denied; the rules without isolation must stay byte-identical", p.envSetup)
	}
}

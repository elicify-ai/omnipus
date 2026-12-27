// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979, spec FR-012 and scenario "Ignore rules the helper added don't
// count" (dataset rows 15 and 16): only ignore rules present at the recorded
// base keep a file from counting as a change. A rule the helper added (an
// edited or new .gitignore, or an entry in the copy's .git/info/exclude)
// never hides a change, and any error in that check keeps the copy.
//
// The copies are made by the engine (CreateChildCopy); the check runs before
// any fetch.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// ignRowShape is one ignore-rule fixture: the source repository, the copy
// (new-design shape, own .git), the copy's branch and the recorded base.
type ignRowShape struct {
	src    string
	copy   string
	branch string
	base   string
}

// ignRowCopy builds a source repository whose base commit optionally carries
// a .gitignore, plus tracked seed files (one in sub/), and an engine-made copy
// of that base on the copy's own branch.
func ignRowCopy(t *testing.T, baseIgnore string) ignRowShape {
	t.Helper()
	baseDir := t.TempDir()
	src := filepath.Join(baseDir, "src")
	rigCPMkdir(t, filepath.Join(src, "sub"))
	rigCPGit(t, src, "init", "-q", "-b", "main")
	rigCPGit(t, src, "config", "user.name", "t")
	rigCPGit(t, src, "config", "user.email", "t@example.invalid")
	if baseIgnore != "" {
		rigCPWrite(t, filepath.Join(src, ".gitignore"), baseIgnore, 0o644)
	}
	rigCPWrite(t, filepath.Join(src, "seed.txt"), "seed", 0o644)
	rigCPWrite(t, filepath.Join(src, "sub", "keep.txt"), "keep", 0o644)
	rigCPGit(t, src, "add", "-A")
	rigCPGit(t, src, "commit", "-q", "-m", "seed")
	base := rigCPGit(t, src, "rev-parse", "HEAD")

	cop := filepath.Join(baseDir, "children", "copy")
	branch := "worktree-ignrow-child-1"
	if err := CreateChildCopy(context.Background(), src, cop, branch, base); err != nil {
		t.Fatalf("CreateChildCopy: %v", err)
	}
	return ignRowShape{src: src, copy: cop, branch: branch, base: base}
}

// ignRowFetch takes the copy's branch into the source, as the end of a run does.
func ignRowFetch(t *testing.T, rig ignRowShape) {
	t.Helper()
	if err := FetchChildCopy(context.Background(), rig.src, rig.copy, rig.branch); err != nil {
		t.Fatalf("FetchChildCopy: %v", err)
	}
}

// ignRowCheck runs the changed-or-not check the way the end-of-run path does:
// before any fetch.
func ignRowCheck(t *testing.T, rig ignRowShape) bool {
	t.Helper()
	changed, err := CheckChildCopy(context.Background(), rig.src, rig.copy, rig.branch, rig.base)
	if err != nil {
		t.Fatalf("CheckChildCopy: %v", err)
	}
	return changed
}

// ignRowFailingGit puts a wrapper named git first on PATH that fails, with
// exit 128, every git call carrying subcommand and passes every other call to
// the real git. It returns the file the wrapper records each refused call in,
// so a row can prove its fault was reached.
func ignRowFailingGit(t *testing.T, subcommand string) string {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("find git: %v", err)
	}
	dir := t.TempDir()
	hit := filepath.Join(dir, "ignrow-refused-calls")
	rigCPWrite(t, filepath.Join(dir, "git"), "#!/bin/sh\nfor a in \"$@\"; do\n  if [ \"$a\" = \""+subcommand+
		"\" ]; then echo refused >> '"+hit+"'; echo 'ignrow fault' >&2; exit 128; fi\ndone\nexec '"+realGit+"' \"$@\"\n", 0o755)
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return hit
}

// TestIsolationCopyIgnoreRules_CountOnlyBaseRules: only rules present at the
// base decide; helper-added rules never do (FR-012).
func TestIsolationCopyIgnoreRules_CountOnlyBaseRules(t *testing.T) {
	t.Run("base-ignored trees stay clean even with an added inner rule", func(t *testing.T) {
		rig := ignRowCopy(t, "node_modules/\ndist/\n")
		// Helper-added tree under a base-ignored path, carrying its own
		// added ignore rule and untracked files.
		rigCPMkdir(t, filepath.Join(rig.copy, "node_modules", "pkg"))
		rigCPWrite(t, filepath.Join(rig.copy, "node_modules", "pkg", ".gitignore"), "*\n", 0o644)
		rigCPWrite(t, filepath.Join(rig.copy, "node_modules", "pkg", "index.js"), "m", 0o644)
		rigCPMkdir(t, filepath.Join(rig.copy, "dist"))
		rigCPWrite(t, filepath.Join(rig.copy, "dist", "bundle.js"), "b", 0o644)

		if ignRowCheck(t, rig) {
			t.Fatalf("the check reports CHANGED for a copy whose only new files sit under base-ignored paths " +
				"(node_modules/, dist/ committed at the base); base rules hide the files there, so the copy " +
				"is clean")
		}
		res, err := RemoveChildCopy(context.Background(), rig.src, rig.copy, rig.branch, rig.base)
		if err != nil || res.PartlyRemoved {
			t.Fatalf("removal of the clean copy = %+v, %v; want the folder removed", res, err)
		}
		if _, statErr := os.Lstat(rig.copy); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("the clean copy folder is still there: %v", statErr)
		}
	})

	t.Run("a rule the helper added cannot hide its own new report", func(t *testing.T) {
		rig := ignRowCopy(t, "")
		// The helper adds a top-level ignore rule and an untracked report:
		// without the rule the report shows, so the copy is changed and stays.
		rigCPWrite(t, filepath.Join(rig.copy, ".gitignore"), "*\n", 0o644)
		rigCPWrite(t, filepath.Join(rig.copy, "report.txt"), "helper wrote this", 0o644)

		if !ignRowCheck(t, rig) {
			t.Fatalf("the check reports CLEAN for a copy whose helper hid its own untracked report.txt behind a " +
				"NEW .gitignore ('*') it added; a rule the helper added does not count, the " +
				"copy is changed and is kept, never removed by a self-added rule")
		}
	})

	t.Run("a rule the helper added in a subfolder cannot hide a file further down", func(t *testing.T) {
		rig := ignRowCopy(t, "")
		rigCPMkdir(t, filepath.Join(rig.copy, "sub"))
		// The new rule file hides itself too, so only the base-rule comparison
		// can see it; sub/ also holds a tracked file from the base.
		rigCPWrite(t, filepath.Join(rig.copy, "sub", ".gitignore"), "deep/\n.gitignore\n", 0o644)
		rigCPMkdir(t, filepath.Join(rig.copy, "sub", "deep"))
		rigCPWrite(t, filepath.Join(rig.copy, "sub", "deep", "secret.txt"), "helper wrote this", 0o644)

		if !ignRowCheck(t, rig) {
			t.Fatalf("the check reports CLEAN for a copy whose helper hid sub/deep/secret.txt behind a NEW " +
				"subfolder rule (sub/.gitignore); a rule the helper added, at any folder depth, does " +
				"not count; the copy is changed and is kept")
		}
	})

	t.Run("an entry the helper added to the copy's info/exclude hides nothing", func(t *testing.T) {
		rig := ignRowCopy(t, "")
		info := filepath.Join(rig.copy, ".git", "info")
		rigCPMkdir(t, info)
		rigCPWrite(t, filepath.Join(info, "exclude"), "report.txt\n", 0o644)
		rigCPWrite(t, filepath.Join(rig.copy, "report.txt"), "helper wrote this", 0o644)

		if !ignRowCheck(t, rig) {
			t.Fatalf("the check reports CLEAN for a report.txt hidden only by the copy's .git/info/exclude; want changed")
		}
	})

	// Each row fails one git step of the ignore decision; the only new file is
	// base-ignored, so without the fault the copy would be clean and removed.
	for _, step := range []string{"check-ignore", "cat-file"} {
		t.Run("a failing "+step+" keeps the copy", func(t *testing.T) {
			rig := ignRowCopy(t, "node_modules/\n")
			rigCPMkdir(t, filepath.Join(rig.copy, "node_modules"))
			rigCPWrite(t, filepath.Join(rig.copy, "node_modules", "index.js"), "m", 0o644)
			ignRowFetch(t, rig)
			hit := ignRowFailingGit(t, step)

			changed, err := CheckChildCopy(context.Background(), rig.src, rig.copy, rig.branch, rig.base)
			if _, statErr := os.Stat(hit); statErr != nil {
				t.Fatalf("instrument: the check never ran git %s, so the fault was not reached: %v", step, statErr)
			}
			if err == nil && !changed {
				t.Fatalf("the check reports CLEAN although git %s failed; an undecided ignore check keeps the copy", step)
			}
			res, rerr := RemoveChildCopy(context.Background(), rig.src, rig.copy, rig.branch, rig.base)
			if rerr == nil || res.PartlyRemoved {
				t.Fatalf("removal = %+v, %v; want a refusal that keeps the folder", res, rerr)
			}
			if _, statErr := os.Stat(filepath.Join(rig.copy, "node_modules", "index.js")); statErr != nil {
				t.Fatalf("the copy was not kept: %v", statErr)
			}
		})
	}
}

// TestIsolationCopyCheck_CleanCopyNeedsNoBranchInTheProject: on the clean
// path there is no takeover fetch and the source never gains a branch (spec
// FR-012, SC-004, presence table "no fetch happens on the clean path"). A
// copy the helper did not change must be decided clean and removed without
// the project ever having had its branch.
func TestIsolationCopyCheck_CleanCopyNeedsNoBranchInTheProject(t *testing.T) {
	rig := ignRowCopy(t, "")

	res, err := RemoveChildCopy(context.Background(), rig.src, rig.copy, rig.branch, rig.base)
	if err != nil {
		t.Fatalf("removal of an untouched copy that was never fetched: %v (result %+v); want it decided clean and removed", err, res)
	}
	if _, statErr := os.Lstat(rig.copy); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the clean copy folder is still there: %v", statErr)
	}
	if rigCPSourceHasBranch(t, rig.src, rig.branch) {
		t.Fatalf("the source has branch %s on the clean path", rig.branch)
	}
}

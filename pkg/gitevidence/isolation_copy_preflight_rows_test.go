// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979, the complete-copy design (spec FR-012, FR-029; scenarios "A rigged
// copy runs nothing during Omnipus's fetch, check and removal" and
// "Alternates or links in the copy are refused before the fetch"). An
// isolated helper works in a complete copy with its own .git. These rows pin:
//
//   - a rigged copy (a program in core.fsmonitor, a filter and
//     core.hooksPath, its own hooks, a nested repository with its own config)
//     runs NOTHING of that rig during the engine's takeover fetch,
//     changed-or-not check and removal attempt; a nested repository counts as
//     changed, so the copy stays.
//   - objects/info/alternates in the copy, a link inside the copy's objects/,
//     or the copy's .git being a link or a file: no fetch, the copy is kept,
//     the check never says "clean".
//
// Every rig uses real git and a marker-file program (a script appending one
// line to a marker file); nothing destructive is executed. Each row first
// proves its instrument: the rig can fire, or a plain fetch from the rigged
// shape succeeds, so a refusal is the engine's own and not a broken fixture.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// rigCPGit runs real git with an isolated config in dir.
func rigCPGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func rigCPWrite(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

func rigCPMkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", path, err)
	}
}

// rigCPMarkerProgram writes the marker-file program: a shell script that
// appends one "fired" line to the marker file it is compiled against. It
// returns the script's path.
func rigCPMarkerProgram(t *testing.T, binDir, markerFile string) string {
	t.Helper()
	rigCPMkdir(t, binDir)
	script := filepath.Join(binDir, "rigcp-marker-program.sh")
	rigCPWrite(t, script,
		"#!/bin/sh\nprintf 'fired\\n' >> "+markerFile+"\nexit 0\n", 0o755)
	return script
}

func rigCPMarkerLines(t *testing.T, markerFile string) int {
	t.Helper()
	body, err := os.ReadFile(markerFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return 0
		}
		t.Fatalf("read marker %s: %v", markerFile, err)
	}
	return strings.Count(string(body), "fired")
}

// rigCPCopyShape is one rigged complete copy: a plain repository folder with
// its own .git (the new design's create), carrying every rig the scenario
// names.
type rigCPCopyShape struct {
	src        string
	copy       string
	marker     string
	nested     string
	nestedGrit string
	branch     string
	head       string
}

// rigCPCompleteCopy builds the new design's copy shape: `git init` in the
// copy folder, its one link to the source's objects, the recorded base set
// up, the copy's own branch at that base, origin URL and user identity
// copied — and then rigs
// it: core.fsmonitor, a filter and core.hooksPath each point at the
// marker-file program, hooks/ carries hooks, and the work tree holds a
// nested repository with its own rigged config.
func rigCPCompleteCopy(t *testing.T, workDir string) rigCPCopyShape {
	t.Helper()
	base := filepath.Join(workDir, "rigcp-rig")
	src := filepath.Join(base, "src")
	rigCPMkdir(t, src)
	rigCPGit(t, src, "init", "-q", "-b", "main")
	rigCPWrite(t, filepath.Join(src, "seed.txt"), "seed", 0o644)
	rigCPGit(t, src, "add", "-A")
	rigCPGit(t, src, "commit", "-q", "-m", "seed")
	head := rigCPGit(t, src, "rev-parse", "HEAD")

	marker := filepath.Join(base, "rigcp-marker.txt")
	program := rigCPMarkerProgram(t, filepath.Join(base, "bin"), marker)

	cop := filepath.Join(base, "copy")
	rigCPMkdir(t, cop)
	rigCPGit(t, cop, "init", "-q", "-b", "main")
	projectGit, resolveErr := filepath.EvalSymlinks(filepath.Join(src, ".git"))
	if resolveErr != nil {
		t.Fatal(resolveErr)
	}
	rigCPWrite(t, filepath.Join(cop, ".git", "objects", "info", "alternates"), filepath.Join(projectGit, "objects")+"\n", 0o644)
	rigCPGit(t, cop, "fetch", "-q", src, "main")
	branch := "worktree-rigcp-child-1"
	rigCPGit(t, cop, "checkout", "-q", "-b", branch, "FETCH_HEAD")
	// The design copies the source's origin URL and user name/email.
	rigCPGit(t, cop, "remote", "add", "origin", src)
	rigCPGit(t, cop, "config", "user.name", "t")
	rigCPGit(t, cop, "config", "user.email", "t@example.invalid")

	gitDir := filepath.Join(cop, ".git")
	rigCPGit(t, cop, "config", "core.fsmonitor", program)
	rigCPGit(t, cop, "config", "filter.rigcp.clean", program)
	rigCPGit(t, cop, "config", "filter.rigcp.smudge", program)
	rigCPGit(t, cop, "config", "filter.rigcp.process", program)
	rigCPGit(t, cop, "config", "filter.rigcp.required", "false")
	// A clean filter only runs for paths an attributes file declares: without
	// this line the canary's git add -A would never invoke the filter and the
	// instrument proof would be dead on arrival.
	rigCPWrite(t, filepath.Join(cop, ".gitattributes"), "* filter=rigcp\n", 0o644)
	// Hooks: the default hooks folder carries hooks that would write the
	// marker if any engine call ever ran one.
	hooks := filepath.Join(gitDir, "hooks")
	rigCPMkdir(t, hooks)
	for _, hook := range []string{"pre-commit", "post-index-change", "reference-transaction"} {
		rigCPWrite(t, filepath.Join(hooks, hook), "#!/bin/sh\nprintf 'fired\\n' >> "+marker+"\nexit 0\n", 0o755)
	}
	rigCPGit(t, cop, "config", "core.hooksPath", hooks)

	// A nested repository with its own rigged config (a nested repository
	// counts as changed: the copy stays).
	nested := filepath.Join(cop, "nested")
	rigCPMkdir(t, nested)
	rigCPGit(t, nested, "init", "-q")
	rigCPGit(t, nested, "config", "core.fsmonitor", program)
	nestedGrit := filepath.Join(nested, ".git")

	return rigCPCopyShape{
		src: src, copy: cop, marker: marker, nested: nested,
		nestedGrit: nestedGrit, branch: branch, head: head,
	}
}

// rigCPCanary proves the rig can fire: one unarmoured git call that runs
// the clean filter must grow the marker file. A rig that cannot fire
// proves nothing about the armour.
func rigCPCanary(t *testing.T, rig rigCPCopyShape) {
	t.Helper()
	before := rigCPMarkerLines(t, rig.marker)
	rigCPWrite(t, filepath.Join(rig.copy, "canary.txt"), "canary", 0o644)
	// The marker is a one-shot clean filter, not a long-running packet
	// protocol filter. Select clean explicitly, and stage only the canary:
	// the deliberately empty nested repository must not break the fixture.
	rigCPGit(t, rig.copy, "-c", "filter.rigcp.process=", "add", "--", "canary.txt")
	after := rigCPMarkerLines(t, rig.marker)
	if after <= before {
		t.Fatalf("the rig is dead: an unarmoured git add -A with a clean filter did not run the marker program (%d -> %d lines); the instrument cannot see the failure it exists to catch", before, after)
	}
}

// --- a rigged copy runs nothing during the engine's own git calls ------------

// rigCPSourceHasBranch reports whether the source repository has branch.
func rigCPSourceHasBranch(t *testing.T, src, branch string) bool {
	t.Helper()
	return rigCPGit(t, src, "for-each-ref", "--format=%(refname)", "refs/heads/"+branch) != ""
}

// TestIsolationCopyEndOfRun_RiggedCopyRunsNothingDuringEngineGitCalls pins
// the changed-or-not check alone: it reports the rigged copy as changed and
// runs none of the rig.
func TestIsolationCopyEndOfRun_RiggedCopyRunsNothingDuringEngineGitCalls(t *testing.T) {
	rig := rigCPCompleteCopy(t, t.TempDir())
	rigCPCanary(t, rig)
	if err := FetchChildCopy(context.Background(), rig.src, rig.copy, rig.branch); err != nil {
		t.Fatalf("takeover fetch from the rigged but plain copy: %v", err)
	}
	fired := rigCPMarkerLines(t, rig.marker)

	changed, err := CheckChildCopy(context.Background(), rig.src, rig.copy, rig.branch, rig.head)
	if err != nil {
		t.Fatalf("CheckChildCopy on a rigged copy: %v", err)
	}
	if !changed {
		t.Fatalf("changed = false, want true: the copy holds untracked files and a nested repository")
	}
	if got := rigCPMarkerLines(t, rig.marker); got != fired {
		t.Fatalf("the engine's check ran part of the rig: marker has %d lines, want %d", got, fired)
	}

	// A nested repository decides "changed" on its own, before any file is
	// compared. Move it out of the copy (inside this test's own temporary
	// folder) so that the file comparison itself runs against the rig.
	if moveErr := os.Rename(rig.nested, filepath.Join(filepath.Dir(rig.copy), "rigcp-nested-moved")); moveErr != nil {
		t.Fatalf("move the nested repository: %v", moveErr)
	}
	changed, err = CheckChildCopy(context.Background(), rig.src, rig.copy, rig.branch, rig.head)
	if err != nil || !changed {
		t.Fatalf("file comparison of the rigged copy = changed %v, err %v; want changed (untracked files)", changed, err)
	}
	if got := rigCPMarkerLines(t, rig.marker); got != fired {
		t.Fatalf("the engine's file comparison ran part of the rig: marker has %d lines, want %d", got, fired)
	}
}

// TestIsolationCopyEndOfRun_FetchCheckRemoveRunNothingFromRiggedCopy covers
// the whole end of a run: takeover fetch, check and removal attempt run
// nothing from the rigged copy, and the changed copy is kept.
func TestIsolationCopyEndOfRun_FetchCheckRemoveRunNothingFromRiggedCopy(t *testing.T) {
	rig := rigCPCompleteCopy(t, t.TempDir())
	rigCPCanary(t, rig)
	fired := rigCPMarkerLines(t, rig.marker)

	if err := FetchChildCopy(context.Background(), rig.src, rig.copy, rig.branch); err != nil {
		t.Fatalf("takeover fetch from the rigged but plain copy: %v", err)
	}
	if got := rigCPGit(t, rig.src, "rev-parse", "refs/heads/"+rig.branch); got != rig.head {
		t.Fatalf("fetched branch tip = %s, want %s", got, rig.head)
	}
	changed, err := CheckChildCopy(context.Background(), rig.src, rig.copy, rig.branch, rig.head)
	if err != nil || !changed {
		t.Fatalf("CheckChildCopy = changed %v, err %v; want changed", changed, err)
	}
	res, err := RemoveChildCopy(context.Background(), rig.src, rig.copy, rig.branch, rig.head)
	if err == nil || res.PartlyRemoved {
		t.Fatalf("removal of a changed copy = %+v, %v; want a refusal that removes nothing", res, err)
	}
	if _, statErr := os.Stat(filepath.Join(rig.copy, "canary.txt")); statErr != nil {
		t.Fatalf("the changed copy was not kept: %v", statErr)
	}
	if got := rigCPMarkerLines(t, rig.marker); got != fired {
		t.Fatalf("fetch, check or removal ran part of the rig: marker has %d lines, want %d", got, fired)
	}
}

// TestIsolationCopyEndOfRun_NestedRepositoryUnderAnIgnoredFolderIsChanged:
// a nested repository counts as changed even where nothing else would show
// it (spec FR-012).
func TestIsolationCopyEndOfRun_NestedRepositoryUnderAnIgnoredFolderIsChanged(t *testing.T) {
	rig := ignRowCopy(t, "node_modules/\n")
	nested := filepath.Join(rig.copy, "node_modules", "rigcp-nested")
	rigCPMkdir(t, nested)
	rigCPGit(t, nested, "init", "-q")

	if !ignRowCheck(t, rig) {
		t.Fatalf("changed = false for a copy holding a nested repository at %s; a nested repository counts as changed", nested)
	}
}

// --- fetch preflight: alternates, links, .git shapes -------------------------

// rigCPRefusedShape builds an engine-made copy holding one commit, applies
// rig to it, proves a plain fetch from the rigged shape would succeed, and
// then requires the engine to refuse: no branch in the source, the check
// never "clean", removal removes nothing.
func rigCPRefusedShape(t *testing.T, rig func(t *testing.T, r ignRowShape)) {
	t.Helper()
	r := ignRowCopy(t, "")
	rigCPWrite(t, filepath.Join(r.copy, "work.txt"), "helper work", 0o644)
	rigCPGit(t, r.copy, "add", "-A")
	rigCPGit(t, r.copy, "commit", "-q", "-m", "work")
	rig(t, r)

	probe := filepath.Join(t.TempDir(), "rigcp-probe.git")
	rigCPMkdir(t, probe)
	rigCPGit(t, probe, "init", "-q", "--bare")
	rigCPGit(t, probe, "fetch", "-q", filepath.Join(r.copy, ".git"), "refs/heads/"+r.branch+":refs/heads/"+r.branch)

	err := FetchChildCopy(context.Background(), r.src, r.copy, r.branch)
	if !errors.Is(err, ErrCopyUnsafe) {
		t.Fatalf("FetchChildCopy error = %v, want ErrCopyUnsafe: an unsafe copy is never fetched from", err)
	}
	if rigCPSourceHasBranch(t, r.src, r.branch) {
		t.Fatalf("the source gained branch %s from an unsafe copy", r.branch)
	}
	if changed, checkErr := CheckChildCopy(context.Background(), r.src, r.copy, r.branch, r.base); checkErr == nil {
		t.Fatalf("CheckChildCopy decided (changed=%v) on an unsafe copy, want an error", changed)
	}
	res, err := RemoveChildCopy(context.Background(), r.src, r.copy, r.branch, r.base)
	if err == nil || res.PartlyRemoved {
		t.Fatalf("removal of an unsafe copy = %+v, %v; want a refusal that removes nothing", res, err)
	}
	if body, readErr := os.ReadFile(filepath.Join(r.copy, "work.txt")); readErr != nil || string(body) != "helper work" {
		t.Fatalf("the unsafe copy was not kept as it was: %q, %v", body, readErr)
	}
}

// TestIsolationCopyFetchPreflight_ForeignObjectLinksRefuseFetch drives the
// shapes FR-029 forbids.
func TestIsolationCopyFetchPreflight_ForeignObjectLinksRefuseFetch(t *testing.T) {
	t.Run("objects/info/alternates in the copy", func(t *testing.T) {
		rigCPRefusedShape(t, func(t *testing.T, r ignRowShape) {
			// Another repository holding the same history: plain git can still
			// read the copy through it, the engine must refuse it.
			other := r.src + "-other"
			rigCPGit(t, filepath.Dir(r.src), "clone", "-q", "--bare", "--no-hardlinks", r.src, other)
			info := filepath.Join(r.copy, ".git", "objects", "info")
			rigCPMkdir(t, info)
			rigCPWrite(t, filepath.Join(info, "alternates"), filepath.Join(other, "objects")+"\n", 0o644)
		})
	})

	t.Run("a link inside the copy's objects/", func(t *testing.T) {
		rigCPRefusedShape(t, func(t *testing.T, r ignRowShape) {
			link := filepath.Join(r.copy, ".git", "objects", "rigcp-link")
			if err := os.Symlink(filepath.Join(r.src, ".git", "objects"), link); err != nil {
				t.Fatalf("symlink: %v", err)
			}
		})
	})

	t.Run(".git is a symlink", func(t *testing.T) {
		rigCPRefusedShape(t, func(t *testing.T, r ignRowShape) {
			moved := filepath.Join(filepath.Dir(r.copy), "rigcp-moved.git")
			if err := os.Rename(filepath.Join(r.copy, ".git"), moved); err != nil {
				t.Fatalf("move .git: %v", err)
			}
			if err := os.Symlink(moved, filepath.Join(r.copy, ".git")); err != nil {
				t.Fatalf("symlink .git: %v", err)
			}
		})
	})

	t.Run(".git is a plain file", func(t *testing.T) {
		rigCPRefusedShape(t, func(t *testing.T, r ignRowShape) {
			moved := filepath.Join(filepath.Dir(r.copy), "rigcp-moved.git")
			if err := os.Rename(filepath.Join(r.copy, ".git"), moved); err != nil {
				t.Fatalf("move .git: %v", err)
			}
			rigCPWrite(t, filepath.Join(r.copy, ".git"), "gitdir: "+moved+"\n", 0o644)
		})
	})
}

// TestIsolationCopyTakeover_FailedFetchLeavesNoBranchAndKeepsTheCopy: a
// fetch that fails reports an error, brings nothing into the project and
// leaves the copy (spec US-3, "a failed fetch is reported").
func TestIsolationCopyTakeover_FailedFetchLeavesNoBranchAndKeepsTheCopy(t *testing.T) {
	r := ignRowCopy(t, "")
	// The copy's branch ref no longer names a commit.
	rigCPWrite(t, filepath.Join(r.copy, ".git", "refs", "heads", r.branch), strings.Repeat("1", 40)+"\n", 0o644)

	if err := FetchChildCopy(context.Background(), r.src, r.copy, r.branch); err == nil {
		t.Fatalf("FetchChildCopy succeeded from a branch ref that names no commit")
	}
	if rigCPSourceHasBranch(t, r.src, r.branch) {
		t.Fatalf("the source gained branch %s from a failed fetch", r.branch)
	}
	if _, err := os.Stat(filepath.Join(r.copy, "seed.txt")); err != nil {
		t.Fatalf("the copy was not kept: %v", err)
	}
}

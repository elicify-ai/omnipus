//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979 FR-029: engine git runs no repository-supplied callback. Since git
// 2.54 a hook can also be set in git config (hook.<name>.command and
// hook.<name>.event), which core.hooksPath does not switch off. These rows
// need git 2.54 or newer; OMNIPUS_TEST_NEWER_GIT may name such a git program.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestChildCopyConfigHooks1979(t *testing.T) {
	version := confighook1979UseGit(t)

	t.Run("in_the_project", func(t *testing.T) { confighook1979Row(t, version, "project") })
	t.Run("in_the_copy", func(t *testing.T) { confighook1979Row(t, version, "copy") })
	t.Run("during_a_clean_removal", func(t *testing.T) { confighook1979RemovalRow(t, version) })
}

// confighook1979RemovalRow: removing an unchanged copy, with its branch in the
// project, runs no hook set in the project's or the copy's git config.
func confighook1979RemovalRow(t *testing.T, version string) {
	x := xfer1979New(t)
	x.create(t)
	ctx := context.Background()
	if err := FetchChildCopy(ctx, x.source, x.copyDir, x.branch); err != nil {
		t.Fatalf("setup: hand over the unchanged copy: %v", err)
	}
	if got := x.sourceBranch(t); got != x.base {
		t.Fatalf("setup: project branch %s = %q, want the base %s", x.branch, got, x.base)
	}
	markers := map[string]string{}
	for side, repo := range map[string]string{"project": x.source, "copy": x.copyDir} {
		marker := filepath.Join(x.ws, "removal-hook-"+side)
		prog := filepath.Join(x.ws, "removal-hook-"+side+".sh")
		script := "#!/bin/sh\necho \"$*\" >> '" + marker + "'\nexit 0\n"
		if err := os.WriteFile(prog, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		x.run(t, repo, "config", "hook.probe.command", prog)
		for _, event := range []string{"reference-transaction", "post-index-change", "post-checkout", "pre-auto-gc"} {
			x.run(t, repo, "config", "--add", "hook.probe.event", event)
		}
		// Positive control: this git runs the hook when that repository is used
		// on purpose.
		x.run(t, repo, "update-ref", "refs/probe/control", "HEAD")
		x.run(t, repo, "update-ref", "-d", "refs/probe/control")
		if !xfer1979Ran(t, marker) {
			t.Fatalf("setup: the hook set in the %s's git config did not run with %s", side, version)
		}
		xfer1979Reset(t, marker)
		markers[side] = marker
	}
	head := x.run(t, x.source, "rev-parse", "HEAD")

	res, err := RemoveChildCopy(ctx, x.source, x.copyDir, x.branch, x.base)
	if err != nil || res.PartlyRemoved {
		t.Errorf("removal = %+v, %v; want the folder removed", res, err)
	}
	for side, marker := range markers {
		if xfer1979Ran(t, marker) {
			t.Errorf("the %s's hook ran during the removal", side)
		}
	}
	if _, statErr := os.Lstat(x.copyDir); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("the copy folder is still there (%v)", statErr)
	}
	// A clean end is a folder deletion only: the project's branch stays.
	if got := x.sourceBranch(t); got != x.base {
		t.Errorf("project branch %s = %q, want it left at %s", x.branch, got, x.base)
	}
	if got := x.run(t, x.source, "rev-parse", "HEAD"); got != head {
		t.Errorf("project HEAD moved from %s to %s", head, got)
	}
}

// confighook1979UseGit puts the git named by OMNIPUS_TEST_NEWER_GIT first on
// PATH, when set, and returns the version line of the git the rows run with.
// With an older git the rows are skipped, except where OMNIPUS_CUT_CHECK=1,
// which fails them so that they cannot go unrun there (#1979 FR-029).
func confighook1979UseGit(t *testing.T) string {
	t.Helper()
	if prog := os.Getenv("OMNIPUS_TEST_NEWER_GIT"); prog != "" {
		dir := t.TempDir()
		script := "#!/bin/sh\nexec '" + prog + "' \"$@\"\n"
		if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	out, err := exec.Command("git", "--version").Output()
	if err != nil {
		t.Fatalf("git --version: %v", err)
	}
	version := strings.TrimSpace(string(out))
	t.Logf("rows run with %s", version)
	m := regexp.MustCompile(`git version (\d+)\.(\d+)`).FindStringSubmatch(version)
	if m == nil {
		t.Fatalf("cannot read the git version from %q", version)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	if major < 2 || (major == 2 && minor < 54) {
		if os.Getenv("OMNIPUS_CUT_CHECK") == "1" {
			t.Fatalf("found %s, need git 2.54 or newer: hooks set in git config need it, and OMNIPUS_CUT_CHECK=1 requires this row to run (#1979 FR-029)", version)
		}
		t.Skipf("SKIPPED, not passed: with %s this row proves nothing; hooks set in git config need git 2.54 or newer (#1979 FR-029)", version)
	}
	return version
}

func confighook1979Row(t *testing.T, version, side string) {
	x := xfer1979New(t)
	marker := filepath.Join(x.ws, "hook-ran-"+side)
	prog := filepath.Join(x.ws, "hook-"+side+".sh")
	script := "#!/bin/sh\necho \"$*\" >> '" + marker + "'\nexit 0\n"
	if err := os.WriteFile(prog, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	plant := func(repo string) {
		x.run(t, repo, "config", "hook.probe.command", prog)
		for _, event := range []string{"reference-transaction", "post-index-change", "post-checkout", "pre-auto-gc"} {
			x.run(t, repo, "config", "--add", "hook.probe.event", event)
		}
	}
	repo := x.source
	if side == "copy" {
		repo = x.copyDir
	}
	// Positive control: this git runs the hook when the planted repository is
	// used on purpose.
	control := func() {
		x.run(t, repo, "update-ref", "refs/probe/control", "HEAD")
		x.run(t, repo, "update-ref", "-d", "refs/probe/control")
		if !xfer1979Ran(t, marker) {
			t.Fatalf("setup: the hook set in git config did not run with %s", version)
		}
		xfer1979Reset(t, marker)
	}

	if side == "project" {
		plant(x.source)
		control()
	}
	x.create(t)
	if xfer1979Ran(t, marker) {
		t.Errorf("the hook ran while the copy was created")
		xfer1979Reset(t, marker)
	}
	if side == "copy" {
		plant(x.copyDir)
		control()
	}

	// The full check of an unchanged copy (no commit yet).
	ctx := context.Background()
	changed, err := CheckChildCopy(ctx, x.source, x.copyDir, x.branch, x.base)
	if err != nil || changed {
		t.Errorf("check of the unchanged copy = changed %t, error %v; want unchanged", changed, err)
	}
	if xfer1979Ran(t, marker) {
		t.Errorf("the hook ran during the end-of-copy check")
		xfer1979Reset(t, marker)
	}

	tip := x.helperCommit(t, "helper.txt")
	xfer1979Reset(t, marker)
	res := x.handBack()
	if xfer1979Ran(t, marker) {
		t.Errorf("the hook ran while the work was taken back (hand-back: %+v)", res)
	}
	if got := x.sourceBranch(t); got != tip {
		t.Errorf("project branch %s = %q, want the helper commit %s", x.branch, got, tip)
	}
}

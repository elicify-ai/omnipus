//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979 child copies: creating a copy and taking its branch back run nothing
// that the project's or the copy's git settings name, and take only the
// helper's own commits. Oracles: spec
// "delegation-isolated-workspace-spec.md" FR-029 and the engine git rule of
// its integration boundaries ("Engine git operations never execute anything a
// repository supplies"), and FR-013 (the branch arrives at a changed end).
// The copy is made and handed back without a git transfer command between
// project and copy (#1979).

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const xfer1979Helper = "helper-1979"

// xfer1979Fixture is a workspace-shaped layout: the project under work/ and
// the copy under children/. git is the real program, resolved before any row
// changes PATH, so that setup commands never go through a recorder.
type xfer1979Fixture struct {
	ws      string
	source  string
	copyDir string
	branch  string
	base    string
	git     string
}

func TestChildCopyTransfer1979(t *testing.T) {
	t.Run("hand_back_delivers_the_helper_commits", xfer1979ControlRow)
	t.Run("project_settings_run_nothing", xfer1979ProjectRows)
	t.Run("copy_settings_run_nothing", xfer1979CopyRows)
	t.Run("address_rewrite_brings_nothing_from_another_project", xfer1979RewriteRow)
	t.Run("no_transfer_command_between_project_and_copy", xfer1979NoTransferCommandRow)
	t.Run("unreadable_copy_settings", xfer1979UnreadableSettingsRows)
}

// Rows e: no engine git call reads the copy's settings (FR-029). The copy's
// .git/config is made unreadable for git, so any read of it fails by itself;
// the hand-back and the removal still work.
func xfer1979UnreadableSettingsRows(t *testing.T) {
	t.Run("changed_copy_is_handed_back", func(t *testing.T) {
		x := xfer1979New(t)
		x.create(t)
		tip := x.helperCommit(t, "helper.txt")
		x.breakCopyConfig(t)

		xfer1979Delivered(t, x, x.handBack(), tip)
	})
	t.Run("unchanged_copy_is_checked_and_removed", func(t *testing.T) {
		x := xfer1979New(t)
		x.create(t)
		ctx := context.Background()
		// The unchanged copy's branch is in the project; removal leaves it.
		if err := FetchChildCopy(ctx, x.source, x.copyDir, x.branch); err != nil {
			t.Fatalf("setup: hand over the unchanged copy: %v", err)
		}
		if got := x.sourceBranch(t); got != x.base {
			t.Fatalf("setup: project branch %s = %q, want the base %s", x.branch, got, x.base)
		}
		head := x.run(t, x.source, "rev-parse", "HEAD")
		x.breakCopyConfig(t)

		if changed, err := CheckChildCopy(ctx, x.source, x.copyDir, x.branch, x.base); err != nil || changed {
			t.Errorf("check of the unchanged copy = changed %t, error %v; want unchanged", changed, err)
		}
		res, err := RemoveChildCopy(ctx, x.source, x.copyDir, x.branch, x.base)
		if err != nil || res.PartlyRemoved {
			t.Errorf("removal = %+v, %v; want the folder removed", res, err)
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
	})
}

// breakCopyConfig leaves the copy's settings unreadable for git, and shows
// that plain git in the copy can no longer run.
func (x xfer1979Fixture) breakCopyConfig(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(x.copyDir, ".git", "config"), []byte("[core\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := x.runErr(x.copyDir, "rev-parse", "HEAD"); err == nil {
		t.Fatalf("setup: plain git read the broken settings: %s", out)
	}
}

// xfer1979Delivered requires a successful hand-back of the helper's commit tip.
func xfer1979Delivered(t *testing.T, x xfer1979Fixture, res xfer1979HandBack, tip string) {
	t.Helper()
	if res.checkErr != nil || res.fetchErr != nil || res.outsideErr != nil || !res.changed || res.outside {
		t.Errorf("hand-back = %+v, want changed, handed over, nothing outside the branch", res)
	}
	if got := x.sourceBranch(t); got != tip {
		t.Errorf("project branch %s = %q, want the helper's commit %s", x.branch, got, tip)
	}
}

// xfer1979Snapshot is every file and link under dir, by relative path.
func xfer1979Snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, linkErr := os.Readlink(p)
			files[rel] = "link to " + target
			return linkErr
		}
		data, err := os.ReadFile(p)
		files[rel] = string(data)
		return err
	})
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	return files
}

func xfer1979New(t *testing.T) xfer1979Fixture {
	t.Helper()
	// The engine's git reads the person's settings from HOME and
	// XDG_CONFIG_HOME; both point at an empty folder.
	person := t.TempDir()
	t.Setenv("HOME", person)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(person, ".config"))
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("installed git is required: %v", err)
	}
	ws := t.TempDir()
	x := xfer1979Fixture{
		ws:      ws,
		source:  filepath.Join(ws, "work", "project"),
		copyDir: filepath.Join(ws, "children", xfer1979Helper),
		branch:  ChildCopyBranch(xfer1979Helper),
		git:     gitPath,
	}
	if err = os.MkdirAll(x.source, 0o700); err != nil {
		t.Fatal(err)
	}
	x.run(t, x.source, "init", "-q", "-b", "main")
	writeFile(t, x.source, "a.txt", "alpha\n")
	writeFile(t, x.source, ".gitattributes", "*.txt filter=probe\n")
	x.run(t, x.source, "add", "-A")
	x.run(t, x.source, "commit", "-q", "-m", "first")
	writeFile(t, x.source, "b.txt", "beta\n")
	x.run(t, x.source, "add", "-A")
	x.run(t, x.source, "commit", "-q", "-m", "second")
	x.base = x.run(t, x.source, "rev-parse", "HEAD")
	return x
}

func (x xfer1979Fixture) runErr(dir string, args ...string) (string, error) {
	cmd := exec.Command(x.git, append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.invalid")
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (x xfer1979Fixture) run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := x.runErr(dir, args...)
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return out
}

func (x xfer1979Fixture) create(t *testing.T) {
	t.Helper()
	if err := CreateChildCopy(context.Background(), x.source, x.copyDir, x.branch, x.base); err != nil {
		t.Fatalf("setup: create the copy: %v", err)
	}
}

// helperCommit commits one new file in the copy, as the helper would.
func (x xfer1979Fixture) helperCommit(t *testing.T, name string) string {
	t.Helper()
	writeFile(t, x.copyDir, name, "helper work "+name+"\n")
	x.run(t, x.copyDir, "add", "--", name)
	x.run(t, x.copyDir, "commit", "-q", "-m", name)
	return x.run(t, x.copyDir, "rev-parse", "HEAD")
}

// sourceBranch is the commit the project's copy branch names, "" when the
// project has no such branch.
func (x xfer1979Fixture) sourceBranch(t *testing.T) string {
	t.Helper()
	out, err := x.runErr(x.source, "rev-parse", "-q", "--verify", "refs/heads/"+x.branch)
	if err == nil {
		return out
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 && out == "" {
		return ""
	}
	t.Fatalf("read the project's branch: %v\n%s", err, out)
	return ""
}

type xfer1979HandBack struct {
	changed, outside               bool
	checkErr, fetchErr, outsideErr error
}

func (r xfer1979HandBack) String() string {
	return fmt.Sprintf("changed=%t outside=%t, check error: %v, hand-over error: %v, outside-branch error: %v",
		r.changed, r.outside, r.checkErr, r.fetchErr, r.outsideErr)
}

// handBack takes the helper's work back in the order the run end uses
// (pkg/agent/isolation_end.go::settleIsolationCopy): check, hand-over,
// then whether work stayed outside the branch.
func (x xfer1979Fixture) handBack() xfer1979HandBack {
	ctx := context.Background()
	var res xfer1979HandBack
	res.changed, res.checkErr = CheckChildCopy(ctx, x.source, x.copyDir, x.branch, x.base)
	res.fetchErr = FetchChildCopy(ctx, x.source, x.copyDir, x.branch)
	if res.fetchErr == nil {
		res.outside, res.outsideErr = WorkOutsideBranchSince(ctx, x.source, x.copyDir, x.branch, x.base)
	}
	return res
}

// xfer1979Program writes a program that records every run in a marker file
// and checks that the program itself runs.
func xfer1979Program(t *testing.T) (prog, marker string) {
	t.Helper()
	dir := t.TempDir()
	marker = filepath.Join(dir, "ran")
	prog = filepath.Join(dir, "program.sh")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\necho ran >> '"+marker+"'\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	_ = exec.Command(prog).Run() // exits 1 on purpose
	if !xfer1979Ran(t, marker) {
		t.Fatal("setup: the recording program does not record a run")
	}
	xfer1979Reset(t, marker)
	return prog, marker
}

func xfer1979Ran(t *testing.T, marker string) bool {
	t.Helper()
	data, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(data) > 0
}

func xfer1979Reset(t *testing.T, marker string) {
	t.Helper()
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Row d: the ordinary hand-back keeps working.
func xfer1979ControlRow(t *testing.T) {
	x := xfer1979New(t)
	x.create(t)
	// #1979: the copy holds one line naming the project's objects folder,
	// and no packed history of its own.
	ccWantOneHistoryLink(t, x.source, x.copyDir)
	first := x.helperCommit(t, "one.txt")
	second := x.helperCommit(t, "two.txt")
	headBefore := x.run(t, x.source, "rev-parse", "HEAD")

	res := x.handBack()
	if res.checkErr != nil || res.fetchErr != nil || res.outsideErr != nil || !res.changed || res.outside {
		t.Fatalf("hand-back = %+v, want changed, handed over, nothing outside the branch", res)
	}
	if got := x.sourceBranch(t); got != second {
		t.Fatalf("project branch %s = %q, want the helper's last commit %s", x.branch, got, second)
	}
	want := second + "\n" + first
	if got := x.run(t, x.source, "rev-list", x.base+".."+x.branch); got != want {
		t.Fatalf("commits on %s after the base = %q, want %q", x.branch, got, want)
	}
	if got := x.run(t, x.source, "rev-parse", "HEAD"); got != headBefore {
		t.Fatalf("project HEAD moved from %s to %s", headBefore, got)
	}
	if got := x.run(t, x.source, "status", "--porcelain"); got != "" {
		t.Fatalf("project working files changed: %q", got)
	}
}

// Rows a: a command named by the project's git settings runs neither while
// the copy is created nor while the work is taken back.
func xfer1979ProjectRows(t *testing.T) {
	// #1979: a project that borrows history from another repository is refused
	// when a copy is made, so the setting is also planted after creation.
	alternateRefs := func(t *testing.T, x xfer1979Fixture, prog string) {
		other := filepath.Join(x.ws, "work", "other")
		if err := os.MkdirAll(other, 0o700); err != nil {
			t.Fatal(err)
		}
		x.run(t, other, "init", "-q", "-b", "main")
		writeFile(t, other, "o.txt", "other\n")
		x.run(t, other, "add", "-A")
		x.run(t, other, "commit", "-q", "-m", "other")
		alternates := filepath.Join(x.source, ".git", "objects", "info", "alternates")
		if err := os.WriteFile(alternates, []byte(filepath.Join(other, ".git", "objects")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		x.run(t, x.source, "config", "core.alternateRefsCommand", prog)
	}
	rows := []struct {
		name string
		// plant writes the setting into the project after its commits.
		plant func(t *testing.T, x xfer1979Fixture, prog, marker string)
		// createMayFail: the project cannot give a copy (no complete history, or
		// a storage option copies do not support), so creating one is refused.
		createMayFail bool
		// afterCreate: the setting is planted once the copy exists.
		afterCreate bool
	}{
		{name: "address_rewrite_to_a_helper_command", plant: func(t *testing.T, x xfer1979Fixture, prog, _ string) {
			x.run(t, x.source, "config", "protocol.ext.allow", "always")
			x.run(t, x.source, "config", "url.ext::"+prog+" .insteadOf", filepath.Join(x.ws, "children")+"/")
		}},
		{name: "address_rewrite_to_ssh_with_a_command", plant: func(t *testing.T, x xfer1979Fixture, prog, _ string) {
			x.run(t, x.source, "config", "core.sshCommand", prog)
			x.run(t, x.source, "config", "url.ssh://probe.invalid/.insteadOf", filepath.Join(x.ws, "children")+"/")
		}},
		{name: "address_rewrite_to_git_with_a_proxy_command", plant: func(t *testing.T, x xfer1979Fixture, prog, _ string) {
			x.run(t, x.source, "config", "core.gitProxy", prog)
			x.run(t, x.source, "config", "url.git://probe.invalid/.insteadOf", filepath.Join(x.ws, "children")+"/")
		}},
		{name: "alternate_refs_command", createMayFail: true, plant: func(t *testing.T, x xfer1979Fixture, prog, _ string) {
			alternateRefs(t, x, prog)
		}},
		{name: "alternate_refs_command_planted_after_creation", afterCreate: true,
			plant: func(t *testing.T, x xfer1979Fixture, prog, marker string) {
				alternateRefs(t, x, prog)
				// Control: the setting is live; plain git runs the command.
				_, _ = x.runErr(x.source, "receive-pack", "--advertise-refs", ".")
				xfer1979MustHaveRun(t, marker)
			}},
		{name: "hooks_folder", plant: func(t *testing.T, x xfer1979Fixture, prog, _ string) {
			xfer1979WriteHooks(t, filepath.Join(x.source, ".git", "hooks"), prog,
				"post-checkout", "reference-transaction", "post-index-change")
		}},
		{name: "filter_commands", plant: func(t *testing.T, x xfer1979Fixture, prog, _ string) {
			for _, key := range []string{"filter.probe.clean", "filter.probe.smudge", "filter.probe.process"} {
				x.run(t, x.source, "config", key, prog)
			}
		}},
		{name: "missing_object_with_a_promisor_remote", createMayFail: true, plant: func(t *testing.T, x xfer1979Fixture, prog, marker string) {
			blob := x.run(t, x.source, "rev-parse", "HEAD:a.txt")
			xfer1979RemoveLooseObject(t, x.source, blob)
			xfer1979AddPromisor(t, x, x.source, prog)
			// Control: the setting is live; an ordinary read of the missing
			// object runs the command.
			_, _ = x.runErr(x.source, "cat-file", "-p", blob)
			if !xfer1979Ran(t, marker) {
				t.Fatal("setup: plain git did not run the planted command, so this row would prove nothing")
			}
			xfer1979Reset(t, marker)
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			x := xfer1979New(t)
			prog, marker := xfer1979Program(t)
			if !row.afterCreate {
				row.plant(t, x, prog, marker)
			}

			before := x.run(t, x.source, "for-each-ref") + " " + x.run(t, x.source, "rev-parse", "HEAD")
			createErr := CreateChildCopy(context.Background(), x.source, x.copyDir, x.branch, x.base)
			if xfer1979Ran(t, marker) {
				t.Errorf("a command from the project's git settings ran while the copy was created (create error: %v)", createErr)
			}
			if row.createMayFail {
				// The project cannot give a copy, so creating one is refused and
				// the project stays as it was.
				if createErr == nil {
					t.Error("a copy was created from a project that cannot give one")
				}
				if got := x.run(t, x.source, "for-each-ref") + " " + x.run(t, x.source, "rev-parse", "HEAD"); got != before {
					t.Errorf("project refs = %q, want them unchanged: %q", got, before)
				}
				return
			}
			if createErr != nil {
				t.Fatalf("create the copy: %v", createErr)
			}
			tip := x.helperCommit(t, "helper.txt")
			if row.afterCreate {
				row.plant(t, x, prog, marker)
			}
			xfer1979Reset(t, marker)

			res := x.handBack()
			if xfer1979Ran(t, marker) {
				t.Errorf("a command from the project's git settings ran while the work was taken back (hand-back: %+v)", res)
			}
			xfer1979Delivered(t, x, res, tip)
		})
	}
}

// Rows b: a command named by the copy's git settings (written after the
// helper has worked) does not run when the work is taken back. Each row
// first shows that plain git in the copy does run it. The work still arrives,
// except from the damaged copy, which is refused and left as it was.
func xfer1979CopyRows(t *testing.T) {
	rows := []struct {
		name  string
		plant func(t *testing.T, x xfer1979Fixture, prog, marker string)
		// damaged: the planted copy misses an object of the helper's commit.
		damaged bool
	}{
		{name: "hooks_folder", plant: func(t *testing.T, x xfer1979Fixture, prog, marker string) {
			xfer1979WriteHooks(t, filepath.Join(x.copyDir, ".git", "hooks"), prog, "reference-transaction", "post-index-change")
			_, _ = x.runErr(x.copyDir, "update-ref", "refs/probe/control", "HEAD")
			xfer1979MustHaveRun(t, marker)
		}},
		{name: "filter_commands", plant: func(t *testing.T, x xfer1979Fixture, prog, marker string) {
			x.run(t, x.copyDir, "config", "filter.probe.clean", prog)
			_, _ = x.runErr(x.copyDir, "hash-object", "--path=a.txt", "a.txt")
			xfer1979MustHaveRun(t, marker)
		}},
		{name: "file_system_monitor", plant: func(t *testing.T, x xfer1979Fixture, prog, marker string) {
			x.run(t, x.copyDir, "config", "core.fsmonitor", prog)
			_, _ = x.runErr(x.copyDir, "status", "--porcelain")
			xfer1979MustHaveRun(t, marker)
		}},
		{name: "missing_object_with_a_promisor_remote", damaged: true, plant: func(t *testing.T, x xfer1979Fixture, prog, marker string) {
			blob := x.run(t, x.copyDir, "rev-parse", "HEAD:helper.txt")
			xfer1979RemoveLooseObject(t, x.copyDir, blob)
			xfer1979AddPromisor(t, x, x.copyDir, prog)
			_, _ = x.runErr(x.copyDir, "cat-file", "-p", blob)
			xfer1979MustHaveRun(t, marker)
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			x := xfer1979New(t)
			prog, marker := xfer1979Program(t)
			x.create(t)
			tip := x.helperCommit(t, "helper.txt")
			row.plant(t, x, prog, marker)
			xfer1979Reset(t, marker)
			copyBefore := xfer1979Snapshot(t, x.copyDir)

			res := x.handBack()
			if xfer1979Ran(t, marker) {
				t.Errorf("a command from the copy's git settings ran while the work was taken back (hand-back: %+v)", res)
			}
			if !row.damaged {
				xfer1979Delivered(t, x, res, tip)
				return
			}
			if res.fetchErr == nil {
				t.Errorf("a damaged copy was handed over: %+v", res)
			}
			if got := x.sourceBranch(t); got != "" {
				t.Errorf("project branch %s = %s, want no branch from a damaged copy", x.branch, got)
			}
			if got := xfer1979Snapshot(t, x.copyDir); !maps.Equal(got, copyBefore) {
				t.Errorf("the damaged copy was changed: %d files, was %d", len(got), len(copyBefore))
			}
		})
	}
}

// Row c: an address rewrite in the project's settings that points at another
// local project brings nothing from that project, neither into the copy nor
// into this project.
func xfer1979RewriteRow(t *testing.T) {
	x := xfer1979New(t)
	decoys := t.TempDir()
	// Another local project at the place the rewrite maps the copy to,
	// holding a branch with the copy's name; and one for the project path.
	decoy := filepath.Join(decoys, xfer1979Helper)
	decoyProject := filepath.Join(decoys, "projects", "project")
	foreign := make([]string, 0, 2)
	for i, dir := range []string{decoy, decoyProject} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		x.run(t, dir, "init", "-q", "-b", "main")
		writeFile(t, dir, "foreign.txt", []string{"foreign copy\n", "foreign project\n"}[i])
		x.run(t, dir, "add", "-A")
		x.run(t, dir, "commit", "-q", "-m", "foreign")
		x.run(t, dir, "branch", "-q", x.branch)
		foreign = append(foreign, x.run(t, dir, "rev-parse", "HEAD"))
	}
	x.run(t, x.source, "config", "url."+decoys+"/.insteadOf", filepath.Join(x.ws, "children")+"/")
	x.run(t, x.source, "config", "url."+filepath.Join(decoys, "projects")+"/.insteadOf", filepath.Join(x.ws, "work")+"/")

	x.create(t)
	for _, sha := range foreign {
		if _, err := x.runErr(x.copyDir, "cat-file", "-e", sha); err == nil {
			t.Errorf("the copy holds commit %s of another project", sha)
		}
	}
	tip := x.helperCommit(t, "helper.txt")

	res := x.handBack()
	for _, sha := range foreign {
		if _, err := x.runErr(x.source, "cat-file", "-e", sha); err == nil {
			t.Errorf("commit %s of another project arrived in this project (hand-back: %+v)", sha, res)
		}
	}
	xfer1979Delivered(t, x, res, tip)
}

// #1979: no git transfer command runs between project and copy, neither when
// the copy is created nor when its branch is taken back; the branch still
// arrives. A recording "git" placed first on PATH passes every call on to the
// real program.
func xfer1979NoTransferCommandRow(t *testing.T) {
	x := xfer1979New(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	recorder := "#!/bin/sh\n{ for a in \"$@\"; do printf '%s\\037' \"$a\"; done; printf '\\n'; } >> '" + log + "'\nexec '" + x.git + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(recorder), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if out, err := exec.Command("git", "version").CombinedOutput(); err != nil {
		t.Fatalf("setup: recorder: %v\n%s", err, out)
	}
	if calls := xfer1979Calls(t, log); len(calls) != 1 || xfer1979Subcommand(calls[0]) != "version" {
		t.Fatalf("setup: recorder saw %q, want the one version call", calls)
	}
	reset := func() {
		if err := os.WriteFile(log, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	reset()

	x.create(t)
	xfer1979NoTransfer(t, "creating the copy", xfer1979Calls(t, log))
	tip := x.helperCommit(t, "helper.txt")
	reset()

	res := x.handBack()
	xfer1979NoTransfer(t, "taking the work back", xfer1979Calls(t, log))
	if res.fetchErr != nil {
		t.Errorf("hand-over failed: %v", res.fetchErr)
	}
	if got := x.sourceBranch(t); got != tip {
		t.Errorf("project branch %s = %q, want the helper's commit %s", x.branch, got, tip)
	}
}

func xfer1979Calls(t *testing.T, log string) [][]string {
	t.Helper()
	data, err := os.ReadFile(log)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	for _, line := range strings.Split(string(data), "\n") {
		if line != "" {
			calls = append(calls, strings.Split(strings.TrimSuffix(line, "\037"), "\037"))
		}
	}
	return calls
}

func xfer1979Subcommand(args []string) string {
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "-c" || a == "-C" || a == "--git-dir" || a == "--work-tree" || a == "--namespace":
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return a
		}
	}
	return ""
}

func xfer1979NoTransfer(t *testing.T, when string, calls [][]string) {
	t.Helper()
	for _, args := range calls {
		switch xfer1979Subcommand(args) {
		case "fetch", "clone", "pull", "push", "ls-remote", "fetch-pack", "send-pack":
			t.Errorf("%s ran a git transfer command: git %s", when, strings.Join(args, " "))
		}
	}
}

func xfer1979WriteHooks(t *testing.T, hooksDir, prog string, names ...string) {
	t.Helper()
	body, err := os.ReadFile(prog)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(hooksDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if err = os.WriteFile(filepath.Join(hooksDir, name), body, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// xfer1979RemoveLooseObject moves one loose object out of the repository.
func xfer1979RemoveLooseObject(t *testing.T, repo, sha string) {
	t.Helper()
	object := filepath.Join(repo, ".git", "objects", sha[:2], sha[2:])
	if err := os.Rename(object, filepath.Join(t.TempDir(), sha)); err != nil {
		t.Fatalf("setup: move object %s: %v", sha, err)
	}
}

// xfer1979AddPromisor makes repo fetch missing objects from a remote whose
// transport runs prog.
func xfer1979AddPromisor(t *testing.T, x xfer1979Fixture, repo, prog string) {
	t.Helper()
	for _, kv := range [][2]string{
		{"core.repositoryformatversion", "1"},
		{"extensions.partialClone", "probe"},
		{"remote.probe.url", "ssh://probe.invalid/x"},
		{"remote.probe.promisor", "true"},
		{"core.sshCommand", prog},
	} {
		x.run(t, repo, "config", kv[0], kv[1])
	}
}

func xfer1979MustHaveRun(t *testing.T, marker string) {
	t.Helper()
	if !xfer1979Ran(t, marker) {
		t.Fatal("setup: plain git did not run the planted command, so this row would prove nothing")
	}
}

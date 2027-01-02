// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func planRestoreOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type planRestoreFixture struct {
	h                  *planEngineHarness
	resolver           *LastMemberCommitResolver
	work, target, hash string
}

func newPlanRestore(t *testing.T, linkedHome bool) planRestoreFixture {
	t.Helper()
	home := t.TempDir()
	if linkedHome {
		link := filepath.Join(t.TempDir(), "home")
		planRestoreOK(t, os.Symlink(home, link))
		home = link
	}
	t.Setenv("OMNIPUS_HOME", home)
	work, err := workspace.EnsureWorkDir(home, "ws")
	planRestoreOK(t, err)
	repo, err := gitevidence.Open(work, gitevidence.WithRedactor(func(s string) string { return s }))
	planRestoreOK(t, err)
	planRestoreOK(t, os.Mkdir(filepath.Join(work, "sub"), 0o700))
	planRestoreOK(t, os.WriteFile(filepath.Join(work, "a.txt"), []byte("alpha"), 0o600))
	planRestoreOK(t, os.WriteFile(filepath.Join(work, "sub", "b.txt"), []byte("beta"), 0o600))
	res, err := repo.Commit(gitevidence.BoundaryTask, gitevidence.CommitMeta{TaskID: "m-1", AgentID: "owner"}, []string{"a.txt", "sub/b.txt"})
	planRestoreOK(t, err)
	if res.Skipped || res.Hash == "" {
		t.Fatal("expected a boundary commit")
	}
	h := newCorrectionHarness(t)
	mustCreatePlan(t, h.plans, &plan.Plan{
		ID: "p-play", Title: "p-play", WorkspaceID: "ws", OwnerAgentID: "owner",
		State: plan.StateFailed, FailedReason: plan.FailedReasonStoppedByUser, JudgeRounds: 3,
		DoD: []task.AcceptanceCriterion{planProseCriterion("DoD is met")},
	})
	mustCreateTask(t, h.tasks, &task.Task{
		ID: "m-1", Title: "m-1", PlanID: "p-play", WorkspaceID: "ws", Status: task.StatusFailed,
	})
	resolver := NewLastMemberCommitResolver(h.tasks, home)
	h.pe.SetCommitResolver(resolver)
	return planRestoreFixture{
		h: h, resolver: resolver, work: work, hash: res.Hash,
		target: filepath.Join(home, "workspaces", "ws", "resume", "m-1"),
	}
}

func (f planRestoreFixture) play(t *testing.T) {
	t.Helper()
	if _, err := f.h.pe.PlayPlan(context.Background(), "p-play"); err != nil {
		t.Errorf("PlayPlan: %v", err)
	}
}

func (f planRestoreFixture) checkStart(t *testing.T, wantHash, wantDir string) {
	t.Helper()
	member, err := f.h.tasks.Get("m-1")
	planRestoreOK(t, err)
	if member.ResumeFromCommit != wantHash {
		t.Errorf("ResumeFromCommit = %q, want %q", member.ResumeFromCommit, wantHash)
	}
	if got := (&TaskExecutor{}).resumeWorkDirFor(member); got != wantDir {
		t.Errorf("resumeWorkDirFor = %q, want %q", got, wantDir)
	}
}

func planRestoreAbsent(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected %s to be absent, Lstat: %v", name, err)
	}
}

func planRestoreFiles(t *testing.T, dir string, want map[string]string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Errorf("read %s: %v", dir, err)
		return
	}
	if len(entries) != len(want) {
		t.Errorf("%s entries = %v, want %v", dir, entries, want)
	}
	for name, content := range want {
		full := filepath.Join(dir, name)
		info, err := os.Lstat(full)
		if err != nil {
			t.Errorf("%s: %v", full, err)
			continue
		}
		if content == "" {
			if !info.IsDir() {
				t.Errorf("expected folder at %s", full)
			}
			continue
		}
		if !info.Mode().IsRegular() {
			t.Errorf("expected file at %s", full)
			continue
		}
		data, err := os.ReadFile(full)
		if err != nil || string(data) != content {
			t.Errorf("%s = %q, error = %v, want %q", full, data, err, content)
		}
	}
}

func (f planRestoreFixture) checkRestored(t *testing.T) {
	t.Helper()
	f.checkStart(t, f.hash, f.target)
	f.checkFiles(t)
}

func (f planRestoreFixture) checkFiles(t *testing.T) {
	t.Helper()
	planRestoreFiles(t, f.target, map[string]string{"a.txt": "alpha", "sub": ""})
	planRestoreFiles(t, filepath.Join(f.target, "sub"), map[string]string{"b.txt": "beta"})
}

func planRestoreStandIn(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("NOT RUN: requires a directly executable /bin/sh script")
	}
	bin := t.TempDir()
	marker, err := filepath.Abs(filepath.Join(t.TempDir(), "marker"))
	planRestoreOK(t, err)
	script := filepath.Join(bin, "git")
	quoted := "'" + strings.ReplaceAll(marker, "'", "'\\''") + "'"
	planRestoreOK(t, os.WriteFile(script, []byte("#!/bin/sh\necho \"$*\" >> "+quoted+"\nexit 1\n"), 0o700))
	if runErr := exec.Command(script, "control").Run(); runErr == nil {
		t.Fatal("expected a nonzero exit")
	}
	data, err := os.ReadFile(marker)
	planRestoreOK(t, err)
	if string(data) != "control\n" {
		t.Fatalf("marker = %q", data)
	}
	planRestoreOK(t, os.Remove(marker))
	return bin, marker
}

func planRestoreAssertNotCalled(t *testing.T, marker, step string) {
	t.Helper()
	calls, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	t.Errorf("%s: stand-in git was called:\n%s", step, calls)
	planRestoreOK(t, err)
	planRestoreOK(t, os.Remove(marker))
}

func TestPlanResumeRestore_RepeatedPlay(t *testing.T) {
	f := newPlanRestore(t, false)
	bin, marker := planRestoreStandIn(t)
	t.Setenv("PATH", bin)
	f.play(t)
	planRestoreAssertNotCalled(t, marker, "PlayPlan")
	f.checkRestored(t)
	f.h.pe.recordMemberResumePoint("p-play", "m-1")
	planRestoreAssertNotCalled(t, marker, "recordMemberResumePoint")
	f.checkRestored(t)
}

func TestPlanResumeRestore_ReplaceAndRemove(t *testing.T) {
	f := newPlanRestore(t, false)
	bin, marker := planRestoreStandIn(t)
	t.Setenv("PATH", bin)

	_, err := f.resolver.ResetMemberCheckout("p-play", "m-1", f.hash)
	planRestoreAssertNotCalled(t, marker, "restore")
	if err != nil {
		t.Errorf("restore: %v", err)
	}
	f.checkFiles(t)

	planRestoreOK(t, os.WriteFile(filepath.Join(f.target, "stale.txt"), []byte("stale"), 0o600))
	planRestoreAssertNotCalled(t, marker, "write stale.txt")
	_, err = f.resolver.ResetMemberCheckout("p-play", "m-1", f.hash)
	planRestoreAssertNotCalled(t, marker, "replace")
	if err != nil {
		t.Errorf("replace: %v", err)
	}
	f.checkFiles(t)

	_, err = f.resolver.ResetMemberCheckout("p-play", "m-1", "")
	planRestoreAssertNotCalled(t, marker, "remove")
	if err != nil {
		t.Errorf("remove: %v", err)
	}
	planRestoreAbsent(t, f.target)
}

func TestPlanResumeRestore_MissingFolder(t *testing.T) {
	f := newPlanRestore(t, false)
	repo, err := git.PlainOpen(f.work)
	planRestoreOK(t, err)
	commit, err := repo.CommitObject(plumbing.NewHash(f.hash))
	planRestoreOK(t, err)
	tree, err := commit.Tree()
	planRestoreOK(t, err)
	sub, err := tree.Tree("sub")
	planRestoreOK(t, err)
	id := sub.Hash.String()
	record := filepath.Join(f.work, ".git", "objects", id[:2], id[2:])
	_, err = os.Lstat(record)
	planRestoreOK(t, err)
	planRestoreOK(t, os.Remove(record))
	t.Setenv("PATH", t.TempDir())
	f.play(t)
	f.checkStart(t, "", "")
	planRestoreAbsent(t, f.target)
	planRestoreFiles(t, f.work, map[string]string{".git": "", "a.txt": "alpha", "sub": ""})
	planRestoreFiles(t, filepath.Join(f.work, "sub"), map[string]string{"b.txt": "beta"})
}

func TestPlanResumeRestore_ReadOnlyParent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NOT RUN: requires folder permissions")
	}
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: requires an ordinary user")
	}
	f := newPlanRestore(t, false)
	t.Setenv("PATH", t.TempDir())
	f.play(t)
	f.checkRestored(t)
	parent := filepath.Dir(f.target)
	planRestoreOK(t, os.Chmod(parent, 0o500))
	t.Cleanup(func() {
		if err := os.Chmod(parent, 0o700); err != nil {
			t.Error(err)
		}
	})
	f.h.pe.recordMemberResumePoint("p-play", "m-1")
	f.checkStart(t, "", "")
}

func TestPlanResumeRestore_CheckoutError(t *testing.T) {
	f := newPlanRestore(t, false)
	hash := strings.Repeat("a1", 20)
	const message = "could not prepare the member folder"
	f.h.pe.SetCommitResolver(&fakeCommitResolver{
		hashes:       map[string]string{"m-1": hash},
		checkoutErrs: map[string]error{"m-1": errors.New(message)},
	})
	logPath := filepath.Join(t.TempDir(), "play.log")
	level := logger.GetLevel()
	t.Cleanup(func() { logger.SetLevel(level) })
	logger.SetLevel(logger.WARN)
	planRestoreOK(t, logger.EnableFileLogging(logPath))
	t.Cleanup(logger.DisableFileLogging)
	t.Setenv("PATH", t.TempDir())
	f.play(t)
	f.checkStart(t, "", "")
	planRestoreAbsent(t, f.target)
	logger.DisableFileLogging()
	data, err := os.ReadFile(logPath)
	planRestoreOK(t, err)
	count := 0
	for _, line := range strings.Split(string(data), "\n") {
		if strings.Contains(line, "m-1") && strings.Contains(line, hash) && strings.Contains(line, message) &&
			strings.Contains(line, `"level":"warn"`) {
			count++
		}
	}
	if count == 0 {
		t.Errorf("matching warnings = %d, want at least one, log = %s", count, data)
	}
}

func planRestoreOtherFolder(t *testing.T) string {
	t.Helper()
	other := t.TempDir()
	planRestoreOK(t, os.Mkdir(filepath.Join(other, "m-1"), 0o700))
	planRestoreOK(t, os.WriteFile(filepath.Join(other, "m-1", "keep.txt"), []byte("keep"), 0o600))
	return other
}

func (f planRestoreFixture) checkOtherFolder(t *testing.T, other string) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	f.play(t)
	planRestoreFiles(t, other, map[string]string{"m-1": ""})
	planRestoreFiles(t, filepath.Join(other, "m-1"), map[string]string{"keep.txt": "keep"})
	member, err := f.h.tasks.Get("m-1")
	planRestoreOK(t, err)
	if got := (&TaskExecutor{}).resumeWorkDirFor(member); got != "" {
		t.Errorf("resumeWorkDirFor = %q, want shared folder", got)
	}
}

func TestPlanResumeRestore_ResumeLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NOT RUN: requires links")
	}
	f := newPlanRestore(t, false)
	other := planRestoreOtherFolder(t)
	planRestoreOK(t, os.Symlink(other, filepath.Dir(f.target)))
	f.checkOtherFolder(t, other)
}

func TestPlanResumeRestore_MemberLink(t *testing.T) {
	for _, name := range []string{"Existing", "Missing"} {
		t.Run(name, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("NOT RUN: requires links")
			}
			f := newPlanRestore(t, false)
			planRestoreOK(t, os.Mkdir(filepath.Dir(f.target), 0o700))
			other := filepath.Join(t.TempDir(), "other")
			if name == "Existing" {
				planRestoreOK(t, os.Mkdir(other, 0o700))
				planRestoreOK(t, os.WriteFile(filepath.Join(other, "keep.txt"), []byte("keep"), 0o600))
			}
			planRestoreOK(t, os.Symlink(other, f.target))
			t.Setenv("PATH", t.TempDir())
			_, _ = f.resolver.ResetMemberCheckout("p-play", "m-1", f.hash)
			if name == "Existing" {
				planRestoreFiles(t, other, map[string]string{"keep.txt": "keep"})
			} else {
				planRestoreAbsent(t, other)
			}
		})
	}
}

func TestPlanResumeRestore_LinkedHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NOT RUN: requires links")
	}
	f := newPlanRestore(t, true)
	t.Setenv("PATH", t.TempDir())
	f.play(t)
	f.checkRestored(t)
}

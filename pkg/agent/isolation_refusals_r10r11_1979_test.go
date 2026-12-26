//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 spec "delegation-isolated-workspace-spec.md", refusal table rows R10
// (git data outside the workspace) and R11 (a git storage option isolated
// copies do not support yet), the matching D-A1 reasons, and the hand-over
// failure text (hand-back table, FR-029 "git's own output when git reported
// something, otherwise Omnipus's plain reason, with no internal program
// prefix").

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// refuse1979Source makes a repository with one commit that allows filtered
// clones, and returns its file URL.
func refuse1979Source(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "origin")
	iso1979Repo(t, dir)
	iso1979Git(t, dir, "config", "uploadpack.allowFilter", "true")
	return "file://" + dir
}

func refuse1979SHA256(t *testing.T, project string) {
	t.Helper()
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	iso1979Git(t, project, "init", "-q", "-b", "main", "--object-format=sha256")
	iso1979Commit(t, project, "readme.txt", "one")
	if got := iso1979Git(t, project, "rev-parse", "--show-object-format"); got != "sha256" {
		t.Fatalf("setup: object format = %q, want sha256", got)
	}
}

func refuse1979PartialClone(t *testing.T, project string) {
	t.Helper()
	iso1979Git(t, filepath.Dir(project), "clone", "-q", "--filter=blob:none", refuse1979Source(t), project)
	if got := iso1979Git(t, project, "config", "--get", "remote.origin.partialclonefilter"); got != "blob:none" {
		t.Fatalf("setup: partial clone filter = %q, want blob:none", got)
	}
}

// refuse1979ShallowClone clones only the newest of two commits.
func refuse1979ShallowClone(t *testing.T, project string) {
	t.Helper()
	url := refuse1979Source(t)
	iso1979Commit(t, strings.TrimPrefix(url, "file://"), "second.txt", "two")
	iso1979Git(t, filepath.Dir(project), "clone", "-q", "--depth=1", url, project)
	if got := iso1979Git(t, project, "rev-parse", "--is-shallow-repository"); got != "true" {
		t.Fatalf("setup: shallow = %q, want true", got)
	}
}

// refuse1979Launch launches against work/p and asserts the exact refusal, with
// no session record and no copies folder.
func refuse1979Launch(t *testing.T, build func(*testing.T, string), want string) {
	t.Helper()
	f := newIso1979Fixture(t)
	build(t, filepath.Join(f.wsDir, "work", "p"))
	res, err := f.launch(t, "work/p")
	if err == nil {
		t.Fatalf("Launch accepted the project (session %s); want the refusal %q", res.SessionID, want)
	}
	var refusal *tools.DelegateIsolationRefusalError
	if !errors.As(err, &refusal) || refusal.Text != want {
		t.Fatalf("Launch error = %v\nwant refusal %q", err, want)
	}
	if _, loadErr := f.al.GetSessionLifecycleStore().Load(f.steerer); !errors.Is(loadErr, session.ErrLifecycleNotFound) {
		t.Errorf("steering record after a refused launch: %v, want not found", loadErr)
	}
	if _, statErr := os.Stat(filepath.Join(f.wsDir, isolationCopiesFolder)); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("copies folder stat = %v, want none", statErr)
	}
}

const refuse1979R10 = `delegate: refused — "work/p" keeps its git data outside this workspace, so an isolated copy cannot be made from it safely. Clone the project into the workspace, or delegate without isolation.`

func refuse1979R11(name string) string {
	return `delegate: refused — "work/p" uses a git storage option (` + name + `) that isolated copies do not support yet. Delegate without isolation.`
}

func TestIsolationRefusal1979_GitDataOutsideWorkspaceIsR10(t *testing.T) {
	refuse1979Launch(t, func(t *testing.T, project string) {
		outside := filepath.Join(t.TempDir(), "store")
		iso1979Repo(t, outside)
		gitdir1979PointWithFile(t, project, outside)
	}, refuse1979R10)
}

func TestIsolationRefusal1979_UnsupportedStorageOptionIsR11(t *testing.T) {
	t.Run("sha256_project", func(t *testing.T) {
		refuse1979Launch(t, refuse1979SHA256, refuse1979R11("objectformat"))
	})
	t.Run("partial_clone", func(t *testing.T) {
		refuse1979Launch(t, refuse1979PartialClone, refuse1979R11("partialclone"))
	})
	t.Run("shallow_clone", func(t *testing.T) {
		refuse1979Launch(t, refuse1979ShallowClone, refuse1979R11("shallow"))
	})
	// Control: an ordinary full clone is admitted.
	t.Run("normal_project_passes", func(t *testing.T) {
		f := newIso1979Fixture(t)
		project := filepath.Join(f.wsDir, "work", "p")
		iso1979Git(t, filepath.Dir(project), "clone", "-q", refuse1979Source(t), project)
		if _, err := f.launch(t, "work/p"); err != nil {
			t.Fatalf("Launch of a normal project: %v", err)
		}
	})
}

// The project changes while the request waits: admission ends the session with
// the D-A1 frame, the reason and the fix-first ending.
func TestIsolationRefusal1979_ChangedWhileQueuedIsDA1(t *testing.T) {
	rows := []struct {
		name, reason string
		change       func(t *testing.T, project string)
	}{
		{"git_data_moved_outside", "its git data is outside this workspace", func(t *testing.T, project string) {
			outside := filepath.Join(t.TempDir(), "store.git")
			if err := os.Rename(filepath.Join(project, ".git"), outside); err != nil {
				t.Fatal(err)
			}
			gitdir1979Write(t, filepath.Join(project, ".git"), "gitdir: "+outside+"\n")
		}},
		{"became_a_sha256_project", "it uses a git storage option (objectformat) that isolated copies do not support yet", func(t *testing.T, project string) {
			if err := os.Rename(project, filepath.Join(t.TempDir(), "old")); err != nil {
				t.Fatal(err)
			}
			refuse1979SHA256(t, project)
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f := newIso1979Fixture(t)
			res, err := f.launch(t, "work/proj")
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			row.change(t, f.proj)
			_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
			want := "The helper could not start: work/proj no longer meets the isolation rules (" + row.reason +
				"). Nothing was delegated. Fix this first, or delegate without isolation."
			var stopped *tools.DelegateAdmissionStoppedError
			if !errors.As(err, &stopped) || stopped.Text != want {
				t.Fatalf("Dispatch error = %v\nwant outcome %q", err, want)
			}
		})
	}
}

// refuse1979HandOver runs the run-end hand-over for a copy of work/proj that
// holds one commit, after spoil has made the hand-over impossible, and returns
// the sentence a person sees.
func refuse1979HandOver(t *testing.T, spoil func(t *testing.T, c session.IsolationCopy)) string {
	t.Helper()
	_, wsDir := iso1979Home(t)
	project := filepath.Join(wsDir, "work", "proj")
	base := iso1979Repo(t, project)
	c := session.IsolationCopy{
		Repo: "work/proj", SourceRepo: project, BaseCommit: base,
		Path:   filepath.Join(wsDir, isolationCopiesFolder, "s-hand-over"),
		Branch: "worktree-s-hand-over",
	}
	if err := gitevidence.CreateChildCopy(context.Background(), project, c.Path, c.Branch, base); err != nil {
		t.Fatalf("CreateChildCopy: %v", err)
	}
	iso1979Commit(t, c.Path, "mine.txt", "own work")
	spoil(t, c)
	line := isolationEndLine("Mia", c, handOverIsolationCopy(context.Background(), c, wsDir))
	head := "Mia finished in its own copy of work/proj, but its branch could not be carried into work/proj ("
	tail := "). The copy stays at folder " + c.Path + ". Nothing was merged."
	if !strings.HasPrefix(line, head) || !strings.HasSuffix(line, tail) {
		t.Fatalf("hand-over sentence = %q\nwant %q<reason>%q", line, head, tail)
	}
	return line
}

func TestIsolationHandOverFailure1979_NoInternalPrefix(t *testing.T) {
	line := refuse1979HandOver(t, func(t *testing.T, c session.IsolationCopy) {
		// The project already has that branch at a commit the copy's work
		// does not contain.
		other := iso1979Commit(t, c.SourceRepo, "other.txt", "other")
		iso1979Git(t, c.SourceRepo, "branch", c.Branch, other)
	})
	if strings.Contains(line, "gitevidence") {
		t.Errorf("a person sees an internal program prefix: %q", line)
	}
	if !strings.Contains(line, "does not contain") {
		t.Errorf("the reason does not say why the branch was refused: %q", line)
	}
}

func TestIsolationHandOverFailure1979_UnsafeCopyHasPlainReason(t *testing.T) {
	line := refuse1979HandOver(t, func(t *testing.T, c session.IsolationCopy) {
		alternates := filepath.Join(c.Path, ".git", "objects", "info", "alternates")
		gitdir1979Write(t, alternates, filepath.Join(c.SourceRepo, ".git", "objects")+"\n")
	})
	if !strings.Contains(line, "its .git folder borrows objects from another repository") {
		t.Errorf("the unsafe copy does not get its plain reason: %q", line)
	}
	if strings.Contains(line, "gitevidence") {
		t.Errorf("a person sees an internal program prefix: %q", line)
	}
}

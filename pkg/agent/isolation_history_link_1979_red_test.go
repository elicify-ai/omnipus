//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 copies use the project's history through one line in their
// .git/objects/info/alternates (spec "delegation-isolated-workspace-spec.md"
// FR-008, FR-029 and the refusal table rows as amended): the line is the real
// path of the project's git folder followed by /objects, compared byte for
// byte at every check. A changed link, or a project path now leading
// elsewhere, is an unsafe copy at every step ("its link to the project's
// history was changed"); a project that is moved, or whose history was removed
// by force, gives "Omnipus could not read all of its git data". A project with
// such a link of its own, or whose objects folder is a link, is refused like
// any unsupported git storage option ("alternates", "objectslink"); a project
// path holding a line break cannot be written as one line, and is refused with
// the path refusal (R1).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const historyLink1979Changed = "its link to the project's history was changed"

const historyLink1979Session = "session-history-link"

func historyLink1979File(copyDir string) string {
	return filepath.Join(copyDir, ".git", "objects", "info", "alternates")
}

// historyLink1979ProjectObjects is the line a copy of proj holds: the real
// path of the project's git folder, followed by /objects.
func historyLink1979ProjectObjects(t *testing.T, proj string) string {
	t.Helper()
	gitDir, err := filepath.EvalSymlinks(filepath.Join(proj, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(gitDir, "objects")
}

// historyLink1979Line is the line the copy's link holds, or the project's
// objects folder when the copy has no link.
func historyLink1979Line(t *testing.T, copyDir, proj string) string {
	t.Helper()
	data, err := os.ReadFile(historyLink1979File(copyDir))
	if errors.Is(err, os.ErrNotExist) {
		return historyLink1979ProjectObjects(t, proj)
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(data), "\n")
}

// historyLink1979Other is another folder holding the same history, so a
// refusal cannot come from git failing to read it.
func historyLink1979Other(t *testing.T, proj string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other-history-1979.git")
	iso1979Git(t, proj, "clone", "-q", "--bare", "--no-hardlinks", ".", other)
	return filepath.Join(other, "objects")
}

func historyLink1979Away(t *testing.T, copyDir string) {
	t.Helper()
	kept := filepath.Join(copyDir, ".git", "history-link-1979-was")
	if err := os.Rename(historyLink1979File(copyDir), kept); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

var historyLink1979Shapes = []struct {
	name  string
	spoil func(t *testing.T, copyDir, proj string)
}{
	{"another_folder_with_the_same_history", func(t *testing.T, copyDir, proj string) {
		gitdir1979Write(t, historyLink1979File(copyDir), historyLink1979Other(t, proj)+"\n")
	}},
	{"the_line_twice", func(t *testing.T, copyDir, proj string) {
		line := historyLink1979Line(t, copyDir, proj)
		gitdir1979Write(t, historyLink1979File(copyDir), line+"\n"+line+"\n")
	}},
	{"a_second_line", func(t *testing.T, copyDir, proj string) {
		line := historyLink1979Line(t, copyDir, proj)
		gitdir1979Write(t, historyLink1979File(copyDir), line+"\n"+historyLink1979Other(t, proj)+"\n")
	}},
	{"the_line_written_as_a_relative_path", func(t *testing.T, copyDir, proj string) {
		rel, err := filepath.Rel(filepath.Join(copyDir, ".git", "objects"), historyLink1979Line(t, copyDir, proj))
		if err != nil {
			t.Fatal(err)
		}
		gitdir1979Write(t, historyLink1979File(copyDir), rel+"\n")
	}},
	{"a_link_to_a_file_holding_the_line", func(t *testing.T, copyDir, proj string) {
		kept := filepath.Join(copyDir, ".git", "history-link-1979-target")
		gitdir1979Write(t, kept, historyLink1979Line(t, copyDir, proj)+"\n")
		historyLink1979Away(t, copyDir)
		if err := os.MkdirAll(filepath.Dir(historyLink1979File(copyDir)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(kept, historyLink1979File(copyDir)); err != nil {
			t.Fatal(err)
		}
	}},
	{"no_link_file", func(t *testing.T, copyDir, _ string) {
		historyLink1979Away(t, copyDir)
	}},
	{"the_line_through_a_link", func(t *testing.T, copyDir, proj string) {
		via := filepath.Join(t.TempDir(), "history-link-1979-via")
		if err := os.Symlink(historyLink1979Line(t, copyDir, proj), via); err != nil {
			t.Fatal(err)
		}
		gitdir1979Write(t, historyLink1979File(copyDir), via+"\n")
	}},
	{"the_project_path_leads_elsewhere", func(t *testing.T, _, proj string) {
		elsewhere := proj + "-other"
		iso1979Git(t, proj, "clone", "-q", "--no-hardlinks", ".", elsewhere)
		if err := os.Rename(proj, proj+"-was"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, proj); err != nil {
			t.Fatal(err)
		}
	}},
}

// historyLink1979Copy makes a project in work/proj of a fresh workspace and a
// bound copy of it with one commit of the helper.
func historyLink1979Copy(t *testing.T) (session.IsolationCopy, string) {
	t.Helper()
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	base := iso1979Repo(t, proj)
	c := historyLink1979CopyAt(t, home, proj, base)
	iso1979Commit(t, c.Path, "mine.txt", "own work")
	return c, wsDir
}

func historyLink1979CopyAt(t *testing.T, home, proj, base string) session.IsolationCopy {
	t.Helper()
	copyDir := isolationCopyDir(home, "ws-1", historyLink1979Session)
	branch := gitevidence.ChildCopyBranch(historyLink1979Session)
	if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
		t.Fatalf("setup: the copy: %v", err)
	}
	now := time.Now().UTC()
	return session.IsolationCopy{Repo: "work/proj", SourceRepo: proj, Path: copyDir, Branch: branch, BaseCommit: base, BoundAt: &now}
}

// historyLink1979Turn runs the next turn of a helper working in c and returns
// the turn's error text and how often the helper's model was called.
func historyLink1979Turn(t *testing.T, c session.IsolationCopy) (string, int) {
	t.Helper()
	al, _ := newSteerAL(t)
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: test agent is not registered")
	}
	prov := &iso1979Provider{}
	inst.Provider = prov
	rec := &session.LifecycleRecord{
		SessionID: historyLink1979Session, Generation: 1, State: session.LifecycleRunning,
		OwnerScopeKind: session.OwnerScopeHuman, WorkspaceID: "ws-1", AgentID: testDefaultAgentID, Isolation: &c,
	}
	if err := al.GetSessionLifecycleStore().Persist(rec); err != nil {
		t.Fatalf("setup: seed: %v", err)
	}
	ts := newTurnState(inst, processOptions{SessionKey: rec.SessionID}, al.newTurnEventScope(inst.ID, rec.SessionID))
	_, err := al.runSteeredTurnBodyInner(context.Background(), rec, ts)
	text := ""
	if err != nil {
		text = err.Error()
	}
	return text, len(prov.seen())
}

func historyLink1979EndNote(t *testing.T, c session.IsolationCopy, wsDir string) string {
	t.Helper()
	c.EndMark = &session.IsolationEndMark{RunID: "run-history-link", At: *c.BoundAt}
	res := settleIsolationCopy(context.Background(), c, wsDir)
	return isolationEndLine("helper", *settledIsolationCopy(c, res, "helper"), res)
}

func historyLink1979CouldNotDecide(reason, copyDir string) string {
	return "Its isolated copy was not removed (the end-of-copy check could not decide: " + reason +
		"). It stays at folder " + copyDir + "."
}

func historyLink1979Refused(t *testing.T, c session.IsolationCopy, reason string) {
	t.Helper()
	text, calls := historyLink1979Turn(t, c)
	if want := refusal1979Sentence(refusal1979Turn, c.Path, reason); text != want {
		t.Errorf("next turn = %q\nwant %q", text, want)
	}
	if calls != 0 {
		t.Errorf("the helper's model was called %d times in the refused copy", calls)
	}
}

// A changed link refuses the helper's next turn, fails the end-of-copy check
// and fails the hand-over, each with the reason that the link was changed;
// nothing reaches the project.
func TestIsolationHistoryLink1979_ChangedLinkIsUnsafe(t *testing.T) {
	for _, shape := range historyLink1979Shapes {
		t.Run(shape.name+"/turn", func(t *testing.T) {
			c, _ := historyLink1979Copy(t)
			shape.spoil(t, c.Path, c.SourceRepo)

			historyLink1979Refused(t, c, historyLink1979Changed)
		})
		t.Run(shape.name+"/end_of_copy_check", func(t *testing.T) {
			c, wsDir := historyLink1979Copy(t)
			shape.spoil(t, c.Path, c.SourceRepo)
			files := runEnd1979Files(t, c.Path)

			line := historyLink1979EndNote(t, c, wsDir)

			if want := historyLink1979CouldNotDecide(historyLink1979Changed, c.Path); line != want {
				t.Errorf("note = %q\nwant %q", line, want)
			}
			runEnd1979CopyUnchanged(t, files, runEnd1979Files(t, c.Path))
			if branches := iso1979Git(t, c.SourceRepo, "for-each-ref", "--format=%(refname)", "refs/heads/"+c.Branch); branches != "" {
				t.Errorf("the project got the branch %s", branches)
			}
		})
		t.Run(shape.name+"/hand_over", func(t *testing.T) {
			c, wsDir := historyLink1979Copy(t)
			shape.spoil(t, c.Path, c.SourceRepo)

			line := isolationEndLine("Mia", c, handOverIsolationCopy(context.Background(), c, wsDir))

			// The hand-over sentence quotes its reason.
			want := fmt.Sprintf("Mia finished in its own copy of work/proj, but its branch could not be carried into work/proj (%q). "+
				"The copy stays at folder %s. Nothing was merged.", historyLink1979Changed, c.Path)
			if line != want {
				t.Errorf("hand-over sentence = %q\nwant %q", line, want)
			}
			if branches := iso1979Git(t, c.SourceRepo, "for-each-ref", "--format=%(refname)", "refs/heads/"+c.Branch); branches != "" {
				t.Errorf("the project got the branch %s", branches)
			}
		})
	}
}

// Recovery: a leftover copy with a changed link is not taken over; the
// helper's admission is refused and the copy stays as it is.
func TestIsolationHistoryLink1979_ChangedLinkRefusesRecovery(t *testing.T) {
	for _, shape := range historyLink1979Shapes {
		t.Run(shape.name, func(t *testing.T) {
			f := newIso1979Fixture(t)
			res, err := f.launch(t, "work/proj")
			if err != nil {
				t.Fatalf("Launch: %v", err)
			}
			copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
			if createErr := isolationCreateCopy(context.Background(), f.proj, copyDir, gitevidence.ChildCopyBranch(res.SessionID), f.head); createErr != nil {
				t.Fatalf("setup: the earlier copy: %v", createErr)
			}
			if mutateErr := f.al.GetSessionLifecycleStore().Mutate(res.SessionID, func(cur *session.LifecycleRecord) error {
				cur.Isolation.BaseCommit = f.head
				return nil
			}); mutateErr != nil {
				t.Fatal(mutateErr)
			}
			shape.spoil(t, copyDir, f.proj)
			was := refusal1979Capture(t, f.al, res.SessionID, copyDir, f.proj)

			_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)

			var stopped *tools.DelegateAdmissionStoppedError
			if !errors.As(err, &stopped) {
				t.Fatalf("Dispatch error = %v, want the unsafe-copy refusal", err)
			}
			if want := refusal1979Sentence(refusal1979Admission, copyDir, historyLink1979Changed); stopped.Text != want {
				t.Errorf("refusal = %q\nwant %q", stopped.Text, want)
			}
			if dirs := f.provider.seen(); len(dirs) != 0 {
				t.Errorf("the helper reached its model %d times in an unsafe copy", len(dirs))
			}
			iso1979SlotFree(t, f, res.SessionID)
			refusal1979CheckKept(t, f.al, res.SessionID, copyDir, f.proj, was)
		})
	}
}

// A moved project leaves the copy's link pointing nowhere: the next turn is
// refused and the end-of-copy check cannot decide, both because Omnipus could
// not read all of its git data. The copy's files stay.
func TestIsolationHistoryLink1979_MovedProject(t *testing.T) {
	moved := func(t *testing.T) (session.IsolationCopy, string) {
		t.Helper()
		c, wsDir := historyLink1979Copy(t)
		if err := os.Rename(c.SourceRepo, c.SourceRepo+"-moved"); err != nil {
			t.Fatal(err)
		}
		return c, wsDir
	}
	t.Run("turn", func(t *testing.T) {
		c, _ := moved(t)
		historyLink1979Refused(t, c, refusal1979Unread)
	})
	t.Run("end_of_copy_check", func(t *testing.T) {
		c, wsDir := moved(t)
		files := runEnd1979Files(t, c.Path)

		line := historyLink1979EndNote(t, c, wsDir)

		if want := historyLink1979CouldNotDecide(refusal1979Unread, c.Path); line != want {
			t.Errorf("note = %q\nwant %q", line, want)
		}
		runEnd1979CopyUnchanged(t, files, runEnd1979Files(t, c.Path))
	})
}

// When the project's old commits are removed by force, an unchanged copy
// based on them cannot be checked: it stays, with the could-not-read reason.
func TestIsolationHistoryLink1979_BaseRemovedByForce(t *testing.T) {
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	first := iso1979Repo(t, proj)
	base := iso1979Commit(t, proj, "second.txt", "two")
	c := historyLink1979CopyAt(t, home, proj, base)
	iso1979Git(t, proj, "reset", "-q", "--hard", first)
	iso1979Git(t, proj, "update-ref", "-d", "ORIG_HEAD")
	iso1979Git(t, proj, "reflog", "expire", "--expire=now", "--all")
	iso1979Git(t, proj, "gc", "-q", "--prune=now")
	if _, err := iso1979GitErr(proj, "cat-file", "-e", base); err == nil {
		t.Fatal("instrument: the project still holds the base commit")
	}
	files := runEnd1979Files(t, c.Path)

	line := historyLink1979EndNote(t, c, wsDir)

	if want := historyLink1979CouldNotDecide(refusal1979Unread, c.Path); line != want {
		t.Errorf("note = %q\nwant %q", line, want)
	}
	runEnd1979CopyUnchanged(t, files, runEnd1979Files(t, c.Path))
}

// A project that borrows its history from another repository has a storage
// option isolated copies do not support: refused at launch and for a queued
// start.
func TestIsolationHistoryLink1979_ProjectWithItsOwnLinkIsR11(t *testing.T) {
	t.Run("at_launch", func(t *testing.T) {
		refuse1979Launch(t, func(t *testing.T, project string) {
			t.Helper()
			origin := filepath.Join(t.TempDir(), "origin")
			iso1979Repo(t, origin)
			iso1979Git(t, filepath.Dir(project), "clone", "-q", "--shared", origin, project)
			if _, err := os.Stat(historyLink1979File(project)); err != nil {
				t.Fatalf("setup: the shared clone has no link of its own: %v", err)
			}
		}, refuse1979R11("alternates"))
	})
	t.Run("changed_while_queued", func(t *testing.T) {
		f := newIso1979Fixture(t)
		res, err := f.launch(t, "work/proj")
		if err != nil {
			t.Fatalf("Launch: %v", err)
		}
		gitdir1979Write(t, historyLink1979File(f.proj), historyLink1979Other(t, f.proj)+"\n")

		_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)

		want := "The helper could not start: work/proj no longer meets the isolation rules (it uses a git storage option " +
			"(alternates) that isolated copies do not support yet). Nothing was delegated. Fix this first, or delegate without isolation."
		var stopped *tools.DelegateAdmissionStoppedError
		if !errors.As(err, &stopped) || stopped.Text != want {
			t.Fatalf("Dispatch error = %v\nwant outcome %q", err, want)
		}
	})
}

// A project whose objects folder is a link has a storage option isolated
// copies do not support: refused at launch ("objectslink").
func TestIsolationHistoryLink1979_ProjectObjectsFolderAsALinkIsR11(t *testing.T) {
	refuse1979Launch(t, func(t *testing.T, project string) {
		t.Helper()
		iso1979Repo(t, project)
		historyLink1979LinkObjects(t, project)
		iso1979Git(t, project, "cat-file", "-e", "HEAD^{tree}") // git still reads the project
	}, refuse1979R11("objectslink"))
}

// historyLink1979LinkObjects moves the project's objects folder next to the
// project and puts a link to it in its place.
func historyLink1979LinkObjects(t *testing.T, proj string) {
	t.Helper()
	objects := filepath.Join(proj, ".git", "objects")
	moved := proj + "-objects-store"
	if err := os.Rename(objects, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, objects); err != nil {
		t.Fatal(err)
	}
}

// When the project's objects folder becomes a link after the copy was made,
// the helper's next turn is refused as an unsafe copy.
func TestIsolationHistoryLink1979_ObjectsFolderBecomingALinkRefusesTheTurn(t *testing.T) {
	c, _ := historyLink1979Copy(t)
	historyLink1979LinkObjects(t, c.SourceRepo)
	iso1979Git(t, c.Path, "cat-file", "-e", c.BaseCommit+"^{tree}") // git in the copy still reads

	text, calls := historyLink1979Turn(t, c)

	refusal1979Want(t, text, refusal1979Turn, c.Path)
	if calls != 0 {
		t.Errorf("the helper's model was called %d times in the refused copy", calls)
	}
}

// A project path holding a line break, given directly or reached through a
// link, is refused at launch with the path refusal (R1): no session, no copy.
func TestIsolationHistoryLink1979_LineBreakInProjectPathIsR1(t *testing.T) {
	const name = "proj\nbroken"
	for _, row := range []struct{ name, given string }{
		{"in_the_given_path", "work/" + name},
		{"behind_a_link", "work/shortcut-1979"},
	} {
		t.Run(row.name, func(t *testing.T) {
			f := newIso1979Fixture(t)
			project := filepath.Join(f.wsDir, "work", name)
			iso1979Repo(t, project)
			if row.given != "work/"+name {
				if err := os.Symlink(project, filepath.Join(f.wsDir, row.given)); err != nil {
					t.Fatal(err)
				}
			}

			res, err := f.launch(t, row.given)

			// The path refusal quotes the given path, a line break escaped.
			want := fmt.Sprintf("delegate: refused — isolation.repo must be a path relative to the workspace root and name a folder inside it. %q does not.",
				row.given)
			var refusal *tools.DelegateIsolationRefusalError
			if !errors.As(err, &refusal) || refusal.Text != want {
				t.Fatalf("Launch = %+v, %v\nwant refusal %q", res, err, want)
			}
			if _, loadErr := f.al.GetSessionLifecycleStore().Load(f.steerer); !errors.Is(loadErr, session.ErrLifecycleNotFound) {
				t.Errorf("steering record after a refused launch: %v, want not found", loadErr)
			}
			if _, statErr := os.Stat(filepath.Join(f.wsDir, isolationCopiesFolder)); !errors.Is(statErr, os.ErrNotExist) {
				t.Errorf("copies folder stat = %v, want none", statErr)
			}
		})
	}
}

// An outside program does not start in a copy whose link to the project's
// history was changed.
func TestIsolationHistoryLink1979_OutsideProgramIsNotStarted(t *testing.T) {
	newRefusal1979Outside(t, "codex", false).refusalAt(t, refusal1979Shape{"changed_history_link",
		func(t *testing.T, copyDir, proj string) {
			t.Helper()
			gitdir1979Write(t, historyLink1979File(copyDir), historyLink1979Other(t, proj)+"\n")
		}, historyLink1979Changed, historyLink1979Changed})
}

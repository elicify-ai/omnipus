//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979: the named repository's git folder and its common folder must lie
// inside the same workspace, checked before a copy is created and again
// before the copy's branch is taken back into the project. A refusal before
// launch leaves no child and no copy (spec
// "delegation-isolated-workspace-spec.md", refusal table: "Refusals are
// pre-launch"; R10: the resolved repository keeps its git data outside the
// workspace).

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// gitdir1979R10 is the spec's R10 text for the repository these rows name.
const gitdir1979R10 = `delegate: refused — "work/proj" keeps its git data outside this workspace, so an isolated copy cannot be made from it safely. Clone the project into the workspace, or delegate without isolation.`

func TestIsolationGitFolderBoundary1979(t *testing.T) {
	t.Run("before_creation", gitdir1979BeforeCreationRows)
	t.Run("before_hand_back", gitdir1979BeforeHandBackRows)
}

// gitdir1979Layout is workspace ws-1 with its project folder work/proj, a
// repository in another workspace, and one outside every workspace.
type gitdir1979Layout struct {
	wsDir, project, other, outside string
}

func gitdir1979NewLayout(t *testing.T) gitdir1979Layout {
	t.Helper()
	home, wsDir := iso1979Home(t)
	l := gitdir1979Layout{
		wsDir:   wsDir,
		project: filepath.Join(wsDir, "work", "proj"),
		other:   filepath.Join(workspace.WorkspaceDir(home, "ws-2"), "work", "other"),
		outside: filepath.Join(t.TempDir(), "store"),
	}
	iso1979Repo(t, l.other)
	iso1979Repo(t, l.outside)
	return l
}

// Three ways to place work/proj's git folder or common folder elsewhere.
func gitdir1979PointWithFile(t *testing.T, project, target string) {
	t.Helper()
	gitdir1979Write(t, filepath.Join(project, ".git"), "gitdir: "+filepath.Join(target, ".git")+"\n")
}

func gitdir1979PointWithLink(t *testing.T, project, target string) {
	t.Helper()
	if err := os.MkdirAll(project, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(target, ".git"), filepath.Join(project, ".git")); err != nil {
		t.Fatal(err)
	}
}

func gitdir1979PointCommonDir(t *testing.T, project, target string) {
	t.Helper()
	gitdir1979Write(t, filepath.Join(project, ".git", "HEAD"), "ref: refs/heads/main\n")
	gitdir1979Write(t, filepath.Join(project, ".git", "commondir"), filepath.Join(target, ".git")+"\n")
}

func gitdir1979Write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

type gitdir1979Child struct {
	al              *AgentLoop
	parentID, id    string
	generation      int
	release         func()
	enteredTheModel <-chan string
}

func gitdir1979Launch(t *testing.T) (gitdir1979Child, error) {
	t.Helper()
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	provider, release := w1hInstallSignalProvider(t, al)
	t.Cleanup(release)
	c := gitdir1979Child{al: al, release: release, enteredTheModel: provider.entered}
	c.parentID = newTestSteeringSession(t, al, "ws-1")
	launched, err := NewSteerLauncher(al).Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: c.parentID,
		TargetAgentID:     testDefaultAgentID,
		Task:              "work in an independent copy",
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "git-folder-1979"},
		Isolation:         &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		return c, err
	}
	c.id, c.generation = launched.SessionID, launched.Generation
	return c, nil
}

// gitdir1979Start dispatches the launched child and waits until its turn has
// reached the model, so its copy exists and is bound.
func gitdir1979Start(t *testing.T, c gitdir1979Child) *session.LifecycleRecord {
	t.Helper()
	dispatch, err := NewSteerLauncher(c.al).Dispatch(context.Background(), c.id, c.generation)
	if err != nil || dispatch.State != steer.DispatchRunning {
		t.Fatalf("setup: dispatch = %+v, error = %v; want running", dispatch, err)
	}
	select {
	case <-c.enteredTheModel:
	case <-time.After(30 * time.Second):
		t.Fatal("setup: the helper did not reach its model")
	}
	rec, err := c.al.GetSessionLifecycleStore().Load(c.id)
	if err != nil || rec.Isolation == nil || !rec.Isolation.Bound() {
		t.Fatalf("setup: isolation record = %+v, error = %v; want a bound copy", rec, err)
	}
	return rec
}

func gitdir1979BeforeCreationRows(t *testing.T) {
	rows := []struct {
		name  string
		place func(t *testing.T, l gitdir1979Layout) (elsewhere string)
	}{
		{"git_file_into_another_workspace", func(t *testing.T, l gitdir1979Layout) string {
			gitdir1979PointWithFile(t, l.project, l.other)
			return l.other
		}},
		{"git_link_outside_the_workspaces", func(t *testing.T, l gitdir1979Layout) string {
			gitdir1979PointWithLink(t, l.project, l.outside)
			return l.outside
		}},
		{"common_folder_in_another_workspace", func(t *testing.T, l gitdir1979Layout) string {
			gitdir1979PointCommonDir(t, l.project, l.other)
			return l.other
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			l := gitdir1979NewLayout(t)
			elsewhere := row.place(t, l)
			want := iso1979Git(t, elsewhere, "rev-parse", "HEAD")
			if got := iso1979Git(t, l.project, "rev-parse", "HEAD"); got != want {
				t.Fatalf("setup: work/proj reads %s, want the other repository's %s", got, want)
			}
			before := gitdir1979Snapshot(t, elsewhere)

			c, err := gitdir1979Launch(t)
			if err == nil {
				rec := gitdir1979Start(t, c)
				t.Fatalf("launch accepted a repository whose git data lies outside the workspace; the copy at %s holds commit %s of that repository",
					rec.Isolation.Path, iso1979Git(t, rec.Isolation.Path, "rev-parse", "HEAD"))
			}
			var refusal *tools.DelegateIsolationRefusalError
			if !errors.As(err, &refusal) || refusal.Text != gitdir1979R10 {
				t.Errorf("launch error = %v\nwant refusal %q", err, gitdir1979R10)
			}
			if entries := gitdir1979Entries(t, filepath.Join(l.wsDir, "children")); len(entries) != 0 {
				t.Errorf("a refused launch left %v in the copies folder", entries)
			}
			if after := gitdir1979Snapshot(t, elsewhere); !reflect.DeepEqual(after, before) {
				t.Errorf("the other repository changed: %s", gitdir1979Diff(before, after))
			}
		})
	}

	// Control: a git folder moved elsewhere inside the same workspace is
	// still the project's own, and its copy is made.
	t.Run("git_folder_elsewhere_in_the_same_workspace", func(t *testing.T) {
		l := gitdir1979NewLayout(t)
		base := iso1979Repo(t, l.project)
		store := filepath.Join(l.wsDir, "work", "stores", "proj.git")
		if err := os.MkdirAll(filepath.Dir(store), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(l.project, ".git"), store); err != nil {
			t.Fatal(err)
		}
		gitdir1979Write(t, filepath.Join(l.project, ".git"), "gitdir: "+store+"\n")

		c, err := gitdir1979Launch(t)
		if err != nil {
			t.Fatalf("launch refused a git folder inside the workspace: %v", err)
		}
		rec := gitdir1979Start(t, c)
		if rec.Isolation.BaseCommit != base {
			t.Fatalf("recorded base = %s, want the project's %s", rec.Isolation.BaseCommit, base)
		}
		if got := iso1979Git(t, rec.Isolation.Path, "rev-parse", "HEAD"); got != base {
			t.Fatalf("copy HEAD = %s, want %s", got, base)
		}
	})
}

// The git folder is replaced while the helper runs; the helper has committed
// in its copy, so the run end would take its branch back.
func gitdir1979BeforeHandBackRows(t *testing.T) {
	rows := []struct {
		name string
		// swap replaces work/proj/.git and returns the repository it now
		// points to; nil keeps the project's own.
		swap func(t *testing.T, l gitdir1979Layout) (elsewhere string)
	}{
		{"git_folder_kept", nil},
		{"git_file_into_another_workspace", func(t *testing.T, l gitdir1979Layout) string {
			gitdir1979PointWithFile(t, l.project, l.other)
			return l.other
		}},
		{"git_link_outside_the_workspaces", func(t *testing.T, l gitdir1979Layout) string {
			gitdir1979PointWithLink(t, l.project, l.outside)
			return l.outside
		}},
		{"common_folder_in_another_workspace", func(t *testing.T, l gitdir1979Layout) string {
			gitdir1979PointCommonDir(t, l.project, l.other)
			return l.other
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			l := gitdir1979NewLayout(t)
			iso1979Repo(t, l.project)
			c, err := gitdir1979Launch(t)
			if err != nil {
				t.Fatalf("setup: launch: %v", err)
			}
			rec := gitdir1979Start(t, c)
			copyDir, branch := rec.Isolation.Path, rec.Isolation.Branch
			tip := iso1979Commit(t, copyDir, "helper.txt", "helper work")

			var elsewhere string
			var before map[string]string
			if row.swap != nil {
				if err = os.Rename(filepath.Join(l.project, ".git"), filepath.Join(l.project, ".git-moved")); err != nil {
					t.Fatal(err)
				}
				elsewhere = row.swap(t, l)
				before = gitdir1979Snapshot(t, elsewhere)
			}

			c.release()
			gitdir1979AwaitHandBack(t, c)

			if row.swap == nil {
				if got := iso1979Git(t, l.project, "rev-parse", "refs/heads/"+branch); got != tip {
					t.Fatalf("project branch = %s, want the helper's commit %s", got, tip)
				}
				return
			}
			if out, gitErr := iso1979GitErr(elsewhere, "rev-parse", "-q", "--verify", "refs/heads/"+branch); gitErr == nil {
				t.Errorf("the other repository received branch %s at %s", branch, strings.TrimSpace(out))
			}
			if _, gitErr := iso1979GitErr(elsewhere, "cat-file", "-e", tip); gitErr == nil {
				t.Errorf("the other repository received the helper's commit %s", tip)
			}
			if after := gitdir1979Snapshot(t, elsewhere); !reflect.DeepEqual(after, before) {
				t.Errorf("the other repository changed: %s", gitdir1979Diff(before, after))
			}
			cur, loadErr := c.al.GetSessionLifecycleStore().Load(c.id)
			if loadErr != nil || cur.Isolation == nil {
				t.Fatalf("record after the run end = %+v, error = %v; want the copy kept", cur, loadErr)
			}
			if cur.Isolation.BranchFetched {
				t.Error("the record says the branch was taken into the project")
			}
			if got := iso1979Git(t, copyDir, "rev-parse", "HEAD"); got != tip {
				t.Errorf("kept copy HEAD = %s, want the helper's commit %s", got, tip)
			}
		})
	}
}

// gitdir1979AwaitHandBack waits for the helper's hand-back, then requires
// exactly one end-of-copy notice and one hand-back, the notice first. Every
// caller's run is uninterrupted: after a gateway restart the notice may arrive
// after the hand-back (#1979 spec, FR-038), and this order must not be required.
func gitdir1979AwaitHandBack(t *testing.T, c gitdir1979Child) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		rec, err := c.al.GetSessionLifecycleStore().Load(c.id)
		if err != nil {
			t.Fatal(err)
		}
		msgs := parentInbox1979(t, c.al, c.parentID, c.id)
		kinds := make([]string, 0, len(msgs))
		for _, m := range msgs {
			kind, kindErr := m.Discriminator()
			if kindErr != nil {
				t.Fatal(kindErr)
			}
			kinds = append(kinds, kind)
		}
		if rec.State == session.LifecycleCompleted && slices.Contains(kinds, "handback") {
			if !slices.Equal(kinds, []string{"error", "handback"}) {
				t.Fatalf("messages to the parent = %q, want one notice, then one hand-back", kinds)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatalf("no hand-back: state = %s, %d messages", rec.State, len(msgs))
		case <-tick.C:
		}
	}
}

func gitdir1979Entries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// gitdir1979Snapshot records every file under root with its content hash.
func gitdir1979Snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		files[rel] = fmt.Sprintf("%x", sha256.Sum256(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func gitdir1979Diff(before, after map[string]string) string {
	var changes []string
	for name, sum := range after {
		if old, ok := before[name]; !ok {
			changes = append(changes, "added "+name)
		} else if old != sum {
			changes = append(changes, "changed "+name)
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			changes = append(changes, "removed "+name)
		}
	}
	return strings.Join(changes, ", ")
}

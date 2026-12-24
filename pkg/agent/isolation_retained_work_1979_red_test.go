package agent

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// #1979 FR-012: HEAD and every branch, tag and stash must be checked against
// the recorded base without reading the copy's config. An unreadable ref
// store keeps the copy. The hand-back requirement names work not on the
// reported branch, without making an automatic commit.
func TestIsolationRetainedWork1979(t *testing.T) {
	t.Run("clean_check", retainedWork1979CleanRows)
	t.Run("hand_back", retainedWork1979HandBackRows)
}

type retainedWork1979Copy struct {
	source string
	folder string
	branch string
	base   string
}

func retainedWork1979NewCopy(t *testing.T) retainedWork1979Copy {
	t.Helper()
	root := t.TempDir()
	f := retainedWork1979Copy{
		source: filepath.Join(root, "project"),
		folder: filepath.Join(root, "children", "retained-work"),
		branch: gitevidence.ChildCopyBranch("retained-work"),
	}
	f.base = iso1979Repo(t, f.source)
	if err := os.MkdirAll(filepath.Dir(f.folder), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := gitevidence.CreateChildCopy(context.Background(), f.source, f.folder, f.branch, f.base); err != nil {
		t.Fatalf("setup: create independent copy: %v", err)
	}
	return f
}

func retainedWork1979CleanRows(t *testing.T) {
	rows := []struct {
		name     string
		kind     string
		keep     bool
		refError bool
	}{
		{"other_branch_commit_then_back_at_base", "other", true, false},
		{"tag_only_on_non_base_commit", "tag", true, false},
		{"stash_with_clean_working_files", "stash", true, false},
		{"detached_head_on_non_base_commit", "detached", true, false},
		{"base_only_ignores_copy_config", "base", false, false},
		{"unreadable_ref_store_is_kept", "ref-error", true, true},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f := retainedWork1979NewCopy(t)
			retainedWork1979Prepare(t, f, row.kind)
			if got := iso1979Git(t, f.folder, "status", "--porcelain", "--untracked-files=all"); got != "" {
				t.Fatalf("setup: files must be unchanged in this ref-only row, got %q", got)
			}
			if got := iso1979Git(t, f.folder, "rev-parse", "refs/heads/"+f.branch); got != f.base {
				t.Fatalf("setup: copy branch = %s, want recorded base %s", got, f.base)
			}
			if err := gitevidence.FetchChildCopy(context.Background(), f.source, f.folder, f.branch); err != nil {
				t.Fatalf("setup: fetch the reported branch: %v", err)
			}
			if row.refError {
				retainedWork1979BreakRefs(t, f.folder)
			} else {
				// FR-012: even invalid local config is not an input to ref inspection.
				retainedWork1979Write(t, f.folder, filepath.Join(".git", "config"), "[invalid\n")
			}
			before := retainedWork1979Snapshot(t, f.folder)
			changed, checkErr := gitevidence.CheckChildCopy(context.Background(), f.source, f.folder, f.branch, f.base)
			if row.refError {
				if checkErr == nil && !changed {
					t.Error("FR-012: an unreadable ref store was reported clean; the copy must be kept")
				}
			} else if checkErr != nil || changed != row.keep {
				t.Errorf("FR-012: changed = %v, error = %v; want changed = %v without using copy config", changed, checkErr, row.keep)
			}
			retainedWork1979Unchanged(t, before, f.folder)
			removed, removeErr := gitevidence.RemoveChildCopy(context.Background(), f.source, f.folder, f.branch, f.base)
			if row.keep {
				if removeErr == nil || removed.PartlyRemoved {
					t.Errorf("FR-012: retained copy removal result = %+v, error = %v; want a refusal with nothing removed", removed, removeErr)
				}
				retainedWork1979Unchanged(t, before, f.folder)
				if got := iso1979Git(t, f.source, "rev-parse", "refs/heads/"+f.branch); got != f.base {
					t.Errorf("FR-012: retained source branch = %s, want recorded base %s", got, f.base)
				}
			} else {
				if removeErr != nil || removed.PartlyRemoved {
					t.Errorf("FR-012: base-only removal = %+v, error = %v; want the folder removed", removed, removeErr)
				}
				if _, statErr := os.Stat(f.folder); !os.IsNotExist(statErr) {
					t.Errorf("FR-012: base-only folder stat = %v, want not found", statErr)
				}
				// A clean end is a folder deletion only: the project's branch
				// of that name is neither read nor deleted.
				if got := iso1979Git(t, f.source, "rev-parse", "refs/heads/"+f.branch); got != f.base {
					t.Errorf("FR-012: project branch = %s, want it left at %s", got, f.base)
				}
			}
			if got := iso1979Git(t, f.source, "rev-parse", "HEAD"); got != f.base {
				t.Errorf("FR-012: source HEAD = %s, want unchanged base %s", got, f.base)
			}
		})
	}
}

func retainedWork1979Prepare(t *testing.T, f retainedWork1979Copy, kind string) {
	t.Helper()
	switch kind {
	case "other", "both":
		if kind == "both" {
			iso1979Commit(t, f.folder, "branch-work.txt", "committed on the reported branch\n")
		}
		iso1979Git(t, f.folder, "switch", "-c", "feature")
		other := iso1979Commit(t, f.folder, "feature-work.txt", "committed on another branch\n")
		iso1979Git(t, f.folder, "switch", f.branch)
		if other == f.base || iso1979Git(t, f.folder, "rev-parse", "refs/heads/feature") != other {
			t.Fatal("setup: the feature branch must retain its distinct commit")
		}
		if kind == "both" {
			retainedWork1979Write(t, f.folder, "uncommitted.txt", "work not committed\n")
		}
	case "tag", "detached":
		// A separate commit with the base tree isolates the ref/HEAD rule
		// from file changes and from any additional branch.
		tree := iso1979Git(t, f.folder, "rev-parse", f.base+"^{tree}")
		commit := iso1979Git(t, f.folder, "commit-tree", tree, "-p", f.base, "-m", "saved work")
		if commit == f.base {
			t.Fatal("setup: the saved commit must differ from the base")
		}
		if kind == "tag" {
			iso1979Git(t, f.folder, "tag", "-a", "saved-work", "-m", "saved work", commit)
			if got := iso1979Git(t, f.folder, "rev-parse", "refs/tags/saved-work^{commit}"); got != commit {
				t.Fatalf("setup: tag target = %s, want %s", got, commit)
			}
		} else {
			iso1979Git(t, f.folder, "switch", "--detach", commit)
			if got := iso1979Git(t, f.folder, "rev-parse", "HEAD"); got != commit {
				t.Fatalf("setup: detached HEAD = %s, want %s", got, commit)
			}
		}
	case "stash":
		retainedWork1979Write(t, f.folder, "readme.txt", "stashed work\n")
		iso1979Git(t, f.folder, "stash", "push", "-m", "saved work")
		if got := iso1979Git(t, f.folder, "rev-parse", "refs/stash"); got == f.base {
			t.Fatal("setup: the stash must point to a distinct commit")
		}
	case "uncommitted":
		retainedWork1979Write(t, f.folder, "uncommitted.txt", "work not committed\n")
	case "reported":
		iso1979Commit(t, f.folder, "branch-work.txt", "committed on the reported branch\n")
	case "base", "ref-error":
	default:
		t.Fatalf("setup: unknown retained-work row %q", kind)
	}
}

func retainedWork1979BreakRefs(t *testing.T, folder string) {
	t.Helper()
	// FR-012: corrupt packed refs cause a real read error even for a process
	// that can read mode-000 files. No permission-based skip is needed.
	retainedWork1979Write(t, folder, filepath.Join(".git", "packed-refs"), "not-a-packed-ref\n")
	out, err := iso1979GitErr(folder, "for-each-ref", "--format=%(objectname)")
	if err == nil || !strings.Contains(out, "packed-refs") {
		t.Fatalf("setup: ref-read instrument = %q, %v; want a packed-refs read error", out, err)
	}
	t.Logf("fixture ref-read error confirmed: %s", strings.TrimSpace(out))
}

func retainedWork1979HandBackRows(t *testing.T) {
	const sentence = "Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch."
	for _, row := range []struct {
		name string
		kind string
		want int
	}{
		{"another_branch_commit", "other", 1},
		{"uncommitted_file_only", "uncommitted", 1},
		{"other_branch_and_uncommitted_plus_reported_commit", "both", 1},
		{"all_work_on_reported_branch", "reported", 0},
	} {
		t.Run(row.name, func(t *testing.T) {
			al, f, parentID, childID, release := retainedWork1979RunningChild(t)
			retainedWork1979Prepare(t, f, row.kind)
			before := retainedWork1979Snapshot(t, f.folder)
			release()
			result := retainedWork1979AwaitHandBack(t, al, parentID, childID)
			retainedWork1979Unchanged(t, before, f.folder)
			retainedWork1979KeptResult(t, result)
			if got := strings.Count(result, sentence); got != row.want {
				t.Errorf("#1979 hand-back: exact folder-only-work sentence occurs %d times, want %d; result = %q", got, row.want, result)
			}
			if got := iso1979Git(t, f.source, "rev-parse", "HEAD"); got != f.base {
				t.Errorf("#1979: source HEAD = %s, want unchanged base %s", got, f.base)
			}
		})
	}
}

// retainedWork1979KeptResult checks the text is the kept-copy result whose
// question "is all work on the branch" was answered, so that a missing
// folder-only-work sentence means all work is on the branch.
func retainedWork1979KeptResult(t *testing.T, result string) {
	t.Helper()
	if !strings.Contains(result, "Its changes are kept, not merged") || strings.Contains(result, "could not be checked whether") {
		t.Fatalf("setup: the parent got no checked result about the kept copy: %q", result)
	}
}

// #1979 hand-back: observe the durable completion and its actual inbox
// messages. A finished turn body alone does not establish either fact. The
// isolation result is its own parent notice, normally just before the
// hand-back, and is not appended to the hand-back (FR-038), so the parent
// gets exactly one notice and one hand-back; the returned text holds both.
func retainedWork1979AwaitHandBack(t *testing.T, al *AgentLoop, parentID, childID string) string {
	t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		rec, err := al.GetSessionLifecycleStore().Load(childID)
		if err != nil {
			t.Fatalf("read hand-back completion: %v", err)
		}
		msgs, _, _, err := al.GetMessageInboxStore().Drain(parentID, childID, "", 10)
		if err != nil {
			t.Fatalf("read hand-back inbox: %v", err)
		}
		notices, handBacks := []string{}, []string{}
		for _, m := range msgs {
			kind, kindErr := m.Discriminator()
			if kindErr != nil {
				t.Fatalf("read message kind: %v", kindErr)
			}
			switch kind {
			case "error":
				body, decodeErr := m.AsSessionMessageError()
				if decodeErr != nil {
					t.Fatalf("decode notice: %v", decodeErr)
				}
				notices = append(notices, body.Text)
			case "handback":
				body, decodeErr := m.AsSessionMessageHandback()
				if decodeErr != nil {
					t.Fatalf("decode hand-back: %v", decodeErr)
				}
				handBacks = append(handBacks, body.ResultSoFar)
			default:
				t.Fatalf("message kind = %q, want only the isolation notice and the hand-back", kind)
			}
		}
		if len(notices) > 1 || len(handBacks) > 1 {
			t.Fatalf("notices = %d, hand-backs = %d, want one of each: %q %q", len(notices), len(handBacks), notices, handBacks)
		}
		if rec.Terminal() && rec.State != session.LifecycleCompleted {
			t.Fatalf("hand-back completion state = %s, want completed", rec.State)
		}
		if rec.State == session.LifecycleCompleted && len(notices) == 1 && len(handBacks) == 1 {
			return notices[0] + "\n" + handBacks[0]
		}
		select {
		case <-deadline.C:
			t.Fatalf("hand-back did not settle: state = %s, notices = %d, hand-backs = %d; want completed, one notice and one hand-back", rec.State, len(notices), len(handBacks))
		case <-tick.C:
		}
	}
}

func retainedWork1979RunningChild(t *testing.T) (*AgentLoop, retainedWork1979Copy, string, string, func()) {
	t.Helper()
	home, wsDir := iso1979Home(t)
	source := filepath.Join(wsDir, "work", "proj")
	base := iso1979Repo(t, source)
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	provider, release := w1hInstallSignalProvider(t, al)
	t.Cleanup(release)
	parentID := newTestSteeringSession(t, al, "ws-1")
	launcher := NewSteerLauncher(al)
	launched, err := launcher.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: parentID,
		TargetAgentID:     testDefaultAgentID,
		Task:              "work in an independent copy",
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "retained-work-1979"},
		Isolation:         &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		t.Fatalf("setup: launch isolated helper: %v", err)
	}
	if dispatch, dispatchErr := launcher.Dispatch(context.Background(), launched.SessionID, launched.Generation); dispatchErr != nil || dispatch.State != steer.DispatchRunning {
		t.Fatalf("setup: dispatch = %+v, error = %v; want running", dispatch, dispatchErr)
	}
	select {
	case <-provider.entered:
	case <-time.After(30 * time.Second):
		t.Fatal("setup: isolated helper did not reach its provider")
	}
	rec, err := al.GetSessionLifecycleStore().Load(launched.SessionID)
	if err != nil || rec.Isolation == nil || !rec.Isolation.Bound() {
		t.Fatalf("setup: bound isolation record = %+v, error = %v", rec, err)
	}
	f := retainedWork1979Copy{source: source, folder: rec.Isolation.Path, branch: rec.Isolation.Branch, base: base}
	if rec.Isolation.BaseCommit != base || f.folder != isolationCopyDir(home, "ws-1", launched.SessionID) {
		t.Fatalf("setup: recorded isolation = %+v, want this helper's copy at the recorded base %s", rec.Isolation, base)
	}
	return al, f, parentID, launched.SessionID, release
}

func retainedWork1979Write(t *testing.T, root, name, contents string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

// #1979: retained work and commit/ref data stay byte-identical across the
// check or hand-back. Index stat refreshes are not automatic commits.
func retainedWork1979Snapshot(t *testing.T, folder string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	walk := func(root string, skipGit bool) {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if skipGit && entry.IsDir() && entry.Name() == ".git" {
				return filepath.SkipDir
			}
			if entry.IsDir() {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			relative, err := filepath.Rel(folder, path)
			if err != nil {
				return err
			}
			out[filepath.ToSlash(relative)] = fmt.Sprintf("%x", sha256.Sum256(raw))
			return nil
		})
		if err != nil {
			t.Fatalf("snapshot retained work: %v", err)
		}
	}
	walk(folder, true)
	for _, name := range []string{"HEAD", "refs", "packed-refs", "logs", "objects"} {
		path := filepath.Join(folder, ".git", name)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			continue
		} else if err != nil {
			t.Fatalf("snapshot git data: %v", err)
		}
		walk(path, false)
	}
	return out
}

func retainedWork1979Unchanged(t *testing.T, before map[string]string, folder string) {
	t.Helper()
	if info, err := os.Stat(folder); err != nil || !info.IsDir() {
		t.Errorf("#1979: retained copy is missing or not a folder: %v", err)
		return
	}
	if after := retainedWork1979Snapshot(t, folder); !reflect.DeepEqual(after, before) {
		t.Errorf("#1979: work, HEAD, refs or commit objects changed during inspection/hand-back; no automatic commit is allowed\nbefore: %v\nafter: %v", before, after)
	}
}

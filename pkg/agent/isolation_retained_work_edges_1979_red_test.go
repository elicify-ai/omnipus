package agent

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// #1979 FR-012: project tags are not copied into a helper's repository.
// A helper that changes nothing is checked as unchanged and removed at run end.
// The hand-back requirement includes stash-only work, but not a tag whose target
// is already in the reported branch's history.
func TestIsolationRetainedWorkEdges1979(t *testing.T) {
	t.Run("older_project_tag_unchanged_copy_removed_at_run_end", retainedWork1979OlderProjectTag)
	t.Run("stash_only_hand_back", retainedWork1979StashHandBack)
	t.Run("older_tag_in_branch_history_no_sentence", retainedWork1979OlderTagHandBack)
}

func retainedWork1979OlderProjectTag(t *testing.T) {
	al, f, parentID, childID, _, release := retainedWork1979HistoryChild(t, true)
	if tags := iso1979Git(t, f.folder, "for-each-ref", "--format=%(refname)", "refs/tags"); tags != "" {
		t.Errorf("FR-012: an unchanged helper copy contains project tags %q; want no copied tags", tags)
	}
	retainedWork1979OnlyBaseBranch(t, f)
	before := retainedWork1979Snapshot(t, f.folder)
	release()
	_ = retainedWork1979AwaitHandBack(t, al, parentID, childID)
	// The spec's exact notice for a clean removal.
	want := testDefaultAgentID + " left work/proj unchanged, so its isolated copy was removed."
	if got := retainedWork1979Notice(t, al, parentID, childID); got != want {
		t.Errorf("FR-012: isolation notice = %q; want %q", got, want)
	}
	rec := retainedWork1979AwaitCopyRemoved(t, al, childID, f.folder)
	if rec.Isolation != nil {
		t.Errorf("FR-012: the record of a removed copy still has its binding %+v; want it cleared", rec.Isolation)
	}
	if rec.IsolationCopyRemoved == nil {
		t.Error("FR-012: the record has no copy-removed marker after a clean removal")
	}
	if _, statErr := os.Stat(f.folder); !os.IsNotExist(statErr) {
		t.Errorf("FR-012: unchanged copy still exists after run end: stat error = %v", statErr)
		if statErr == nil {
			retainedWork1979Unchanged(t, before, f.folder)
		}
	}
	out, branchErr := iso1979GitErr(f.source, "show-ref", "--verify", "--quiet", "refs/heads/"+f.branch)
	var exit *exec.ExitError
	if !errors.As(branchErr, &exit) || exit.ExitCode() != 1 {
		t.Errorf("FR-012: an unchanged copy left a branch in the project: output = %q, error = %v; want git exit 1", out, branchErr)
	}
	if got := iso1979Git(t, f.source, "rev-parse", "HEAD"); got != f.base {
		t.Errorf("FR-012: source HEAD = %s, want unchanged base %s", got, f.base)
	}
}

// retainedWork1979Notice is the text of the one isolation notice the parent
// received from the helper.
func retainedWork1979Notice(t *testing.T, al *AgentLoop, parentID, childID string) string {
	t.Helper()
	msgs, _, _, err := al.GetMessageInboxStore().Drain(parentID, childID, "", 10)
	if err != nil {
		t.Fatalf("read the parent's inbox: %v", err)
	}
	for _, m := range msgs {
		if kind, kindErr := m.Discriminator(); kindErr == nil && kind == "error" {
			body, decodeErr := m.AsSessionMessageError()
			if decodeErr != nil {
				t.Fatalf("decode notice: %v", decodeErr)
			}
			return body.Text
		}
	}
	t.Fatal("the parent received no isolation notice")
	return ""
}

// FR-012: cleanup can settle after final publication. Observe the recorded
// removal and the actual removal, with the same synchronization bound as the
// durable hand-back wait, then assert the required outcome rather than timing.
func retainedWork1979AwaitCopyRemoved(t *testing.T, al *AgentLoop, childID, folder string) *session.LifecycleRecord {
	t.Helper()
	deadline := time.NewTimer(20 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		rec, err := al.GetSessionLifecycleStore().Load(childID)
		if err != nil || rec == nil {
			t.Fatalf("FR-012: record of the finished helper = %+v, error = %v", rec, err)
		}
		_, statErr := os.Stat(folder)
		if rec.Isolation == nil && rec.IsolationCopyRemoved != nil && os.IsNotExist(statErr) {
			return rec
		}
		select {
		case <-deadline.C:
			return rec
		case <-tick.C:
		}
	}
}

func retainedWork1979StashHandBack(t *testing.T) {
	al, f, parentID, childID, release := retainedWork1979RunningChild(t)
	retainedWork1979Prepare(t, f, "stash")
	retainedWork1979OnlyBaseBranch(t, f)
	before := retainedWork1979Snapshot(t, f.folder)
	release()
	result := retainedWork1979AwaitHandBack(t, al, parentID, childID)
	retainedWork1979Unchanged(t, before, f.folder)
	retainedWork1979KeptResult(t, result)
	const sentence = "Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch."
	if got := strings.Count(result, sentence); got != 1 {
		t.Errorf("#1979 hand-back: stash-only sentence occurs %d times, want 1; result = %q", got, result)
	}
	if got := iso1979Git(t, f.source, "rev-parse", "HEAD"); got != f.base {
		t.Errorf("#1979: source HEAD = %s, want unchanged base %s", got, f.base)
	}
}

func retainedWork1979OlderTagHandBack(t *testing.T) {
	al, f, parentID, childID, ancestor, release := retainedWork1979HistoryChild(t, false)
	iso1979Git(t, f.folder, "tag", "-a", "history-marker", "-m", "saved history", ancestor)
	if got := iso1979Git(t, f.folder, "rev-parse", "refs/tags/history-marker^{commit}"); got != ancestor {
		t.Fatalf("setup: older tag target = %s, want ancestor %s", got, ancestor)
	}
	iso1979Git(t, f.folder, "merge-base", "--is-ancestor", ancestor, f.base)
	retainedWork1979OnlyBaseBranch(t, f)
	before := retainedWork1979Snapshot(t, f.folder)
	release()
	result := retainedWork1979AwaitHandBack(t, al, parentID, childID)
	retainedWork1979Unchanged(t, before, f.folder)
	retainedWork1979KeptResult(t, result)
	const sentence = "Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch."
	if got := strings.Count(result, sentence); got != 0 {
		t.Errorf("#1979 hand-back: older in-history tag sentence occurs %d times, want 0; result = %q", got, result)
	}
	if got := iso1979Git(t, f.source, "rev-parse", "HEAD"); got != f.base {
		t.Errorf("#1979: source HEAD = %s, want unchanged base %s", got, f.base)
	}
}

func retainedWork1979OnlyBaseBranch(t *testing.T, f retainedWork1979Copy) {
	t.Helper()
	if got := iso1979Git(t, f.folder, "status", "--porcelain", "--untracked-files=all"); got != "" {
		t.Fatalf("setup: working files = %q, want clean files", got)
	}
	if got := iso1979Git(t, f.folder, "for-each-ref", "--format=%(refname)", "refs/heads"); got != "refs/heads/"+f.branch {
		t.Fatalf("setup: local branches = %q, want only the reported branch %s", got, f.branch)
	}
	if got := iso1979Git(t, f.folder, "rev-parse", "HEAD"); got != f.base {
		t.Fatalf("setup: HEAD = %s, want recorded base %s", got, f.base)
	}
}

func retainedWork1979HistoryChild(t *testing.T, tagInProject bool) (*AgentLoop, retainedWork1979Copy, string, string, string, func()) {
	t.Helper()
	home, wsDir := iso1979Home(t)
	source := filepath.Join(wsDir, "work", "proj")
	ancestor := iso1979Repo(t, source)
	if tagInProject {
		iso1979Git(t, source, "tag", "-a", "history-marker", "-m", "saved history", ancestor)
	}
	base := iso1979Commit(t, source, "base-work.txt", "project base after the older commit\n")
	if base == ancestor {
		t.Fatal("setup: the tag's commit must be a proper ancestor of the base")
	}
	iso1979Git(t, source, "merge-base", "--is-ancestor", ancestor, base)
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
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "retained-history-1979"},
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
		t.Fatalf("setup: recorded isolation = %+v, want this copy at the recorded base %s", rec.Isolation, base)
	}
	return al, f, parentID, launched.SessionID, ancestor, release
}

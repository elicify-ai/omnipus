// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979, spec US-3, FR-012, FR-025 and FR-027: what happens to an isolated
// helper's copy when its run reaches a final end.
//
// Oracles (spec "delegation-isolated-workspace-spec.md", "Hand-back and
// stop-notice texts"):
//   - clean: the copy folder is removed, the project never gains a branch,
//     the hand-back says the copy was removed (SC-004).
//   - changed: the branch is taken into the project, and the hand-back names
//     folder, branch and base only after that fetch succeeded.
//   - failed fetch: the hand-back names the folder and the reason only.
//   - a process still using the copy: no fetch, no removal, the deferral is
//     visible.
//   - removal failed partway: the hand-back says the copy was only partly
//     removed and what remains; nothing retries.
//
// Every row drives a real admitted child to its real final end. The child's
// only stand-in is the model: its first reply is held until the test has
// prepared the copy.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

const (
	efRunTask   = "produce the artifact in your copy"
	efRunAnswer = "ef1979-run-end-answer"
)

// efRun is one child held at its first model call.
type efRun struct {
	f       *geRow17Fixture
	al      *AgentLoop
	childID string
	copyDir string
	release chan struct{}
	// toolOutput is the text the child's tool call returned, if it made one.
	toolOutput chan string
}

// efStart delegates work/proj with isolation. The child's first model call
// waits for release; then it runs background (when not empty) in its own
// shell, and ends with efRunAnswer.
func efStart(t *testing.T, f *geRow17Fixture, background string) *efRun {
	t.Helper()
	r := &efRun{f: f, al: f.al, release: make(chan struct{}), toolOutput: make(chan string, 1)}
	entered := make(chan struct{}, 1)
	// Without these the hand-back never reaches the parent.
	wireSteerCompletionDeps(t, f.al)
	calls := 0
	f.prov.script = func(msgs []providers.Message, defs []providers.ToolDefinition) *providers.LLMResponse {
		childTurn := false
		for _, m := range msgs {
			if strings.Contains(m.Content, efRunTask) {
				childTurn = true
			}
		}
		if !childTurn || len(defs) == 0 {
			return nil
		}
		calls++
		if calls == 1 {
			entered <- struct{}{}
			<-r.release
			if background != "" {
				args := map[string]any{"action": "run", "command": background, "run_in_background": true}
				raw, err := json.Marshal(args)
				if err != nil {
					panic(err)
				}
				return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
					ID: "ef1979-call-1", Type: "function", Name: "bash", Arguments: args,
					Function: &providers.FunctionCall{Name: "bash", Arguments: string(raw)},
				}}}
			}
		}
		if calls == 2 && background != "" {
			for _, m := range msgs {
				if m.Role == "tool" {
					select {
					case r.toolOutput <- m.Content:
					default:
					}
				}
			}
		}
		return &providers.LLMResponse{Content: efRunAnswer}
	}

	res, err := f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: f.steerer,
		TargetAgentID:     testDefaultAgentID,
		Task:              efRunTask,
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-ef1979"},
		Isolation:         &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	dr, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if err != nil || dr.State != steer.DispatchRunning {
		t.Fatalf("Dispatch = %+v, %v; want running", dr, err)
	}
	r.childID = res.SessionID
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("PRECONDITION: the helper's model was not called within 30 s")
	}
	rec := r.record(t)
	if rec.Isolation == nil || !rec.Isolation.Bound() || rec.Isolation.BaseCommit != f.head {
		t.Fatalf("PRECONDITION: bound isolation = %+v, want a copy bound at base %s", rec.Isolation, f.head)
	}
	r.copyDir = rec.Isolation.Path
	return r
}

func (r *efRun) record(t *testing.T) *session.LifecycleRecord {
	t.Helper()
	rec, err := r.al.GetSessionLifecycleStore().Load(r.childID)
	if err != nil {
		t.Fatalf("Load(%s): %v", r.childID, err)
	}
	return rec
}

// finish releases the model and waits for the run's final end: a terminal
// record and the child's answer in the parent's inbox. It returns the parent's
// inbox as text. This is the control of every row: the run itself ended well.
func (r *efRun) finish(t *testing.T) string {
	t.Helper()
	close(r.release)
	deadline := time.Now().Add(40 * time.Second)
	for {
		rec := r.record(t)
		entries, err := r.al.GetMessageInboxStore().Entries(r.f.steerer)
		if err != nil {
			t.Fatalf("Entries(parent): %v", err)
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(entries); err != nil {
			t.Fatal(err)
		}
		if rec.Terminal() && strings.Contains(buf.String(), efRunAnswer) {
			if rec.State != session.LifecycleCompleted {
				t.Fatalf("CONTROL: the run ended in state %s, want completed; inbox: %s", rec.State, buf.String())
			}
			return buf.String()
		}
		if time.Now().After(deadline) {
			t.Fatalf("CONTROL: no final end with the answer in the parent's inbox within 40 s (state %s): %s", rec.State, buf.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (r *efRun) branch() string { return "worktree-" + r.childID }

func efSourceHasBranch(t *testing.T, proj, branch string) bool {
	t.Helper()
	return geRow17Git(t, proj, "for-each-ref", "--format=%(refname)", "refs/heads/"+branch) != ""
}

func efCommitInCopy(t *testing.T, copyDir string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(copyDir, "report-ef1979.txt"), []byte("from-copy"), 0o644); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, copyDir, "add", "-A")
	geRow17Git(t, copyDir, "commit", "-q", "-m", "artifact")
	return geRow17Git(t, copyDir, "rev-parse", "HEAD")
}

// efLivePIDs returns the processes whose command line is "sleep <arg>".
func efLivePIDs(t *testing.T, arg string) []int {
	t.Helper()
	dirs, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatalf("read /proc: %v", err)
	}
	var pids []int
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", d.Name(), "cmdline"))
		if err != nil {
			continue // the process ended between the listing and the read
		}
		if string(raw) == "sleep\x00"+arg+"\x00" {
			pids = append(pids, pid)
		}
	}
	return pids
}

// efRequireAlive proves the helper's background process started and outlived
// the run's end, so the row really has a live user of the copy.
func efRequireAlive(t *testing.T, r *efRun, arg string) {
	t.Helper()
	pids := efLivePIDs(t, arg)
	t.Cleanup(func() {
		for _, pid := range efLivePIDs(t, arg) {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
		}
	})
	if len(pids) == 0 {
		out := "(no tool result)"
		select {
		case out = <-r.toolOutput:
		default:
		}
		t.Fatalf("PRECONDITION: the helper's background process (sleep %s) is not alive after the run's end; tool result: %s", arg, out)
	}
}

func TestIsolationRunEnd_CleanCopyRemovedWithoutAnyBranch(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	inbox := r.finish(t)

	if !strings.Contains(inbox, "unchanged, so its isolated copy was removed.") {
		t.Errorf("the hand-back does not say the unchanged copy was removed: %s", inbox)
	}
	if _, err := os.Lstat(r.copyDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the clean copy folder %s is still there after the final end (%v)", r.copyDir, err)
	}
	if efSourceHasBranch(t, f.proj, r.branch()) {
		t.Errorf("the project gained branch %s from a clean run", r.branch())
	}
	rec := r.record(t)
	if rec.Isolation != nil && rec.Isolation.Bound() {
		t.Errorf("the binding is still recorded after removal: %+v", rec.Isolation)
	}
	if rec.IsolationCopyRemoved == nil {
		t.Errorf("no copy-removed marker on the record")
	}
}

func TestIsolationRunEnd_BranchNamedOnlyAfterFetch(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	tip := efCommitInCopy(t, r.copyDir)
	if efSourceHasBranch(t, f.proj, r.branch()) {
		t.Fatalf("PRECONDITION: the project already has %s before the run ended", r.branch())
	}
	inbox := r.finish(t)

	for _, want := range []string{
		"Its changes are kept, not merged: folder " + r.copyDir + ", branch " + r.branch() + " in ",
		"at commit " + f.head[:7],
		"Please merge the branch in the project; don't run git in the helper's folder.",
	} {
		if !strings.Contains(inbox, want) {
			t.Errorf("hand-back lacks %q: %s", want, inbox)
		}
	}
	if !efSourceHasBranch(t, f.proj, r.branch()) {
		t.Errorf("the project has no branch %s after a changed run", r.branch())
	} else if got := geRow17Git(t, f.proj, "rev-parse", "refs/heads/"+r.branch()); got != tip {
		t.Errorf("project branch %s = %s, want the copy's commit %s", r.branch(), got, tip)
	}
	if _, err := os.Lstat(r.copyDir); err != nil {
		t.Errorf("the changed copy must be kept: %v", err)
	}
	rec := r.record(t)
	if rec.Isolation == nil || !rec.Isolation.BranchFetched || rec.Isolation.Changed == nil || !*rec.Isolation.Changed {
		t.Errorf("record = %+v, want a fetched branch and changed=true", rec.Isolation)
	}
}

func TestIsolationRunEnd_FailedFetchNamesFolderAndReasonOnly(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	efCommitInCopy(t, r.copyDir)
	// The check passes and the hand-over's object transfer itself fails, on
	// the receiving side (git index-pack).
	efWrapGit(t, "index-pack", "fail")
	inbox := r.finish(t)

	for _, want := range []string{
		"but its branch could not be carried into ",
		"ef1979 fault",
		"The copy stays at folder " + r.copyDir + ". Nothing was merged.",
	} {
		if !strings.Contains(inbox, want) {
			t.Errorf("hand-back lacks %q: %s", want, inbox)
		}
	}
	if strings.Contains(inbox, r.branch()) {
		t.Errorf("the hand-back names branch %s although nothing was fetched: %s", r.branch(), inbox)
	}
	if efSourceHasBranch(t, f.proj, r.branch()) {
		t.Errorf("the project has branch %s after a refused fetch", r.branch())
	}
	if _, err := os.Lstat(r.copyDir); err != nil {
		t.Errorf("the copy must be kept after a failed fetch: %v", err)
	}
	if rec := r.record(t); rec.Isolation == nil || rec.Isolation.BranchFetched {
		t.Errorf("record = %+v, want a kept binding without a fetched branch", rec.Isolation)
	}
}

func TestIsolationRunEnd_ChangedCopyInUseIsNotFetched(t *testing.T) {
	const arg = "47.197901"
	f := geRow17Loop(t)
	r := efStart(t, f, "sleep "+arg)
	efCommitInCopy(t, r.copyDir)
	inbox := r.finish(t)
	efRequireAlive(t, r, arg)

	if efSourceHasBranch(t, f.proj, r.branch()) {
		t.Errorf("the project has branch %s although a process still uses the copy", r.branch())
	}
	if _, err := os.Lstat(r.copyDir); err != nil {
		t.Errorf("a copy in use must be kept: %v", err)
	}
	efAssertStillInUse(t, f, r, inbox)
	if strings.Contains(inbox, r.branch()) {
		t.Errorf("the hand-back names branch %s before any fetch: %s", r.branch(), inbox)
	}
}

func TestIsolationRunEnd_CleanCopyInUseIsKeptAndSaid(t *testing.T) {
	const arg = "47.197902"
	f := geRow17Loop(t)
	r := efStart(t, f, "sleep "+arg)
	inbox := r.finish(t)
	efRequireAlive(t, r, arg)

	efAssertStillInUse(t, f, r, inbox)
	if _, err := os.Lstat(r.copyDir); err != nil {
		t.Errorf("a copy in use must be kept: %v", err)
	}
	if efSourceHasBranch(t, f.proj, r.branch()) {
		t.Errorf("the project gained branch %s on the clean path", r.branch())
	}
}

func TestIsolationRunEnd_PartialRemovalSaysWhatRemains(t *testing.T) {
	f := geRow17Loop(t)
	// The stuck folder is ignored by a rule the base has, so the copy stays
	// clean.
	if err := os.WriteFile(filepath.Join(f.proj, ".gitignore"), []byte("stuck-ef1979/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, f.proj, "add", "-A")
	geRow17Git(t, f.proj, "commit", "-q", "-m", "ignore")
	f.head = geRow17Git(t, f.proj, "rev-parse", "HEAD")

	r := efStart(t, f, "")
	stuck := filepath.Join(r.copyDir, "stuck-ef1979")
	if err := os.MkdirAll(stuck, 0o755); err != nil {
		t.Fatal(err)
	}
	inner := filepath.Join(stuck, "inner.txt")
	if err := os.WriteFile(inner, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o755) })
	if probe := os.WriteFile(filepath.Join(stuck, "probe"), nil, 0o644); probe == nil {
		t.Fatal("PRECONDITION: this user can write into a read-only folder, so the removal cannot be made to fail")
	}
	inbox := r.finish(t)

	for _, want := range []string{
		"Its isolated copy was only partly removed (",
		"). Nothing else was deleted.",
	} {
		if !strings.Contains(inbox, want) {
			t.Errorf("hand-back lacks %q: %s", want, inbox)
		}
	}
	rec := r.record(t)
	if rec.Isolation == nil || rec.Isolation.Path != r.copyDir || rec.Isolation.BranchFetched ||
		rec.Isolation.Changed == nil || *rec.Isolation.Changed {
		t.Errorf("survivor record = %+v, want the folder recorded, no branch, changed=false", rec.Isolation)
	}
	if efSourceHasBranch(t, f.proj, r.branch()) {
		t.Errorf("the project gained branch %s on the clean path", r.branch())
	}
	// Nothing retries: once the folder could be removed, it still stays.
	if err := os.Chmod(stuck, 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Second)
	if _, err := os.Lstat(inner); err != nil {
		t.Errorf("the remains were removed by a later retry: %v", err)
	}
	if rec := r.record(t); rec.Isolation == nil || rec.Isolation.Changed == nil || *rec.Isolation.Changed {
		t.Errorf("record = %+v, want the decided value false kept after a failed removal", rec.Isolation)
	}
}

// geRow17EndFetchCopy builds a complete copy by hand: git init in the copy,
// the base fetched from the source, the copy's branch at that base.
func geRow17EndFetchCopy(t *testing.T) (src, cop, branch, base string) {
	t.Helper()
	baseDir := t.TempDir()
	src = filepath.Join(baseDir, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, src, "init", "-q", "-b", "main")
	geRow17Git(t, src, "config", "user.name", "t")
	geRow17Git(t, src, "config", "user.email", "t@example.invalid")
	if err := os.WriteFile(filepath.Join(src, "seed.txt"), []byte("seed"), 0o644); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, src, "add", "-A")
	geRow17Git(t, src, "commit", "-q", "-m", "seed")
	base = geRow17Git(t, src, "rev-parse", "HEAD")

	cop = filepath.Join(baseDir, "copy")
	if err := os.MkdirAll(cop, 0o755); err != nil {
		t.Fatal(err)
	}
	geRow17Git(t, cop, "init", "-q", "-b", "main")
	// The copy's one link to its project's history (#1979).
	projectGit, resolveErr := filepath.EvalSymlinks(filepath.Join(src, ".git"))
	if resolveErr != nil {
		t.Fatal(resolveErr)
	}
	if linkErr := os.WriteFile(filepath.Join(cop, ".git", "objects", "info", "alternates"),
		[]byte(filepath.Join(projectGit, "objects")+"\n"), 0o600); linkErr != nil {
		t.Fatal(linkErr)
	}
	geRow17Git(t, cop, "fetch", "-q", src, "main")
	branch = "worktree-ge17endfetch-child"
	geRow17Git(t, cop, "checkout", "-q", "-b", branch, "FETCH_HEAD")
	geRow17Git(t, cop, "config", "user.name", "t")
	geRow17Git(t, cop, "config", "user.email", "t@example.invalid")
	return src, cop, branch, base
}

//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-029 unsafe-copy refusals, spec
// "delegation-isolated-workspace-spec.md", "Unsafe-copy check at admission
// and before every turn": one text before the helper starts (D-A5), one text
// when a turn is refused. An outside program's first or resumed start uses
// the turn text. <reason> is the observed cause. For a copy whose git data
// cannot all be read it is one fixed text (refusal1979Unread); otherwise the
// spec does not fix the wording.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	refusal1979Admission = "The helper could not start: its isolated copy at "
	refusal1979Turn      = "The helper's turn was refused: its isolated copy at "
)

// refusal1979Matches reports whether text holds the refusal sentence that
// starts with frame and names copyDir, with a non-empty reason.
func refusal1979Matches(text, frame, copyDir string) bool {
	head := frame + copyDir + " could not be checked safely ("
	tail := "). The copy stays at " + copyDir + ". Delegate new work instead."
	i := strings.Index(text, head)
	if i < 0 {
		return false
	}
	rest := text[i+len(head):]
	j := strings.Index(rest, tail)
	return j > 0 && strings.TrimSpace(rest[:j]) != ""
}

func refusal1979Want(t *testing.T, got, frame, copyDir string) {
	t.Helper()
	if !refusal1979Matches(got, frame, copyDir) {
		t.Errorf("refusal = %q\nwant %q", got, frame+copyDir+
			" could not be checked safely (<reason>). The copy stays at "+copyDir+". Delegate new work instead.")
	}
}

// refusal1979Borrow makes the copy at copyDir unsafe: its object store
// borrows from another repository.
func refusal1979Borrow(t *testing.T, copyDir, other string) {
	t.Helper()
	gitdir1979Write(t, filepath.Join(copyDir, ".git", "objects", "info", "alternates"), other+"\n")
}

// Turn refusals: a native helper's turn and the first start of each outside
// program, on a recorded copy that is no longer safe.
func TestIsolationRefusalText1979_Turn(t *testing.T) {
	for _, row := range []struct {
		name     string
		executor *config.ExecutorConfig
	}{
		{"native_turn", nil},
		{"claude_code_first_start", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "claude-code"}},
		{"opencode_first_start", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "opencode"}},
		{"codex_first_start", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "codex"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			al, _ := newSteerAL(t)
			copyDir := filepath.Join(t.TempDir(), "children", "child-1")
			refusal1979Borrow(t, copyDir, "/elsewhere/objects")
			at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			rec := &session.LifecycleRecord{
				SessionID: "child-1", Generation: 1, State: session.LifecycleRunning, OwnerScopeKind: session.OwnerScopeHuman,
				WorkspaceID: "ws-1", AgentID: "worker",
				Isolation: &session.IsolationCopy{
					Repo: "work/p", BaseCommit: strings.Repeat("a", 40), SourceRepo: "/src",
					Path: copyDir, Branch: gitevidence.ChildCopyBranch("child-1"), BoundAt: &at,
				},
			}
			if err := al.GetSessionLifecycleStore().Persist(rec); err != nil {
				t.Fatalf("setup: seed: %v", err)
			}
			agent := &AgentInstance{ID: "worker"}
			if row.executor != nil {
				agent.Subagents = &config.SubagentsConfig{Executor: row.executor}
			}
			ts := newTurnState(agent, processOptions{SessionKey: rec.SessionID}, al.newTurnEventScope(agent.ID, rec.SessionID))

			res, err := al.runSteeredTurnBodyInner(context.Background(), rec, ts)

			if !errors.Is(err, errIsolationCopyUnusable) {
				t.Fatalf("setup: turn error = %v, want the unusable-copy refusal", err)
			}
			refusal1979Want(t, err.Error(), refusal1979Turn, copyDir)
			refusal1979Want(t, res.finalContent, refusal1979Turn, copyDir)
		})
	}
}

// A new copy that is unsafe before the helper starts.
func TestIsolationRefusalText1979_AdmissionNewCopy(t *testing.T) {
	create := isolationCreateCopy
	isolationCreateCopy = func(ctx context.Context, repoDir, copyDir, branch, base string) error {
		if err := create(ctx, repoDir, copyDir, branch, base); err != nil {
			return err
		}
		info := filepath.Join(copyDir, ".git", "objects", "info")
		if err := os.MkdirAll(info, 0o700); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(info, "alternates"), []byte(filepath.Join(repoDir+"-other", ".git", "objects")+"\n"), 0o600)
	}
	t.Cleanup(func() { isolationCreateCopy = create })

	home, wsDir := iso1979Home(t)
	iso1979Repo(t, filepath.Join(wsDir, "work", "proj"))
	c, err := gitdir1979Launch(t)
	if err != nil {
		t.Fatalf("setup: launch: %v", err)
	}
	refusal1979Start(t, c, refusal1979Admission, isolationCopyDir(home, "ws-1", c.id))
}

// A stopped native helper whose copy became unsafe is started again.
func TestIsolationRefusalText1979_AdmissionContinuingCopy(t *testing.T) {
	f := newIso1979StoppedChild(t)
	refusal1979Borrow(t, f.copyDir, filepath.Join(f.proj+"-other", ".git", "objects"))
	refusal1979Revive(t, f)
	c := gitdir1979Child{al: f.al, parentID: f.parentID, id: f.childID, generation: f.gen, enteredTheModel: f.provider.entered}
	refusal1979Start(t, c, refusal1979Admission, f.copyDir)
}

// An outside program's resumed start uses the turn text.
func TestIsolationRefusalText1979_OutsideProgramResumed(t *testing.T) {
	f := newIso1979StoppedChild(t)
	refusal1979Borrow(t, f.copyDir, filepath.Join(f.proj+"-other", ".git", "objects"))
	lifecycle := f.al.GetSessionLifecycleStore()
	rec, err := lifecycle.Load(f.childID)
	if err != nil {
		t.Fatal(err)
	}
	rec.Is3P = true
	if err := lifecycle.Persist(rec); err != nil {
		t.Fatalf("setup: record the helper as an outside program: %v", err)
	}
	agent, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: no default agent")
	}
	agent.Subagents = &config.SubagentsConfig{Executor: &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "claude-code"}}
	refusal1979Revive(t, f)
	c := gitdir1979Child{al: f.al, parentID: f.parentID, id: f.childID, generation: f.gen, enteredTheModel: f.provider.entered}
	refusal1979Start(t, c, refusal1979Turn, f.copyDir)
}

func refusal1979Revive(t *testing.T, f *iso1979StopFixture) {
	t.Helper()
	if _, err := NewSteerCanceller(f.al.GetSessionLifecycleStore()).Revive(context.Background(), f.childID, w1hOwner("iso-1979-refusal")); err != nil {
		t.Fatalf("setup: revive: %v", err)
	}
}

// refusal1979Start starts the helper and checks the refusal the parent gets,
// whether starting answers with it or the helper's messages carry it; the
// helper never reaches its model and its copy stays.
func refusal1979Start(t *testing.T, c gitdir1979Child, frame, copyDir string) {
	t.Helper()
	_, err := NewSteerLauncher(c.al).Dispatch(context.Background(), c.id, c.generation)
	var stopped *tools.DelegateAdmissionStoppedError
	switch {
	case errors.As(err, &stopped):
		refusal1979Want(t, stopped.Text, frame, copyDir)
	case err != nil:
		t.Fatalf("Dispatch error = %v, want a refusal", err)
	default:
		deadline := time.After(30 * time.Second)
		for {
			texts := strings.Join(runEnd1979ParentTexts(t, c), "\n")
			// Every wording of a refusal reads ": its isolated copy at
			// <path>"; once one arrived, judge it.
			if strings.Contains(texts, ": its isolated copy at "+copyDir) {
				refusal1979Want(t, texts, frame, copyDir)
				break
			}
			select {
			case <-c.enteredTheModel:
				t.Fatal("the helper reached its model in an unsafe copy")
			case <-deadline:
				refusal1979Want(t, texts, frame, copyDir)
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	select {
	case <-c.enteredTheModel:
		t.Error("the helper reached its model in an unsafe copy")
	default:
	}
	if _, statErr := os.Stat(filepath.Join(copyDir, ".git", "HEAD")); statErr != nil {
		t.Errorf("the copy was touched: %v", statErr)
	}
}

// --- every way into a helper's copy -----------------------------------------
//
// Spec "An unsafe copy is refused at admission and before every turn" and
// dataset D10: each way in, once with an unsafe copy (it borrows another
// repository's objects) and once with a copy whose check cannot finish. Each
// refusal names the observed cause, starts no helper work and leaves the copy,
// the binding and the project as they were. The unsafe shapes themselves are
// exercised at the shared check. The recovery row for a check that cannot
// finish is TestIsolationAdmission1979_RecoveryCheckThatCannotRunSaysSo.

// refusal1979Borrows is the plain reason of a copy whose link to the
// project's history points somewhere else.
const refusal1979Borrows = "its link to the project's history was changed"

// refusal1979Unread is the plain reason of a copy whose check cannot finish
// because something in it cannot be read.
const refusal1979Unread = "Omnipus could not read all of its git data"

// refusal1979Shape is a state the unsafe-copy check must refuse. reason is the
// refusal's plain reason, naming the observed cause; noteCause is the reason in
// the end-of-copy note.
type refusal1979Shape struct {
	name      string
	spoil     func(t *testing.T, copyDir, proj string)
	reason    string
	noteCause string
}

var (
	refusal1979Unsafe = refusal1979Shape{"unsafe", func(t *testing.T, copyDir, proj string) {
		t.Helper()
		refusal1979Borrow(t, copyDir, filepath.Join(proj+"-other", ".git", "objects"))
	}, refusal1979Borrows, refusal1979Borrows}
	refusal1979Undecided = refusal1979Shape{"undecided", func(t *testing.T, copyDir, _ string) {
		t.Helper()
		refusal1979Unreadable(t, copyDir)
	}, refusal1979Unread, refusal1979Unread}
)

// refusal1979Unreadable leaves the check unable to finish: the object store's
// info folder is replaced by a file, so looking for its alternates fails with
// a system error other than "does not exist".
func refusal1979Unreadable(t *testing.T, copyDir string) {
	t.Helper()
	info := filepath.Join(copyDir, ".git", "objects", "info")
	if err := os.Rename(info, info+"-kept"); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	gitdir1979Write(t, info, "not a folder\n")
}

// refusal1979Sentence is the whole refusal of frame for copyDir (spec
// "Unsafe-copy check at admission and before every turn").
func refusal1979Sentence(frame, copyDir, reason string) string {
	return frame + copyDir + " could not be checked safely (" + reason + "). The copy stays at " +
		copyDir + ". Delegate new work instead."
}

// refusal1979Messages checks that the parent got exactly the messages of a
// refused turn. For the helper that owns the copy: the end-of-copy note, then
// the refusal. For a helper that only shares the copy (noteCause empty): the
// refusal alone.
//
// Note before refusal holds for an uninterrupted run, which every caller is.
// The spec says the notice is "normally sent just before the hand-back", and
// that after a gateway restart it may arrive after it, so a test that restarts
// the gateway must not require this order.
func refusal1979Messages(t *testing.T, texts []string, copyDir, reason, noteCause string) {
	t.Helper()
	want := 1
	if noteCause != "" {
		want = 2
	}
	if len(texts) != want {
		t.Fatalf("the parent got %d messages, want %d: %q", len(texts), want, texts)
	}
	if noteCause != "" {
		head := "Its isolated copy was not removed (the end-of-copy check could not decide: "
		tail := "). It stays at folder " + copyDir + "."
		got, framed := strings.CutPrefix(texts[0], head)
		got, closed := strings.CutSuffix(got, tail)
		if !framed || !closed || got != noteCause {
			t.Errorf("first message = %q\nwant %q", texts[0], head+noteCause+tail)
		}
	}
	refusal := "failed: " + refusal1979Sentence(refusal1979Turn, copyDir, reason)
	if got := texts[len(texts)-1]; got != refusal {
		t.Errorf("last message = %q\nwant %q", got, refusal)
	}
}

// refusal1979Await waits until a refusal naming copyDir is among the texts,
// and fails at once when helper work started instead.
func refusal1979Await(t *testing.T, copyDir string, texts func() []string, started func() bool) {
	t.Helper()
	deadline := time.After(30 * time.Second)
	for {
		all := strings.Join(texts(), "\n")
		if strings.Contains(all, ": its isolated copy at "+copyDir) {
			return
		}
		if started() {
			t.Fatalf("helper work started in a copy that must be refused; messages: %q", all)
		}
		select {
		case <-deadline:
			t.Fatalf("no refusal reached the parent within 30 s; messages: %q", all)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// refusal1979State is what a refusal must leave as it found it.
type refusal1979State struct {
	files   map[string]string
	binding session.IsolationCopy
	refs    string
}

func refusal1979Capture(t *testing.T, al *AgentLoop, owner, copyDir, proj string) refusal1979State {
	t.Helper()
	rec, err := al.GetSessionLifecycleStore().Load(owner)
	if err != nil || rec.Isolation == nil {
		t.Fatalf("setup: the helper records no isolation (%v)", err)
	}
	return refusal1979State{
		files:   runEnd1979Files(t, copyDir),
		binding: *rec.Isolation,
		refs:    iso1979Git(t, proj, "for-each-ref", "--format=%(refname) %(objectname)"),
	}
}

// refusal1979CheckKept: every entry of the copy, the binding and the project's
// branches are as before; nothing was checked off, handed over or removed.
func refusal1979CheckKept(t *testing.T, al *AgentLoop, owner, copyDir, proj string, was refusal1979State) {
	t.Helper()
	runEnd1979CopyUnchanged(t, was.files, runEnd1979Files(t, copyDir))
	rec, err := al.GetSessionLifecycleStore().Load(owner)
	if err != nil {
		t.Fatal(err)
	}
	c, w := rec.Isolation, was.binding
	if c == nil {
		t.Fatalf("the helper lost its isolation record, want %+v", w)
	}
	sameBound := c.BoundAt == w.BoundAt || (c.BoundAt != nil && w.BoundAt != nil && c.BoundAt.Equal(*w.BoundAt))
	if c.Repo != w.Repo || c.BaseCommit != w.BaseCommit || c.SourceRepo != w.SourceRepo ||
		c.Path != w.Path || c.Branch != w.Branch || !sameBound {
		t.Errorf("binding = %+v, want it unchanged: %+v", c, w)
	}
	if c.Changed != nil || c.BranchFetched || c.PartlyRemoved || rec.IsolationCopyRemoved != nil {
		t.Errorf("isolation = %+v, removed = %+v; want no check result, hand-over or removal", c, rec.IsolationCopyRemoved)
	}
	if got := iso1979Git(t, proj, "for-each-ref", "--format=%(refname) %(objectname)"); got != was.refs {
		t.Errorf("project branches = %q, want %q: nothing may be handed over", got, was.refs)
	}
}

// refusal1979Delegate launches and starts a helper of parent.
func refusal1979Delegate(t *testing.T, al *AgentLoop, parent, task string, iso *steer.IsolationRequest) gitdir1979Child {
	t.Helper()
	res, err := NewSteerLauncher(al).Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: parent,
		TargetAgentID:     testDefaultAgentID,
		Task:              task,
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-" + strings.ReplaceAll(task, " ", "-")},
		Isolation:         iso,
	})
	if err != nil {
		t.Fatalf("setup: launch %q: %v", task, err)
	}
	return gitdir1979Child{al: al, parentID: parent, id: res.SessionID, generation: res.Generation}
}

func refusal1979Dispatch(t *testing.T, c gitdir1979Child) {
	t.Helper()
	dr, err := NewSteerLauncher(c.al).Dispatch(context.Background(), c.id, c.generation)
	if err != nil || dr.State != steer.DispatchRunning {
		t.Fatalf("Dispatch = %+v, %v; want running", dr, err)
	}
}

const (
	refusal1979HelperTask = "refusal1979 helper task"
	refusal1979InnerTask  = "refusal1979 inner task"
)

// refusal1979Provider counts the model calls of each of the two tasks, holds
// the first call of each until the test releases it, and answers.
type refusal1979Provider struct {
	mu      sync.Mutex
	calls   map[string]int
	entered map[string]chan struct{}
	release map[string]chan struct{}
}

func newRefusal1979Provider() *refusal1979Provider {
	p := &refusal1979Provider{calls: map[string]int{}, entered: map[string]chan struct{}{}, release: map[string]chan struct{}{}}
	for _, task := range []string{refusal1979HelperTask, refusal1979InnerTask} {
		p.entered[task] = make(chan struct{})
		p.release[task] = make(chan struct{})
	}
	return p
}

func (p *refusal1979Provider) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	// A session's history starts with its own task, so the first user message
	// naming a task says whose call this is.
	task := ""
	for _, m := range msgs {
		if m.Role == "user" && strings.Contains(m.Content, refusal1979HelperTask) {
			task = refusal1979HelperTask
			break
		}
		if m.Role == "user" && strings.Contains(m.Content, refusal1979InnerTask) {
			task = refusal1979InnerTask
			break
		}
	}
	if task != "" {
		p.mu.Lock()
		p.calls[task]++
		first := p.calls[task] == 1
		p.mu.Unlock()
		if first {
			close(p.entered[task])
			select {
			case <-p.release[task]:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	return &providers.LLMResponse{Content: "refusal1979 answer"}, nil
}

func (p *refusal1979Provider) GetDefaultModel() string { return "refusal-1979-test" }

func (p *refusal1979Provider) count(task string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[task]
}

func (p *refusal1979Provider) awaitCall(t *testing.T, task string) {
	t.Helper()
	select {
	case <-p.entered[task]:
	case <-time.After(30 * time.Second):
		t.Fatalf("setup: %q never reached its model", task)
	}
}

// refusal1979Tree is a running isolated helper held in its first model call.
type refusal1979Tree struct {
	al            *AgentLoop
	prov          *refusal1979Provider
	proj          string
	copyDir       string
	helper        gitdir1979Child // parentID is the person's session
	releaseHelper func()
	releaseInner  func()
}

func newRefusal1979Tree(t *testing.T) *refusal1979Tree {
	t.Helper()
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	iso1979Repo(t, proj)
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	pwWireRuntime(t, al)
	prov := newRefusal1979Provider()
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: test agent is not registered")
	}
	inst.Provider = prov
	runCtx, stopRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		_ = al.Run(runCtx)
	}()
	t.Cleanup(func() {
		stopRun()
		<-runDone
	})
	// Registered after the loop's cleanup, so held calls are let go first.
	f := &refusal1979Tree{
		al: al, prov: prov, proj: proj,
		releaseHelper: sync.OnceFunc(func() { close(prov.release[refusal1979HelperTask]) }),
		releaseInner:  sync.OnceFunc(func() { close(prov.release[refusal1979InnerTask]) }),
	}
	t.Cleanup(f.releaseHelper)
	t.Cleanup(f.releaseInner)

	root := newTestSteeringSession(t, al, "ws-1")
	f.helper = refusal1979Delegate(t, al, root, refusal1979HelperTask, &steer.IsolationRequest{Repo: "work/proj"})
	refusal1979Dispatch(t, f.helper)
	prov.awaitCall(t, refusal1979HelperTask)
	rec, err := al.GetSessionLifecycleStore().Load(f.helper.id)
	if err != nil || rec.Isolation == nil || !rec.Isolation.Bound() || rec.Isolation.Path != isolationCopyDir(home, "ws-1", f.helper.id) {
		t.Fatalf("setup: isolation = %+v, %v; want a bound copy", rec, err)
	}
	f.copyDir = rec.Isolation.Path
	return f
}

// The helper's next turn: it waits for its own helper, whose result starts it.
func TestIsolationRefusalMatrix1979_NextTurn(t *testing.T) {
	for _, shape := range []refusal1979Shape{refusal1979Unsafe, refusal1979Undecided} {
		t.Run(shape.name, func(t *testing.T) {
			f := newRefusal1979Tree(t)
			inner := refusal1979Delegate(t, f.al, f.helper.id, refusal1979InnerTask, nil)
			refusal1979Dispatch(t, inner)
			f.prov.awaitCall(t, refusal1979InnerTask)
			f.releaseHelper()
			iso1979WaitTurn(t, f.al, f.helper.id)
			rec, err := f.al.GetSessionLifecycleStore().Load(f.helper.id)
			if err != nil || rec.Terminal() || f.al.getActiveTurnState(f.helper.id) != nil {
				t.Fatalf("setup: want the helper running between turns, got %+v, %v", rec, err)
			}
			shape.spoil(t, f.copyDir, f.proj)
			was := refusal1979Capture(t, f.al, f.helper.id, f.copyDir, f.proj)

			f.releaseInner()

			texts := func() []string { return runEnd1979ParentTexts(t, f.helper) }
			refusal1979Await(t, f.copyDir, texts,
				func() bool { return f.prov.count(refusal1979HelperTask) > 1 })
			iso1979WaitTurn(t, f.al, f.helper.id)
			refusal1979Messages(t, texts(), f.copyDir, shape.reason, shape.noteCause)
			if n := f.prov.count(refusal1979HelperTask); n != 1 {
				t.Errorf("the helper's model was called %d times, want only the turn before the copy changed", n)
			}
			refusal1979CheckKept(t, f.al, f.helper.id, f.copyDir, f.proj, was)
		})
	}
}

// A helper of the isolated helper inherits its copy.
func TestIsolationRefusalMatrix1979_InheritedTurn(t *testing.T) {
	for _, shape := range []refusal1979Shape{refusal1979Unsafe, refusal1979Undecided} {
		t.Run(shape.name, func(t *testing.T) {
			f := newRefusal1979Tree(t)
			shape.spoil(t, f.copyDir, f.proj)
			was := refusal1979Capture(t, f.al, f.helper.id, f.copyDir, f.proj)

			inner := refusal1979Delegate(t, f.al, f.helper.id, refusal1979InnerTask, nil)
			refusal1979Dispatch(t, inner)

			texts := func() []string { return runEnd1979ParentTexts(t, inner) }
			refusal1979Await(t, f.copyDir, texts,
				func() bool { return f.prov.count(refusal1979InnerTask) > 0 })
			iso1979WaitTurn(t, f.al, inner.id)
			refusal1979Messages(t, texts(), f.copyDir, shape.reason, "")
			if n := f.prov.count(refusal1979InnerTask); n != 0 {
				t.Errorf("the inheriting helper's model was called %d times in a refused copy", n)
			}
			refusal1979CheckKept(t, f.al, f.helper.id, f.copyDir, f.proj, was)
		})
	}
}

// refusal1979Program stands in for an outside program and records the working
// folder of every start; a held first run lasts until it is stopped.
type refusal1979Program struct {
	mu        sync.Mutex
	starts    []string
	holdFirst bool
	cancelled chan struct{}
	cancel    sync.Once
}

func (p *refusal1979Program) Run(ctx context.Context, opts runner.RunOptions) (<-chan runner.RunEvent, error) {
	p.mu.Lock()
	p.starts = append(p.starts, opts.WorkDir)
	hold := p.holdFirst && len(p.starts) == 1
	p.mu.Unlock()
	ch := make(chan runner.RunEvent)
	if !hold {
		close(ch)
		return ch, nil
	}
	// The first run stays live until it is cancelled, either way the runner
	// contract allows.
	go func() {
		defer close(ch)
		select {
		case <-ctx.Done():
		case <-p.cancelled:
		}
	}()
	return ch, nil
}

func (p *refusal1979Program) Resume(context.Context, string, ...string) (<-chan runner.RunEvent, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.starts = append(p.starts, "resume")
	ch := make(chan runner.RunEvent)
	close(ch)
	return ch, nil
}

func (p *refusal1979Program) Decide(runner.PermissionDecision) {}
func (p *refusal1979Program) Cancel()                          { p.cancel.Do(func() { close(p.cancelled) }) }
func (p *refusal1979Program) Input(string) error               { return nil }
func (p *refusal1979Program) Test(context.Context) runner.ConnectionTestResult {
	return runner.ConnectionTestResult{OK: true}
}

func (p *refusal1979Program) started() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.starts)
}

// refusal1979Outside is an isolated helper that is an outside program, not
// yet started.
type refusal1979Outside struct {
	al      *AgentLoop
	program *refusal1979Program
	proj    string
	copyDir string
	helper  gitdir1979Child
}

func newRefusal1979Outside(t *testing.T, cli string, holdFirst bool) *refusal1979Outside {
	t.Helper()
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	iso1979Repo(t, proj)
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	program := &refusal1979Program{holdFirst: holdFirst, cancelled: make(chan struct{})}
	prev := newExternalDriver
	newExternalDriver = func(string, runner.ConsentHandler) (runner.ExternalAgentRunner, error) { return program, nil }
	t.Cleanup(func() { newExternalDriver = prev })
	agent, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: no default agent")
	}
	agent.Subagents = &config.SubagentsConfig{Executor: &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: cli}}
	root := newTestSteeringSession(t, al, "ws-1")
	helper := refusal1979Delegate(t, al, root, refusal1979HelperTask, &steer.IsolationRequest{Repo: "work/proj"})
	rec, err := al.GetSessionLifecycleStore().Load(helper.id)
	if err != nil || !rec.Is3P {
		t.Fatalf("setup: helper = %+v, %v; want an outside program", rec, err)
	}
	return &refusal1979Outside{al: al, program: program, proj: proj, copyDir: isolationCopyDir(home, "ws-1", helper.id), helper: helper}
}

// refusal1979BeforeTurn runs change after session id is admitted and before
// its turn starts; ran reports that it completed. The start runs in the
// background, so the cleanup waits for the turn and for the background start
// to end before it resets the hook.
func refusal1979BeforeTurn(t *testing.T, al *AgentLoop, id string, change func()) (ran func() bool) {
	t.Helper()
	prev := dispatchStateWriteTestHook
	var once sync.Once
	var done atomic.Bool
	dispatchStateWriteTestHook = func(sessionID string, gen int) {
		if prev != nil {
			prev(sessionID, gen)
		}
		if sessionID == id {
			once.Do(func() {
				change()
				done.Store(true)
			})
		}
	}
	t.Cleanup(func() {
		iso1979WaitTurn(t, al, id)
		starts2486WaitLegacyRuns(t, al)
		dispatchStateWriteTestHook = prev
	})
	return done.Load
}

// refusalAt starts f's helper after spoiling its admitted copy, and checks that
// the program is not started again and everything is left as it was.
func (f *refusal1979Outside) refusalAt(t *testing.T, shape refusal1979Shape) {
	t.Helper()
	startsBefore := len(f.program.started())
	var was refusal1979State
	ran := refusal1979BeforeTurn(t, f.al, f.helper.id, func() {
		shape.spoil(t, f.copyDir, f.proj)
		was = refusal1979Capture(t, f.al, f.helper.id, f.copyDir, f.proj)
	})

	refusal1979Dispatch(t, f.helper)
	w1hWaitFor(t, 30*time.Second, "the copy is changed before the turn", ran)
	if !ran() {
		t.Fatal("setup: the copy was not changed before the turn")
	}

	texts := func() []string { return runEnd1979ParentTexts(t, f.helper) }
	refusal1979Await(t, f.copyDir, texts,
		func() bool { return len(f.program.started()) > startsBefore })
	iso1979WaitTurn(t, f.al, f.helper.id)
	refusal1979Messages(t, texts(), f.copyDir, shape.reason, shape.noteCause)
	if starts := f.program.started(); len(starts) != startsBefore {
		t.Errorf("the outside program was started %v; want no start in a refused copy", starts[startsBefore:])
	}
	refusal1979CheckKept(t, f.al, f.helper.id, f.copyDir, f.proj, was)
}

func TestIsolationRefusalMatrix1979_OutsideProgramFirstStart(t *testing.T) {
	for _, row := range []struct {
		shape refusal1979Shape
		cli   string
	}{{refusal1979Unsafe, "claude-code"}, {refusal1979Undecided, "codex"}} {
		t.Run(row.shape.name+"_"+row.cli, func(t *testing.T) {
			newRefusal1979Outside(t, row.cli, false).refusalAt(t, row.shape)
		})
	}
}

// startAndHold dispatches f's helper and waits until its first run is live.
func (f *refusal1979Outside) startAndHold(t *testing.T) {
	t.Helper()
	refusal1979Dispatch(t, f.helper)
	if !w1hWaitFor(t, 30*time.Second, "the first run starts", func() bool {
		return slices.Equal(f.program.started(), []string{f.copyDir})
	}) {
		t.Fatalf("setup: program starts = %q, want the first run in the copy", f.program.started())
	}
}

// followUp queues an instruction for the running program, which then continues
// the same conversation through the program's resume.
func (f *refusal1979Outside) followUp(t *testing.T) {
	t.Helper()
	if _, err := f.al.DeliverExternalCLIInstruction(context.Background(), f.helper.id, testDefaultAgentID,
		providers.Message{Role: "user", Content: "refusal1979 follow-up"}, "refusal1979-follow-up"); err != nil {
		t.Fatalf("setup: follow-up: %v", err)
	}
}

// A safe copy: the program starts in the copy and a follow-up resumes it. This
// also shows that the recording above sees both a start and a resume.
func TestIsolationRefusalMatrix1979_OutsideProgramSafeControl(t *testing.T) {
	f := newRefusal1979Outside(t, "opencode", true)
	f.startAndHold(t)
	f.followUp(t)
	if !w1hWaitFor(t, 30*time.Second, "the program resumes", func() bool { return len(f.program.started()) > 1 }) {
		t.Fatalf("the program was never resumed in a safe copy: %q; messages: %q", f.program.started(), runEnd1979ParentTexts(t, f.helper))
	}
	iso1979WaitTurn(t, f.al, f.helper.id)
	if starts := f.program.started(); !slices.Equal(starts, []string{f.copyDir, "resume"}) {
		t.Fatalf("program starts = %q, want a start in the copy %s, then a resume", starts, f.copyDir)
	}
}

// A follow-up resumes a running outside program; its copy changed since the
// first run started, so the resume is refused before the program is touched.
func TestIsolationRefusalMatrix1979_OutsideProgramResume(t *testing.T) {
	for _, row := range []struct {
		shape refusal1979Shape
		cli   string
	}{{refusal1979Unsafe, "opencode"}, {refusal1979Undecided, "claude-code"}} {
		t.Run(row.shape.name+"_"+row.cli, func(t *testing.T) {
			f := newRefusal1979Outside(t, row.cli, true)
			f.startAndHold(t)
			row.shape.spoil(t, f.copyDir, f.proj)
			was := refusal1979Capture(t, f.al, f.helper.id, f.copyDir, f.proj)
			f.followUp(t)

			texts := func() []string { return runEnd1979ParentTexts(t, f.helper) }
			refusal1979Await(t, f.copyDir, texts,
				func() bool { return len(f.program.started()) > 1 })
			iso1979WaitTurn(t, f.al, f.helper.id)
			refusal1979Messages(t, texts(), f.copyDir, row.shape.reason, row.shape.noteCause)
			if starts := f.program.started(); !slices.Equal(starts, []string{f.copyDir}) {
				t.Errorf("program starts = %q, want only the first run: no resume in a refused copy", starts)
			}
			refusal1979CheckKept(t, f.al, f.helper.id, f.copyDir, f.proj, was)
		})
	}
}

// A copy left by a crash before its binding was written, and unsafe: the
// recovery refuses admission and adopts nothing.
func TestIsolationRefusalMatrix1979_RecoveryUnsafe(t *testing.T) {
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
	refusal1979Unsafe.spoil(t, copyDir, f.proj)
	was := refusal1979Capture(t, f.al, res.SessionID, copyDir, f.proj)

	want := refusal1979Sentence(refusal1979Admission, copyDir, refusal1979Unsafe.reason)
	starts2486CheckLegacyRefusal(t, f, starts2486DispatchFirstCopy(t, f, res), want, copyDir)
	if dirs := f.provider.seen(); len(dirs) != 0 {
		t.Errorf("the helper reached its model %d times in an unsafe copy", len(dirs))
	}
	iso1979SlotFree(t, f, res.SessionID)
	refusal1979CheckKept(t, f.al, res.SessionID, copyDir, f.proj, was)
}

// Dataset D10 shapes the shared check's own rows (pkg/gitevidence) do not
// have: the copy folder itself replaced, and metadata that cannot be checked.
func TestIsolationUnsafeCopyShapes1979(t *testing.T) {
	_, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	head := iso1979Repo(t, proj)
	moveAway := func(t *testing.T, copyDir string) string {
		t.Helper()
		kept := copyDir + "-kept"
		if err := os.Rename(copyDir, kept); err != nil {
			t.Fatal(err)
		}
		return kept
	}
	for _, row := range []struct {
		name   string
		spoil  func(t *testing.T, copyDir string)
		unsafe bool
		cause  string
	}{
		{"copy_folder_is_a_link", func(t *testing.T, copyDir string) {
			if err := os.Symlink(moveAway(t, copyDir), copyDir); err != nil {
				t.Fatal(err)
			}
		}, true, "a link or a file"},
		{"file_in_the_copy_folders_place", func(t *testing.T, copyDir string) {
			moveAway(t, copyDir)
			gitdir1979Write(t, copyDir, "not a folder\n")
		}, true, "a link or a file"},
		{"metadata_cannot_be_checked", refusal1979Unreadable, false, refusal1979Unread},
	} {
		t.Run(row.name, func(t *testing.T) {
			copyDir := filepath.Join(wsDir, "children", "shape-"+row.name)
			if err := isolationCreateCopy(context.Background(), proj, copyDir, "worktree-shape", head); err != nil {
				t.Fatalf("setup: copy: %v", err)
			}
			if err := gitevidence.VerifyCopyGitDir(copyDir, proj); err != nil {
				t.Fatalf("setup: the new copy is refused: %v", err)
			}
			row.spoil(t, copyDir)

			err := gitevidence.VerifyCopyGitDir(copyDir, proj)

			if err == nil || (row.unsafe && !errors.Is(err, gitevidence.ErrCopyUnsafe)) {
				t.Fatalf("VerifyCopyGitDir = %v, want a refusal", err)
			}
			// An unsafe shape names its cause in words of its own; a check that
			// cannot read the copy gives one fixed reason.
			got := gitevidence.PlainCopyProblem(err)
			if row.unsafe && !strings.Contains(got, row.cause) {
				t.Errorf("plain reason = %q, want it to name %q", got, row.cause)
			}
			if !row.unsafe && got != row.cause {
				t.Errorf("plain reason = %q, want %q", got, row.cause)
			}
		})
	}
}

package agent

// Spec delegation-isolated-workspace-spec.md FR-016 and scenario "Retry of an
// isolated child starts fresh" (#1979): the parent delegates the same task
// again with isolation. The retry is a new session with a new copy and a new
// branch from the current base; the first helper's kept copy is untouched and
// its own status still reports it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	isoRetry1979Task = "retried isolated task 1979"
	isoRetry1979Wait = 20 * time.Second
)

// isoRetry1979Provider makes the first helper commit a file in its copy and
// holds the retry's model call until freed. Every other call is answered.
type isoRetry1979Provider struct {
	mu            sync.Mutex
	first, second string // copy folders, set before each dispatch
	workErr       error

	work, enter, free sync.Once
	entered           chan struct{}
	release           chan struct{}
}

func (p *isoRetry1979Provider) copies() (string, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.first, p.second
}

func (p *isoRetry1979Provider) Chat(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	dir := tools.TurnWorkspaceDir(ctx)
	first, second := p.copies()
	switch {
	case first != "" && dir == first:
		p.work.Do(func() { p.commitWork(first) })
	case second != "" && dir == second:
		p.enter.Do(func() { close(p.entered) })
		select {
		case <-p.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &providers.LLMResponse{Content: "done"}, nil
}

func (p *isoRetry1979Provider) commitWork(dir string) {
	err := os.WriteFile(filepath.Join(dir, "first-work.txt"), []byte("work of the first helper\n"), 0o644)
	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "first helper work"}} {
		if err != nil {
			break
		}
		if out, gitErr := iso1979GitErr(dir, args...); gitErr != nil {
			err = fmt.Errorf("git %v: %w: %s", args, gitErr, out)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.workErr = err
}

func (p *isoRetry1979Provider) GetDefaultModel() string { return "iso-retry-1979" }

func (p *isoRetry1979Provider) freeSecond() { p.free.Do(func() { close(p.release) }) }

// isoRetry1979OldState is everything about the first helper's kept copy that a
// retry must leave as it was.
type isoRetry1979OldState struct {
	files     map[string]string
	record    string
	status    string
	branchTip string
}

func TestIsolationRetryGetsAFreshCopy1979(t *testing.T) {
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	base := iso1979Repo(t, proj)
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	p := &isoRetry1979Provider{entered: make(chan struct{}), release: make(chan struct{})}
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("test agent is not registered")
	}
	inst.Provider = p
	t.Cleanup(p.freeSecond)

	lifecycle := al.GetSessionLifecycleStore()
	load := func(id string) *session.LifecycleRecord {
		rec, err := lifecycle.Load(id)
		if err != nil {
			t.Fatalf("load record %s: %v", id, err)
		}
		return rec
	}
	parent := newTestSteeringSession(t, al, "ws-1")
	launcher := NewSteerLauncher(al)
	// delegate starts one isolated helper with the same task each time, under
	// a tool call of its own, and dispatches it.
	delegate := func(callID string, publish func(copyDir string)) (string, string) {
		launched, err := launcher.Launch(context.Background(), steer.LaunchRequest{
			SteeringSessionID: parent,
			TargetAgentID:     testDefaultAgentID,
			Task:              isoRetry1979Task,
			Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: callID},
			Isolation:         &steer.IsolationRequest{Repo: "work/proj"},
		})
		if err != nil {
			t.Fatalf("launch %s: %v", callID, err)
		}
		copyDir := isolationCopyDir(home, "ws-1", launched.SessionID)
		publish(copyDir)
		d, err := launcher.Dispatch(context.Background(), launched.SessionID, launched.Generation)
		if err != nil || d.State != steer.DispatchRunning {
			t.Fatalf("dispatch %s = %+v, %v; want running", callID, d, err)
		}
		return launched.SessionID, copyDir
	}

	// The first helper commits work, ends, and so keeps its copy.
	oldID, oldDir := delegate("retry-first-1979", func(dir string) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.first = dir
	})
	if !w1hWaitFor(t, isoRetry1979Wait, "the first helper's kept copy is recorded", func() bool {
		rec, err := lifecycle.Load(oldID)
		return err == nil && rec.State == session.LifecycleCompleted && rec.Isolation != nil &&
			!rec.Isolation.EndUnsettled() && rec.Isolation.Changed != nil
	}) {
		t.Fatalf("setup: the first helper did not finish with a recorded copy: %+v", load(oldID))
	}
	p.mu.Lock()
	workErr := p.workErr
	p.mu.Unlock()
	if workErr != nil {
		t.Fatalf("setup: the first helper's work: %v", workErr)
	}
	old := load(oldID)
	if !*old.Isolation.Changed || !old.Isolation.BranchFetched || old.IsolationCopyRemoved != nil {
		t.Fatalf("setup: want a kept, handed-over copy, got %+v, removed %+v", old.Isolation, old.IsolationCopyRemoved)
	}

	statusTool, asParent := u4DelegateToolFor(lifecycle, al.GetMessageInboxStore(), parent)
	oldState := func() isoRetry1979OldState {
		rec := load(oldID)
		raw, err := json.Marshal(rec.Isolation)
		if err != nil {
			t.Fatal(err)
		}
		res := statusTool.Execute(asParent, map[string]any{"action": "status", "session_id": oldID})
		if res.IsError {
			t.Fatalf("status of the first helper: %s", res.ForLLM)
		}
		at := strings.Index(res.ForLLM, "; isolated copy")
		if at < 0 {
			t.Fatalf("status of the first helper does not report its copy: %q", res.ForLLM)
		}
		return isoRetry1979OldState{
			files:     retainedWork1979Snapshot(t, oldDir),
			record:    string(raw),
			status:    res.ForLLM[at:],
			branchTip: iso1979Git(t, proj, "rev-parse", "refs/heads/"+old.Isolation.Branch),
		}
	}
	before := oldState()
	for _, want := range []string{oldDir, old.Isolation.Branch} {
		if !strings.Contains(before.status, want) {
			t.Errorf("status of the first helper = %q, want it to name %s", before.status, want)
		}
	}

	// The project moves on before the parent delegates the same task again.
	current := iso1979Commit(t, proj, "newer.txt", "added after the first helper\n")
	if current == base {
		t.Fatal("setup: the project did not move")
	}
	newID, newDir := delegate("retry-second-1979", func(dir string) {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.second = dir
	})
	select {
	case <-p.entered:
	case <-time.After(30 * time.Second):
		t.Fatalf("the retry never reached its model in its own copy %s: %+v", newDir, load(newID))
	}

	fresh := load(newID)
	if newID == oldID || newDir == oldDir {
		t.Fatalf("the retry reused session %s / copy %s", newID, newDir)
	}
	if fresh.Isolation == nil || !fresh.Isolation.Bound() || fresh.Isolation.Path != newDir {
		t.Fatalf("the retry's copy binding = %+v, want folder %s", fresh.Isolation, newDir)
	}
	if fresh.Isolation.Branch == old.Isolation.Branch {
		t.Errorf("the retry reused the branch %s", fresh.Isolation.Branch)
	}
	if fresh.Isolation.BaseCommit != current {
		t.Errorf("the retry's base = %s, want the current base %s", fresh.Isolation.BaseCommit, current)
	}
	if head := iso1979Git(t, newDir, "rev-parse", "HEAD"); head != current {
		t.Errorf("the retry's copy HEAD = %s, want the current base %s", head, current)
	}
	if _, err := os.Lstat(filepath.Join(newDir, "newer.txt")); err != nil {
		t.Errorf("the retry's copy lacks the current base's file: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(newDir, "first-work.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the retry's copy holds the first helper's work (%v)", err)
	}
	if during := oldState(); !reflect.DeepEqual(during, before) {
		t.Errorf("starting the retry changed the first helper's copy:\n before %+v\n during %+v", before, during)
	}

	p.freeSecond()
	if !w1hWaitFor(t, isoRetry1979Wait, "the retry ends and its clean copy is removed", func() bool {
		rec, err := lifecycle.Load(newID)
		return err == nil && rec.State == session.LifecycleCompleted && rec.IsolationCopyRemoved != nil
	}) {
		t.Fatalf("setup: the retry did not end clean: %+v", load(newID))
	}
	if after := oldState(); !reflect.DeepEqual(after, before) {
		t.Errorf("the retry's run changed the first helper's copy:\n before %+v\n after  %+v", before, after)
	}
}

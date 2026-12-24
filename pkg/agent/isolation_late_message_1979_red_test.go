//go:build !windows

package agent

// Spec delegation-isolated-workspace-spec.md FR-038 and test row 35 (#1979):
// an isolated helper that finishes while a message to it is already accepted,
// or while a result of its own helper is waiting, keeps its copy and starts
// its next round in it. No removal and no copy-removed marker may come before
// that round. Each case holds the finish at one fixed point, so no case
// depends on timing.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	isoLate1979Task       = "late-message child task 1979"
	isoLate1979Message    = "late instruction 1979"
	isoLate1979Grandchild = "grandchild result 1979"
	isoLate1979Wait       = 20 * time.Second
)

// isoLate1979Call is what one later model call of the helper saw.
type isoLate1979Call struct {
	dir           string
	copyThere     bool
	markedRemoved bool
	text          string
}

// isoLate1979Provider holds the helper's first model call until freed and
// records every later one. A call of any other session is answered at once.
type isoLate1979Provider struct {
	al      *AgentLoop
	childID string
	copyDir string

	started  atomic.Bool
	entered  chan struct{}
	release  chan struct{}
	freeOnce sync.Once
	later    chan isoLate1979Call
}

func (p *isoLate1979Provider) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	var text strings.Builder
	for _, m := range msgs {
		text.WriteString(m.Content + "\n")
	}
	if !strings.Contains(text.String(), isoLate1979Task) {
		return &providers.LLMResponse{Content: "not the helper"}, nil
	}
	if p.started.CompareAndSwap(false, true) {
		close(p.entered)
		select {
		case <-p.release:
			return &providers.LLMResponse{Content: "first answer"}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := isoLate1979Call{dir: tools.TurnWorkspaceDir(ctx), text: text.String()}
	_, statErr := os.Lstat(filepath.Join(p.copyDir, ".git"))
	call.copyThere = statErr == nil
	if rec, err := p.al.GetSessionLifecycleStore().Load(p.childID); err == nil {
		call.markedRemoved = rec.IsolationCopyRemoved != nil
	}
	p.later <- call
	return &providers.LLMResponse{Content: "answered"}, nil
}

func (p *isoLate1979Provider) GetDefaultModel() string { return "iso-late-1979" }

func (p *isoLate1979Provider) free() { p.freeOnce.Do(func() { close(p.release) }) }

// isoLate1979 is one running isolated helper held inside its first model call.
type isoLate1979 struct {
	al       *AgentLoop
	childID  string
	copyDir  string
	provider *isoLate1979Provider
}

func newIsoLate1979(t *testing.T) *isoLate1979 {
	t.Helper()
	home, wsDir := iso1979Home(t)
	iso1979Repo(t, filepath.Join(wsDir, "work", "proj"))
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	p := &isoLate1979Provider{
		al: al, entered: make(chan struct{}), release: make(chan struct{}),
		later: make(chan isoLate1979Call, 8),
	}
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("test agent is not registered")
	}
	inst.Provider = p
	t.Cleanup(p.free)

	launcher := NewSteerLauncher(al)
	launched, err := launcher.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: newTestSteeringSession(t, al, "ws-1"),
		TargetAgentID:     testDefaultAgentID,
		Task:              isoLate1979Task,
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "late-message-1979"},
		Isolation:         &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		t.Fatalf("setup: launch the isolated helper: %v", err)
	}
	p.childID, p.copyDir = launched.SessionID, isolationCopyDir(home, "ws-1", launched.SessionID)
	d, err := launcher.Dispatch(context.Background(), launched.SessionID, launched.Generation)
	if err != nil || d.State != steer.DispatchRunning {
		t.Fatalf("setup: dispatch = %+v, %v; want running", d, err)
	}
	select {
	case <-p.entered:
	case <-time.After(30 * time.Second):
		t.Fatal("setup: the isolated helper did not reach its model")
	}
	return &isoLate1979{al: al, childID: p.childID, copyDir: p.copyDir, provider: p}
}

func (f *isoLate1979) record(t *testing.T) *session.LifecycleRecord {
	t.Helper()
	rec, err := f.al.GetSessionLifecycleStore().Load(f.childID)
	if err != nil {
		t.Fatalf("load the helper's record: %v", err)
	}
	return rec
}

// send queues the late message as a delegate steer does. It returns an error
// unless the message was accepted into the finish that is under way.
func (f *isoLate1979) send() error {
	_, status, err := f.al.EnqueueSteeringMessageWithStatus(f.childID, testDefaultAgentID,
		providers.Message{Role: "user", Content: isoLate1979Message}, "")
	if err != nil {
		return fmt.Errorf("the late message was refused: %w", err)
	}
	if status != EnqueueStatusPostFinish {
		return errors.New("setup: the late message did not arrive while the helper was finishing")
	}
	return nil
}

// awaitCommitted waits until the round's final record is written and its
// end-of-copy step has not yet recorded anything.
func (f *isoLate1979) awaitCommitted(t *testing.T) {
	t.Helper()
	if !w1hWaitFor(t, isoLate1979Wait, "the final record is written", func() bool {
		rec, err := f.al.GetSessionLifecycleStore().Load(f.childID)
		return err == nil && rec.State == session.LifecycleCompleted && rec.Isolation.EndUnsettled()
	}) {
		t.Fatalf("setup: no final record with an open end of copy: %+v", f.record(t))
	}
	if _, err := os.Lstat(filepath.Join(f.copyDir, ".git")); err != nil {
		t.Fatalf("setup: the copy is already gone at the hold point: %v", err)
	}
}

// nextRound waits for the helper's next model call, and fails at once if its
// copy is recorded removed before that call.
func (f *isoLate1979) nextRound(t *testing.T) isoLate1979Call {
	t.Helper()
	deadline := time.NewTimer(isoLate1979Wait)
	defer deadline.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case c := <-f.provider.later:
			return c
		case <-tick.C:
			removed := f.record(t).IsolationCopyRemoved
			if removed == nil {
				continue
			}
			select {
			case c := <-f.provider.later:
				return c
			default:
				t.Fatalf("the accepted input never reached the helper: its copy was recorded removed first (%q)", removed.EndNotice)
			}
		case <-deadline.C:
			rec := f.record(t)
			t.Fatalf("the accepted input never reached the helper within %s: state %s, generation %d, copy removed %+v",
				isoLate1979Wait, rec.State, rec.Generation, rec.IsolationCopyRemoved)
		}
	}
}

// checkNextRound asserts the next round carried want, ran in the same copy,
// and found that copy kept and unmarked; then the clean helper's last round
// ends and its copy is removed.
func (f *isoLate1979) checkNextRound(t *testing.T, want string) {
	t.Helper()
	c := f.nextRound(t)
	if !strings.Contains(c.text, want) {
		t.Errorf("the next round did not carry %q", want)
	}
	if c.dir != f.copyDir {
		t.Errorf("the next round ran in %q, want the same copy %q", c.dir, f.copyDir)
	}
	if !c.copyThere || c.markedRemoved {
		t.Errorf("at the next round: copy present %v, marked removed %v; want the copy kept", c.copyThere, c.markedRemoved)
	}
	if !w1hWaitFor(t, isoLate1979Wait, "the clean copy is removed after the last round", func() bool {
		rec, err := f.al.GetSessionLifecycleStore().Load(f.childID)
		return err == nil && rec.State == session.LifecycleCompleted && rec.IsolationCopyRemoved != nil
	}) {
		t.Fatalf("after the last round: record %+v, want completed with the clean copy removed", f.record(t))
	}
}

// holdBeforeEndStep makes the helper's finish stop after its final record is
// written and before the end-of-copy step: from the completion decision on,
// the finish cannot pass the read of its delivery dependencies until the
// returned release is called.
func (f *isoLate1979) holdBeforeEndStep(t *testing.T) (release func()) {
	t.Helper()
	var once, unlockOnce sync.Once
	var held atomic.Bool
	release = func() {
		unlockOnce.Do(func() {
			if held.Load() {
				f.al.steerDepsMu.Unlock()
			}
		})
	}
	t.Cleanup(release)
	completeStateWriteTestHook = func(id string) {
		if id != f.childID {
			return
		}
		once.Do(func() {
			f.al.steerDepsMu.Lock()
			held.Store(true)
		})
	}
	return release
}

// isoLate1979CheckGate installs a git stand-in that holds the first git call
// on the copy's files until release is called; every other call runs git.
func isoLate1979CheckGate(t *testing.T, copyDir string) (entered func() bool, release func()) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("find git: %v", err)
	}
	bin := t.TempDir()
	in, out := filepath.Join(bin, "entered"), filepath.Join(bin, "release")
	script := fmt.Sprintf(`#!/bin/sh
for a in "$@"; do
  if [ "$a" = %s ] && [ ! -e %s ]; then
    : > %s
    while [ ! -e %s ]; do sleep 0.05; done
  fi
done
exec %s "$@"
`, strconv.Quote("--work-tree="+copyDir), strconv.Quote(in), strconv.Quote(in), strconv.Quote(out), strconv.Quote(realGit))
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	release = func() {
		if err := os.WriteFile(out, nil, 0o600); err != nil {
			t.Errorf("release the held git call: %v", err)
		}
	}
	t.Cleanup(release)
	return func() bool { _, statErr := os.Stat(in); return statErr == nil }, release
}

func TestIsolationAcceptedLateMessageKeepsCopy(t *testing.T) {
	// Registered before every helper fixture, so the hook is cleared only
	// after that helper's loop has closed.
	reset := func() { completeStateWriteTestHook = nil }

	t.Run("accepted before the completion decision", func(t *testing.T) {
		t.Cleanup(reset)
		f := newIsoLate1979(t)
		var once sync.Once
		sent := make(chan error, 1)
		completeStateWriteTestHook = func(id string) {
			if id == f.childID {
				once.Do(func() { sent <- f.send() })
			}
		}
		f.provider.free()
		select {
		case err := <-sent:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(isoLate1979Wait):
			t.Fatal("setup: the finish never reached its completion decision")
		}
		f.checkNextRound(t, isoLate1979Message)
	})

	t.Run("accepted after the final record", func(t *testing.T) {
		t.Cleanup(reset)
		f := newIsoLate1979(t)
		release := f.holdBeforeEndStep(t)
		f.provider.free()
		f.awaitCommitted(t)
		if err := f.send(); err != nil {
			t.Fatal(err)
		}
		release()
		f.checkNextRound(t, isoLate1979Message)
	})

	t.Run("accepted while the copy is checked", func(t *testing.T) {
		t.Cleanup(reset)
		f := newIsoLate1979(t)
		entered, release := isoLate1979CheckGate(t, f.copyDir)
		f.provider.free()
		if !w1hWaitFor(t, isoLate1979Wait, "the end-of-copy check reads the copy", entered) {
			t.Fatal("setup: the end-of-copy check never read the copy")
		}
		f.awaitCommitted(t)
		if err := f.send(); err != nil {
			t.Fatal(err)
		}
		release()
		f.checkNextRound(t, isoLate1979Message)
	})

	t.Run("a result of its own helper is waiting", func(t *testing.T) {
		t.Cleanup(reset)
		f := newIsoLate1979(t)
		release := f.holdBeforeEndStep(t)
		f.provider.free()
		f.awaitCommitted(t)
		const messageID = "grandchild-1979-final"
		var msg generated.SessionMessage
		if err := msg.FromSessionMessageHandback(generated.SessionMessageHandback{
			MessageId: messageID, SessionId: "grandchild-1979", CreatedAt: time.Now().UTC(), Depth: 2,
			SenderIdentity: "worker", Mode: generated.SessionMessageHandbackModePause,
			ResultSoFar: isoLate1979Grandchild, Artifacts: []string{}, OpenQuestions: []string{},
		}); err != nil {
			t.Fatal(err)
		}
		// What the delivery leaves for a recipient that is still finishing:
		// the stored message and its queued wake.
		if appended, err := f.al.GetMessageInboxStore().Append(f.childID, msg); err != nil || !appended.Accepted {
			t.Fatalf("store the grandchild result: %+v, %v", appended, err)
		}
		if err := f.al.EnqueueSteeringWake(f.childID, testDefaultAgentID, f.childID, messageID,
			providers.Message{Role: "user", Content: deliverySummary(msg)}); err != nil {
			t.Fatalf("queue the grandchild result: %v", err)
		}
		release()
		f.checkNextRound(t, isoLate1979Grandchild)
	})
}

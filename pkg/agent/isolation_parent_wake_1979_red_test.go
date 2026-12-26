//go:build !windows

package agent

// Spec delegation-isolated-workspace-spec.md FR-038 (#1979): a result of a
// helper's own sub-helper that reaches the helper while the helper's turn or
// finish is ending is never lost. Each row holds one point of that ending open
// with a test hook and lets a real sub-helper result arrive there.
//
//   - While the turn's admission slot is still held: exactly one next turn
//     starts and uses the result once.
//   - A Stop during that wait: no turn starts and the result stays saved.
//   - While the helper is finishing (before the finishing window, or inside it):
//     the first final answer goes out, the copy stays, exactly one next round
//     uses the result in the same copy.
//   - An ordinary wake of a helper with an unchanged copy: the helper finishes
//     and the copy is removed.
//   - A helper with a goal: exactly one next round, and its parent is not told
//     that the result could not be saved.
//   - A helper whose turn fails: it ends failed exactly once, no next round
//     starts and the result stays saved.
//   - Two sub-helper results (FR-038, #1979): each is used exactly once, at
//     most one new turn starts per result and the helper never runs two turns
//     at once. The second arrives while the run started by the first works, or
//     both arrive while the helper's turn or finish is ending, including the
//     second arriving after the first restarted the helper and before that
//     turn is registered.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	wake1979ParentTask = "wake1979 helper task"
	wake1979ChildTask  = "wake1979 sub-helper task"
	wake1979Result     = "wake1979 sub-helper result"
	wake1979First      = "wake1979 first answer of the helper"
	wake1979Second     = "wake1979 answer of the helper with the sub-helper result"
	// The prose goal claim a goal-bearing helper's turn ends with.
	wake1979Claim   = "[goal:evidence] wake1979 the work is checked\nGOAL_STATUS: met"
	wake1979Refusal = "an admission is already reserved"
	// The second sub-helper of rows 7a and 7b and its result.
	wake1979ChildTask2 = "wake1979 second sub-helper task"
	wake1979Result2    = "wake1979 second sub-helper result"
	// The third sub-helper of the three-result row and its result.
	wake1979ChildTask3 = "wake1979 third sub-helper task"
	wake1979Result3    = "wake1979 third sub-helper result"
	wake1979Wait       = 20 * time.Second
	// How long nothing may follow, once every wake of a row is handled.
	wake1979Quiet = 2 * time.Second
)

// wake1979Call is one model call of the helper.
type wake1979Call struct {
	text          string
	dir           string
	copyThere     bool
	markedRemoved bool
}

// wake1979Model answers every model call of a row. The first call of the helper
// and of each sub-helper wait until the row releases them; a row can also hold
// the helper's second call.
type wake1979Model struct {
	al *AgentLoop

	mu          sync.Mutex
	parent      string // the helper's session
	child       string // the sub-helper's session
	child2      string // the second sub-helper's session, when a row has one
	child3      string // the third sub-helper's session, when a row has one
	copyDir     string
	parentFirst string
	parentFails bool
	calls       []wake1979Call // the helper's calls
	childCalls  int
	child2Calls int
	child3Calls int
	// How many of the helper's calls run now, and the most at once.
	running, mostAtOnce int

	parentEntered, childEntered, child2Entered, child3Entered chan struct{}
	parentGo, childGo, child2Go, child3Go                     chan struct{}
	// Set by a row that holds the helper's second call.
	secondEntered, secondGo chan struct{}
}

func newWake1979Model() *wake1979Model {
	return &wake1979Model{
		parentFirst:   wake1979First,
		parentEntered: make(chan struct{}), childEntered: make(chan struct{}), child2Entered: make(chan struct{}),
		parentGo: make(chan struct{}), childGo: make(chan struct{}), child2Go: make(chan struct{}),
		child3Entered: make(chan struct{}), child3Go: make(chan struct{}),
	}
}

func (m *wake1979Model) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	id := tools.ToolTranscriptSessionID(ctx)
	m.mu.Lock()
	parent, child, child2, child3, copyDir := m.parent, m.child, m.child2, m.child3, m.copyDir
	m.mu.Unlock()
	switch {
	case id != "" && id == parent:
		m.mu.Lock()
		m.running++
		m.mostAtOnce = max(m.mostAtOnce, m.running)
		m.mu.Unlock()
		defer func() {
			m.mu.Lock()
			m.running--
			m.mu.Unlock()
		}()
		var text strings.Builder
		for _, msg := range msgs {
			text.WriteString(msg.Content + "\n")
		}
		call := wake1979Call{text: text.String(), dir: tools.TurnWorkspaceDir(ctx)}
		if copyDir != "" {
			_, statErr := os.Lstat(filepath.Join(copyDir, ".git"))
			call.copyThere = statErr == nil
			if rec, err := m.al.GetSessionLifecycleStore().Load(id); err == nil {
				call.markedRemoved = rec.IsolationCopyRemoved != nil
			}
		}
		m.mu.Lock()
		m.calls = append(m.calls, call)
		n, fails, first := len(m.calls), m.parentFails, m.parentFirst
		secondEntered, secondGo := m.secondEntered, m.secondGo
		m.mu.Unlock()
		if n == 1 {
			close(m.parentEntered)
			select {
			case <-m.parentGo:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if n == 2 && secondGo != nil {
			close(secondEntered)
			select {
			case <-secondGo:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		if fails {
			return nil, errors.New("wake1979 fixture: the helper's model fails")
		}
		if n == 1 {
			return &providers.LLMResponse{Content: first}, nil
		}
		return &providers.LLMResponse{Content: wake1979Second}, nil
	case id != "" && id == child:
		m.mu.Lock()
		m.childCalls++
		n := m.childCalls
		m.mu.Unlock()
		if n == 1 {
			close(m.childEntered)
			select {
			case <-m.childGo:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &providers.LLMResponse{Content: wake1979Result}, nil
	case id != "" && id == child2:
		m.mu.Lock()
		m.child2Calls++
		n := m.child2Calls
		m.mu.Unlock()
		if n == 1 {
			close(m.child2Entered)
			select {
			case <-m.child2Go:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &providers.LLMResponse{Content: wake1979Result2}, nil
	case id != "" && id == child3:
		m.mu.Lock()
		m.child3Calls++
		n := m.child3Calls
		m.mu.Unlock()
		if n == 1 {
			close(m.child3Entered)
			select {
			case <-m.child3Go:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &providers.LLMResponse{Content: wake1979Result3}, nil
	}
	return &providers.LLMResponse{Content: "wake1979 noted"}, nil
}

func (m *wake1979Model) GetDefaultModel() string { return "wake-1979-test" }

func (m *wake1979Model) parentCalls() []wake1979Call {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.calls)
}

// wake1979Rig is a helper and its sub-helper, both held in their first model
// call, with the agent loop running.
type wake1979Rig struct {
	al           *AgentLoop
	model        *wake1979Model
	root         string
	parent       gitdir1979Child // parentID is root
	child        gitdir1979Child // parentID is the helper
	copyDir      string          // empty without isolation
	log          func() string
	releaseHelp  func() // the helper's first call
	releaseChild func() // the sub-helper's first call
}

// wake1979Run starts the agent loop and stops it at the end of the test, after
// every held call was released.
func wake1979Run(t *testing.T, al *AgentLoop) {
	t.Helper()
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
}

// wake1979Launch launches a session of parent and returns it before dispatch,
// so that the model knows the session id before its first call.
func wake1979Launch(t *testing.T, al *AgentLoop, parent, agentID, task string,
	iso *steer.IsolationRequest, goal *steer.GoalSpec) gitdir1979Child {
	t.Helper()
	res, err := NewSteerLauncher(al).Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: parent,
		TargetAgentID:     agentID,
		Task:              task,
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-" + strings.ReplaceAll(task, " ", "-")},
		Isolation:         iso,
		Goal:              goal,
	})
	if err != nil {
		t.Fatalf("setup: launch %q: %v", task, err)
	}
	return gitdir1979Child{al: al, parentID: parent, id: res.SessionID, generation: res.Generation}
}

// wake1979Start launches and holds the helper and its sub-helper.
func wake1979Start(t *testing.T, rig *wake1979Rig, agentID string, iso *steer.IsolationRequest, goal *steer.GoalSpec) {
	t.Helper()
	m := rig.model
	rig.releaseHelp = sync.OnceFunc(func() { close(m.parentGo) })
	rig.releaseChild = sync.OnceFunc(func() { close(m.childGo) })
	// Registered after the loop's cleanup, so held calls are let go first.
	t.Cleanup(rig.releaseHelp)
	t.Cleanup(rig.releaseChild)

	rig.parent = wake1979Launch(t, rig.al, rig.root, agentID, wake1979ParentTask, iso, goal)
	m.mu.Lock()
	m.parent = rig.parent.id
	m.mu.Unlock()
	refusal1979Dispatch(t, rig.parent)
	wake1979Await(t, m.parentEntered, "the helper's first model call")
	if iso != nil {
		rec := wake1979Record(t, rig.al, rig.parent.id)
		if rec.Isolation == nil || !rec.Isolation.Bound() {
			t.Fatalf("setup: the helper has no bound copy: %+v", rec.Isolation)
		}
		rig.copyDir = rec.Isolation.Path
		m.mu.Lock()
		m.copyDir = rig.copyDir
		m.mu.Unlock()
	}
	rig.child = wake1979Launch(t, rig.al, rig.parent.id, agentID, wake1979ChildTask, nil, nil)
	m.mu.Lock()
	m.child = rig.child.id
	m.mu.Unlock()
	refusal1979Dispatch(t, rig.child)
	wake1979Await(t, m.childEntered, "the sub-helper's first model call")

	t.Cleanup(func() {
		if t.Failed() {
			t.Log(wake1979Diag(rig))
		}
	})
}

// newWake1979Rig is the row's usual shape: an isolated helper of the person's
// session with one sub-helper in its copy.
func newWake1979Rig(t *testing.T, parentFails bool) *wake1979Rig {
	t.Helper()
	_, wsDir := iso1979Home(t)
	iso1979Repo(t, filepath.Join(wsDir, "work", "proj"))
	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	pwWireRuntime(t, al)
	model := newWake1979Model()
	model.al, model.parentFails = al, parentFails
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: test agent is not registered")
	}
	inst.Provider = model
	wake1979Run(t, al)
	rig := &wake1979Rig{al: al, model: model, log: plainReason1979Log(t)}
	rig.root = newTestSteeringSession(t, al, "ws-1")
	wake1979Start(t, rig, testDefaultAgentID, &steer.IsolationRequest{Repo: "work/proj"}, nil)
	return rig
}

func wake1979Await(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(wake1979Wait):
		t.Fatalf("setup: not reached within %s: %s", wake1979Wait, what)
	}
}

func wake1979Record(t *testing.T, al *AgentLoop, id string) *session.LifecycleRecord {
	t.Helper()
	rec, err := al.GetSessionLifecycleStore().Load(id)
	if err != nil {
		t.Fatalf("load session %s: %v", id, err)
	}
	return rec
}

// wake1979SlotHeld reports whether id still holds its admission slot.
func wake1979SlotHeld(al *AgentLoop, id string) bool {
	gate := al.steerAdmission()
	gate.mu.Lock()
	defer gate.mu.Unlock()
	_, held := gate.active[id]
	return held
}

// wake1979Gate is one point where a row holds the product: closed reached says
// the point was reached, release lets it go on.
type wake1979Gate struct {
	reached chan struct{}
	release func()
	once    sync.Once
	free    chan struct{}
}

func newWake1979Gate(t *testing.T) *wake1979Gate {
	t.Helper()
	g := &wake1979Gate{reached: make(chan struct{}), free: make(chan struct{})}
	g.release = sync.OnceFunc(func() { close(g.free) })
	t.Cleanup(g.release)
	return g
}

// hold blocks the first time it is called for the wanted session.
func (g *wake1979Gate) hold() {
	first := false
	g.once.Do(func() { first = true })
	if !first {
		return
	}
	close(g.reached)
	<-g.free
}

// wake1979Hooks clears the hooks the rows set. It is registered before the rig,
// so it runs after the loop has stopped.
func wake1979Hooks(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		steeredSlotReleaseTestHook = nil
		steeredWakeAwaitTestHook = nil
		completeBeforeDeliveryTestHook = nil
		completeStateWriteTestHook = nil
		steerUpwardAfterInboxAppendTestHook = nil
		steerUpwardDelivererAfterLiveTurnCheckTestHook = nil
		turnRegisteredTestHook = nil
	})
}

// wake1979CountTurns counts the turns registered for each session. Set it before
// the rig starts its first turn.
func wake1979CountTurns() func(id string) int {
	var mu sync.Mutex
	turns := map[string]int{}
	turnRegisteredTestHook = func(id string, _ *turnState) {
		mu.Lock()
		turns[id]++
		mu.Unlock()
	}
	return func(id string) int {
		mu.Lock()
		defer mu.Unlock()
		return turns[id]
	}
}

// wake1979Waiting records that a wake of id waits for the turn slot.
func wake1979Waiting(id string) <-chan struct{} {
	waiting := make(chan struct{})
	var once sync.Once
	steeredWakeAwaitTestHook = func(got string) {
		if got == id {
			once.Do(func() { close(waiting) })
		}
	}
	return waiting
}

// wake1979Delivery holds the first result carried to recipient, after it is
// saved in the recipient's inbox and before the recipient is woken.
func wake1979Delivery(t *testing.T, recipient string) (g *wake1979Gate, messageID func() string) {
	t.Helper()
	g = newWake1979Gate(t)
	var mu sync.Mutex
	var id string
	steerUpwardAfterInboxAppendTestHook = func(owner, got string) error {
		if owner != recipient {
			return nil
		}
		mu.Lock()
		if id == "" {
			id = got
		}
		mu.Unlock()
		g.hold()
		return nil
	}
	return g, func() string {
		mu.Lock()
		defer mu.Unlock()
		return id
	}
}

// wake1979ChildMessage is the id of the sub-helper's result in the helper's
// inbox.
func wake1979ChildMessage(t *testing.T, rig *wake1979Rig) string {
	t.Helper()
	return wake1979MessageFrom(t, rig, rig.child, wake1979Result)
}

// wake1979MessageFrom is the id of child's result in the helper's inbox.
func wake1979MessageFrom(t *testing.T, rig *wake1979Rig, child gitdir1979Child, result string) string {
	t.Helper()
	var id string
	if !w1hWaitFor(t, wake1979Wait, "the sub-helper's result is saved for the helper", func() bool {
		for _, m := range parentInbox1979(t, rig.al, rig.parent.id, child.id) {
			raw, err := m.MarshalJSON()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), result) {
				id = messageIDOf(m)
				return true
			}
		}
		return false
	}) {
		t.Fatalf("setup: no sub-helper result %q in the helper's inbox", result)
	}
	return id
}

// wake1979Delivered waits until child's run ended: its slot is free only after
// its delivery returned, so its result was handed to the helper by then.
func wake1979Delivered(t *testing.T, rig *wake1979Rig, child gitdir1979Child) {
	t.Helper()
	if !w1hWaitFor(t, wake1979Wait, "the sub-helper's run has ended", func() bool {
		return !wake1979SlotHeld(rig.al, child.id)
	}) {
		t.Fatalf("setup: the sub-helper still holds its turn slot")
	}
}

// wake1979Pending reports whether the wake of the message is still on its way.
func wake1979Pending(rig *wake1979Rig, messageID string) bool {
	_, pending := rig.al.asyncNotifier.sessionWakes.Load(rig.parent.id + "\x00" + messageID)
	return pending
}

// wake1979Handled waits until the sub-helper's wake of the helper was either
// handled, or waits for the helper's turn slot.
func wake1979Handled(t *testing.T, rig *wake1979Rig, messageID string, waiting <-chan struct{}) {
	t.Helper()
	wake1979Delivered(t, rig, rig.child)
	key := rig.parent.id + "\x00" + messageID
	if !w1hWaitFor(t, wake1979Wait, "the wake is handled or waits", func() bool {
		select {
		case <-waiting:
			return true
		default:
		}
		_, pending := rig.al.asyncNotifier.sessionWakes.Load(key)
		return !pending
	}) {
		t.Fatalf("setup: the sub-helper's wake was neither handled nor waiting")
	}
}

// wake1979AwaitCalls waits until the helper's model was called n times.
func wake1979AwaitCalls(t *testing.T, rig *wake1979Rig, n int) bool {
	t.Helper()
	return w1hWaitFor(t, wake1979Wait, fmt.Sprintf("the helper's model call %d", n), func() bool {
		return len(rig.model.parentCalls()) >= n
	})
}

// wake1979Consumed counts the helper's markers that it used the message.
func wake1979Consumed(t *testing.T, al *AgentLoop, id, messageID string) int {
	t.Helper()
	entries, err := al.ResolveSessionStore(id).ReadTranscript(id)
	if err != nil {
		t.Fatalf("read the helper's conversation: %v", err)
	}
	n := 0
	for _, e := range entries {
		if e.Content == "consumed "+messageID {
			n++
		}
	}
	return n
}

// wake1979Saved asserts the result is kept for the helper and was not used.
func wake1979Saved(t *testing.T, rig *wake1979Rig, messageID string) {
	t.Helper()
	found := false
	for _, m := range parentInbox1979(t, rig.al, rig.parent.id, rig.child.id) {
		found = found || messageIDOf(m) == messageID
	}
	acked, err := deliverEntryIsAcked(rig.al.GetMessageInboxStore(), rig.parent.id, "", messageID)
	if err != nil {
		t.Fatalf("read the acknowledgement of %s: %v", messageID, err)
	}
	if !found || acked || wake1979Consumed(t, rig.al, rig.parent.id, messageID) != 0 {
		t.Errorf("result %s: saved %v, acknowledged %v, used %d time(s); want it saved and not used",
			messageID, found, acked, wake1979Consumed(t, rig.al, rig.parent.id, messageID))
	}
}

// wake1979UsedOnce asserts the next turn got the result once and it is marked
// used once.
func wake1979UsedOnce(t *testing.T, rig *wake1979Rig, call wake1979Call, messageID string) {
	t.Helper()
	if n := strings.Count(call.text, wake1979Result); n != 1 {
		t.Errorf("the next turn's input carries the sub-helper result %d times, want once:\n%s", n, call.text)
	}
	if !w1hWaitFor(t, wake1979Wait, "the result is marked used", func() bool {
		acked, err := deliverEntryIsAcked(rig.al.GetMessageInboxStore(), rig.parent.id, "", messageID)
		return err == nil && acked
	}) {
		t.Errorf("result %s is not acknowledged after the next turn", messageID)
	}
	if n := wake1979Consumed(t, rig.al, rig.parent.id, messageID); n != 1 {
		t.Errorf("result %s is marked used %d times, want once", messageID, n)
	}
}

// wake1979Told is every message the helper sent its parent, as JSON.
func wake1979Told(t *testing.T, rig *wake1979Rig) []string {
	t.Helper()
	inbox := parentInbox1979(t, rig.al, rig.root, rig.parent.id)
	texts := make([]string, 0, len(inbox))
	for _, m := range inbox {
		raw, err := m.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		texts = append(texts, string(raw))
	}
	return texts
}

// wake1979Finals is the helper's final messages to its parent.
func wake1979Finals(t *testing.T, rig *wake1979Rig) []generated.SessionMessage {
	t.Helper()
	var finals []generated.SessionMessage
	for _, m := range parentInbox1979(t, rig.al, rig.root, rig.parent.id) {
		if strings.HasSuffix(messageIDOf(m), ":final") {
			finals = append(finals, m)
		}
	}
	return finals
}

// wake1979FinalWith reports whether some final message carries text.
func wake1979FinalWith(t *testing.T, rig *wake1979Rig, text string) bool {
	t.Helper()
	for _, m := range wake1979Finals(t, rig) {
		raw, err := m.MarshalJSON()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), text) {
			return true
		}
	}
	return false
}

// wake1979Diag is what a failed row prints: the ids and the log lines about the
// result and its delivery.
func wake1979Diag(rig *wake1979Rig) string {
	var b strings.Builder
	fmt.Fprintf(&b, "helper session %s, sub-helper session %s, parent session %s\n",
		rig.parent.id, rig.child.id, rig.root)
	if inbox := rig.al.GetMessageInboxStore(); inbox != nil {
		if entries, err := inbox.Entries(rig.parent.id); err == nil {
			for _, e := range entries {
				raw, _ := json.Marshal(e)
				fmt.Fprintf(&b, "helper inbox entry: %s\n", raw)
			}
		}
	}
	for _, line := range strings.Split(rig.log(), "\n") {
		for _, want := range []string{"admission", "stale generation", "post-finish", "durable inbox", "could not be saved",
			"could not be consumed", "Turn failed", "complete turn failed", "completion tail failed"} {
			if strings.Contains(line, want) {
				fmt.Fprintf(&b, "log: %s\n", line)
				break
			}
		}
	}
	return b.String()
}

// wake1979NextTurnStarted fails the row when no next turn follows.
func wake1979NextTurnStarted(t *testing.T, rig *wake1979Rig, when string) wake1979Call {
	t.Helper()
	if !wake1979AwaitCalls(t, rig, 2) {
		rec := wake1979Record(t, rig.al, rig.parent.id)
		t.Fatalf("no next turn of the helper started within %s although the sub-helper's result arrived %s "+
			"(FR-038): helper state %s, generation %d, copy removed %+v",
			wake1979Wait, when, rec.State, rec.Generation, rec.IsolationCopyRemoved)
	}
	return rig.model.parentCalls()[1]
}

// wake1979NoMoreTurns asserts the helper's model was called exactly n times,
// also after a quiet moment.
func wake1979NoMoreTurns(t *testing.T, rig *wake1979Rig, n int) {
	t.Helper()
	time.Sleep(wake1979Quiet)
	if got := len(rig.model.parentCalls()); got != n {
		t.Errorf("the helper's model was called %d times, want %d", got, n)
	}
}

// wake1979CopyGone asserts the unchanged copy was removed at the helper's end.
func wake1979CopyGone(t *testing.T, rig *wake1979Rig) {
	t.Helper()
	if !w1hWaitFor(t, wake1979Wait, "the unchanged copy is removed", func() bool {
		rec := wake1979Record(t, rig.al, rig.parent.id)
		return rec.State == session.LifecycleCompleted && rec.IsolationCopyRemoved != nil
	}) {
		rec := wake1979Record(t, rig.al, rig.parent.id)
		t.Errorf("after the helper's last turn: state %s, copy removed %+v; want completed with the unchanged copy removed",
			rec.State, rec.IsolationCopyRemoved)
		return
	}
	if _, err := os.Lstat(rig.copyDir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the copy folder %s is left behind (%v)", rig.copyDir, err)
	}
}

// wake1979TurnEndedSlotHeld runs the helper's first turn to its end and holds
// the point where its turn slot is about to be released.
func wake1979TurnEndedSlotHeld(t *testing.T, rig *wake1979Rig, slot *wake1979Gate) {
	t.Helper()
	steeredSlotReleaseTestHook = func(id string) {
		if id == rig.parent.id {
			slot.hold()
		}
	}
	rig.releaseHelp()
	wake1979Await(t, slot.reached, "the end of the helper's first turn")
	rec := wake1979Record(t, rig.al, rig.parent.id)
	if rec.Terminal() || rig.al.getActiveTurnState(rig.parent.id) != nil || !wake1979SlotHeld(rig.al, rig.parent.id) {
		t.Fatalf("setup: want the helper between its turns with the slot held, got %+v", rec)
	}
}

// Row 1: the result arrives after the helper's turn ended and before its turn
// slot is free.
func TestIsolationParentWake1979_ResultWhileTheSlotIsHeld(t *testing.T) {
	wake1979Hooks(t)
	rig := newWake1979Rig(t, false)
	slot := newWake1979Gate(t)
	waiting := wake1979Waiting(rig.parent.id)
	wake1979TurnEndedSlotHeld(t, rig, slot)

	rig.releaseChild()
	messageID := wake1979ChildMessage(t, rig)
	wake1979Handled(t, rig, messageID, waiting)
	slot.release()

	call := wake1979NextTurnStarted(t, rig, "while the previous turn's slot was still held")
	wake1979UsedOnce(t, rig, call, messageID)
	if call.dir != rig.copyDir || !call.copyThere || call.markedRemoved {
		t.Errorf("the next turn ran in %q (copy present %v, marked removed %v), want the kept copy %q",
			call.dir, call.copyThere, call.markedRemoved, rig.copyDir)
	}
	wake1979CopyGone(t, rig)
	wake1979NoMoreTurns(t, rig, 2)
	if finals := wake1979Finals(t, rig); len(finals) != 1 || !wake1979FinalWith(t, rig, wake1979Second) {
		t.Errorf("the parent got %d final answer(s), want one, from the turn with the result: %q",
			len(finals), wake1979Told(t, rig))
	}
}

// Row 2: a Stop arrives while the wake waits for the turn slot.
func TestIsolationParentWake1979_StopWhileTheWakeWaits(t *testing.T) {
	wake1979Hooks(t)
	rig := newWake1979Rig(t, false)
	slot := newWake1979Gate(t)
	waiting := wake1979Waiting(rig.parent.id)
	wake1979TurnEndedSlotHeld(t, rig, slot)

	rig.releaseChild()
	messageID := wake1979ChildMessage(t, rig)
	wake1979Handled(t, rig, messageID, waiting)
	select {
	case <-waiting:
	default:
		t.Errorf("the sub-helper's wake did not wait for the helper's turn slot: the result was refused "+
			"instead (FR-038)\n%s", wake1979Diag(rig))
	}

	stopped := make(chan error, 1)
	go func() {
		_, err := rig.al.StopSession(context.Background(), StopRequest{SessionID: rig.parent.id, By: w1hOwner("wake1979-owner")})
		stopped <- err
	}()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatalf("StopSession: %v", err)
		}
	case <-time.After(wake1979Wait):
		slot.release()
		t.Fatal("StopSession did not return while the helper's turn slot was held")
	}
	slot.release()

	if !w1hWaitFor(t, wake1979Wait, "the helper lands stopped", func() bool {
		return wake1979Record(t, rig.al, rig.parent.id).State == session.LifecycleStopped
	}) {
		t.Errorf("the helper is %s after the Stop", wake1979Record(t, rig.al, rig.parent.id).State)
	}
	wake1979NoMoreTurns(t, rig, 1)
	wake1979Saved(t, rig, messageID)
	if log := rig.log(); strings.Contains(log, wake1979Refusal) {
		t.Errorf("the result was refused instead of waiting:\n%s", wake1979Diag(rig))
	}
}

// Rows 3a and 3b: the result arrives while the helper is finishing.
func TestIsolationParentWake1979_ResultWhileFinishing(t *testing.T) {
	points := []struct {
		name string
		hold func(id string, g *wake1979Gate)
	}{
		{"before_the_finishing_window", func(id string, g *wake1979Gate) {
			completeBeforeDeliveryTestHook = func(got string) {
				if got == id {
					g.hold()
				}
			}
		}},
		{"inside_the_finishing_window", func(id string, g *wake1979Gate) {
			completeStateWriteTestHook = func(got string) {
				if got == id {
					g.hold()
				}
			}
		}},
	}
	for _, p := range points {
		t.Run(p.name, func(t *testing.T) {
			wake1979Hooks(t)
			rig := newWake1979Rig(t, false)
			delivery, carriedID := wake1979Delivery(t, rig.parent.id)
			window := newWake1979Gate(t)
			p.hold(rig.parent.id, window)
			waiting := wake1979Waiting(rig.parent.id)

			// The sub-helper finishes: its result is saved for the helper and
			// held before it wakes the helper.
			rig.releaseChild()
			wake1979Await(t, delivery.reached, "the sub-helper's result is saved for the helper")
			rig.releaseHelp()
			wake1979Await(t, window.reached, "the helper finishing")
			rec := wake1979Record(t, rig.al, rig.parent.id)
			if rec.Terminal() || rig.al.getActiveTurnState(rig.parent.id) != nil {
				t.Fatalf("setup: want the helper finishing its turn, got %+v", rec)
			}

			delivery.release()
			messageID := carriedID()
			wake1979Handled(t, rig, messageID, waiting)
			window.release()

			if !w1hWaitFor(t, wake1979Wait, "the first final answer goes out", func() bool {
				return wake1979FinalWith(t, rig, wake1979First)
			}) {
				t.Errorf("the helper's first final answer did not go out: %q", wake1979Told(t, rig))
			}
			call := wake1979NextTurnStarted(t, rig, p.name+" while the helper was finishing")
			wake1979UsedOnce(t, rig, call, messageID)
			if call.dir != rig.copyDir || !call.copyThere || call.markedRemoved {
				t.Errorf("the next round ran in %q (copy present %v, marked removed %v), want the kept copy %q",
					call.dir, call.copyThere, call.markedRemoved, rig.copyDir)
			}
			if !w1hWaitFor(t, wake1979Wait, "the next round's answer reaches the parent", func() bool {
				return wake1979FinalWith(t, rig, wake1979Second)
			}) {
				t.Errorf("the next round's final answer did not reach the parent: %q", wake1979Told(t, rig))
			}
			wake1979CopyGone(t, rig)
			wake1979NoMoreTurns(t, rig, 2)
		})
	}
}

// Row 4: an ordinary wake after the helper's turn; the unchanged copy is removed
// at the helper's end.
func TestIsolationParentWake1979_UnchangedCopyRemovedAfterAWake(t *testing.T) {
	wake1979Hooks(t)
	rig := newWake1979Rig(t, false)
	rig.releaseHelp()
	if !w1hWaitFor(t, wake1979Wait, "the helper's first turn ended and its slot is free", func() bool {
		return rig.al.getActiveTurnState(rig.parent.id) == nil && !wake1979SlotHeld(rig.al, rig.parent.id)
	}) {
		t.Fatal("setup: the helper's first turn did not end")
	}

	rig.releaseChild()
	messageID := wake1979ChildMessage(t, rig)
	call := wake1979NextTurnStarted(t, rig, "after the helper's turn ended")
	wake1979UsedOnce(t, rig, call, messageID)
	wake1979CopyGone(t, rig)
	wake1979NoMoreTurns(t, rig, 2)
}

// Row 5: a helper with a goal gets the result while its goal is being checked.
func TestIsolationParentWake1979_GoalHelper(t *testing.T) {
	for _, when := range []string{"while_the_goal_is_checked", "inside_the_finishing_window"} {
		t.Run(when, func(t *testing.T) {
			wake1979Hooks(t)
			judged := make(chan string, 4)
			oldDone := goalDeferredAdjudicationDoneFn
			goalDeferredAdjudicationDoneFn = func(id string) { judged <- id }
			t.Cleanup(func() { goalDeferredAdjudicationDoneFn = oldDone })

			model := newWake1979Model()
			model.parentFirst = wake1979Claim
			al, judgeInst := newGoalLoopTestLoop(t, model, nil)
			model.al = al
			al.SetSessionMessagingStores(session.NewMessageInboxStore(t.TempDir()), session.NewLifecycleStore(t.TempDir()))
			wireSteerCompletionDeps(t, al)
			pwWireRuntime(t, al)
			wake1979Run(t, al)
			rootMeta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "native-agent")
			if err != nil {
				t.Fatalf("setup: the person's session: %v", err)
			}
			rig := &wake1979Rig{al: al, model: model, log: plainReason1979Log(t), root: rootMeta.ID}
			judgeEntered := make(chan struct{})
			judgeGo := newWake1979Gate(t)
			var rec *session.LifecycleRecord
			var enteredOnce sync.Once
			judgeInst.Provider = &fakeJudgeProvider{chatFn: func(n int) (*providers.LLMResponse, error) {
				if n == 1 {
					enteredOnce.Do(func() { close(judgeEntered) })
					<-judgeGo.free
				}
				return &providers.LLMResponse{Content: metGoalVerdict947(t, rec)}, nil
			}}
			wake1979Start(t, rig, "native-agent", nil, &steer.GoalSpec{
				Criteria: []steer.Criterion{{Text: "the work is complete"}},
				DoD:      []steer.Criterion{{Text: "the evidence is sufficient"}},
			})
			rec = wake1979Record(t, al, rig.parent.id)
			delivery, carriedID := wake1979Delivery(t, rig.parent.id)
			window := newWake1979Gate(t)
			waiting := wake1979Waiting(rig.parent.id)

			rig.releaseChild()
			wake1979Await(t, delivery.reached, "the sub-helper's result is saved for the helper")
			rig.releaseHelp()
			wake1979Await(t, judgeEntered, "the goal check of the helper's claim")
			if !w1hWaitFor(t, wake1979Wait, "the helper's turn slot is free", func() bool {
				return !wake1979SlotHeld(al, rig.parent.id)
			}) {
				t.Fatal("setup: the helper's claiming turn did not release its slot")
			}
			if when == "inside_the_finishing_window" {
				completeStateWriteTestHook = func(got string) {
					if got == rig.parent.id {
						window.hold()
					}
				}
				judgeGo.release()
				wake1979Await(t, window.reached, "the goal check finishing the helper")
			}

			delivery.release()
			messageID := carriedID()
			wake1979Handled(t, rig, messageID, waiting)
			window.release()
			call := wake1979NextTurnStarted(t, rig, when)
			judgeGo.release()
			select {
			case <-judged:
			case <-time.After(wake1979Wait):
				t.Fatal("setup: the goal check never finished")
			}

			wake1979UsedOnce(t, rig, call, messageID)
			wake1979NoMoreTurns(t, rig, 2)
			for _, text := range wake1979Told(t, rig) {
				if strings.Contains(text, "could not be saved") {
					t.Errorf("the parent was told the result could not be saved: %s", text)
				}
			}
		})
	}
}

// Row 6: the helper's turn fails while its sub-helper's result is on the way.
func TestIsolationParentWake1979_FailedHelperKeepsTheResultSaved(t *testing.T) {
	points := []struct {
		name string
		hold func(id string, g *wake1979Gate)
	}{
		{"before_the_finishing_window", func(id string, g *wake1979Gate) {
			completeBeforeDeliveryTestHook = func(got string) {
				if got == id {
					g.hold()
				}
			}
		}},
		{"inside_the_finishing_window", func(id string, g *wake1979Gate) {
			completeStateWriteTestHook = func(got string) {
				if got == id {
					g.hold()
				}
			}
		}},
	}
	for _, p := range points {
		t.Run(p.name, func(t *testing.T) {
			wake1979Hooks(t)
			rig := newWake1979Rig(t, true)
			delivery, carriedID := wake1979Delivery(t, rig.parent.id)
			window := newWake1979Gate(t)
			p.hold(rig.parent.id, window)
			waiting := wake1979Waiting(rig.parent.id)

			rig.releaseChild()
			wake1979Await(t, delivery.reached, "the sub-helper's result is saved for the helper")
			rig.releaseHelp()
			wake1979Await(t, window.reached, "the failed helper finishing")
			calls, generation := len(rig.model.parentCalls()), wake1979Record(t, rig.al, rig.parent.id).Generation

			delivery.release()
			messageID := carriedID()
			wake1979Handled(t, rig, messageID, waiting)
			window.release()

			if !w1hWaitFor(t, wake1979Wait, "the helper ends failed", func() bool {
				return wake1979Record(t, rig.al, rig.parent.id).State == session.LifecycleFailed
			}) {
				t.Errorf("the helper is %s, want failed", wake1979Record(t, rig.al, rig.parent.id).State)
			}
			wake1979NoMoreTurns(t, rig, calls)
			rec := wake1979Record(t, rig.al, rig.parent.id)
			if rec.State != session.LifecycleFailed || rec.Generation != generation {
				t.Errorf("the helper is %s, generation %d; want it to stay failed, generation %d", rec.State, rec.Generation, generation)
			}
			if finals := wake1979Finals(t, rig); len(finals) != 1 {
				t.Errorf("the parent got %d final message(s) of the failed helper, want exactly one: %q",
					len(finals), wake1979Told(t, rig))
			}
			wake1979Saved(t, rig, messageID)
		})
	}
}

// wake1979SecondChild launches a second sub-helper in the helper's copy and
// holds it in its first model call. Call it while the helper's first call is
// held.
func wake1979SecondChild(t *testing.T, rig *wake1979Rig) (child gitdir1979Child, release func()) {
	t.Helper()
	m := rig.model
	release = sync.OnceFunc(func() { close(m.child2Go) })
	t.Cleanup(release)
	child = wake1979Launch(t, rig.al, rig.parent.id, testDefaultAgentID, wake1979ChildTask2, nil, nil)
	m.mu.Lock()
	m.child2 = child.id
	m.mu.Unlock()
	refusal1979Dispatch(t, child)
	wake1979Await(t, m.child2Entered, "the second sub-helper's first model call")
	return child, release
}

// wake1979ThirdChild is wake1979SecondChild for a third sub-helper.
func wake1979ThirdChild(t *testing.T, rig *wake1979Rig) (child gitdir1979Child, release func()) {
	t.Helper()
	m := rig.model
	release = sync.OnceFunc(func() { close(m.child3Go) })
	t.Cleanup(release)
	child = wake1979Launch(t, rig.al, rig.parent.id, testDefaultAgentID, wake1979ChildTask3, nil, nil)
	m.mu.Lock()
	m.child3 = child.id
	m.mu.Unlock()
	refusal1979Dispatch(t, child)
	wake1979Await(t, m.child3Entered, "the third sub-helper's first model call")
	return child, release
}

// wake1979HoldSecondCall holds the helper's second model call until released.
func wake1979HoldSecondCall(t *testing.T, rig *wake1979Rig) (entered <-chan struct{}, release func()) {
	t.Helper()
	e, g := make(chan struct{}), make(chan struct{})
	release = sync.OnceFunc(func() { close(g) })
	t.Cleanup(release)
	rig.model.mu.Lock()
	rig.model.secondEntered, rig.model.secondGo = e, g
	rig.model.mu.Unlock()
	return e, release
}

// wake1979HoldResults holds results carried to the helper, each after it is
// saved in the helper's inbox and before the helper is woken: the i-th waits at
// gates[i] (a nil gate lets it through). toParent, if set, holds the helper's
// first message to its own parent.
func wake1979HoldResults(rig *wake1979Rig, toParent *wake1979Gate, gates ...*wake1979Gate) {
	var mu sync.Mutex
	n := 0
	steerUpwardAfterInboxAppendTestHook = func(owner, _ string) error {
		switch owner {
		case rig.parent.id:
			mu.Lock()
			i := n
			n++
			mu.Unlock()
			if i < len(gates) && gates[i] != nil {
				gates[i].hold()
			}
		case rig.root:
			if toParent != nil {
				toParent.hold()
			}
		}
		return nil
	}
}

// wake1979FinishedSlotHeld runs the helper's first turn to its end, its
// sub-helpers already ended, and holds the point where its turn slot is about to
// be released: the helper has finished and still holds the slot.
func wake1979FinishedSlotHeld(t *testing.T, rig *wake1979Rig, slot *wake1979Gate) {
	t.Helper()
	steeredSlotReleaseTestHook = func(id string) {
		if id == rig.parent.id {
			slot.hold()
		}
	}
	rig.releaseHelp()
	wake1979Await(t, slot.reached, "the end of the helper's first turn")
	rec := wake1979Record(t, rig.al, rig.parent.id)
	if rec.State != session.LifecycleCompleted || rig.al.getActiveTurnState(rig.parent.id) != nil ||
		!wake1979SlotHeld(rig.al, rig.parent.id) {
		t.Fatalf("setup: want the helper finished with its slot still held, got %+v", rec)
	}
}

// wake1979Sent is one sub-helper result: the message that carried it and its text.
type wake1979Sent struct{ id, result string }

// wake1979EachUsedOnce waits until no wake is on its way and the helper is at
// rest, then asserts that each result was used exactly once, that the helper
// never ran two turns at once and that at most one new turn started per result.
func wake1979EachUsedOnce(t *testing.T, rig *wake1979Rig, turns func(string) int, sent ...wake1979Sent) {
	t.Helper()
	if !w1hWaitFor(t, wake1979Wait, "every wake is handled", func() bool {
		for _, s := range sent {
			if wake1979Pending(rig, s.id) {
				return false
			}
		}
		return true
	}) {
		t.Errorf("a wake of the helper is still on its way after %s", wake1979Wait)
	}
	w1hWaitFor(t, wake1979Wait, "the helper is at rest", func() bool {
		return rig.al.getActiveTurnState(rig.parent.id) == nil && !wake1979SlotHeld(rig.al, rig.parent.id)
	})
	time.Sleep(wake1979Quiet)
	calls := rig.model.parentCalls()
	last := calls[len(calls)-1].text
	for _, s := range sent {
		acked, err := deliverEntryIsAcked(rig.al.GetMessageInboxStore(), rig.parent.id, "", s.id)
		if err != nil {
			t.Fatalf("read the acknowledgement of %s: %v", s.id, err)
		}
		marked, inInput := wake1979Consumed(t, rig.al, rig.parent.id, s.id), strings.Count(last, s.result)
		if !acked || marked != 1 || inInput != 1 {
			t.Errorf("result %q (%s): acknowledged %v, marked used %d time(s), %d time(s) in the helper's "+
				"last model input; want it used exactly once (FR-038)", s.result, s.id, acked, marked, inInput)
		}
	}
	rig.model.mu.Lock()
	most := rig.model.mostAtOnce
	rig.model.mu.Unlock()
	if most != 1 {
		t.Errorf("the helper ran %d model calls at once; want never two turns at once", most)
	}
	if n := turns(rig.parent.id); n > 1+len(sent) {
		t.Errorf("%d turns of the helper started for %d results; want at most one new turn per result", n, len(sent))
	}
}

// Row 7a: the second result arrives while the run started by the first result
// works. It may join that run or get a run of its own.
func TestIsolationParentWake1979_SecondResultWhileTheNextRunWorks(t *testing.T) {
	wake1979Hooks(t)
	turns := wake1979CountTurns()
	rig := newWake1979Rig(t, false)
	nextEntered, releaseNext := wake1979HoldSecondCall(t, rig)
	second, releaseSecond := wake1979SecondChild(t, rig)
	slot := newWake1979Gate(t)
	waiting := wake1979Waiting(rig.parent.id)
	wake1979TurnEndedSlotHeld(t, rig, slot)

	rig.releaseChild()
	first := wake1979ChildMessage(t, rig)
	wake1979Handled(t, rig, first, waiting)
	slot.release()
	wake1979NextTurnStarted(t, rig, "while the previous turn's slot was still held")
	wake1979Await(t, nextEntered, "the helper's next run")

	releaseSecond()
	secondID := wake1979MessageFrom(t, rig, second, wake1979Result2)
	wake1979Delivered(t, rig, second)
	releaseNext()

	wake1979EachUsedOnce(t, rig, turns, wake1979Sent{first, wake1979Result}, wake1979Sent{secondID, wake1979Result2})
	wake1979CopyGone(t, rig)
}

// Row 7b: both results wait for the same ending of the helper's turn.
func TestIsolationParentWake1979_TwoResultsWaitForTheSameEnding(t *testing.T) {
	// Both sub-helpers have ended and the helper has finished, but still holds
	// its turn slot when their results wake it.
	t.Run("both_while_the_finished_helper_holds_its_slot", func(t *testing.T) {
		wake1979Hooks(t)
		turns := wake1979CountTurns()
		rig := newWake1979Rig(t, false)
		second, releaseSecond := wake1979SecondChild(t, rig)
		firstSaved, secondSaved := newWake1979Gate(t), newWake1979Gate(t)
		wake1979HoldResults(rig, nil, firstSaved, secondSaved)
		slot := newWake1979Gate(t)
		waiting := wake1979Waiting(rig.parent.id)

		rig.releaseChild()
		wake1979Await(t, firstSaved.reached, "the first result saved")
		first := wake1979ChildMessage(t, rig)
		releaseSecond()
		wake1979Await(t, secondSaved.reached, "the second result saved")
		secondID := wake1979MessageFrom(t, rig, second, wake1979Result2)
		wake1979FinishedSlotHeld(t, rig, slot)
		if rec := wake1979Record(t, rig.al, rig.parent.id); rec.IsolationCopyRemoved != nil {
			t.Errorf("the helper's copy was removed while results of its sub-helpers wait; want it kept (FR-038): %+v",
				rec.IsolationCopyRemoved)
		}

		firstSaved.release()
		wake1979Handled(t, rig, first, waiting)
		secondSaved.release()
		wake1979Delivered(t, rig, second)
		slot.release()

		wake1979NextTurnStarted(t, rig, "while the finished helper still held its slot")
		wake1979EachUsedOnce(t, rig, turns, wake1979Sent{first, wake1979Result}, wake1979Sent{secondID, wake1979Result2})
		wake1979CopyGone(t, rig)
	})

	// The helper's turn ended while the second sub-helper was still working, so
	// the helper has not finished; both results arrive while its turn slot is
	// still held.
	t.Run("both_after_a_turn_that_left_a_sub_helper_working", func(t *testing.T) {
		wake1979Hooks(t)
		turns := wake1979CountTurns()
		rig := newWake1979Rig(t, false)
		second, releaseSecond := wake1979SecondChild(t, rig)
		slot := newWake1979Gate(t)
		waiting := wake1979Waiting(rig.parent.id)
		wake1979TurnEndedSlotHeld(t, rig, slot)

		rig.releaseChild()
		first := wake1979ChildMessage(t, rig)
		wake1979Handled(t, rig, first, waiting)
		releaseSecond()
		secondID := wake1979MessageFrom(t, rig, second, wake1979Result2)
		wake1979Delivered(t, rig, second)
		slot.release()

		wake1979NextTurnStarted(t, rig, "while the previous turn's slot was still held")
		wake1979EachUsedOnce(t, rig, turns, wake1979Sent{first, wake1979Result}, wake1979Sent{secondID, wake1979Result2})
		wake1979CopyGone(t, rig)
	})

	// The first result joins the helper's finishing window and, after it, restarts
	// the helper, whose new turn is not registered yet because the finished run
	// still holds the turn slot. The second result either wakes the helper just
	// then, or has waited for the slot since the window and goes on only while
	// the new turn works.
	for _, arrival := range []string{"woken_before_the_new_turn_registers", "waiting_since_the_finishing_window"} {
		t.Run("one_in_the_finishing_window_the_other_"+arrival, func(t *testing.T) {
			waitsFirst := arrival == "waiting_since_the_finishing_window"
			wake1979Hooks(t)
			turns := wake1979CountTurns()
			rig := newWake1979Rig(t, false)
			nextEntered, releaseNext := wake1979HoldSecondCall(t, rig)
			second, releaseSecond := wake1979SecondChild(t, rig)

			// The first result finds the helper's turn live, and is held there.
			liveCheck := newWake1979Gate(t)
			steerUpwardDelivererAfterLiveTurnCheckTestHook = func(id string, _ int) {
				if id == rig.parent.id {
					liveCheck.hold()
				}
			}
			// The helper's first final answer is held inside its finishing window;
			// the second result is held before it wakes the helper.
			publish, secondSaved := newWake1979Gate(t), newWake1979Gate(t)
			wake1979HoldResults(rig, publish, nil, secondSaved)
			slot := newWake1979Gate(t)
			steeredSlotReleaseTestHook = func(id string) {
				if id == rig.parent.id {
					slot.hold()
				}
			}
			await := newWake1979Gate(t)
			steeredWakeAwaitTestHook = func(id string) {
				if id == rig.parent.id {
					await.hold()
				}
			}

			rig.releaseChild()
			wake1979Await(t, liveCheck.reached, "the first result finding the helper's turn live")
			first := wake1979ChildMessage(t, rig)
			releaseSecond()
			wake1979Await(t, secondSaved.reached, "the second result saved")
			secondID := wake1979MessageFrom(t, rig, second, wake1979Result2)
			wakeSecond := func() {
				secondSaved.release()
				wake1979Delivered(t, rig, second)
				if !w1hWaitFor(t, wake1979Wait, "the second result is taken up or waits", func() bool {
					select {
					case <-await.reached:
						return true
					default:
						return !wake1979Pending(rig, secondID)
					}
				}) {
					t.Fatal("setup: the second result was neither taken up nor waiting")
				}
			}
			generation := wake1979Record(t, rig.al, rig.parent.id).Generation
			rig.releaseHelp()
			wake1979Await(t, publish.reached, "the helper's first final answer")
			liveCheck.release()
			if !w1hWaitFor(t, wake1979Wait, "the first result joins the finishing window", func() bool {
				return rig.al.steering.finishingPending(rig.parent.id)
			}) {
				t.Fatalf("the result that arrived while the helper was finishing did not join its finishing window "+
					"(FR-038)\n%s", wake1979Diag(rig))
			}
			if waitsFirst {
				wakeSecond()
			}
			publish.release()
			if !w1hWaitFor(t, wake1979Wait, "the first result restarts the helper", func() bool {
				return wake1979Record(t, rig.al, rig.parent.id).Generation == generation+1 &&
					!wake1979Pending(rig, first)
			}) {
				rec := wake1979Record(t, rig.al, rig.parent.id)
				t.Fatalf("the first result did not restart the helper (FR-038): state %s, generation %d, copy removed %+v\n%s",
					rec.State, rec.Generation, rec.IsolationCopyRemoved, wake1979Diag(rig))
			}
			if ts := rig.al.getActiveTurnState(rig.parent.id); ts != nil {
				t.Fatal("setup: want the restarted helper with no turn registered yet")
			}
			if !waitsFirst {
				wakeSecond()
				await.release()
			}
			slot.release()
			wake1979NextTurnStarted(t, rig, "while the helper was finishing")
			if waitsFirst {
				wake1979Await(t, nextEntered, "the helper's next run")
				await.release()
				if !w1hWaitFor(t, wake1979Wait, "the second result is handled", func() bool {
					return !wake1979Pending(rig, secondID) || rig.al.pendingSteeringCountForScope(rig.parent.id) > 0
				}) {
					t.Fatal("setup: the second result was not handled while the next run worked")
				}
			}
			releaseNext()

			wake1979EachUsedOnce(t, rig, turns, wake1979Sent{first, wake1979Result}, wake1979Sent{secondID, wake1979Result2})
			wake1979CopyGone(t, rig)
		})
	}
}

// Three results wait for the same ending of the helper's turn: each is saved,
// then wakes the finished helper, which still holds its turn slot, in the order
// the row sets.
func TestIsolationParentWake1979_ThreeResultsForTheSameEnding(t *testing.T) {
	for _, order := range []struct {
		name string
		wake []int
	}{
		{"woken_in_the_order_they_were_saved", []int{0, 1, 2}},
		{"woken_in_the_reverse_order", []int{2, 1, 0}},
	} {
		t.Run(order.name, func(t *testing.T) {
			wake1979Hooks(t)
			turns := wake1979CountTurns()
			rig := newWake1979Rig(t, false)
			second, releaseSecond := wake1979SecondChild(t, rig)
			third, releaseThird := wake1979ThirdChild(t, rig)
			saved := [3]*wake1979Gate{newWake1979Gate(t), newWake1979Gate(t), newWake1979Gate(t)}
			wake1979HoldResults(rig, nil, saved[0], saved[1], saved[2])
			slot := newWake1979Gate(t)
			waiting := wake1979Waiting(rig.parent.id)

			children := [3]gitdir1979Child{rig.child, second, third}
			results := [3]string{wake1979Result, wake1979Result2, wake1979Result3}
			var sent [3]wake1979Sent
			for i, release := range [3]func(){rig.releaseChild, releaseSecond, releaseThird} {
				release()
				wake1979Await(t, saved[i].reached, fmt.Sprintf("result %d saved", i+1))
				sent[i] = wake1979Sent{wake1979MessageFrom(t, rig, children[i], results[i]), results[i]}
			}
			wake1979FinishedSlotHeld(t, rig, slot)
			if rec := wake1979Record(t, rig.al, rig.parent.id); rec.IsolationCopyRemoved != nil {
				t.Errorf("the helper's copy was removed while results of its sub-helpers wait; want it kept (FR-038): %+v",
					rec.IsolationCopyRemoved)
			}

			for _, i := range order.wake {
				saved[i].release()
				wake1979Delivered(t, rig, children[i])
				if !w1hWaitFor(t, wake1979Wait, "the wake is handled or waits", func() bool {
					select {
					case <-waiting:
						return true
					default:
						return !wake1979Pending(rig, sent[i].id)
					}
				}) {
					t.Fatalf("setup: the wake for %q was neither handled nor waiting", sent[i].result)
				}
			}
			slot.release()

			wake1979NextTurnStarted(t, rig, "while the finished helper still held its slot")
			wake1979EachUsedOnce(t, rig, turns, sent[:]...)
			wake1979CopyGone(t, rig)
		})
	}
}

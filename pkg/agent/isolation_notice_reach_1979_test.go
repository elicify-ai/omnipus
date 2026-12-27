//go:build !windows

package agent

// What reaches the parent agent and the person when an isolated helper's run
// ends (spec docs/internal/specs/delegation-isolated-workspace-spec.md, "Parent
// isolation notice and restart delivery"; issue #1979).
//
//   - The parent agent's next model input carries the round's isolation notice,
//     before the helper's stored reports, in every outcome.
//   - The person's chat gets one helper line, kind "finished", whose text is
//     that notice alone, exactly when the copy stays.
//   - A line that cannot be saved is logged and never holds back the hand-back.
//   - A restart that delivers the hand-back again changes nothing saved and
//     adds no second line.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	notice1979Task   = "notice1979 helper task"
	notice1979Answer = "notice1979 helper result"
	// A goal helper ends its turn with a prose claim the Judge then checks.
	notice1979Claim  = "[goal:evidence] notice1979 the work is checked\nGOAL_STATUS: met"
	notice1979Report = "notice1979 step report"
)

// notice1979Model holds the helper's first model call until released and keeps
// every model input of the parent agent.
type notice1979Model struct {
	mu            sync.Mutex
	parent, child string
	answer        string
	parentInputs  []string
	childCalls    int
	entered       chan struct{}
	release       chan struct{}
}

func (m *notice1979Model) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	id := tools.ToolTranscriptSessionID(ctx)
	m.mu.Lock()
	parent, child := m.parent, m.child
	m.mu.Unlock()
	switch {
	case id != "" && id == parent:
		var input strings.Builder
		for _, msg := range msgs {
			input.WriteString(msg.Content + "\n")
		}
		m.mu.Lock()
		m.parentInputs = append(m.parentInputs, input.String())
		m.mu.Unlock()
	case id != "" && id == child:
		m.mu.Lock()
		m.childCalls++
		first := m.childCalls == 1
		m.mu.Unlock()
		if first {
			close(m.entered)
			select {
			case <-m.release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return &providers.LLMResponse{Content: m.answer}, nil
	}
	return &providers.LLMResponse{Content: "notice1979 noted"}, nil
}

func (m *notice1979Model) GetDefaultModel() string { return "notice-1979-test" }

func (m *notice1979Model) firstParentInput() (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.parentInputs) == 0 {
		return "", false
	}
	return m.parentInputs[0], true
}

// notice1979Rig is a parent agent's chat and one isolated helper of it, held at
// its first model call with the agent loop running.
type notice1979Rig struct {
	al      *AgentLoop
	model   *notice1979Model
	agentID string
	parent  string
	child   gitdir1979Child
	copyDir string
	base    string // the commit the copy starts from
	result  string // text of the helper's own result
	release func() // lets the helper finish
}

// newNotice1979Rig delegates work/proj with isolation from the parent's chat.
// inProject adds commits to the project before the copy is made.
func newNotice1979Rig(t *testing.T, goal bool, inProject func(t *testing.T, proj string)) *notice1979Rig {
	t.Helper()
	model := &notice1979Model{answer: notice1979Answer, entered: make(chan struct{}), release: make(chan struct{})}
	var (
		al      *AgentLoop
		judge   *AgentInstance
		agentID string
		proj    string
	)
	if goal {
		model.answer = notice1979Claim
		al, judge = newGoalLoopTestLoop(t, model, nil)
		home := os.Getenv(config.EnvHome)
		agentID = "native-agent"
		iso1979WriteTeam(t, home, agentID)
		proj = filepath.Join(workspace.WorkspaceDir(home, "ws-1"), "work", "proj")
		al.SetSessionMessagingStores(session.NewMessageInboxStore(t.TempDir()), session.NewLifecycleStore(t.TempDir()))
	} else {
		_, wsDir := iso1979Home(t)
		proj = filepath.Join(wsDir, "work", "proj")
		al, _ = newSteerAL(t)
		agentID = testDefaultAgentID
		inst, ok := al.GetRegistry().GetAgent(agentID)
		if !ok {
			t.Fatal("setup: test agent is not registered")
		}
		inst.Provider = model
	}
	iso1979Repo(t, proj)
	if inProject != nil {
		inProject(t, proj)
	}
	r := &notice1979Rig{al: al, model: model, agentID: agentID, result: notice1979Answer,
		base: iso1979Git(t, proj, "rev-parse", "HEAD")}
	wireSteerCompletionDeps(t, al)
	pwWireRuntime(t, al)
	wake1979Run(t, al)
	r.parent = newTestSteeringSessionOwnedBy(t, al, "ws-1", agentID)

	var spec *steer.GoalSpec
	var goalRecord *session.LifecycleRecord
	if goal {
		r.result = "notice1979 the work is checked"
		judge.Provider = &fakeJudgeProvider{chatFn: func(int) (*providers.LLMResponse, error) {
			return &providers.LLMResponse{Content: metGoalVerdict947(t, goalRecord)}, nil
		}}
		spec = &steer.GoalSpec{
			Criteria: []steer.Criterion{{Text: "the work is complete"}},
			DoD:      []steer.Criterion{{Text: "the evidence is sufficient"}},
		}
	}
	model.mu.Lock()
	model.parent = r.parent
	model.mu.Unlock()
	r.child = wake1979Launch(t, al, r.parent, agentID, notice1979Task, &steer.IsolationRequest{Repo: "work/proj"}, spec)
	model.mu.Lock()
	model.child = r.child.id
	model.mu.Unlock()
	r.release = sync.OnceFunc(func() { close(model.release) })
	// Registered after the loop's cleanup, so the held call is let go first.
	t.Cleanup(r.release)
	refusal1979Dispatch(t, r.child)
	wake1979Await(t, model.entered, "the helper's first model call")
	rec := wake1979Record(t, al, r.child.id)
	if rec.Isolation == nil || !rec.Isolation.Bound() || rec.Isolation.BaseCommit != r.base {
		t.Fatalf("setup: the helper has no copy at %s: %+v", r.base, rec.Isolation)
	}
	r.copyDir = rec.Isolation.Path
	goalRecord = rec // the Judge reads it after the release below
	return r
}

// notice1979Progress saves a progress report of the helper's current round in
// the parent's inbox, as the helper's own report would be.
func notice1979Progress(t *testing.T, r *notice1979Rig, id, text string) {
	t.Helper()
	generation := r.child.generation
	var message generated.SessionMessage
	if err := message.FromSessionMessageProgress(generated.SessionMessageProgress{
		MessageId: id, SessionId: r.child.id, ParentSessionId: &r.parent, CreatedAt: time.Now().UTC(), Depth: 1,
		Direction: "child_to_parent", Generation: &generation, Kind: "progress", Text: text,
		SenderIdentity: r.agentID, UntrustedOrigin: true,
	}); err != nil {
		t.Fatalf("setup: progress report %s: %v", id, err)
	}
	if _, err := r.al.GetMessageInboxStore().Append(r.parent, message); err != nil {
		t.Fatalf("setup: save progress report %s: %v", id, err)
	}
}

// notice1979ParentInput waits for the parent agent's next model call.
func notice1979ParentInput(t *testing.T, r *notice1979Rig) string {
	t.Helper()
	var input string
	if !w1hWaitFor(t, wake1979Wait, "the parent agent's next model call", func() bool {
		var ok bool
		input, ok = r.model.firstParentInput()
		return ok
	}) {
		t.Fatalf("setup: the parent agent got no model call within %s", wake1979Wait)
	}
	return input
}

// notice1979Text is the round's isolation notice as saved for the parent.
func notice1979Text(t *testing.T, al *AgentLoop, parent string, child gitdir1979Child) string {
	t.Helper()
	id := isolationNoticeID(child.id, child.generation)
	for _, message := range parentInbox1979(t, al, parent, child.id) {
		if messageIDOf(message) != id {
			continue
		}
		v, err := message.AsSessionMessageError()
		if err != nil || v.Text == "" {
			t.Fatalf("setup: the isolation notice %s has no text: %v", id, err)
		}
		return v.Text
	}
	t.Fatalf("setup: no isolation notice %s in the parent's inbox", id)
	return ""
}

// notice1979Carriers returns the ids of the parent's saved messages from the
// helper that carry text anywhere in them.
func notice1979Carriers(t *testing.T, al *AgentLoop, parent string, child gitdir1979Child, text string) []string {
	t.Helper()
	var carries func(v any) bool
	carries = func(v any) bool {
		switch value := v.(type) {
		case string:
			return strings.Contains(value, text)
		case []any:
			for _, item := range value {
				if carries(item) {
					return true
				}
			}
		case map[string]any:
			for _, item := range value {
				if carries(item) {
					return true
				}
			}
		}
		return false
	}
	var ids []string
	for _, message := range parentInbox1979(t, al, parent, child.id) {
		raw, err := message.MarshalJSON()
		if err != nil {
			t.Fatalf("read a saved message: %v", err)
		}
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatalf("read a saved message: %v", err)
		}
		if carries(decoded) {
			ids = append(ids, messageIDOf(message))
		}
	}
	return ids
}

// notice1979PersonLines are the helper lines about childID in the parent's chat.
func notice1979PersonLines(t *testing.T, al *AgentLoop, parent, childID string) []session.TranscriptEntry {
	t.Helper()
	var lines []session.TranscriptEntry
	for _, e := range pwHelperEventRows(t, al, parent, "") {
		if e.HelperEvent != nil && e.HelperEvent.HelperSessionId == childID {
			lines = append(lines, e)
		}
	}
	return lines
}

func notice1979Describe(lines []session.TranscriptEntry) string {
	var b strings.Builder
	for _, e := range lines {
		kind := generated.HelperEventKind("")
		if e.HelperEvent != nil {
			kind = e.HelperEvent.Kind
		}
		fmt.Fprintf(&b, "\n  [%s] %s: %q", kind, e.ID, e.Content)
	}
	if b.Len() == 0 {
		return " no helper line"
	}
	return b.String()
}

// notice1979GoalEnded reports whether the parent's chat records a goal outcome.
// A helper with a goal ends with that record instead of a hand-back line.
func notice1979GoalEnded(t *testing.T, al *AgentLoop, parent string) bool {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(parent)
	if err != nil {
		t.Fatalf("read the parent's chat: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.ID, "goal-outcome-"+parent+"-") {
			return true
		}
	}
	return false
}

// notice1979CheckLines checks the person's chat: exactly one "finished" line
// whose text is the notice alone when the copy stays, no line about the copy
// when it was removed.
func notice1979CheckLines(t *testing.T, al *AgentLoop, parent, childID, notice string, stays bool, when string) {
	t.Helper()
	ended := func() bool {
		return len(notice1979PersonLines(t, al, parent, childID)) > 0 || notice1979GoalEnded(t, al, parent)
	}
	w1hWaitFor(t, 10*time.Second, "the helper's ending in the chat", func() bool {
		if !stays {
			return ended()
		}
		for _, e := range notice1979PersonLines(t, al, parent, childID) {
			if e.Content == notice {
				return true
			}
		}
		return false
	})
	time.Sleep(wake1979Quiet)
	lines := notice1979PersonLines(t, al, parent, childID)
	var exact, about []session.TranscriptEntry
	for _, e := range lines {
		if e.Content == notice {
			exact = append(exact, e)
		}
		if strings.Contains(e.Content, "isolated copy") || strings.Contains(e.Content, notice) {
			about = append(about, e)
		}
	}
	if !stays {
		if !ended() {
			t.Fatalf("instrument (%s): the chat records no ending of the helper, so a missing copy line proves nothing", when)
		}
		if len(about) != 0 {
			t.Errorf("%s: the copy was removed, yet the person's chat has a line about it:%s", when, notice1979Describe(about))
		}
		return
	}
	if len(exact) != 1 {
		t.Errorf("%s: the person's chat has %d lines whose text is the notice, want 1\n notice: %q\n lines:%s",
			when, len(exact), notice, notice1979Describe(lines))
		return
	}
	if ev := exact[0].HelperEvent; ev.Kind != generated.HelperEventKindFinished || ev.Text != notice {
		t.Errorf("%s: the notice line is %+v, want kind %q with the notice alone", when, ev, generated.HelperEventKindFinished)
	}
	for _, e := range about {
		if e.ID != exact[0].ID {
			t.Errorf("%s: a second line talks about the copy:%s", when, notice1979Describe([]session.TranscriptEntry{e}))
		}
	}
}

// notice1979Stuck makes the copy unchanged but not removable: an ignored folder
// whose content cannot be deleted.
func notice1979Stuck(t *testing.T, r *notice1979Rig) {
	t.Helper()
	stuck := filepath.Join(r.copyDir, "stuck-notice1979")
	if err := os.Mkdir(stuck, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stuck, "inside.txt"), []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(stuck, 0o755) })
	if err := os.WriteFile(filepath.Join(stuck, "probe.txt"), nil, 0o644); err == nil {
		t.Fatal("instrument: the locked folder still takes new files")
	}
}

func TestNoticeReach1979_ParentInputAndPersonLine(t *testing.T) {
	commit := func(t *testing.T, r *notice1979Rig) { efCommitInCopy(t, r.copyDir) }
	kept := func(t *testing.T, r *notice1979Rig, notice string) {
		want := " finished in its own copy of work/proj. Its changes are kept, not merged: folder " + r.copyDir +
			", branch worktree-" + r.child.id + " in work/proj, based on work/proj at commit " + r.base +
			". Your own uncommitted edits in work/proj were not part of the copy. " +
			"Please merge the branch in the project; don't run git in the helper's folder."
		if !strings.HasSuffix(notice, want) {
			t.Errorf("notice = %q, want the kept notice ending %q", notice, want)
		}
	}
	removed := func(t *testing.T, r *notice1979Rig, notice string) {
		if want := " left work/proj unchanged, so its isolated copy was removed."; !strings.HasSuffix(notice, want) {
			t.Errorf("notice = %q, want the removed notice ending %q", notice, want)
		}
	}
	ignored := func(t *testing.T, proj string) { iso1979Commit(t, proj, ".gitignore", "stuck-notice1979/\n") }
	// The sentence follows what happened to the folder: the spec names one for a
	// removal that failed partway and another for one that removed nothing.
	stuck := func(t *testing.T, r *notice1979Rig, notice string) {
		if _, err := os.Lstat(filepath.Join(r.copyDir, ".gitignore")); errors.Is(err, os.ErrNotExist) {
			want := "Its isolated copy was only partly removed (the folder " + r.copyDir + "). Nothing else was deleted."
			if notice != want {
				t.Errorf("notice = %q, want %q", notice, want)
			}
			return
		}
		if !strings.HasPrefix(notice, "Its isolated copy was not removed (") ||
			!strings.HasSuffix(notice, "). It stays at folder "+r.copyDir+".") {
			t.Errorf("notice = %q, want the not-removed notice for %s", notice, r.copyDir)
		}
	}
	failedHandOver := func(t *testing.T, r *notice1979Rig, notice string) {
		if !strings.Contains(notice, " finished in its own copy of work/proj, but its branch could not be carried into work/proj (") ||
			!strings.HasSuffix(notice, "). The copy stays at folder "+r.copyDir+". Nothing was merged.") {
			t.Errorf("notice = %q, want the failed hand-over notice for %s", notice, r.copyDir)
		}
	}
	for _, tc := range []struct {
		name    string
		goal    bool
		project func(t *testing.T, proj string)
		work    func(t *testing.T, r *notice1979Rig)
		want    func(t *testing.T, r *notice1979Rig, notice string)
		stays   bool
		// Extra reports of 8 KiB each, past the input's 32 KiB for reports;
		// the inbox takes at most ten messages a minute from one helper.
		large int
	}{
		{name: "kept_changes", work: commit, want: kept, stays: true},
		{name: "kept_changes_reports_at_the_size_limit", work: commit, want: kept, stays: true, large: 5},
		{name: "kept_unchanged_copy_cannot_be_removed", project: ignored, work: notice1979Stuck, want: stuck, stays: true},
		{name: "kept_hand_over_failed", work: func(t *testing.T, r *notice1979Rig) {
			efCommitInCopy(t, r.copyDir)
			efWrapGit(t, "index-pack", "fail")
		}, want: failedHandOver, stays: true},
		{name: "removed_unchanged", want: removed},
		{name: "goal_kept_changes", goal: true, work: commit, want: kept, stays: true},
		{name: "goal_removed_unchanged", goal: true, want: removed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newNotice1979Rig(t, tc.goal, tc.project)
			if tc.work != nil {
				tc.work(t, r)
			}
			notice1979Progress(t, r, "notice1979-report", notice1979Report)
			for i := range tc.large {
				notice1979Progress(t, r, fmt.Sprintf("notice1979-large-%02d", i), strings.Repeat("r", 8192))
			}
			r.release()
			input := notice1979ParentInput(t, r)
			if !strings.Contains(input, r.result) {
				t.Fatalf("setup: the parent's next input does not carry the helper's result: %q", input)
			}
			reports := "Stored reports from helper " + r.child.id
			if !strings.Contains(input, reports) {
				t.Fatalf("setup: the parent's next input has no stored reports: %q", input)
			}
			if tc.large > 0 && !strings.Contains(input, "More stored reports are available through delegate inbox") {
				t.Fatal("instrument: the large reports did not reach the size limit")
			}
			notice := notice1979Text(t, r.al, r.parent, r.child)
			tc.want(t, r, notice)
			if _, err := os.Lstat(r.copyDir); (err == nil) != tc.stays {
				t.Fatalf("setup: copy folder present = %v (%v), want %v", err == nil, err, tc.stays)
			}

			// The parent agent.
			switch n := strings.Count(input, notice); {
			case n != 1:
				t.Errorf("the parent's next input carries the notice %d times, want 1\n notice: %q\n input: %.600q",
					n, notice, input)
			case strings.Index(input, notice) > strings.Index(input, reports):
				t.Errorf("the notice comes after the stored reports in the parent's next input")
			}
			if ids := notice1979Carriers(t, r.al, r.parent, r.child, notice); len(ids) != 1 {
				t.Errorf("the notice is saved for the parent in %d messages %v, want only its own", len(ids), ids)
			}

			// The person.
			notice1979CheckLines(t, r.al, r.parent, r.child.id, notice, tc.stays, "after the hand-back")
		})
	}
}

// The line belongs to the round: a second round of the same helper adds its own
// and does not reuse or replace the first.
func TestNoticeReach1979_EachRoundHasItsLine(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	efCommitInCopy(t, r.copyDir)
	r.finish(t)
	child := gitdir1979Child{al: f.al, parentID: f.steerer, id: r.childID, generation: r.record(t).Generation}
	first := notice1979Text(t, f.al, f.steerer, child)
	if res := fe1979Tool(t, r, fe1979Args(t, r, "resume")); res.IsError {
		t.Fatalf("setup: resume the helper: %s", res.ForLLM)
	}
	fe1979NextRound(t, r, child.generation)
	child.generation = r.record(t).Generation
	if !w1hWaitFor(t, 20*time.Second, "the second round's notice", func() bool {
		for _, m := range parentInbox1979(t, f.al, f.steerer, child.id) {
			if messageIDOf(m) == isolationNoticeID(child.id, child.generation) {
				return true
			}
		}
		return false
	}) {
		t.Fatalf("setup: the second round (%d) sent no notice", child.generation)
	}
	second := notice1979Text(t, f.al, f.steerer, child)
	perRound := func() []session.TranscriptEntry {
		var lines []session.TranscriptEntry
		for _, e := range notice1979PersonLines(t, f.al, f.steerer, child.id) {
			if e.Content == first || e.Content == second {
				lines = append(lines, e)
			}
		}
		return lines
	}
	w1hWaitFor(t, 10*time.Second, "a line for each round", func() bool { return len(perRound()) >= 2 })
	time.Sleep(wake1979Quiet)
	if lines := perRound(); len(lines) != 2 || lines[0].ID == lines[1].ID {
		t.Errorf("after two rounds the person's chat has %d notice lines, want one per round\n notices: %q | %q\n lines:%s",
			len(lines), first, second, notice1979Describe(notice1979PersonLines(t, f.al, f.steerer, child.id)))
	}
}

// notice1979Appends sees every message saved into a steering inbox.
type notice1979Appends struct {
	mu   sync.Mutex
	seen map[string]int
	on   func(owner, id string)
}

// watchNotice1979Appends installs the watcher. Call it before the rig starts
// anything that delivers, so the hook is never replaced while in use.
func watchNotice1979Appends(t *testing.T) *notice1979Appends {
	t.Helper()
	wake1979Hooks(t)
	w := &notice1979Appends{seen: map[string]int{}}
	steerUpwardAfterInboxAppendTestHook = func(owner, id string) error {
		w.mu.Lock()
		w.seen[owner+" "+id]++
		on := w.on
		w.mu.Unlock()
		if on != nil {
			on(owner, id)
		}
		return nil
	}
	return w
}

func (w *notice1979Appends) then(on func(owner, id string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.on = on
}

func (w *notice1979Appends) count(owner, id string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.seen[owner+" "+id]
}

func TestNoticeReach1979_RefusedPersonLineIsLogged(t *testing.T) {
	appends := watchNotice1979Appends(t)
	r := newNotice1979Rig(t, false, nil)
	efCommitInCopy(t, r.copyDir)
	log := plainReason1979Log(t)
	dir := filepath.Join(r.al.GetSessionStore().BaseDir(), r.parent)
	chat := filepath.Join(dir, "transcript.jsonl")
	if _, err := os.Stat(chat); err != nil {
		t.Fatalf("setup: the parent's chat file: %v", err)
	}
	restore := sync.OnceFunc(func() {
		_ = os.Chmod(dir, 0o700)
		_ = os.Chmod(chat, 0o600)
	})
	t.Cleanup(restore)
	if err := os.Chmod(chat, 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	if f, err := os.OpenFile(chat, os.O_WRONLY|os.O_APPEND, 0); err == nil {
		_ = f.Close()
		t.Fatal("instrument: the parent's chat file still takes writes")
	}
	// The chat stays closed while the copy is settled and the notice goes out,
	// and opens again once the hand-back is saved for the parent.
	final := fmt.Sprintf("%s:%d:final", r.child.id, r.child.generation)
	appends.then(func(owner, id string) {
		if owner == r.parent && id == final {
			restore()
		}
	})
	r.release()
	if input := notice1979ParentInput(t, r); !strings.Contains(input, r.result) {
		t.Errorf("the hand-back did not arrive: %q", input)
	}
	if !w1hWaitFor(t, 10*time.Second, "the refused line in the log", func() bool {
		for _, line := range strings.Split(log(), "\n") {
			if strings.Contains(line, r.child.id) && strings.Contains(line, "permission denied") {
				return true
			}
		}
		return false
	}) {
		t.Errorf("no log line reports the line that could not be saved for helper %s; the person's chat:%s\nlog:\n%s",
			r.child.id, notice1979Describe(notice1979PersonLines(t, r.al, r.parent, r.child.id)), log())
	}
}

// notice1979Restart starts a second gateway on the same home and runs its boot
// recovery, collecting what it tells the operator.
func notice1979Restart(t *testing.T, home string, operator func(string)) *AgentLoop {
	t.Helper()
	restart := rerRestartLoop(t, home)
	epochs := session.NewBootEpochStore(filepath.Join(home, "boot_epoch"))
	if _, err := epochs.Mint(); err != nil {
		t.Fatalf("restart: boot epoch: %v", err)
	}
	restart.SetBootEpochStore(epochs)
	recovery := &SteerBootRecovery{
		Lifecycle: restart.GetSessionLifecycleStore(), Sessions: restart.GetSessionStore(),
		Inbox: restart.GetMessageInboxStore(), BootEpoch: epochs,
		Classifier: NewSteerRecordClassifier(restart.GetSessionLifecycleStore(), restart.GetSessionStore()),
		Deliverer:  restart.getUpwardDeliverer(), OperatorNotice: operator,
	}
	done := make(chan error, 1)
	go func() { done <- recovery.Run(context.Background()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("restart: boot recovery: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("restart: boot recovery did not return within 30 s")
	}
	return restart
}

// notice1979Saved returns the input saved for outcome in sessionID's chat and
// how many records carry it.
func notice1979Saved(t *testing.T, al *AgentLoop, sessionID, outcome string) (string, int) {
	t.Helper()
	entries, err := al.GetSessionStore().ReadTranscript(sessionID)
	if err != nil {
		t.Fatalf("read the chat of %s: %v", sessionID, err)
	}
	var body string
	var n int
	for _, e := range entries {
		if e.ID == "saved-input-"+outcome {
			body, n = e.Content, n+1
		}
	}
	return body, n
}

func TestNoticeReach1979_DeliveredAgainAfterRestart(t *testing.T) {
	appends := watchNotice1979Appends(t)
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	efCommitInCopy(t, r.copyDir)
	r.finish(t)
	child := gitdir1979Child{al: f.al, parentID: f.steerer, id: r.childID, generation: r.record(t).Generation}
	final := fmt.Sprintf("%s:%d:final", child.id, child.generation)
	var before string
	if !w1hWaitFor(t, 20*time.Second, "the saved input of the hand-back", func() bool {
		var n int
		before, n = notice1979Saved(t, f.al, f.steerer, final)
		return n > 0
	}) {
		t.Fatal("setup: no input was saved for the hand-back")
	}
	notice := notice1979Text(t, f.al, f.steerer, child)
	notice1979CheckLines(t, f.al, f.steerer, child.id, notice, true, "before the restart")

	first := appends.count(f.steerer, final)
	if first == 0 {
		t.Fatal("instrument: the first delivery of the hand-back was not seen")
	}
	var mu sync.Mutex
	var told []string
	restart := notice1979Restart(t, f.home, func(message string) {
		mu.Lock()
		defer mu.Unlock()
		told = append(told, message)
	})
	if !w1hWaitFor(t, 10*time.Second, "the hand-back delivered again", func() bool {
		return appends.count(f.steerer, final) > first
	}) {
		mu.Lock()
		defer mu.Unlock()
		t.Fatalf("instrument: the restart did not deliver the hand-back again (operator: %q)", told)
	}
	notice1979CheckLines(t, restart, f.steerer, child.id, notice, true, "after the restart")
	after, n := notice1979Saved(t, restart, f.steerer, final)
	if n != 1 || after != before {
		t.Errorf("saved input after the restart: %d records, text changed = %v\n before: %q\n after: %q",
			n, after != before, before, after)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, message := range told {
		if strings.Contains(message, final) {
			t.Errorf("the restart reports a problem with the hand-back: %s", message)
		}
	}
}

// notice1979ServeTwoReads answers two reads of the file at path, each through
// its own named pipe (the second one waits at second): the first with content,
// the second with an entry the store refuses. The real file, waiting at kept,
// is put back before the second answer is written.
func notice1979ServeTwoReads(path, second, kept string, content []byte) error {
	answer := func(next string, data []byte) error {
		w, err := os.OpenFile(path, os.O_WRONLY, 0) // returns once a reader has opened it
		if err != nil {
			return err
		}
		err = os.Rename(next, path)
		if err == nil {
			_, err = w.Write(data)
		}
		return errors.Join(err, w.Close())
	}
	if err := answer(second, content); err != nil {
		return err
	}
	return answer(kept, []byte("{}\n"))
}

// Spec docs/internal/specs/delegation-isolated-workspace-spec.md, "Parent
// isolation notice and restart delivery" (issue #1979): "If the notice cannot
// be read when the parent's input is built, building the input fails with that
// error, and the error is logged. The parent is not woken without the notice.
// The notice stays saved and without a receipt; a restart delivers it, and the
// parent can read it in its inbox before then."
//
// Building the input reads the parent's saved messages twice: the stored
// reports first, then the notice. Named pipes stand in for the file so that
// only the second read fails: the first gets the real content, the second an
// entry without a sequence number, which the store refuses.
func TestNoticeReach1979_UnreadableNoticeStopsTheWake(t *testing.T) {
	r := newNotice1979Rig(t, false, nil)
	// The helper is held at its first model call: nothing else reads the file.
	notice1979Progress(t, r, r.child.id+"-report", notice1979Report)
	rec := wake1979Record(t, r.al, r.child.id)
	deliverer, ok := r.al.getUpwardDeliverer().(*SteerUpwardDeliverer)
	if !ok {
		t.Fatalf("setup: the upward deliverer is %T", r.al.getUpwardDeliverer())
	}
	message, err := isolationNoticeMessage(rec, "notice1979 the copy stays")
	if err != nil {
		t.Fatalf("setup: notice: %v", err)
	}
	if _, err = deliverer.Deliver(context.Background(), steer.UpwardEvent{
		ChildSessionID: rec.SessionID, Generation: rec.Generation, Outcome: steer.OutcomeLifecycleNotice,
		Message: message, SuppressWake: true,
	}); err != nil {
		t.Fatalf("setup: save the notice: %v", err)
	}
	inbox := r.al.GetMessageInboxStore()
	final := fmt.Sprintf("%s:%d:final", r.child.id, r.child.generation)
	var handback generated.SessionMessage
	if err = handback.FromSessionMessageHandback(generated.SessionMessageHandback{
		MessageId: final, SessionId: r.child.id, CreatedAt: time.Now().UTC(), Depth: 1,
		SenderIdentity: r.agentID, Mode: generated.SessionMessageHandbackModeFinal,
		ResultSoFar: notice1979Answer, Artifacts: []string{}, OpenQuestions: []string{},
	}); err != nil {
		t.Fatalf("setup: hand-back: %v", err)
	}
	appended, err := inbox.Append(r.parent, handback)
	if err != nil {
		t.Fatalf("setup: save the hand-back: %v", err)
	}

	files, err := filepath.Glob(filepath.Join(r.al.GetConfig().Agents.Defaults.Home, "session_messages", "*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatalf("setup: the parent's saved messages: %v (%v)", files, err)
	}
	path, second, kept := files[0], files[0]+".second", files[0]+".kept"
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("setup: read %s: %v", path, err)
	}
	if err = os.Rename(path, kept); err != nil {
		t.Fatalf("setup: set the file aside: %v", err)
	}
	// Runs before the held helper is let go, so no later write meets a pipe.
	t.Cleanup(func() {
		if restoreErr := os.Rename(kept, path); restoreErr != nil && !errors.Is(restoreErr, os.ErrNotExist) {
			t.Errorf("put the parent's saved messages back: %v", restoreErr)
		}
	})
	for _, pipe := range []string{path, second} {
		if err = syscall.Mkfifo(pipe, 0o600); err != nil {
			t.Fatalf("setup: named pipe %s: %v", pipe, err)
		}
	}
	served := make(chan error, 1)
	go func() { served <- notice1979ServeTwoReads(path, second, kept, content) }()

	_, built := deliverer.wakeOwnerOrStore(context.Background(), r.al, r.al.GetSessionLifecycleStore(), r.parent, rec,
		steer.UpwardEvent{ChildSessionID: r.child.id, Outcome: steer.OutcomeFinalAnswer, Message: handback},
		handback, appended)

	select {
	case err = <-served:
		if err != nil {
			t.Fatalf("setup: the named pipes: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("setup: the parent's saved messages were not read twice (building returned %v)", built)
	}

	if !errors.Is(built, session.ErrInboxUnsequencedEntry) {
		t.Errorf("building the parent's input returned %v, want the error of the notice read", built)
	}
	if body, n := notice1979Saved(t, r.al, r.parent, final); n != 0 {
		t.Errorf("the parent's input was built without the notice (%d saved):\n%s", n, body)
	}
	unread, _, _, err := inbox.Drain(r.parent, r.child.id, "", session.DefaultInboxUnackedMax)
	if err != nil {
		t.Fatalf("read the parent's inbox: %v", err)
	}
	id := isolationNoticeID(r.child.id, r.child.generation)
	var held int
	for _, m := range unread {
		if messageIDOf(m) == id {
			held++
		}
	}
	if held != 1 {
		t.Errorf("unread notices in the parent's inbox = %d, want 1", held)
	}
	receipts, err := (&SteerBootRecovery{Sessions: r.al.GetSessionStore()}).consumedIDs(r.parent)
	if err != nil {
		t.Fatalf("read the parent's receipts: %v", err)
	}
	if receipts[id] {
		t.Errorf("the notice has a receipt, so no restart would deliver it")
	}
}

// The working-directory block of a helper's own system prompt (#1979; spec
// delegation-isolated-workspace-spec.md FR-010: an isolated helper's file tools
// and shell work in its copy, and a helper of it without isolation inherits the
// copy). The block names the folder the helper's tools work in:
//
//   - its own copy, or the copy it inherits: the copy's path, and not the
//     workspace's shared directory;
//   - no copy: the shared directory, in the same words as for any agent.

const (
	workdir1979Header = "## Working Directory (exception to the Environment section above)"
	workdir1979Intro  = "You work in your own copy of a project. Your file tools (read_file, " +
		"write_file, edit_file, list_directory, bash, etc.) work in this copy, not in the " +
		"workspace's shared directory:"
	workdir1979Outro = "Use RELATIVE paths for file operations. Do not report the shared " +
		"directory or agents/" + testDefaultAgentID + "/ as the place of your files."
)

// workdir1979Model keeps the system prompt of each session's first model call
// and holds that call until released, so a helper and its copy stay in place.
type workdir1979Model struct {
	mu      sync.Mutex
	prompts map[string]string
	entered map[string]chan struct{}
	release chan struct{}
}

// channel is closed at the first model call of session id. Callers hold mu.
func (m *workdir1979Model) channel(id string) chan struct{} {
	ch, ok := m.entered[id]
	if !ok {
		ch = make(chan struct{})
		m.entered[id] = ch
	}
	return ch
}

func (m *workdir1979Model) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	id := tools.ToolTranscriptSessionID(ctx)
	var prompt strings.Builder
	for _, msg := range msgs {
		if msg.Role == "system" {
			prompt.WriteString(msg.Content + "\n")
		}
	}
	m.mu.Lock()
	_, again := m.prompts[id]
	if !again {
		m.prompts[id] = prompt.String()
		close(m.channel(id))
	}
	m.mu.Unlock()
	if !again && id != "" {
		select {
		case <-m.release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return &providers.LLMResponse{Content: "workdir1979 done"}, nil
}

func (m *workdir1979Model) GetDefaultModel() string { return "workdir-1979-test" }

func (m *workdir1979Model) firstCall(id string) <-chan struct{} {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.channel(id)
}

func (m *workdir1979Model) prompt(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.prompts[id]
}

// workdir1979Rig is a person's chat in a workspace with a project at work/proj.
type workdir1979Rig struct {
	al     *AgentLoop
	model  *workdir1979Model
	parent string
	shared string // the workspace's shared directory
}

func newWorkdir1979Rig(t *testing.T) *workdir1979Rig {
	t.Helper()
	_, wsDir := iso1979Home(t)
	iso1979Repo(t, filepath.Join(wsDir, "work", "proj"))
	al, _ := newSteerAL(t)
	model := &workdir1979Model{
		prompts: map[string]string{},
		entered: map[string]chan struct{}{},
		release: make(chan struct{}),
	}
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: test agent is not registered")
	}
	inst.Provider = model
	wireSteerCompletionDeps(t, al)
	pwWireRuntime(t, al)
	wake1979Run(t, al)
	// Registered after the loop's cleanup, so held calls are let go first.
	t.Cleanup(sync.OnceFunc(func() { close(model.release) }))
	return &workdir1979Rig{al: al, model: model, shared: filepath.Join(wsDir, "work"),
		parent: newTestSteeringSessionOwnedBy(t, al, "ws-1", testDefaultAgentID)}
}

// block launches a helper of parent, waits for its first model call and returns
// the working-directory block of the system prompt that call carried.
func (r *workdir1979Rig) block(t *testing.T, parent, task string, iso *steer.IsolationRequest) (gitdir1979Child, string) {
	t.Helper()
	child := wake1979Launch(t, r.al, parent, testDefaultAgentID, task, iso, nil)
	refusal1979Dispatch(t, child)
	wake1979Await(t, r.model.firstCall(child.id), "the first model call of "+task)
	prompt := r.model.prompt(child.id)
	// The whole heading: the workspace section only quotes its first words.
	if n := strings.Count(prompt, workdir1979Header); n != 1 {
		t.Fatalf("%s: %d working-directory blocks in the system prompt, want 1:\n%s", task, n, prompt)
	}
	// The block ends at the next section or the next part of the system prompt.
	block := prompt[strings.Index(prompt, workdir1979Header):]
	for _, next := range []string{"\n## ", "\n\n---\n\n"} {
		if end := strings.Index(block, next); end >= 0 {
			block = block[:end]
		}
	}
	return child, strings.TrimRight(block, "\n")
}

// copyOf is the path of the copy of helper id.
func (r *workdir1979Rig) copyOf(t *testing.T, id string) string {
	t.Helper()
	rec := wake1979Record(t, r.al, id)
	if rec.Isolation == nil || !rec.Isolation.Bound() {
		t.Fatalf("setup: the helper has no copy: %+v", rec.Isolation)
	}
	return rec.Isolation.Path
}

// wantCopy checks that block is the one of a helper working in the copy at
// path. The words are compared, not the line breaks.
func (r *workdir1979Rig) wantCopy(t *testing.T, block, path string) {
	t.Helper()
	words := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	want := words(workdir1979Header + " " + workdir1979Intro + " " + path + " " + workdir1979Outro)
	if got := words(block); got != want {
		t.Errorf("working-directory block, as words:\n got %q\nwant %q", got, want)
	}
	if strings.Contains(block, r.shared) {
		t.Errorf("the block names the shared directory %s:\n%s", r.shared, block)
	}
}

func TestWorkingDirectory1979_HelperWithItsOwnCopyIsToldTheCopy(t *testing.T) {
	r := newWorkdir1979Rig(t)
	child, block := r.block(t, r.parent, "workdir1979 own copy", &steer.IsolationRequest{Repo: "work/proj"})
	r.wantCopy(t, block, r.copyOf(t, child.id))
}

func TestWorkingDirectory1979_HelperOfAHelperWithACopyIsToldThatCopy(t *testing.T) {
	r := newWorkdir1979Rig(t)
	owner, _ := r.block(t, r.parent, "workdir1979 copy owner", &steer.IsolationRequest{Repo: "work/proj"})
	inner, block := r.block(t, owner.id, "workdir1979 inheriting helper", nil)
	if rec := wake1979Record(t, r.al, inner.id); rec.Isolation != nil {
		t.Fatalf("setup: the inner helper has a copy of its own: %+v", rec.Isolation)
	}
	r.wantCopy(t, block, r.copyOf(t, owner.id))
}

func TestWorkingDirectory1979_HelperWithoutACopyIsToldTheSharedDirectory(t *testing.T) {
	r := newWorkdir1979Rig(t)
	_, block := r.block(t, r.parent, "workdir1979 no copy", nil)
	want := workdir1979Header + "\n" +
		"As a member of the Workspace \"ws-1\" (id: ws-1)'s shared team, your file tools " +
		"(read_file, write_file, edit_file, list_directory, bash, etc.) are RE-ROOTED to " +
		"this workspace's SHARED directory instead of your usual private one:\n\n" +
		r.shared + "\n\n" +
		"Use RELATIVE paths for file operations (e.g. \"report.html\") — the tools are " +
		"already rooted here. Do not construct or report an absolute path under agents/" +
		testDefaultAgentID + "/; that is not where your files are for this session."
	if block != want {
		t.Errorf("working-directory block = %q\nwant %q", block, want)
	}
}

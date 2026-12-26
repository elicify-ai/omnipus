// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 spec row 7 (external_isolation_lock): an isolated third-party helper
// gets its copy as the program's working folder, the per-path run lock keys
// on the copy so isolated siblings of one repository run in parallel, and
// runs without isolation still queue per shared folder.
//
// Oracles (spec "delegation-isolated-workspace-spec.md"):
//   - FR-017, FR-033; execution matrix (API and Data) rows for the
//     third-party program column; SC-002.
//   - Scenario "Third-party helper starts in the copy (Claude Code, Codex,
//     OpenCode)": the copy exists before the program starts and the
//     program's working folder is the copy, for the three programs alike.
//   - Scenario "Two isolated helpers on one repository run in parallel":
//     two distinct copies, both running instead of queueing on a folder.
//   - FR-003 (unchanged default): the per-path run lock still serialises
//     same-folder program runs when no isolation applies.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// extLockWSID is this file's own harness workspace. The delegation edges and
// the workspace record are written by the same helpers the dispatch fixtures
// use, with this file's membership list overwritten on top (core_team below).
const extLockWSID = "01JXEXTLOCKWS0000000000001"

// extLockAgentIDs are the three third-party targets, one per program.
var extLockAgentIDs = []string{"extlock-worker-claude", "extlock-worker-codex", "extlock-worker-opencode"}

func extLockCLIOf(agentID string) string {
	cli := strings.TrimPrefix(agentID, "extlock-worker-")
	if cli == "claude" {
		return "claude-code"
	}
	return cli
}

// --- file-local git helpers (unique names for this file's fixtures) ---------

func extLockGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// --- blocking driver fake recording RunOptions -------------------------------

// extLockDriver is a runner.ExternalAgentRunner double: it records every
// RunOptions it receives (the program's working folder is opts.WorkDir),
// reports whether its working folder already existed when the program
// started, and blocks inside Run until the test releases it or the run's
// context is cancelled — so a test can hold the per-path run lock for as
// long as it needs.
type extLockDriver struct {
	mu      sync.Mutex
	cli     string
	opts    []runner.RunOptions
	started bool
	dirSeen bool
	release chan struct{}
	once    sync.Once
}

func newExtLockDriver(cli string) *extLockDriver {
	return &extLockDriver{cli: cli, release: make(chan struct{})}
}

func (d *extLockDriver) Run(ctx context.Context, opts runner.RunOptions) (<-chan runner.RunEvent, error) {
	d.mu.Lock()
	d.opts = append(d.opts, opts)
	d.started = true
	if opts.WorkDir != "" {
		if _, err := os.Stat(opts.WorkDir); err == nil {
			d.dirSeen = true
		}
	}
	d.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-d.release:
	}
	ch := make(chan runner.RunEvent, 1)
	ch <- runner.RunEvent{Kind: runner.EventKindEnd}
	close(ch)
	return ch, nil
}

func (d *extLockDriver) finish() { d.once.Do(func() { close(d.release) }) }

// runCount reports how many times Run began (one per program start).
func (d *extLockDriver) runCount() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.opts)
}

// snapshot returns the first recorded RunOptions, whether Run began, and
// whether the working folder existed at that moment.
func (d *extLockDriver) snapshot() (runner.RunOptions, bool, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var opts runner.RunOptions
	if len(d.opts) > 0 {
		opts = d.opts[0]
	}
	return opts, d.started, d.dirSeen
}

// optsAt returns the i-th recorded RunOptions (0-based) and whether it exists.
func (d *extLockDriver) optsAt(i int) (runner.RunOptions, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if i < 0 || i >= len(d.opts) {
		return runner.RunOptions{}, false
	}
	return d.opts[i], true
}

func (d *extLockDriver) Resume(context.Context, string, ...string) (<-chan runner.RunEvent, error) {
	return nil, errors.New("extLockDriver: Resume not expected in this fixture")
}

func (d *extLockDriver) Decide(runner.PermissionDecision) {}
func (d *extLockDriver) Cancel()                          {}
func (d *extLockDriver) Input(string) error               { return nil }
func (d *extLockDriver) Test(context.Context) runner.ConnectionTestResult {
	return runner.ConnectionTestResult{OK: true}
}

var _ runner.ExternalAgentRunner = (*extLockDriver)(nil)

// extLockDriverFactory hands out one blocking driver per CLI.
type extLockDriverFactory struct {
	mu    sync.Mutex
	byCLI map[string]*extLockDriver
}

func newExtLockDriverFactory() *extLockDriverFactory {
	return &extLockDriverFactory{byCLI: map[string]*extLockDriver{}}
}

func (f *extLockDriverFactory) forCLI(cli string) *extLockDriver {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.byCLI[cli]
	if !ok {
		d = newExtLockDriver(cli)
		f.byCLI[cli] = d
	}
	return d
}

func (f *extLockDriverFactory) install(t *testing.T) {
	t.Helper()
	prev := newExternalDriver
	newExternalDriver = func(cli string, _ runner.ConsentHandler) (runner.ExternalAgentRunner, error) {
		return f.forCLI(cli), nil
	}
	t.Cleanup(func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, d := range f.byCLI {
			d.finish()
		}
		newExternalDriver = prev
	})
}

// --- fixture -----------------------------------------------------------------

type extLockFixture struct {
	al      *AgentLoop
	l       *SteerLauncher
	home    string
	wsDir   string
	work    string
	proj    string
	head    string
	steerer string
	drivers *extLockDriverFactory
	prov    *extLockProvider
}

// extLockProvider is a native provider stub; the third-party targets never
// call it, and the steering session's own bookkeeping runs no native turn.
type extLockProvider struct{}

func (p *extLockProvider) Chat(
	_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	return &providers.LLMResponse{Content: "extlock stub"}, nil
}

func (p *extLockProvider) GetDefaultModel() string { return "extlock-stub-model" }

func extLockWriteMembership(t *testing.T, home string, members ...string) {
	t.Helper()
	quoted := make([]string, 0, len(members))
	for _, m := range members {
		quoted = append(quoted, `"`+m+`"`)
	}
	body := `{"id":"` + extLockWSID + `","is_default":true,"core_team":[` + strings.Join(quoted, ",") + `]}`
	if err := os.WriteFile(filepath.Join(home, "workspaces", extLockWSID+".json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newExtLockFixture(t *testing.T) *extLockFixture {
	t.Helper()
	// Delegation edges for the launcher's graph gate, written the same way
	// the dispatch fixtures seed them; the membership list is this file's own
	// (the steerer and all three third-party targets are workspace members).
	edges := make([]graphEdge, 0, len(extLockAgentIDs)+1)
	edges = append(edges, edge(testDefaultAgentID, testDefaultAgentID, nil, nil))
	for _, id := range extLockAgentIDs {
		edges = append(edges, edge(testDefaultAgentID, id, nil, nil))
	}
	home := seedWorkspaceGraph(t, extLockWSID, true, edges)
	extLockWriteMembership(t, home, append([]string{testDefaultAgentID}, extLockAgentIDs...)...)

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              home,
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
		},
	}
	cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{ID: testDefaultAgentID, Home: home})
	for _, id := range extLockAgentIDs {
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{
			ID: id, Name: "External Worker " + id, Home: t.TempDir(),
			Subagents: &config.SubagentsConfig{
				Executor: &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: extLockCLIOf(id)},
			},
		})
	}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), &extLockProvider{})
	lifecycle := session.NewLifecycleStore(filepath.Join(home, "session_lifecycle"))
	inbox := session.NewMessageInboxStore(filepath.Join(home, "session_messages"))
	al.SetSessionMessagingStores(inbox, lifecycle)
	epochDir := filepath.Join(home, "boot_epoch")
	if err := os.MkdirAll(epochDir, 0o700); err != nil {
		t.Fatalf("create boot epoch dir: %v", err)
	}
	boot := session.NewBootEpochStore(epochDir)
	if _, err := boot.Mint(); err != nil {
		t.Fatalf("mint boot epoch: %v", err)
	}
	al.SetBootEpochStore(boot)
	t.Cleanup(func() { al.Close() })

	wsDir := workspace.WorkspaceDir(home, extLockWSID)
	work, err := workspace.EnsureWorkDir(home, extLockWSID)
	if err != nil {
		t.Fatalf("EnsureWorkDir: %v", err)
	}
	proj := filepath.Join(work, "proj")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	extLockGit(t, proj, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(proj, "readme.txt"), []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	extLockGit(t, proj, "add", "-A")
	extLockGit(t, proj, "commit", "-q", "-m", "readme")
	head := extLockGit(t, proj, "rev-parse", "HEAD")

	drivers := newExtLockDriverFactory()
	drivers.install(t)

	return &extLockFixture{
		al: al, l: NewSteerLauncher(al), home: home, wsDir: wsDir, work: work,
		proj: proj, head: head,
		steerer: newTestSteeringSessionOwnedBy(t, al, extLockWSID, testDefaultAgentID),
		drivers: drivers, prov: &extLockProvider{},
	}
}

func (f *extLockFixture) agentForCLI(cli string) string {
	for _, id := range extLockAgentIDs {
		if extLockCLIOf(id) == cli {
			return id
		}
	}
	return ""
}

func (f *extLockFixture) launch(t *testing.T, targetAgentID string, isolate bool) steer.LaunchResult {
	t.Helper()
	req := steer.LaunchRequest{
		SteeringSessionID: f.steerer,
		TargetAgentID:     targetAgentID,
		Task:              "work the delegated task",
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-extlock-" + targetAgentID},
	}
	if isolate {
		req.Isolation = &steer.IsolationRequest{Repo: "work/proj"}
	}
	res, err := f.l.Launch(context.Background(), req)
	if err != nil {
		t.Fatalf("Launch(-> %s): %v", targetAgentID, err)
	}
	return res
}

func (f *extLockFixture) dispatch(t *testing.T, id string, generation int) steer.DispatchResult {
	t.Helper()
	dr, err := f.l.Dispatch(context.Background(), id, generation)
	if err != nil {
		t.Fatalf("Dispatch(%s): %v", id, err)
	}
	return dr
}

func (f *extLockFixture) record(t *testing.T, id string) *session.LifecycleRecord {
	t.Helper()
	rec, err := f.al.GetSessionLifecycleStore().Load(id)
	if err != nil {
		t.Fatalf("Load(%s): %v", id, err)
	}
	return rec
}

func (f *extLockFixture) waitTurnCleared(t *testing.T, id string) {
	t.Helper()
	waitUntil(t, 15*time.Second, "the steered turn to be cleared from activeTurnStates", func() bool {
		_, active := f.al.activeTurnStates.Load(id)
		return !active
	})
}

// --- row 7, scenario "Third-party helper starts in the copy" -----------------

// TestExternalIsolationLock_ProgramWorkFolderIsTheCopy proves FR-017's work
// folder: for each of the three programs alike, the copy exists before the
// program starts and the program's working folder is the bound copy.
func TestExternalIsolationLock_ProgramWorkFolderIsTheCopy(t *testing.T) {
	for _, cli := range []string{"claude-code", "codex", "opencode"} {
		t.Run(cli, func(t *testing.T) {
			f := newExtLockFixture(t)
			agentID := f.agentForCLI(cli)
			if agentID == "" {
				t.Fatalf("no fixture agent for CLI %q", cli)
			}
			res := f.launch(t, agentID, true)
			dr := f.dispatch(t, res.SessionID, res.Generation)
			if dr.State != steer.DispatchRunning {
				t.Fatalf("Dispatch state = %q, want running", dr.State)
			}
			d := f.drivers.forCLI(cli)
			waitUntil(t, 15*time.Second, "the program to start", func() bool {
				_, started, _ := d.snapshot()
				return started
			})
			opts, _, dirSeen := d.snapshot()
			rec := f.record(t, res.SessionID)
			if rec.Isolation == nil || !rec.Isolation.Bound() {
				t.Fatalf("isolation binding = %+v, want a bound copy before the program ran", rec.Isolation)
			}
			want := isolationCopyDir(f.home, extLockWSID, res.SessionID)
			if opts.WorkDir != rec.Isolation.Path {
				t.Fatalf("program working folder = %q, want the bound copy %q (FR-017: the copy is the program's working folder)", opts.WorkDir, rec.Isolation.Path)
			}
			if opts.WorkDir != want {
				t.Fatalf("program working folder = %q, want %q (the copy folder under children/)", opts.WorkDir, want)
			}
			if !dirSeen {
				t.Fatalf("copy folder %q did not exist when the program started (the copy is created before the program starts)", want)
			}
			if !strings.Contains(opts.Input, "work the delegated task") {
				t.Fatalf("program input = %q, want it to carry the delegated task", opts.Input)
			}
			d.finish()
			f.waitTurnCleared(t, res.SessionID)
		})
	}
}

// --- row 7, scenario "Two isolated helpers on one repository run in parallel"

// TestExternalIsolationLock_IsolatedSiblingsRunInParallel proves the lock key
// per copy (FR-017): two isolated third-party helpers on the same repository
// both start while neither has finished, in two distinct copies.
func TestExternalIsolationLock_IsolatedSiblingsRunInParallel(t *testing.T) {
	f := newExtLockFixture(t)
	r1 := f.launch(t, f.agentForCLI("claude-code"), true)
	r2 := f.launch(t, f.agentForCLI("codex"), true)
	if dr := f.dispatch(t, r1.SessionID, r1.Generation); dr.State != steer.DispatchRunning {
		t.Fatalf("first dispatch state = %q, want running", dr.State)
	}
	if dr := f.dispatch(t, r2.SessionID, r2.Generation); dr.State != steer.DispatchRunning {
		t.Fatalf("second dispatch state = %q, want running", dr.State)
	}
	d1 := f.drivers.forCLI("claude-code")
	d2 := f.drivers.forCLI("codex")
	waitUntil(t, 15*time.Second, "both isolated programs to start (the per-path lock must key on each copy, not on the shared folder)", func() bool {
		_, s1, _ := d1.snapshot()
		_, s2, _ := d2.snapshot()
		return s1 && s2
	})
	p1 := f.record(t, r1.SessionID).Isolation.Path
	p2 := f.record(t, r2.SessionID).Isolation.Path
	if p1 == "" || p2 == "" || p1 == p2 {
		t.Fatalf("copy paths %q and %q, want two distinct copy folders", p1, p2)
	}
	if o1, _, _ := d1.snapshot(); o1.WorkDir != p1 {
		t.Fatalf("first program work folder = %q, want its own copy %q", o1.WorkDir, p1)
	}
	if o2, _, _ := d2.snapshot(); o2.WorkDir != p2 {
		t.Fatalf("second program work folder = %q, want its own copy %q", o2.WorkDir, p2)
	}
	d1.finish()
	d2.finish()
	f.waitTurnCleared(t, r1.SessionID)
	f.waitTurnCleared(t, r2.SessionID)
}

// --- FR-003 control: unchanged default, non-isolated runs still queue --------

// TestExternalIsolationLock_NonIsolatedRunsStillQueueOnSharedFolder proves the
// execution matrix's no-isolation column: without isolation the per-path run
// lock still serialises same-folder program runs on the shared folder.
func TestExternalIsolationLock_NonIsolatedRunsStillQueueOnSharedFolder(t *testing.T) {
	f := newExtLockFixture(t)
	r1 := f.launch(t, f.agentForCLI("claude-code"), false)
	r2 := f.launch(t, f.agentForCLI("claude-code"), false)
	if dr := f.dispatch(t, r1.SessionID, r1.Generation); dr.State != steer.DispatchRunning {
		t.Fatalf("first dispatch state = %q, want running", dr.State)
	}
	d1 := f.drivers.forCLI("claude-code")
	waitUntil(t, 15*time.Second, "the first program to start", func() bool {
		_, started, _ := d1.snapshot()
		return started
	})
	if dr := f.dispatch(t, r2.SessionID, r2.Generation); dr.State != steer.DispatchRunning {
		t.Fatalf("second dispatch state = %q, want running (the lock queues the run, not the dispatch)", dr.State)
	}
	o1, _, _ := d1.snapshot()
	if o1.WorkDir != f.work {
		t.Fatalf("non-isolated program work folder = %q, want the shared work folder %q", o1.WorkDir, f.work)
	}

	// While the first run holds the shared folder, the second must not start.
	// The bounded window is the absence half of the oracle; the "starts after
	// release" half below proves the second run was queued, not denied.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if f.drivers.forCLI("claude-code").runCount() > 1 {
			t.Fatalf("second non-isolated program started while the first still held the shared folder: the per-path lock no longer queues same-folder runs (FR-003, FR-017)")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if rec2 := f.record(t, r2.SessionID); rec2.Isolation != nil {
		t.Fatalf("second run isolation = %+v, want none without the field (FR-003)", rec2.Isolation)
	}

	d1.finish()
	d2 := f.drivers.forCLI("claude-code")
	waitUntil(t, 15*time.Second, "the queued second program to start after the first released the folder", func() bool {
		return d2.runCount() > 1
	})
	o2, ok := d2.optsAt(1)
	if !ok {
		t.Fatalf("no second recorded RunOptions after the queued program started (runCount=%d)", d2.runCount())
	}
	if o2.WorkDir != f.work {
		t.Fatalf("queued program work folder = %q, want the same shared folder %q the first run held", o2.WorkDir, f.work)
	}
	d2.finish()
	f.waitTurnCleared(t, r1.SessionID)
	f.waitTurnCleared(t, r2.SessionID)
}

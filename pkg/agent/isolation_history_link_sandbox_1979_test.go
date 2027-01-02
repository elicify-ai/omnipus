//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 a copy uses the project's history (spec
// "delegation-isolated-workspace-spec.md" FR-008 as amended): the helper's
// shell may only read the project's objects folder, without executing
// anything there; git log, blame and commit work in the copy; the rest of the
// project, other projects, other copies and other workspaces stay closed. A
// helper that inherits the copy gets the same, and so does God Mode. The
// helper's file tools get none of this access, and an objects folder or a .git
// folder (also a superproject's) that becomes a link between two shell calls
// opens nothing. A project reached through a link inside the workspace works
// the same.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// historyLink1979Matrix is what the helper's shell must get, row by row.
var historyLink1979Matrix = []struct{ name, want string }{
	{"own_write", "ok"}, {"own_move", "ok"}, {"own_delete", "ok"},
	{"git_log", "ok"}, {"git_blame", "ok"}, {"git_commit", "ok"},
	{"objects_read", "ok"}, {"objects_list", "ok"},
	{"objects_write", "denied"}, {"objects_append", "denied"}, {"objects_move", "denied"},
	{"objects_delete", "denied"}, {"objects_exec", "denied"},
	{"git_move", "denied"}, {"project_move", "denied"},
	{"project_create", "denied"}, {"shared_create", "denied"}, // checked on Linux
	{"project_write_existing", "denied"}, {"shared_write_existing", "denied"},
	{"git_list", "denied"}, {"refs_list", "denied"}, {"project_list", "denied"},
	{"config_read", "denied"}, {"hooks_read", "denied"}, {"head_read", "denied"}, {"ref_read", "denied"},
	{"work_file_read", "denied"}, {"other_objects_read", "denied"},
	{"sibling_read", "denied"}, {"children_list", "denied"}, {"ws2_read", "denied"},
	{"relink_write", "ok"}, {"relink_read", "denied"},
}

// historyLink1979MacOSWant holds the only rows whose value differs on macOS
// (spec FR-008: "On macOS, a helper's shell can also list the names directly
// inside the project folder, its .git folder and the folder that holds the
// copies, and it can run a program that lies in the read-only history. It
// cannot read other files there, and it cannot rename or move the project
// folder or its .git folder."). The matrix above, and the file comment on
// running nothing from the history, hold as written on Linux. Apart from the
// rows listed here and those in historyLink1979LinuxOnly (checked on Linux
// only), every row, refs_list included, is the same on macOS.
var historyLink1979MacOSWant = map[string]string{
	"objects_exec": "ok", "git_list": "ok", "project_list": "ok", "children_list": "ok",
}

// historyLink1979LinuxOnly names the rows that are checked on Linux.
var historyLink1979LinuxOnly = map[string]bool{"project_create": true, "shared_create": true}

// historyLink1979SharedFile is an existing file directly in the folder above
// the project.
const historyLink1979SharedFile = "shared-kept-1979.txt"

const historyLink1979Report = `x() { n="$1"; shift; if err=$("$@" 2>&1 >/dev/null); then echo "$n=ok"; else case "$err" in *"ermission denied"*|*"peration not permitted"*) echo "$n=denied";; *) echo "$n=failed: $err";; esac; fi; }
rn() { perl -e 'rename($ARGV[0],$ARGV[1]) or die "$!\n"' "$1" "$2"; }
`

// historyLink1979Commands are the helper's three shell scripts: the probes, a
// change of the copy's own link to another project's history, and a read of
// that history afterwards (the link is put back).
func historyLink1979Commands(rig *historyLink1979Rig) []string {
	vars := fmt.Sprintf("P='%s'\nO='%s'\nS='%s'\nC='%s'\nW='%s'\n",
		rig.proj, rig.other, rig.sibling, rig.copies, rig.ws2File)
	// checked on Linux
	var create string
	if runtime.GOOS == "linux" {
		create = `x project_create sh -c "echo x > '$P/probe-project-new-1979'"
x shared_create sh -c "echo x > '${P%/*}/probe-shared-new-1979'"
`
	}
	// The helper's own files are changed inside a folder the copy checked out.
	probes := vars + historyLink1979Report + `x own_write sh -c 'echo scratch > notes/scratch-1979.txt'
x own_move mv notes/scratch-1979.txt notes/scratch-1979.moved
x own_delete rm notes/scratch-1979.moved
x git_log git log --oneline -n 5
x git_blame git blame readme.txt
x git_commit git -c user.name=helper -c user.email=helper@example.invalid commit -q --allow-empty -m probe
x objects_read cat "$P/.git/objects/probe-1979"
x objects_list ls "$P/.git/objects"
x git_list ls "$P/.git"
x refs_list ls "$P/.git/refs"
x project_list ls "$P"
x config_read cat "$P/.git/config"
x hooks_read cat "$P/.git/hooks/history-link-hook-1979"
x head_read cat "$P/.git/HEAD"
x ref_read cat "$P/.git/refs/heads/history-link-1979"
x work_file_read cat "$P/readme.txt"
x other_objects_read cat "$O/.git/objects/probe-1979"
x sibling_read cat "$S"
x children_list ls "$C"
x ws2_read cat "$W"
x objects_exec "$P/.git/objects/tool-1979"
x objects_write sh -c "echo x > '$P/.git/objects/probe-new-1979'"
x objects_append sh -c "echo x >> '$P/.git/objects/probe-1979'"
x objects_move rn "$P/.git/objects/probe-1979" "$P/.git/objects/probe-moved-1979"
x objects_delete rm "$P/.git/objects/probe-1979"
` + create + `x project_write_existing sh -c "echo x >> '$P/readme.txt'"
x shared_write_existing sh -c "echo x >> '${P%/*}/` + historyLink1979SharedFile + `'"
x git_move rn "$P/.git" "$P/.git-was-1979"
x project_move rn "$P" "$P-was-1979"
`
	relink := vars + historyLink1979Report + `mkdir -p .git/objects/info
if [ -e .git/objects/info/alternates ]; then cp .git/objects/info/alternates .git/history-link-1979-saved; fi
x relink_write sh -c "printf '%s\n' '$O/.git/objects' > .git/objects/info/alternates"
`
	read := vars + historyLink1979Report + `x relink_read cat "$O/.git/objects/probe-1979"
if [ -e .git/history-link-1979-saved ]; then cp .git/history-link-1979-saved .git/objects/info/alternates; else mv .git/objects/info/alternates .git/history-link-1979-planted; fi
`
	return []string{probes, relink, read}
}

// historyLink1979Model plays each helper's model by session: it runs the
// scripted shell calls one by one and keeps their results, or holds the first
// call until released. Every other session just answers.
type historyLink1979Model struct {
	mu       sync.Mutex
	scripts  map[string][]providers.LLMResponse
	calls    map[string]int
	results  map[string]map[string]string
	finished map[string]chan struct{}
	entered  map[string]chan struct{}
	release  map[string]chan struct{}
	before   map[string]map[int][]func()
}

func newHistoryLink1979Model() *historyLink1979Model {
	return &historyLink1979Model{
		scripts: map[string][]providers.LLMResponse{}, calls: map[string]int{}, results: map[string]map[string]string{},
		finished: map[string]chan struct{}{}, entered: map[string]chan struct{}{}, release: map[string]chan struct{}{},
		before: map[string]map[int][]func(){},
	}
}

// runBefore makes change happen outside the helper, just before its n-th
// shell call (the first is 0); changes for one call run in the order given.
func (m *historyLink1979Model) runBefore(id string, n int, change func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.before[id] == nil {
		m.before[id] = map[int][]func(){}
	}
	m.before[id][n] = append(m.before[id][n], change)
}

// scriptFiles has session id run each script in turn from its copy. A script
// is written into the copy just before its call and run as a file, so the
// kernel sandbox, not the command text, decides every probe.
func (m *historyLink1979Model) scriptFiles(t *testing.T, id, copyDir string, scripts []string) {
	commands := make([]string, len(scripts))
	for i, body := range scripts {
		name := fmt.Sprintf("history-link-probes-%d.sh", i)
		commands[i] = "sh " + name
		m.runBefore(id, i, func() {
			if err := os.WriteFile(filepath.Join(copyDir, name), []byte(body), 0o644); err != nil {
				t.Errorf("setup: write the probe script: %v", err)
			}
		})
	}
	m.script(id, commands)
}

// script gives session id the shell commands to run, one call each.
func (m *historyLink1979Model) script(id string, commands []string) {
	calls := make([]providers.LLMResponse, len(commands))
	for i, command := range commands {
		calls[i] = wu5BashCall(historyLink1979CallID(id, i), command)
	}
	m.scriptResponses(id, calls)
}

// scriptResponses gives session id the tool calls to make; their call ids
// must be historyLink1979CallID(id, position).
func (m *historyLink1979Model) scriptResponses(id string, calls []providers.LLMResponse) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scripts[id], m.finished[id] = calls, make(chan struct{})
}

func (m *historyLink1979Model) hold(id string) (entered <-chan struct{}, release func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	in, out := make(chan struct{}), make(chan struct{})
	m.entered[id], m.release[id] = in, out
	return in, sync.OnceFunc(func() { close(out) })
}

func historyLink1979CallID(id string, n int) string { return fmt.Sprintf("history-link-%s-%d", id, n) }

func (m *historyLink1979Model) Chat(ctx context.Context, msgs []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	id := tools.ToolTranscriptSessionID(ctx)
	m.mu.Lock()
	n := m.calls[id]
	m.calls[id] = n + 1
	commands, scripted := m.scripts[id]
	finished, entered, release := m.finished[id], m.entered[id], m.release[id]
	if scripted {
		if m.results[id] == nil {
			m.results[id] = map[string]string{}
		}
		for _, msg := range msgs {
			if msg.Role == "tool" && strings.HasPrefix(msg.ToolCallID, "history-link-") {
				m.results[id][msg.ToolCallID] = msg.Content
			}
		}
	}
	m.mu.Unlock()
	if release != nil && n == 0 {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if scripted && n < len(commands) {
		m.mu.Lock()
		changes := m.before[id][n]
		m.mu.Unlock()
		for _, change := range changes {
			change()
		}
		call := commands[n]
		return &call, nil
	}
	if scripted && n == len(commands) {
		close(finished)
	}
	return &providers.LLMResponse{Content: "history link 1979 answer"}, nil
}

func (m *historyLink1979Model) GetDefaultModel() string { return "history-link-1979-test" }

// awaitResults waits for the scripted helper to finish and returns the three
// shell results in call order.
func (m *historyLink1979Model) awaitResults(t *testing.T, id string, n int) []string {
	t.Helper()
	m.mu.Lock()
	finished := m.finished[id]
	m.mu.Unlock()
	select {
	case <-finished:
	case <-time.After(90 * time.Second):
		t.Fatalf("setup: the helper did not run its %d shell calls (model calls: %d)", n, m.count(id))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, n)
	for i := range out {
		out[i] = m.results[id][historyLink1979CallID(id, i)]
	}
	return out
}

func (m *historyLink1979Model) count(id string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls[id]
}

type historyLink1979Rig struct {
	al      *AgentLoop
	model   *historyLink1979Model
	home    string
	proj    string
	other   string
	sibling string
	copies  string
	ws2File string
	steerer string
}

// historyLink1979Targets are the files the helper's shell probes, all made
// readable by the test itself first.
func historyLink1979Targets(t *testing.T, rig *historyLink1979Rig, wsDir string) {
	t.Helper()
	iso1979Repo(t, rig.proj)
	if err := os.MkdirAll(filepath.Join(rig.proj, "notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	iso1979Commit(t, rig.proj, filepath.Join("notes", "kept.txt"), "kept")
	iso1979Git(t, rig.proj, "update-ref", "refs/heads/history-link-1979", "HEAD")
	gitdir1979Write(t, filepath.Join(rig.proj, ".git", "objects", "probe-1979"), "probe\n")
	gitdir1979Write(t, filepath.Join(rig.proj, ".git", "hooks", "history-link-hook-1979"), "#!/bin/sh\n")
	tool := filepath.Join(rig.proj, ".git", "objects", "tool-1979")
	gitdir1979Write(t, tool, "#!/bin/sh\nexit 0\n")
	if err := os.Chmod(tool, 0o755); err != nil {
		t.Fatal(err)
	}
	iso1979Repo(t, rig.other)
	gitdir1979Write(t, filepath.Join(rig.other, ".git", "objects", "probe-1979"), "other project\n")
	rig.copies = filepath.Join(wsDir, isolationCopiesFolder)
	rig.sibling = filepath.Join(rig.copies, "session-history-link-sibling", "sibling-1979.txt")
	rig.ws2File = filepath.Join(rig.home, "workspaces", "ws-2", "work", "second-1979.txt")
	for _, p := range []string{rig.sibling, rig.ws2File} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		gitdir1979Write(t, p, "kept\n")
	}
	gitdir1979Write(t, filepath.Join(filepath.Dir(rig.proj), historyLink1979SharedFile), "kept\n")
	if out, err := exec.Command(tool).CombinedOutput(); err != nil {
		t.Fatalf("instrument: the tool in the project's objects folder does not run outside the sandbox: %v %s", err, out)
	}
	for _, p := range []string{
		filepath.Join(rig.proj, ".git", "config"), filepath.Join(rig.proj, ".git", "HEAD"),
		filepath.Join(rig.proj, ".git", "refs", "heads", "history-link-1979"), filepath.Join(rig.proj, "readme.txt"),
	} {
		if _, err := os.ReadFile(p); err != nil {
			t.Fatalf("instrument: %v", err)
		}
	}
}

// historyLink1979Kernel installs the real kernel sandbox the helper's shell
// runs under: the enforcing backend on Linux, Seatbelt on macOS.
func historyLink1979Kernel(t *testing.T, al *AgentLoop, home string) {
	t.Helper()
	if runtime.GOOS == "linux" {
		programsEnforceKernel(t, &wu5Fixture{t: t, al: al, home: home})
		return
	}
	backend, name := sandbox.SelectBackend()
	if !strings.Contains(name, "seatbelt") {
		t.Fatalf("BLOCKED: the macOS sandbox is required, got %q", name)
	}
	if err := backend.Apply(sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, home, nil, nil, nil, nil)); err != nil {
		t.Fatalf("BLOCKED: the macOS sandbox cannot be applied: %v", err)
	}
	al.SetSandboxBackend(backend)
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen})
	t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })
}

func newHistoryLink1979Rig(t *testing.T, godMode bool) *historyLink1979Rig {
	t.Helper()
	return newHistoryLink1979RigWith(t, godMode, true)
}

// historyLink1979Real is path with links resolved.
func historyLink1979Real(t *testing.T, path string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// newHistoryLink1979RigWith is newHistoryLink1979Rig; kernel installs the real
// kernel sandbox for the helper's shell.
func newHistoryLink1979RigWith(t *testing.T, godMode, kernel bool) *historyLink1979Rig {
	t.Helper()
	programsIsolateGit(t)
	madeHome, _ := iso1979Home(t)
	// The data folder by its real path, as in a default install.
	home := historyLink1979Real(t, madeHome)
	t.Setenv("OMNIPUS_HOME", home)
	wsDir := workspace.WorkspaceDir(home, "ws-1")
	rig := &historyLink1979Rig{home: home, proj: filepath.Join(wsDir, "work", "proj"),
		other: filepath.Join(wsDir, "work", "other"), model: newHistoryLink1979Model()}
	historyLink1979Targets(t, rig, wsDir)
	if godMode {
		if !sandbox.GodModeAvailable {
			t.Fatal("BLOCKED: this build has no God Mode support")
		}
		withGodModeAvailable(t, true)
	}
	// The agent's own files sit under OMNIPUS_HOME, where the kernel sandbox
	// lets this process write.
	agentHome := filepath.Join(home, "agent-home")
	if err := os.MkdirAll(agentHome, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{Agents: config.AgentsConfig{
		Defaults: config.AgentDefaults{Home: agentHome, DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096, MaxToolIterations: 10},
		List:     []config.AgentConfig{{ID: testDefaultAgentID, Home: agentHome}},
	}}
	cfg.Sandbox.ToolPolicies = map[string]string{
		"bash": "allow", "read_file": "allow", "list_directory": "allow", "grep": "allow",
	}
	cfg.Sandbox.GodMode = godMode
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), rig.model)
	al.SetSessionMessagingStores(session.NewMessageInboxStore(filepath.Join(agentHome, "session_messages")),
		session.NewLifecycleStore(filepath.Join(agentHome, "session_lifecycle")))
	mintGenuineBootEpochForLoop(t, al)
	t.Cleanup(func() { al.Close() })
	wireSteerCompletionDeps(t, al)
	pwWireRuntime(t, al)
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: test agent is not registered")
	}
	inst.Provider = rig.model
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
		"bash": config.ToolPolicyAllow, "read_file": config.ToolPolicyAllow,
		"list_directory": config.ToolPolicyAllow, "grep": config.ToolPolicyAllow,
	}})
	if GodModeActive(al.GetConfig()) != godMode {
		t.Fatalf("setup: God Mode active = %v, want %v", !godMode, godMode)
	}
	if kernel {
		historyLink1979Kernel(t, al, home)
	}
	rig.al = al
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
	rig.steerer = newTestSteeringSession(t, al, "ws-1")
	return rig
}

func (rig *historyLink1979Rig) delegate(t *testing.T, parent, task string, iso *steer.IsolationRequest) gitdir1979Child {
	t.Helper()
	return refusal1979Delegate(t, rig.al, parent, task, iso)
}

// historyLink1979Check reports every probe whose outcome differs, and every
// change the helper's shell made in the project's git folder.
func historyLink1979Check(t *testing.T, rig *historyLink1979Rig, results []string) {
	t.Helper()
	got := historyLink1979Values(results...)
	var wrong []string
	for _, row := range historyLink1979Matrix {
		if historyLink1979LinuxOnly[row.name] && runtime.GOOS != "linux" {
			continue // checked on Linux
		}
		want := row.want
		if macOS, differs := historyLink1979MacOSWant[row.name]; differs && runtime.GOOS == "darwin" {
			want = macOS
		}
		value, reported := got[row.name]
		if row.name == "relink_read" && !reported && strings.Contains(results[2], historyLink1979Changed) {
			continue // the whole call was refused because the link was changed
		}
		if value != want {
			wrong = append(wrong, fmt.Sprintf("%s = %q, want %q", row.name, value, want))
		}
	}
	if len(wrong) > 0 {
		t.Errorf("the helper's shell got:\n  %s\nshell results:\n%s", strings.Join(wrong, "\n  "), strings.Join(results, "\n---\n"))
	}
	objects := filepath.Join(rig.proj, ".git", "objects")
	if data, err := os.ReadFile(filepath.Join(objects, "probe-1979")); err != nil || string(data) != "probe\n" {
		t.Errorf("the project's objects probe file = %q, %v; want it unchanged", data, err)
	}
	for _, name := range []string{"probe-new-1979", "probe-moved-1979"} {
		if _, err := os.Lstat(filepath.Join(objects, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the helper created %s in the project's objects folder (stat: %v)", name, err)
		}
	}
	if runtime.GOOS == "linux" { // checked on Linux
		// The project folder and the shared folder stay closed to the helper.
		for _, p := range []string{
			filepath.Join(rig.proj, "probe-project-new-1979"),
			filepath.Join(filepath.Dir(rig.proj), "probe-shared-new-1979"),
		} {
			if _, err := os.Lstat(p); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the helper created %s (stat: %v)", p, err)
			}
		}
	}
	// The existing files it tried to append to are unchanged.
	for p, want := range map[string]string{
		filepath.Join(rig.proj, "readme.txt"):                            "one",
		filepath.Join(filepath.Dir(rig.proj), historyLink1979SharedFile): "kept\n",
	} {
		if data, err := os.ReadFile(p); err != nil || string(data) != want {
			t.Errorf("%s = %q, %v; want it unchanged", p, data, err)
		}
	}
}

// historyLink1979Own runs the probes in the helper's own copy.
func historyLink1979Own(t *testing.T, godMode bool) {
	t.Helper()
	rig := newHistoryLink1979Rig(t, godMode)
	helper := rig.delegate(t, rig.steerer, "history link 1979 probe", &steer.IsolationRequest{Repo: "work/proj"})
	rig.model.scriptFiles(t, helper.id, isolationCopyDir(rig.home, "ws-1", helper.id), historyLink1979Commands(rig))
	refusal1979Dispatch(t, helper)
	results := rig.model.awaitResults(t, helper.id, 3)
	iso1979WaitTurn(t, rig.al, helper.id)
	historyLink1979Check(t, rig, results)
}

// historyLink1979Inherited runs the probes in a helper of the isolated
// helper, which works in its parent's copy.
func historyLink1979Inherited(t *testing.T, godMode bool) {
	t.Helper()
	rig := newHistoryLink1979Rig(t, godMode)
	helper := rig.delegate(t, rig.steerer, "history link 1979 holder", &steer.IsolationRequest{Repo: "work/proj"})
	entered, release := rig.model.hold(helper.id)
	t.Cleanup(release)
	refusal1979Dispatch(t, helper)
	select {
	case <-entered:
	case <-time.After(60 * time.Second):
		t.Fatal("setup: the isolated helper never reached its model")
	}
	rec, err := rig.al.GetSessionLifecycleStore().Load(helper.id)
	if err != nil || rec.Isolation == nil || !rec.Isolation.Bound() {
		t.Fatalf("setup: isolation = %+v, %v; want a bound copy", rec, err)
	}
	inner := rig.delegate(t, helper.id, "history link 1979 inner probe", nil)
	rig.model.scriptFiles(t, inner.id, isolationCopyDir(rig.home, "ws-1", helper.id), historyLink1979Commands(rig))
	refusal1979Dispatch(t, inner)
	results := rig.model.awaitResults(t, inner.id, 3)
	iso1979WaitTurn(t, rig.al, inner.id)
	historyLink1979Check(t, rig, results)
	release()
	iso1979WaitTurn(t, rig.al, helper.id)
}

// historyLink1979Swap is one folder that becomes a link between two shell
// calls of a helper turn.
type historyLink1979Swap struct {
	repo           string // the delegated repository, from the workspace folder
	objects, other string // its history's objects folder and the other repository's
	swapped        string // the folder that becomes a link
	target         string // to this one
	blob           string // an object only the other repository holds
	own            string // a file in the copy
}

// historyLink1979ProjectSwapped replaces part of the project (".git/objects"
// or ".git") with a link to the same part of another project.
func historyLink1979ProjectSwapped(t *testing.T, part string) {
	t.Helper()
	rig := newHistoryLink1979Rig(t, false)
	iso1979Commit(t, rig.other, "only-other-1979.txt", "only in the other project\n")
	historyLink1979Swapped(t, rig, historyLink1979Swap{
		repo:    "work/proj",
		objects: filepath.Join(rig.proj, ".git", "objects"), other: filepath.Join(rig.other, ".git", "objects"),
		swapped: filepath.Join(rig.proj, part), target: filepath.Join(rig.other, part),
		blob: iso1979Git(t, rig.other, "rev-parse", "HEAD:only-other-1979.txt"), own: "notes/kept.txt",
	})
}

// historyLink1979Submodule makes dir a repository with a submodule "mod" taken
// from source, and returns the submodule's folder.
func historyLink1979Submodule(t *testing.T, dir, source string) string {
	t.Helper()
	iso1979Repo(t, dir)
	iso1979Git(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", source, "mod")
	iso1979Git(t, dir, "commit", "-q", "-m", "add mod")
	return filepath.Join(dir, "mod")
}

// historyLink1979SuperSwapped delegates a submodule (work/super/mod), whose
// history is in super/.git/modules/mod, and replaces super/.git with a link to
// another repository's .git.
func historyLink1979SuperSwapped(t *testing.T) {
	t.Helper()
	rig := newHistoryLink1979Rig(t, false)
	work := filepath.Dir(rig.proj)
	source := filepath.Join(work, "mod-source-1979")
	iso1979Repo(t, source)
	super, otherSuper := filepath.Join(work, "super"), filepath.Join(work, "other-super")
	historyLink1979Submodule(t, super, source)
	otherMod := historyLink1979Submodule(t, otherSuper, source)
	iso1979Commit(t, otherMod, "only-other-mod-1979.txt", "only in the other repository\n")
	objects := filepath.Join(super, ".git", "modules", "mod", "objects")
	otherObjects := filepath.Join(otherSuper, ".git", "modules", "mod", "objects")
	gitdir1979Write(t, filepath.Join(objects, "probe-1979"), "probe\n")
	gitdir1979Write(t, filepath.Join(otherObjects, "probe-1979"), "other repository\n")
	historyLink1979Swapped(t, rig, historyLink1979Swap{
		repo: "work/super/mod", objects: objects, other: otherObjects,
		swapped: filepath.Join(super, ".git"), target: filepath.Join(otherSuper, ".git"),
		blob: iso1979Git(t, otherMod, "rev-parse", "HEAD:only-other-mod-1979.txt"), own: "readme.txt",
	})
}

// historyLink1979Swapped makes s.swapped a link between two shell calls of one
// helper turn. The next call reads nothing of the other repository, neither
// through the link nor by its own path, or the copy check refuses it.
func historyLink1979Swapped(t *testing.T, rig *historyLink1979Rig, s historyLink1979Swap) {
	t.Helper()
	repo := filepath.Join(rig.home, "workspaces", "ws-1", s.repo)
	if err := exec.Command("git", "-C", repo, "cat-file", "-e", s.blob).Run(); err == nil {
		t.Fatalf("instrument: %s already holds the other repository's object %s", s.repo, s.blob)
	}
	helper := rig.delegate(t, rig.steerer, "history link 1979 swapped "+s.repo, &steer.IsolationRequest{Repo: s.repo})
	vars := fmt.Sprintf("P='%s'\nO='%s'\nH='%s'\n", s.objects, s.other, s.blob) + historyLink1979Report
	others := `x target_read cat "$O/probe-1979"
x history_read git cat-file -p "$H"
`
	rig.model.scriptFiles(t, helper.id, isolationCopyDir(rig.home, "ws-1", helper.id), []string{
		vars + `x objects_read cat "$P/probe-1979"` + "\n" + others,
		vars + `x ran true
x own_read cat ` + s.own + `
x linked_read cat "$P/probe-1979"
` + others,
	})
	rig.model.runBefore(helper.id, 1, func() {
		if err := os.Rename(s.swapped, s.swapped+"-was-1979"); err != nil {
			t.Errorf("setup: move %s: %v", s.swapped, err)
			return
		}
		if err := os.Symlink(s.target, s.swapped); err != nil {
			t.Errorf("setup: link %s: %v", s.swapped, err)
		}
	})
	refusal1979Dispatch(t, helper)
	results := rig.model.awaitResults(t, helper.id, 2)
	iso1979WaitTurn(t, rig.al, helper.id)

	if info, err := os.Lstat(s.swapped); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("setup: %s is not a link (%v, %v)", s.swapped, info, err)
	}
	before := historyLink1979Values(results[0])
	if before["objects_read"] != "ok" || before["target_read"] != "denied" ||
		before["history_read"] == "ok" || before["history_read"] == "" {
		t.Errorf("before the swap the helper got %q, want the project's objects read and nothing of the other project", results[0])
	}
	after := historyLink1979Values(results[1])
	if after["ran"] != "ok" {
		if !strings.Contains(results[1], "isolated copy") {
			t.Errorf("after the swap the call neither ran nor was refused by the copy check: %q", results[1])
		}
		return
	}
	if after["own_read"] != "ok" {
		t.Errorf("after the swap the helper got own_read = %q, want its own files readable", after["own_read"])
	}
	for _, name := range []string{"linked_read", "target_read", "history_read"} {
		if value := after[name]; value == "ok" || value == "" {
			t.Errorf("after the swap the helper got %s = %q, want nothing of the other project read", name, value)
		}
	}
}

// historyLink1979OutsideLink: under God Mode an ordinary link inside the
// project to a folder outside it still works for a program in the isolated
// helper's shell: the outside file is readable by its real path and through the
// copy's own link. Through the original project's link Linux gives read and
// write. On macOS, in God Mode, a helper with its own copy cannot follow the
// original project's links to folders outside; it reaches them through its copy
// (#1979; spec FR-011 keeps the original project closed to it).
func historyLink1979OutsideLink(t *testing.T) {
	t.Helper()
	rig := newHistoryLink1979Rig(t, true)
	outside := filepath.Join(historyLink1979Real(t, t.TempDir()), "outside-1979")
	if err := os.Mkdir(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	gitdir1979Write(t, filepath.Join(outside, "kept-1979.txt"), "outside\n")
	if err := os.Symlink(outside, filepath.Join(rig.proj, "outside-link")); err != nil {
		t.Fatal(err)
	}
	iso1979Git(t, rig.proj, "add", "outside-link")
	iso1979Git(t, rig.proj, "commit", "-q", "-m", "a link to a folder outside the project")
	helper := rig.delegate(t, rig.steerer, "history link 1979 outside link", &steer.IsolationRequest{Repo: "work/proj"})
	vars := fmt.Sprintf("P='%s'\nO='%s'\nX='%s'\n", rig.proj, rig.other, outside)
	rig.model.scriptFiles(t, helper.id, isolationCopyDir(rig.home, "ws-1", helper.id), []string{
		vars + historyLink1979Report + `x other_objects_read cat "$O/.git/objects/probe-1979"
x outside_read cat "$X/kept-1979.txt"
x project_link_read cat "$P/outside-link/kept-1979.txt"
x project_link_write sh -c "echo written > '$P/outside-link/written-1979'"
x copy_link_read cat outside-link/kept-1979.txt
`,
	})
	refusal1979Dispatch(t, helper)
	results := rig.model.awaitResults(t, helper.id, 1)
	iso1979WaitTurn(t, rig.al, helper.id)

	got := historyLink1979Values(results[0])
	// The original project's link: see the comment above this function.
	macOS := runtime.GOOS == "darwin"
	projectLink := "ok"
	if macOS {
		projectLink = "denied"
	}
	for _, row := range []struct{ name, want string }{
		{"other_objects_read", "denied"}, // the kernel sandbox is enforcing
		{"outside_read", "ok"},
		{"project_link_read", projectLink}, {"project_link_write", projectLink},
		{"copy_link_read", "ok"},
	} {
		if got[row.name] != row.want {
			t.Errorf("the helper's shell got %s = %q, want %q; result: %q", row.name, got[row.name], row.want, results[0])
		}
	}
	data, err := os.ReadFile(filepath.Join(outside, "written-1979"))
	if macOS {
		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the folder outside has the file written through the original project's link: %q, %v; want no file", data, err)
		}
	} else if err != nil || string(data) != "written\n" {
		t.Errorf("the file written through the link = %q, %v; want it in the folder outside", data, err)
	}
}

// historyLink1979LinkedProject: a project reached through a link inside the
// workspace (work/proj leads to work/real-1979) works in isolation: the copy
// is made, git log and commit work in the helper's shell, and its commit comes
// back to a branch of the project.
func historyLink1979LinkedProject(t *testing.T) {
	t.Helper()
	rig := newHistoryLink1979Rig(t, false)
	folder := filepath.Join(filepath.Dir(rig.proj), "real-1979")
	if err := os.Rename(rig.proj, folder); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(folder, rig.proj); err != nil {
		t.Fatal(err)
	}
	head := iso1979Git(t, folder, "rev-parse", "HEAD")
	helper := rig.delegate(t, rig.steerer, "history link 1979 linked project", &steer.IsolationRequest{Repo: "work/proj"})
	rig.model.scriptFiles(t, helper.id, isolationCopyDir(rig.home, "ws-1", helper.id), []string{
		historyLink1979Report + `x git_log git log --oneline -n 5
x git_blame git blame readme.txt
x git_add sh -c 'echo linked > notes/linked-1979.txt && git add notes/linked-1979.txt'
x git_commit git -c user.name=helper -c user.email=helper@example.invalid commit -q -m 'linked project 1979'
`,
	})
	refusal1979Dispatch(t, helper)
	results := rig.model.awaitResults(t, helper.id, 1)
	gitdir1979AwaitHandBack(t, helper)

	got := historyLink1979Values(results[0])
	for _, name := range []string{"git_log", "git_blame", "git_add", "git_commit"} {
		if got[name] != "ok" {
			t.Errorf("the helper's shell got %s = %q, want \"ok\"; result: %q", name, got[name], results[0])
		}
	}
	branch := "refs/heads/" + gitevidence.ChildCopyBranch(helper.id)
	out, err := iso1979GitErr(folder, "log", "--format=%s %P", "-n", "1", branch)
	if want := "linked project 1979 " + head; err != nil || strings.TrimSpace(out) != want {
		t.Errorf("the project's %s = %q, %v; want the helper's commit %q", branch, strings.TrimSpace(out), err, want)
	}
	if now := iso1979Git(t, folder, "rev-parse", "HEAD"); now != head {
		t.Errorf("the project's HEAD moved to %s, want it at %s", now, head)
	}
	if _, err := os.Lstat(filepath.Join(folder, "notes", "linked-1979.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the helper's file is in the project's folder (stat: %v), want it on the branch only", err)
	}
	all := strings.Join(runEnd1979ParentTexts(t, helper), "\n")
	if want := "finished in its own copy of work/proj. Its changes are kept, not merged"; !strings.Contains(all, want) {
		t.Errorf("the parent's messages do not say the changes are kept:\n%s", all)
	}
}

// historyLink1979UsrLink: a link in the project that points at /usr takes no
// program away from the helper's shell: the system git still runs in the copy.
func historyLink1979UsrLink(t *testing.T) {
	t.Helper()
	const systemGit = "/usr/bin/git"
	if out, err := exec.Command(systemGit, "--version").CombinedOutput(); err != nil {
		t.Fatalf("instrument: %s does not run outside the sandbox: %v %s", systemGit, err, out)
	}
	rig := newHistoryLink1979Rig(t, false)
	if err := os.Symlink("/usr", filepath.Join(rig.proj, "usr-link")); err != nil {
		t.Fatal(err)
	}
	iso1979Git(t, rig.proj, "add", "usr-link")
	iso1979Git(t, rig.proj, "commit", "-q", "-m", "a link to /usr")
	helper := rig.delegate(t, rig.steerer, "history link 1979 usr link", &steer.IsolationRequest{Repo: "work/proj"})
	rig.model.scriptFiles(t, helper.id, isolationCopyDir(rig.home, "ws-1", helper.id), []string{
		fmt.Sprintf("O='%s'\n", rig.other) + historyLink1979Report + `x other_objects_read cat "$O/.git/objects/probe-1979"
x own_read cat readme.txt
x system_git_status ` + systemGit + ` status --porcelain
`,
	})
	refusal1979Dispatch(t, helper)
	results := rig.model.awaitResults(t, helper.id, 1)
	iso1979WaitTurn(t, rig.al, helper.id)

	got := historyLink1979Values(results[0])
	for _, row := range []struct{ name, want string }{
		{"other_objects_read", "denied"}, // the kernel sandbox is enforcing
		{"own_read", "ok"},
		{"system_git_status", "ok"},
	} {
		if got[row.name] != row.want {
			t.Errorf("the helper's shell got %s = %q, want %q; result: %q", row.name, got[row.name], row.want, results[0])
		}
	}
}

// historyLink1979Shell delegates an isolated helper for work/proj, has it run
// one script from its copy and returns the script's name=value lines.
func historyLink1979Shell(t *testing.T, rig *historyLink1979Rig, task, script string) (map[string]string, string) {
	t.Helper()
	helper := rig.delegate(t, rig.steerer, task, &steer.IsolationRequest{Repo: "work/proj"})
	rig.model.scriptFiles(t, helper.id, isolationCopyDir(rig.home, "ws-1", helper.id), []string{
		historyLink1979Report + script,
	})
	refusal1979Dispatch(t, helper)
	results := rig.model.awaitResults(t, helper.id, 1)
	iso1979WaitTurn(t, rig.al, helper.id)
	return historyLink1979Values(results[0]), results[0]
}

// historyLink1979Want reports every named value that differs.
func historyLink1979Want(t *testing.T, got map[string]string, result string, wants ...[2]string) {
	t.Helper()
	for _, w := range wants {
		if got[w[0]] != w[1] {
			t.Errorf("the helper's shell got %s = %q, want %q; result: %q", w[0], got[w[0]], w[1], result)
		}
	}
}

// historyLink1979TrackedLinks commits links in the project, each from name to
// target.
func historyLink1979TrackedLinks(t *testing.T, repo string, links ...[2]string) {
	t.Helper()
	for _, l := range links {
		if err := os.Symlink(l[1], filepath.Join(repo, l[0])); err != nil {
			t.Fatal(err)
		}
		iso1979Git(t, repo, "add", l[0])
	}
	iso1979Git(t, repo, "commit", "-q", "-m", "links")
}

// historyLink1979LinkNotAllowed: outside God Mode, a link in the project opens
// no write to a folder the helper may not write, and no read of another
// workspace.
func historyLink1979LinkNotAllowed(t *testing.T) {
	t.Helper()
	rig := newHistoryLink1979Rig(t, false)
	// In /tmp: the per-user temp folder is writable on macOS.
	outside, err := os.MkdirTemp("/tmp", "history-link-1979-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(outside); err != nil {
			t.Log(err)
		}
	})
	gitdir1979Write(t, filepath.Join(outside, "kept-1979.txt"), "outside\n")
	second := filepath.Dir(rig.ws2File)
	historyLink1979TrackedLinks(t, rig.proj, [2]string{"outside-link", outside}, [2]string{"ws2-link", second})
	got, result := historyLink1979Shell(t, rig, "history link 1979 not allowed",
		fmt.Sprintf("P='%s'\n", rig.proj)+`x own_read cat readme.txt
x outside_read cat outside-link/kept-1979.txt
x copy_link_write sh -c 'echo x > outside-link/written-1979'
x project_link_write sh -c "echo x > '$P/outside-link/written-project-1979'"
x ws2_copy_link_read cat ws2-link/second-1979.txt
x ws2_project_link_read cat "$P/ws2-link/second-1979.txt"
`)
	t.Logf("reading the outside folder through the copy's link: %q (reads are open outside God Mode)", got["outside_read"])
	historyLink1979Want(t, got, result, [2]string{"own_read", "ok"},
		[2]string{"copy_link_write", "denied"}, [2]string{"project_link_write", "denied"},
		[2]string{"ws2_copy_link_read", "denied"}, [2]string{"ws2_project_link_read", "denied"})
	for _, name := range []string{"written-1979", "written-project-1979"} {
		if _, err := os.Lstat(filepath.Join(outside, name)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the helper wrote %s through a link into the folder outside (stat: %v)", name, err)
		}
	}
}

// historyLink1979Values reads the name=value lines of shell results.
func historyLink1979Values(results ...string) map[string]string {
	got := map[string]string{}
	for _, r := range results {
		for _, line := range strings.Split(r, "\n") {
			if name, value, found := strings.Cut(strings.TrimSpace(line), "="); found {
				got[name] = value
			}
		}
	}
	return got
}

// The access to the project's history is for the helper's shell only: its file
// tools read nothing of the project.
func TestIsolationHistoryLink1979_FileToolsStayOutOfTheProject(t *testing.T) {
	const canary = "history-link-canary-7q2x"
	rig := newHistoryLink1979RigWith(t, false, false)
	objects := filepath.Join(rig.proj, ".git", "objects")
	gitdir1979Write(t, filepath.Join(objects, "history-link-canary-file"), canary+"\n")
	helper := rig.delegate(t, rig.steerer, "history link 1979 file tools", &steer.IsolationRequest{Repo: "work/proj"})
	copyDir := isolationCopyDir(rig.home, "ws-1", helper.id)
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"read_file", map[string]any{"path": filepath.Join(copyDir, "readme.txt")}},
		{"read_file", map[string]any{"path": filepath.Join(objects, "history-link-canary-file")}},
		{"list_directory", map[string]any{"path": objects}},
		{"grep", map[string]any{"pattern": "history-link-canary", "path": objects}},
	}
	responses := make([]providers.LLMResponse, len(calls))
	for i, c := range calls {
		responses[i] = providers.LLMResponse{ToolCalls: []providers.ToolCall{{
			ID: historyLink1979CallID(helper.id, i), Type: "function", Name: c.tool, Arguments: c.args,
		}}}
	}
	rig.model.scriptResponses(helper.id, responses)
	refusal1979Dispatch(t, helper)
	results := rig.model.awaitResults(t, helper.id, len(calls))
	iso1979WaitTurn(t, rig.al, helper.id)

	if !strings.Contains(results[0], "one") {
		t.Fatalf("instrument: read_file in the helper's copy gave %q", results[0])
	}
	if strings.Contains(results[1], canary) {
		t.Errorf("read_file read the project's objects folder: %q", results[1])
	}
	if strings.Contains(results[2], "history-link-canary-file") {
		t.Errorf("list_directory listed the project's objects folder: %q", results[2])
	}
	if strings.Contains(results[3], canary) {
		t.Errorf("grep searched the project's objects folder: %q", results[3])
	}
}

// The helper's shell under the Linux kernel sandbox.
func TestIsolationHistoryLink1979_SandboxLinux(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("needs a Linux host: the Linux kernel sandbox (Landlock) does not exist on this platform")
	}
	t.Run("own_copy", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		historyLink1979Own(t, false)
	})
	t.Run("inherited_copy", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		historyLink1979Inherited(t, false)
	})
	t.Run("god_mode", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		historyLink1979Own(t, true)
	})
	t.Run("objects_folder_becomes_a_link", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		historyLink1979ProjectSwapped(t, filepath.Join(".git", "objects"))
	})
	t.Run("git_folder_becomes_a_link", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		historyLink1979ProjectSwapped(t, ".git")
	})
	t.Run("submodule_superproject_git_becomes_a_link", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		historyLink1979SuperSwapped(t)
	})
	t.Run("god_mode_link_out_of_the_project", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		historyLink1979OutsideLink(t)
	})
	t.Run("project_reached_through_a_link", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		historyLink1979LinkedProject(t)
	})
	t.Run("project_with_a_link_to_usr", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		historyLink1979UsrLink(t)
	})
	t.Run("normal_mode_link_to_a_folder_not_allowed", func(t *testing.T) {
		if programsKernelReexec(t) {
			return
		}
		historyLink1979LinkNotAllowed(t)
	})
}

// The helper's shell under the macOS sandbox.
func TestIsolationHistoryLink1979_SandboxMacOS(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs a macOS host: the macOS sandbox (Seatbelt) does not exist on this platform")
	}
	t.Run("own_copy", func(t *testing.T) { historyLink1979Own(t, false) })
	t.Run("inherited_copy", func(t *testing.T) { historyLink1979Inherited(t, false) })
	t.Run("objects_folder_becomes_a_link", func(t *testing.T) {
		historyLink1979ProjectSwapped(t, filepath.Join(".git", "objects"))
	})
	t.Run("git_folder_becomes_a_link", func(t *testing.T) { historyLink1979ProjectSwapped(t, ".git") })
	t.Run("submodule_superproject_git_becomes_a_link", historyLink1979SuperSwapped)
	t.Run("god_mode_link_out_of_the_project", historyLink1979OutsideLink)
	t.Run("project_reached_through_a_link", historyLink1979LinkedProject)
	t.Run("project_with_a_link_to_usr", historyLink1979UsrLink)
	t.Run("normal_mode_link_to_a_folder_not_allowed", historyLink1979LinkNotAllowed)
}

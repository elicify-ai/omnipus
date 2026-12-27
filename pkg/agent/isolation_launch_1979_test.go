// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 launch and admission of an isolated delegated child. Oracles: spec
// "delegation-isolated-workspace-spec.md" refusal table R1-R7 and R9 with
// its fixed order (FR-004, FR-005, FR-006, dataset D1 rows 21-24), the
// admission cases table and deferred outcomes D-A1, D-A2 and D-A4 (FR-009,
// FR-030, FR-037), the queued-child scenario (no copy while queued), FR-010
// and S8 for the turn root.

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func iso1979Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := iso1979GitErr(dir, args...)
	if err != nil {
		t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(out)
}

// iso1979GitErr runs git in dir. The string is what git wrote to standard
// output, so it can be compared as a value. When git fails, what it wrote to
// standard error follows, for the failure message.
func iso1979GitErr(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String() + stderr.String(), err
	}
	return stdout.String(), nil
}

// iso1979Repo makes a repository with one commit and returns its HEAD.
func iso1979Repo(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	iso1979Git(t, dir, "init", "-q", "-b", "main")
	iso1979Commit(t, dir, "readme.txt", "one")
	return iso1979Git(t, dir, "rev-parse", "HEAD")
}

func iso1979Commit(t *testing.T, dir, name, body string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	iso1979Git(t, dir, "add", "-A")
	iso1979Git(t, dir, "commit", "-q", "-m", name)
	return iso1979Git(t, dir, "rev-parse", "HEAD")
}

// iso1979Home makes a fresh OMNIPUS_HOME with workspace ws-1 whose core team
// is the default test agent, and returns home and the workspace folder.
func iso1979Home(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	iso1979WriteTeam(t, home, testDefaultAgentID)
	wsDir := workspace.WorkspaceDir(home, "ws-1")
	if err := os.MkdirAll(filepath.Join(wsDir, "work"), 0o755); err != nil {
		t.Fatal(err)
	}
	return home, wsDir
}

func iso1979WriteTeam(t *testing.T, home string, members ...string) {
	t.Helper()
	quoted := make([]string, 0, len(members))
	for _, m := range members {
		quoted = append(quoted, `"`+m+`"`)
	}
	body := `{"id":"ws-1","core_team":[` + strings.Join(quoted, ",") + `]}`
	if err := os.MkdirAll(filepath.Join(home, "workspaces"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "workspaces", "ws-1.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// --- pre-launch checks, fixed order (FR-004) ---------------------------------

func TestIsolationChecks1979_RefusalTextsInFixedOrder(t *testing.T) {
	home, wsDir := iso1979Home(t)
	work := filepath.Join(wsDir, "work")
	iso1979Repo(t, work) // the record-keeping repository
	head := iso1979Repo(t, filepath.Join(work, "proj"))
	if err := os.MkdirAll(filepath.Join(work, "proj", "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(work, "plain"), 0o755); err != nil {
		t.Fatal(err)
	}
	iso1979Git(t, work, "init", "-q", "--bare", "bare.git")
	if err := os.MkdirAll(filepath.Join(work, "unborn"), 0o755); err != nil {
		t.Fatal(err)
	}
	iso1979Git(t, filepath.Join(work, "unborn"), "init", "-q")
	outside := t.TempDir()
	iso1979Repo(t, outside)
	if err := os.Symlink(outside, filepath.Join(wsDir, "link-out")); err != nil {
		t.Fatal(err)
	}
	branchRepo := filepath.Join(work, "branched")
	iso1979Repo(t, branchRepo)
	iso1979Git(t, branchRepo, "branch", "worktree-child-1")
	copiesDir := filepath.Join(wsDir, isolationCopiesFolder)
	if err := os.MkdirAll(copiesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	iso1979Git(t, filepath.Join(work, "proj"), "worktree", "add", "-q", "-b", "old-copy", filepath.Join(copiesDir, "old"))

	r1 := func(given string) string {
		return `delegate: refused — isolation.repo must be a path relative to the workspace root and name a folder inside it. "` + given + `" does not.`
	}
	r2 := func(repo string) string {
		return `delegate: refused — "` + repo + `" is not a git repository, so there are no commits to base a copy on. Initialise or clone the project there first, or delegate without isolation.`
	}
	rows := []struct {
		name, given, callerCopy, want string
	}{
		{"R1 absolute", filepath.Join(work, "proj"), "", r1(filepath.Join(work, "proj"))},
		{"R1 dot-dot segment", "work/../work/proj", "", r1("work/../work/proj")},
		{"R1 symlink out of the workspace", "link-out", "", r1("link-out")},
		{"R2 missing folder", "work/missing", "", r2("work/missing")},
		{"R2 plain folder", "work/plain", "", r2("work/plain")},
		{"R2 bare repository (D1 row 24)", "work/bare.git", "", r2("work/bare.git")},
		{"R2 no upward search", "work/proj/sub", "", r2("work/proj/sub")},
		{"R3 no commits", "work/unborn", "", `delegate: refused — "work/unborn" has no commits yet, so a copy has nothing to base on. Make a first commit, or delegate without isolation.`},
		{"R3 before R5", "work/unborn", "/copies/parent", `delegate: refused — "work/unborn" has no commits yet, so a copy has nothing to base on. Make a first commit, or delegate without isolation.`},
		{"R9 record repository", "work", "", `delegate: refused — "work" is Omnipus's own record-keeping area, not a project repository. Name a project folder you keep yourself.`},
		{"R5 caller works in a copy", "work/proj", "/copies/parent", `delegate: refused — this session already works in its own isolated copy (/copies/parent). Its helpers share that copy; ask for isolation only from a session that has none.`},
		{"R6 branch exists", "work/branched", "", `delegate: refused — work/branched already has a branch named worktree-child-1, so a new copy cannot use it. Rename or remove that branch first.`},
		{"R7 inside the copies folder", "children/old", "", `delegate: refused — "children/old" is inside the folder Omnipus keeps isolated copies in. Name a repository you keep yourself.`},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			_, fail := runIsolationChecks(isolationCheckInput{
				home: home, workspaceID: "ws-1", given: row.given, branch: "worktree-child-1",
				helper: "Mia", callerCopy: row.callerCopy, checkBranch: true,
			})
			if fail == nil || fail.refusal != row.want {
				t.Fatalf("refusal = %+v\nwant     %q", fail, row.want)
			}
		})
	}
	t.Run("independent repository under work is a valid source (D1 rows 22-23)", func(t *testing.T) {
		src, fail := runIsolationChecks(isolationCheckInput{
			home: home, workspaceID: "ws-1", given: "work/proj", branch: "worktree-child-1", helper: "Mia", checkBranch: true,
		})
		if fail != nil {
			t.Fatalf("refused: %s", fail.refusal)
		}
		if src.base != head {
			t.Fatalf("base = %s, want HEAD %s", src.base, head)
		}
	})
	t.Run("R4 git missing, and R1 still first (D1 row 21)", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		_, fail := runIsolationChecks(isolationCheckInput{home: home, workspaceID: "ws-1", given: "work/proj", branch: "b", helper: "Mia", checkBranch: true})
		if want := "Mia was not started: an isolated copy needs git, which is not installed here."; fail == nil || fail.refusal != want {
			t.Fatalf("refusal = %+v, want %q", fail, want)
		}
		_, fail = runIsolationChecks(isolationCheckInput{home: home, workspaceID: "ws-1", given: "/abs", branch: "b", helper: "Mia", checkBranch: true})
		if fail == nil || fail.refusal != r1("/abs") {
			t.Fatalf("refusal = %+v, want R1", fail)
		}
	})
}

// --- launch -------------------------------------------------------------------

type iso1979Provider struct {
	mu   sync.Mutex
	dirs []string
}

func (p *iso1979Provider) Chat(ctx context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	p.dirs = append(p.dirs, tools.TurnWorkspaceDir(ctx))
	p.mu.Unlock()
	return &providers.LLMResponse{Content: "done"}, nil
}

func (p *iso1979Provider) GetDefaultModel() string { return "iso-1979-test" }

func (p *iso1979Provider) seen() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.dirs...)
}

type iso1979Fixture struct {
	al       *AgentLoop
	l        *SteerLauncher
	home     string
	wsDir    string
	proj     string
	head     string
	steerer  string
	provider *iso1979Provider
}

func newIso1979Fixture(t *testing.T) *iso1979Fixture {
	t.Helper()
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	head := iso1979Repo(t, proj)
	al, _ := newSteerAL(t)
	provider := &iso1979Provider{}
	if inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID); ok {
		inst.Provider = provider
	} else {
		t.Fatal("test agent is not registered")
	}
	return &iso1979Fixture{
		al: al, l: NewSteerLauncher(al), home: home, wsDir: wsDir, proj: proj, head: head,
		steerer: newTestSteeringSession(t, al, "ws-1"), provider: provider,
	}
}

func (f *iso1979Fixture) launch(t *testing.T, repo string) (steer.LaunchResult, error) {
	t.Helper()
	return f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: f.steerer, TargetAgentID: testDefaultAgentID, Task: "work in a copy",
		Origin:    steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-1979"},
		Isolation: &steer.IsolationRequest{Repo: repo},
	})
}

func (f *iso1979Fixture) record(t *testing.T, id string) *session.LifecycleRecord {
	t.Helper()
	rec, err := f.al.GetSessionLifecycleStore().Load(id)
	if err != nil {
		t.Fatalf("Load(%s): %v", id, err)
	}
	return rec
}

func iso1979WaitTurn(t *testing.T, al *AgentLoop, id string) {
	t.Helper()
	if ts := al.getActiveTurnState(id); ts != nil {
		select {
		case <-ts.Finished():
		case <-time.After(20 * time.Second):
			t.Fatal("turn did not finish within 20 s")
		}
	}
}

func TestIsolationLaunch1979_RefusalCreatesNoSession(t *testing.T) {
	f := newIso1979Fixture(t)
	_, err := f.launch(t, "work/missing")
	var refusal *tools.DelegateIsolationRefusalError
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Text, `"work/missing" is not a git repository`) {
		t.Fatalf("Launch error = %v, want the R2 refusal", err)
	}
	// No record was written for the steering session either: the refusal ran
	// before the publication that would have minted its root record.
	if _, loadErr := f.al.GetSessionLifecycleStore().Load(f.steerer); !errors.Is(loadErr, session.ErrLifecycleNotFound) {
		t.Fatalf("steering record after a refused launch: %v, want not found", loadErr)
	}
	if _, statErr := os.Stat(filepath.Join(f.wsDir, isolationCopiesFolder)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copies folder stat = %v, want none", statErr)
	}
}

func TestIsolationLaunch1979_QueuedChildHasRepoOnlyAndNoCopy(t *testing.T) {
	f := newIso1979Fixture(t)
	f.al.GetConfig().Performance.MaxParallelAgents = 1
	f.al.steerAdmission().tryAdmit("occupying-session", 1)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if c := f.record(t, res.SessionID).Isolation; c == nil || c.Repo != "work/proj" || c.Bound() || c.BaseCommit != "" {
		t.Fatalf("launched isolation = %+v, want repo only", c)
	}
	dr, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if err != nil || dr.State != steer.DispatchQueued {
		t.Fatalf("Dispatch = %+v, %v; want queued", dr, err)
	}
	if _, statErr := os.Stat(isolationCopyDir(f.home, "ws-1", res.SessionID)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copy folder while queued: %v, want none", statErr)
	}
}

func TestIsolationAdmission1979_FirstCreationBindsAndRootsTheTurn(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	dr, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if err != nil || dr.State != steer.DispatchRunning {
		t.Fatalf("Dispatch = %+v, %v; want running", dr, err)
	}
	iso1979WaitTurn(t, f.al, res.SessionID)
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	branch := gitevidence.ChildCopyBranch(res.SessionID)
	c := f.record(t, res.SessionID).Isolation
	if c == nil || !c.Bound() || c.Path != copyDir || c.Branch != branch || c.BaseCommit != f.head {
		t.Fatalf("bound isolation = %+v, want path %s branch %s base %s", c, copyDir, branch, f.head)
	}
	if got := iso1979Git(t, copyDir, "rev-parse", "--abbrev-ref", "HEAD"); got != branch {
		t.Fatalf("copy branch = %s, want %s", got, branch)
	}
	seen := f.provider.seen()
	if len(seen) == 0 || seen[0] != copyDir {
		t.Fatalf("turn work dirs = %v, want the first turn rooted in %s (FR-010)", seen, copyDir)
	}
}

func TestIsolationAdmission1979_MembershipRecheckedAtActualStart(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	iso1979WriteTeam(t, f.home, "someone-else")
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	want := "The helper could not start: work/proj no longer meets the isolation rules (the helper's agent is no longer a member of this workspace). Nothing was delegated. Fix this first, or delegate without isolation."
	iso1979AssertStopped(t, f, res.SessionID, err, want)
}

func TestIsolationAdmission1979_RepositoryGoneWhileQueuedIsDA1(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if renameErr := os.Rename(f.proj, f.proj+"-moved"); renameErr != nil {
		t.Fatal(renameErr)
	}
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	iso1979AssertStopped(t, f, res.SessionID, err,
		"The helper could not start: work/proj no longer meets the isolation rules (it is not a git repository). Nothing was delegated. Fix this first, or delegate without isolation.")
}

func TestIsolationAdmission1979_CreationFailureIsDA2(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	// A recorded base the repository does not hold makes the fetch fail.
	missing := strings.Repeat("d", 40)
	if mutateErr := f.al.GetSessionLifecycleStore().Mutate(res.SessionID, func(cur *session.LifecycleRecord) error {
		cur.Isolation.BaseCommit = missing
		return nil
	}); mutateErr != nil {
		t.Fatal(mutateErr)
	}
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	var stopped *tools.DelegateAdmissionStoppedError
	if !errors.As(err, &stopped) {
		t.Fatalf("Dispatch error = %v, want the D-A2 outcome", err)
	}
	prefix := `The isolated copy of work/proj could not be created: "`
	suffix := `". The helper stopped before starting; nothing was delegated.`
	if !strings.HasPrefix(stopped.Text, prefix) || !strings.HasSuffix(stopped.Text, suffix) || len(stopped.Text) <= len(prefix)+len(suffix) {
		t.Fatalf("D-A2 text = %q", stopped.Text)
	}
	iso1979AssertStopped(t, f, res.SessionID, err, stopped.Text)
	if exists, _ := gitevidence.BranchExists(f.proj, gitevidence.ChildCopyBranch(res.SessionID)); exists {
		t.Fatal("a branch is left behind after a failed creation")
	}
}

func iso1979AssertStopped(t *testing.T, f *iso1979Fixture, id string, err error, want string) {
	t.Helper()
	var stopped *tools.DelegateAdmissionStoppedError
	if !errors.As(err, &stopped) || stopped.Text != want {
		t.Fatalf("Dispatch error = %v\nwant outcome %q", err, want)
	}
	if !errors.Is(err, steer.ErrDispatchCancelled) {
		t.Fatalf("Dispatch error %v does not read as a settled dispatch", err)
	}
	rec := f.record(t, id)
	if rec.State != session.LifecycleStopped || rec.StopNote == nil {
		t.Fatalf("state = %s note = %+v, want stopped with a note", rec.State, rec.StopNote)
	}
	if rec.Isolation == nil || rec.Isolation.AdmissionOutcome != want || rec.Isolation.Bound() {
		t.Fatalf("isolation = %+v, want the recorded outcome and no binding", rec.Isolation)
	}
	if _, statErr := os.Stat(isolationCopyDir(f.home, "ws-1", id)); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("copy folder after a stopped admission: %v, want none", statErr)
	}
	// FR-030: the slot was released.
	if f.al.steerAdmission().hasExecutionReservation(executionClaimFor1979(rec)) {
		t.Fatal("the admission slot is still held")
	}
}

func executionClaimFor1979(rec *session.LifecycleRecord) executionClaim {
	if rec.ExecutionID == nil {
		return executionClaim{SessionID: rec.SessionID, Generation: rec.Generation}
	}
	return executionClaim{SessionID: rec.SessionID, Generation: rec.Generation, RunID: rec.ExecutionID.RunID, BootSeq: rec.ExecutionID.BootSeq}
}

// --- recovery of an unbound same-session creation (FR-037) ---------------------

func TestIsolationAdmission1979_RecoveryAdoptsRecordedBase(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	branch := gitevidence.ChildCopyBranch(res.SessionID)
	// The crash window: base recorded, copy created, no binding.
	if mutateErr := f.al.GetSessionLifecycleStore().Mutate(res.SessionID, func(cur *session.LifecycleRecord) error {
		cur.Isolation.BaseCommit = f.head
		return nil
	}); mutateErr != nil {
		t.Fatal(mutateErr)
	}
	if copyErr := gitevidence.CreateChildCopy(context.Background(), f.proj, copyDir, branch, f.head); copyErr != nil {
		t.Fatal(copyErr)
	}
	iso1979Commit(t, f.proj, "moved.txt", "C1")     // source default moves C0 -> C1
	iso1979Commit(t, copyDir, "advanced.txt", "C2") // leftover advances C0 -> C2
	dr, err := f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	if err != nil || dr.State != steer.DispatchRunning {
		t.Fatalf("Dispatch = %+v, %v; want running (adopted, R6 not applied)", dr, err)
	}
	iso1979WaitTurn(t, f.al, res.SessionID)
	c := f.record(t, res.SessionID).Isolation
	if c == nil || !c.Bound() || c.Path != copyDir || c.BaseCommit != f.head {
		t.Fatalf("adopted isolation = %+v, want bound at %s with base C0 %s", c, copyDir, f.head)
	}
}

func TestIsolationAdmission1979_RecoveryWithoutRecordedBaseIsDA4(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	copyDir := isolationCopyDir(f.home, "ws-1", res.SessionID)
	branch := gitevidence.ChildCopyBranch(res.SessionID)
	if copyErr := gitevidence.CreateChildCopy(context.Background(), f.proj, copyDir, branch, f.head); copyErr != nil {
		t.Fatal(copyErr)
	}
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	want := "The helper could not start: its earlier isolated copy has no recorded starting point, so it cannot be taken over safely. The copy stays at " + copyDir + "; merge or remove it by hand."
	var stopped *tools.DelegateAdmissionStoppedError
	if !errors.As(err, &stopped) || stopped.Text != want {
		t.Fatalf("Dispatch error = %v\nwant %q", err, want)
	}
	if _, statErr := os.Stat(copyDir); statErr != nil {
		t.Fatalf("the leftover must stay untouched: %v", statErr)
	}
	if c := f.record(t, res.SessionID).Isolation; c.Bound() || c.AdmissionOutcome != want {
		t.Fatalf("isolation = %+v, want unbound with the D-A4 outcome", c)
	}
}

func TestIsolationAdmission1979_ForeignBranchWithoutFolderIsRefusedByR6(t *testing.T) {
	f := newIso1979Fixture(t)
	res, err := f.launch(t, "work/proj")
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	branch := gitevidence.ChildCopyBranch(res.SessionID)
	iso1979Git(t, f.proj, "branch", branch)
	_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
	iso1979AssertStopped(t, f, res.SessionID, err,
		"The helper could not start: work/proj no longer meets the isolation rules (the branch "+branch+" already exists). Nothing was delegated. Fix this first, or delegate without isolation.")
}

// --- turn root (FR-010, S8) ----------------------------------------------------

func TestIsolationTurnRoot1979_OwnInheritedAndUnusable(t *testing.T) {
	al, _ := newSteerAL(t)
	lc := al.GetSessionLifecycleStore()
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	base := strings.Repeat("a", 40)
	bound := func(path string) *session.IsolationCopy {
		return &session.IsolationCopy{Repo: "work/p", BaseCommit: base, SourceRepo: "/src", Path: path, Branch: "worktree-x", BoundAt: &at}
	}
	seed := func(id, parent string, iso *session.IsolationCopy, removed *session.IsolationCopyRemoved, state session.LifecycleState) {
		rec := &session.LifecycleRecord{
			SessionID: id, Generation: 1, State: state, OwnerScopeKind: session.OwnerScopeHuman,
			WorkspaceID: "ws-1", AgentID: "worker", Isolation: iso, IsolationCopyRemoved: removed,
		}
		if parent != "" {
			rec.OwnerScopeKind = session.OwnerScopeParentSession
			rec.OwnerScopeID = parent
			rec.SteeredBy = &session.SteeredBy{SteeringSessionID: parent, RootSessionID: "root"}
		}
		if err := lc.Persist(rec); err != nil {
			t.Fatalf("seed %s: %v", id, err)
		}
	}
	seed("root", "", nil, nil, session.LifecycleRunning)
	seed("plain", "root", nil, nil, session.LifecycleRunning)
	seed("iso", "root", bound("/copies/iso"), nil, session.LifecycleRunning)
	seed("borrower", "iso", nil, nil, session.LifecycleRunning)
	seed("grandborrower", "borrower", nil, nil, session.LifecycleRunning)
	seed("unbound", "root", &session.IsolationCopy{Repo: "work/p"}, nil, session.LifecycleRunning)
	survivor := bound("/copies/survivor")
	f := false
	survivor.Changed, survivor.PartlyRemoved = &f, true
	seed("survivor", "root", survivor, nil, session.LifecycleRunning)
	seed("removed", "root", nil, &session.IsolationCopyRemoved{Outcome: session.LifecycleCompleted, RemovedAt: at}, session.LifecycleCompleted)

	for id, want := range map[string]string{"root": "", "plain": "", "iso": "/copies/iso", "borrower": "/copies/iso", "grandborrower": "/copies/iso"} {
		got, _, err := al.isolationTurnRoot(id)
		if err != nil || got != want {
			t.Errorf("isolationTurnRoot(%s) = %q, %v; want %q", id, got, err, want)
		}
	}
	for _, id := range []string{"unbound", "survivor", "removed"} {
		if got, _, err := al.isolationTurnRoot(id); !errors.Is(err, errIsolationCopyUnusable) || got != "" {
			t.Errorf("isolationTurnRoot(%s) = %q, %v; want a refusal, never the shared folder", id, got, err)
		}
	}
	// R5 reads the same chain: a borrower's caller copy is the inherited one.
	if got, err := al.callerIsolationCopy("borrower"); err != nil || got != "/copies/iso" {
		t.Errorf("callerIsolationCopy(borrower) = %q, %v", got, err)
	}
	if got, err := al.callerIsolationCopy("plain"); err != nil || got != "" {
		t.Errorf("callerIsolationCopy(plain) = %q, %v", got, err)
	}
}

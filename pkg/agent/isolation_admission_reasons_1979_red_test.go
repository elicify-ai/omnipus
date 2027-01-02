package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// Spec delegation-isolated-workspace-spec.md, "The D-A1 reason list and its
// endings" (#1979): each reason, produced for real at admission, gives
// `The helper could not start: <repo> no longer meets the isolation rules
// (<reason>).` and the reason's own ending.
const (
	admission1979Fix   = "Nothing was delegated. Fix this first, or delegate without isolation."
	admission1979Retry = "Nothing was delegated; delegate again."
)

// admission1979Case is one waiting request: a launched child whose world
// changes before it is admitted.
type admission1979Case struct {
	f       *iso1979Fixture
	childID string
	copyDir string
	branch  string
}

// bind records a bound copy at the child's copy place, made from source.
func (c admission1979Case) bind(t *testing.T, source string, partlyRemoved bool) {
	t.Helper()
	at := time.Now().UTC()
	iso := &session.IsolationCopy{
		Repo: "work/proj", BaseCommit: c.f.head, SourceRepo: source,
		Path: c.copyDir, Branch: c.branch, BoundAt: &at,
	}
	if partlyRemoved {
		clean := false
		iso.Changed, iso.PartlyRemoved = &clean, true
	}
	admission1979SetCopy(t, c.f, c.childID, iso)
}

func admission1979SetCopy(t *testing.T, f *iso1979Fixture, id string, iso *session.IsolationCopy) {
	t.Helper()
	if err := f.al.GetSessionLifecycleStore().Mutate(id, func(cur *session.LifecycleRecord) error {
		cur.Isolation = iso
		return nil
	}); err != nil {
		t.Fatalf("seed the copy record of %s: %v", id, err)
	}
}

// admission1979Replace puts a link to target where the project folder was.
func admission1979Replace(t *testing.T, f *iso1979Fixture, target string) {
	t.Helper()
	if err := os.Rename(f.proj, f.proj+".away"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, f.proj); err != nil {
		t.Fatal(err)
	}
}

func admission1979MoveGit(t *testing.T, dir string) string {
	t.Helper()
	away := filepath.Join(t.TempDir(), "moved.git")
	if err := os.Rename(filepath.Join(dir, ".git"), away); err != nil {
		t.Fatal(err)
	}
	return away
}

func admission1979Write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestIsolationAdmission1979_EverySpecReasonHasItsExactEnding(t *testing.T) {
	fixed := func(reason string) func(admission1979Case) string {
		return func(admission1979Case) string { return reason }
	}
	rows := []struct {
		name   string
		reason func(c admission1979Case) string
		ending string
		change func(t *testing.T, c admission1979Case)
	}{
		{"not a git repository", fixed("it is not a git repository"), admission1979Fix,
			func(t *testing.T, c admission1979Case) { admission1979MoveGit(t, c.f.proj) }},
		{"git data outside", fixed("its git data is outside this workspace"), admission1979Fix,
			func(t *testing.T, c admission1979Case) {
				away := admission1979MoveGit(t, c.f.proj)
				admission1979Write(t, filepath.Join(c.f.proj, ".git"), "gitdir: "+away+"\n")
			}},
		{"no commits", fixed("it has no commits yet"), admission1979Fix,
			func(t *testing.T, c admission1979Case) {
				admission1979MoveGit(t, c.f.proj)
				iso1979Git(t, c.f.proj, "init", "-q", "-b", "main")
			}},
		{"record-keeping area", fixed("it is Omnipus's own record-keeping area"), admission1979Fix,
			func(t *testing.T, c admission1979Case) {
				work := filepath.Join(c.f.wsDir, "work")
				if _, err := os.Stat(filepath.Join(work, ".git")); errors.Is(err, os.ErrNotExist) {
					iso1979Git(t, work, "init", "-q", "-b", "main")
				}
				iso1979Git(t, work, "commit", "--allow-empty", "-q", "-m", "records")
				admission1979Replace(t, c.f, work)
			}},
		{"branch exists", func(c admission1979Case) string { return "the branch " + c.branch + " already exists" }, admission1979Fix,
			func(t *testing.T, c admission1979Case) { iso1979Git(t, c.f.proj, "branch", c.branch) }},
		{"git not installed", fixed("git is not installed here"), admission1979Fix,
			func(t *testing.T, c admission1979Case) { t.Setenv("PATH", t.TempDir()) }},
		{"delegator has a copy", fixed("the delegating session works in an isolated copy"), admission1979Fix,
			func(t *testing.T, c admission1979Case) {
				at := time.Now().UTC()
				iso := &session.IsolationCopy{
					Repo: "work/proj", BaseCommit: c.f.head, SourceRepo: c.f.proj,
					Path: isolationCopyDir(c.f.home, "ws-1", c.f.steerer), Branch: gitevidence.ChildCopyBranch(c.f.steerer), BoundAt: &at,
				}
				lc := c.f.al.GetSessionLifecycleStore()
				if lc.Exists(c.f.steerer) {
					admission1979SetCopy(t, c.f, c.f.steerer, iso)
					return
				}
				if err := lc.Persist(&session.LifecycleRecord{
					SessionID: c.f.steerer, Generation: 1, State: session.LifecycleRunning,
					OwnerScopeKind: session.OwnerScopeHuman, WorkspaceID: "ws-1", AgentID: testDefaultAgentID, Isolation: iso,
				}); err != nil {
					t.Fatalf("seed the delegating session: %v", err)
				}
			}},
		{"inside the copies folder", fixed("it is inside the isolated-copies folder"), admission1979Fix,
			func(t *testing.T, c admission1979Case) {
				inside := filepath.Join(c.f.wsDir, "children", "other")
				iso1979Repo(t, inside)
				admission1979Replace(t, c.f, inside)
			}},
		{"path leaves the workspace", fixed("the path does not name a folder inside the workspace"), admission1979Fix,
			func(t *testing.T, c admission1979Case) {
				outside := filepath.Join(t.TempDir(), "elsewhere")
				iso1979Repo(t, outside)
				admission1979Replace(t, c.f, outside)
			}},
		{"agent left the workspace", fixed("the helper's agent is no longer a member of this workspace"), admission1979Fix,
			func(t *testing.T, c admission1979Case) { iso1979WriteTeam(t, c.f.home, "someone-else") }},
		{"storage option", fixed("it uses a git storage option (shallow) that isolated copies do not support yet"), admission1979Fix,
			func(t *testing.T, c admission1979Case) {
				admission1979Write(t, filepath.Join(c.f.proj, ".git", "shallow"), c.f.head+"\n")
			}},
		{"folder it cannot take over", func(c admission1979Case) string {
			return "a folder it cannot take over as its isolated copy is already at " + c.copyDir
		}, admission1979Fix,
			func(t *testing.T, c admission1979Case) {
				admission1979Write(t, filepath.Join(c.copyDir, "notes.txt"), "someone's notes\n")
			}},
		{"another recorded repository", fixed("it is no longer the repository recorded for this helper"), admission1979Retry,
			func(t *testing.T, c admission1979Case) {
				other := filepath.Join(c.f.wsDir, "work", "other")
				iso1979Repo(t, other)
				admission1979SetCopy(t, c.f, c.childID, &session.IsolationCopy{Repo: "work/proj", BaseCommit: c.f.head, SourceRepo: other})
			}},
		{"earlier copy cannot be checked", func(c admission1979Case) string {
			return "its earlier isolated copy at " + c.copyDir + " could not be checked"
		}, admission1979Retry,
			func(t *testing.T, c admission1979Case) {
				admission1979Write(t, filepath.Join(c.f.wsDir, "children"), "not a folder\n")
			}},
		{"only part of the copy is left", fixed("only part of its isolated copy is left"), admission1979Retry,
			func(t *testing.T, c admission1979Case) { c.bind(t, c.f.proj, true) }},
		{"copy made from another repository", fixed("it is no longer the repository this helper's copy was made from"), admission1979Retry,
			func(t *testing.T, c admission1979Case) {
				other := filepath.Join(c.f.wsDir, "work", "other")
				iso1979Repo(t, other)
				c.bind(t, other, false)
			}},
		{"copy folder missing", func(c admission1979Case) string {
			return "its isolated copy at " + c.copyDir + " is missing or no longer a checkout of it"
		}, admission1979Retry,
			func(t *testing.T, c admission1979Case) { c.bind(t, c.f.proj, false) }},
		{"record-keeping area cannot be checked", fixed("it could not be checked against Omnipus's own record-keeping area"), admission1979Retry,
			func(t *testing.T, c admission1979Case) {
				work := filepath.Join(c.f.wsDir, "work")
				if _, err := os.Lstat(filepath.Join(work, ".git")); err == nil {
					admission1979MoveGit(t, work)
				}
				admission1979Write(t, filepath.Join(work, ".git"), "gitdir: "+filepath.Join(t.TempDir(), "gone")+"\n")
			}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			f := newIso1979Fixture(t)
			res, err := f.launch(t, "work/proj")
			if err != nil {
				t.Fatalf("setup: Launch: %v", err)
			}
			c := admission1979Case{
				f: f, childID: res.SessionID,
				copyDir: isolationCopyDir(f.home, "ws-1", res.SessionID),
				branch:  gitevidence.ChildCopyBranch(res.SessionID),
			}
			row.change(t, c)

			want := "The helper could not start: work/proj no longer meets the isolation rules (" + row.reason(c) + "). " + row.ending
			switch row.name {
			case "only part of the copy is left", "copy made from another repository", "copy folder missing":
				_, err = f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
				var stopped *tools.DelegateAdmissionStoppedError
				if !errors.As(err, &stopped) || stopped.Text != want {
					t.Fatalf("Dispatch error = %v\nwant %q", err, want)
				}
			default:
				starts2486CheckLegacyRefusal(t, f, starts2486DispatchFirstCopy(t, f, res), want, "")
			}
		})
	}
}

// Spec "Unsafe-copy check", turn text when the copy folder is missing: no
// helper work starts, and the text does not say the folder stays.
func TestIsolationTurn1979_MissingCopyFolderIsRefused(t *testing.T) {
	for _, row := range []struct {
		name     string
		executor *config.ExecutorConfig
	}{
		{"native", nil},
		{"claude-code", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "claude-code"}},
		{"opencode", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "opencode"}},
		{"codex", &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "codex"}},
	} {
		t.Run(row.name, func(t *testing.T) {
			al, _ := newSteerAL(t)
			copyDir := filepath.Join(t.TempDir(), "children", "child-1")
			at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			rec := &session.LifecycleRecord{
				SessionID: "child-1", Generation: 1, State: session.LifecycleRunning, OwnerScopeKind: session.OwnerScopeHuman,
				WorkspaceID: "ws-1", AgentID: "worker",
				Isolation: &session.IsolationCopy{
					Repo: "work/p", BaseCommit: "0123456789abcdef0123456789abcdef01234567", SourceRepo: "/src",
					Path: copyDir, Branch: gitevidence.ChildCopyBranch("child-1"), BoundAt: &at,
				},
			}
			if err := al.GetSessionLifecycleStore().Persist(rec); err != nil {
				t.Fatalf("seed: %v", err)
			}
			agent := &AgentInstance{ID: "worker"}
			if row.executor != nil {
				agent.Subagents = &config.SubagentsConfig{Executor: row.executor}
			}
			ts := newTurnState(agent, processOptions{SessionKey: rec.SessionID}, al.newTurnEventScope(agent.ID, rec.SessionID))

			res, err := al.runSteeredTurnBodyInner(context.Background(), rec, ts)

			want := "The helper's turn was refused: its isolated copy at " + copyDir + " is missing. Delegate new work instead."
			if !errors.Is(err, errIsolationCopyUnusable) || err.Error() != want {
				t.Fatalf("turn error = %v\nwant %q", err, want)
			}
			if !res.turnFailed || res.finalContent != want {
				t.Fatalf("turn result = %+v, want a failed turn with the refusal text", res)
			}
		})
	}
}

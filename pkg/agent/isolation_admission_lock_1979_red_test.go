package agent

// Failing tests for the isolation copy-creation admission lock (#1979; spec
// delegation-isolated-workspace-spec.md FR-010, FR-015): while an isolated
// child's copy is created, admission must not hold the app-wide admission
// lock. With one isolated child's copy creation hanging on a git command,
//
//   - an ordinary chat message in ANOTHER session must still start within a
//     short bound, and
//   - a Stop on the hanging child must end the hanging attempt: the attempt
//     returns, the child's record carries the stop outcome, and the
//     concurrency slot is released (a plain child dispatches afterwards).
//
// Seam: the test intercepts the narrowest existing seam — the process
// boundary the copy creation itself uses (the copy engine execs the real git
// program) — with a PATH shim that hangs exactly the copy-creating git
// invocation and delegates every other invocation to the real git binary.
// The copy model is a complete copy with its own .git (git init + git fetch
// of the base commit into the copy); the shim therefore hangs `git fetch` /
// `git init` when they target the copy folder, and — for a tree that still
// builds the copy as a linked worktree — `git worktree add`. Source-side
// invocations (the end-of-copy fetch) are never hung. The bound is 15
// seconds: the oracle's "short bound" has no number, the value must absorb a
// slow CI machine, and it is decisive against a hang that never ends.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// isoAdm1979Bound is the short bound for both oracles.
const isoAdm1979Bound = 15 * time.Second

// isoAdm1979Shim installs the git PATH shim: every invocation delegates to
// the real git binary, except the copy-creating invocation, which records
// its pid and hangs. Hung invocations: `worktree add` (a tree that still
// builds the copy as a linked worktree), and `fetch` / `init` whose target
// folder is the copy folder (the complete-copy model: init + fetch of the
// base commit into the copy). The copy folder is named in a file the shim
// reads on every call, written by the fixture once the child id exists: the
// engine starts git with a closed environment, so a variable set by the test
// never reaches it. Source-side invocations (the end-of-copy fetch) are
// delegated. Cleanup kills a hung shim child. Returns the pid file path the
// hang is deterministic on, and the file that names the copy folder.
func isoAdm1979Shim(t *testing.T) (string, string) {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("find the real git binary: %v", err)
	}
	bin := filepath.Join(t.TempDir(), "bin")
	if err := os.MkdirAll(bin, 0o700); err != nil {
		t.Fatalf("create shim dir: %v", err)
	}
	pidFile := filepath.Join(bin, "hung.pid")
	copyFile := filepath.Join(bin, "copy.dir")
	script := fmt.Sprintf(`#!/bin/sh
hang() {
  echo $$ > %s
  exec sleep 300
}
ISOCOPY_DIR=$(cat %s 2>/dev/null)
# The copy engine invokes git with initial -c config pairs before -C DIR:
# skip every initial -c/-C pair, remembering the -C target.
dir=""
while [ "$1" = "-c" ] || [ "$1" = "-C" ]; do
  if [ "$1" = "-C" ]; then
    dir="$2"
  fi
  shift 2
done
if [ "$1" = "worktree" ] && [ "$2" = "add" ]; then
  hang
fi
if [ -n "$ISOCOPY_DIR" ]; then
  case "$dir" in
    "$ISOCOPY_DIR"*)
      if [ "$1" = "fetch" ] || [ "$1" = "init" ]; then
        hang
      fi
      ;;
  esac
  for a in "$@"; do
    case "$a" in
      "$ISOCOPY_DIR"*)
        if [ "$1" = "init" ]; then
          hang
        fi
        ;;
    esac
  done
fi
exec %s "$@"
`, strconv.Quote(pidFile), strconv.Quote(copyFile), strconv.Quote(realGit))
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatalf("write git shim: %v", err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(func() {
		raw, readErr := os.ReadFile(pidFile)
		if readErr != nil {
			return
		}
		pid, convErr := strconv.Atoi(string(raw[:len(raw)-1]))
		if convErr != nil {
			return
		}
		if p, findErr := os.FindProcess(pid); findErr == nil {
			_ = p.Kill()
		}
	})
	return pidFile, copyFile
}

// isoAdm1979HungChild launches one isolated child and parks its admission
// inside the hung copy creation. The returned channel receives the Dispatch
// result only when the attempt ends — which the current tree must not do
// while the git command hangs.
func isoAdm1979HungChild(t *testing.T) (*AgentLoop, *w1hSignalProvider, string, string, <-chan error) {
	t.Helper()
	home, wsDir := iso1979Home(t)
	iso1979Repo(t, filepath.Join(wsDir, "work", "proj"))

	pidFile, copyFile := isoAdm1979Shim(t)

	al, _ := newSteerAL(t)
	wireSteerCompletionDeps(t, al)
	provider, releaseTurns := w1hInstallSignalProvider(t, al)
	t.Cleanup(releaseTurns)

	parentID := newTestSteeringSession(t, al, "ws-1")
	l := NewSteerLauncher(al)
	res, err := l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: parentID, TargetAgentID: testDefaultAgentID, Task: "work in a copy",
		Origin:    steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-1979-admlock"},
		Isolation: &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	// The copy folder is known once the child id exists; the shim reads it
	// on every call, so writing it now scopes the hang to exactly the
	// copy-creation calls of this child.
	if err := os.WriteFile(copyFile, []byte(isolationCopyDir(home, "ws-1", res.SessionID)), 0o600); err != nil {
		t.Fatalf("name the copy folder for the git shim: %v", err)
	}

	dispatchErr := make(chan error, 1)
	go func() {
		_, err := l.Dispatch(context.Background(), res.SessionID, res.Generation)
		dispatchErr <- err
	}()
	// The hang is deterministic only once the shim child is running: wait
	// for its pid file before anything else contends with admission.
	if !w1hWaitFor(t, isoAdm1979Bound, "the copy creation reached the hung git command", func() bool {
		raw, readErr := os.ReadFile(pidFile)
		return readErr == nil && len(raw) > 0
	}) {
		t.Fatal("setup: the copy creation never reached the hung git command")
	}
	return al, provider, parentID, res.SessionID, dispatchErr
}

func TestIsolationCopyCreation1979_AdmissionLockNotHeld(t *testing.T) {
	al, provider, parentID, childID, dispatchErr := isoAdm1979HungChild(t)

	t.Run("ordinary message starts in another session", func(t *testing.T) {
		go func() {
			_, _ = al.ProcessDirectAs(context.Background(), testDefaultAgentID, "hello there", "iso-adm-1979-other")
		}()
		select {
		case <-provider.entered:
			// The ordinary message's turn started while the copy creation
			// hangs: admission did not hold the lock.
		case <-time.After(isoAdm1979Bound):
			t.Fatalf("an ordinary message in another session did not start within %s while an isolated copy creation hangs — the app-wide admission lock is held", isoAdm1979Bound)
		}
	})

	t.Run("stop ends the hanging attempt", func(t *testing.T) {
		lifecycle := al.GetSessionLifecycleStore()
		wakes := observeU1ParentNoticeWakes(t, al, parentID)
		stopping := make(chan error, 1)
		go func() {
			_, err := NewSteerCanceller(lifecycle).StopTurns(context.Background(), childID, w1hOwner("iso-adm-1979-owner"), false, al.SteerGenerationCancel)
			stopping <- err
		}()
		select {
		case err := <-stopping:
			if err != nil {
				t.Fatalf("StopTurns: %v", err)
			}
		case <-time.After(isoAdm1979Bound):
			t.Fatal("StopTurns did not return while the Git command hung")
		}
		select {
		case <-dispatchErr:
			// Dispatch can return before the Git command exits; its result is not the settlement witness.
		case <-time.After(isoAdm1979Bound):
			t.Fatal("Dispatch did not return")
		}
		if !w1hWaitFor(t, isoAdm1979Bound, "the stopped attempt has retired", func() bool {
			rec, err := lifecycle.Load(childID)
			if err != nil || rec.State != session.LifecycleStopped || al.getActiveTurnState(childID) != nil || al.steerAdmission().hasExecutionReservation(executionClaimFor1979(rec)) {
				return false
			}
			trs, err := lifecycle.ListStoppedTransitions(childID)
			return err == nil && len(trs) >= 1
		}) {
			t.Fatal("the hanging Git attempt did not retire with a landed Stop and a free place")
		}
		starts2486WaitLegacyRuns(t, al)
		starts2486CheckQuietStop(t, al, parentID, childID, wakes)
		// Slot released: a plain (non-isolated) child dispatches afterwards.
		l := NewSteerLauncher(al)
		res, err := l.Launch(context.Background(), steer.LaunchRequest{
			SteeringSessionID: parentID, TargetAgentID: testDefaultAgentID, Task: "plain child",
			Origin: steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-1979-admlock-plain"},
		})
		if err != nil {
			t.Fatalf("plain Launch after the attempt ended: %v", err)
		}
		if dr, dispatchErr2 := l.Dispatch(context.Background(), res.SessionID, res.Generation); dispatchErr2 != nil || dr.State != steer.DispatchRunning {
			t.Fatalf("plain Dispatch after the attempt ended = %+v, %v; want running (the slot must be released)", dr, dispatchErr2)
		}
	})
}

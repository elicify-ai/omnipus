//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-032: the goal's "has anything changed since the last look?" question
// asks the helper's copy. That look is limited to 10 seconds: when git hangs,
// the look stops and the answer is "could not be read", never "nothing
// changed"; it is logged once per goal, not on every 30-second sweep; and the
// sweep goes on to the next goal.
//
// Uses the fixture of isolation_goal_evidence_row17_test.go.

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// look1979Bound is the 10-second limit plus room for a loaded machine.
const look1979Bound = 20 * time.Second

type look1979Hang struct{ hits, gate string }

// look1979HangGit makes every git call that touches one of the named copies
// hang until the gate is opened. All other git calls run as usual.
func look1979HangGit(t *testing.T, sessionIDs ...string) look1979Hang {
	t.Helper()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatalf("find git: %v", err)
	}
	dir := t.TempDir()
	h := look1979Hang{hits: filepath.Join(dir, "hits"), gate: filepath.Join(dir, "open")}
	script := "#!/bin/sh\nfor id in " + strings.Join(sessionIDs, " ") + "; do\n" +
		"  case \"$* $PWD $GIT_DIR $GIT_WORK_TREE\" in\n" +
		"  *\"$id\"*) echo \"$id\" >> '" + h.hits + "'; while [ ! -e '" + h.gate + "' ]; do sleep 0.05; done; exit 128 ;;\n" +
		"  esac\ndone\nexec '" + realGit + "' \"$@\"\n"
	if werr := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0o755); werr != nil {
		t.Fatal(werr)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(h.open)
	return h
}

func (h look1979Hang) open() { _ = os.WriteFile(h.gate, nil, 0o644) }

func (h look1979Hang) seen(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(h.hits)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(data)
}

// look1979Within runs fn and fails when it does not return within limit; the
// hung git is then released so that nothing stays blocked.
func look1979Within(t *testing.T, h look1979Hang, limit time.Duration, what string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(limit):
		h.open()
		<-done
		t.Fatalf("%s did not return within %s with a git that hangs: the look has no time limit (FR-032)", what, limit)
	}
}

func TestIsolationGoalLook1979_HungGitIsStopped(t *testing.T) {
	t.Run("reminder_look_could_not_be_read", func(t *testing.T) {
		f := geRow17Loop(t)
		childID, _ := f.admitIsolatedChild(t)
		resetGoalTriggerStateForTest()
		h := look1979HangGit(t, childID)
		var err error
		look1979Within(t, h, look1979Bound, "the reminder's look", func() {
			_, err = f.al.reminderScopedDiff(childID, geRow17WSID)
		})
		if h.seen(t) == "" {
			t.Fatal("PRECONDITION: the look never ran git on the copy")
		}
		if err == nil {
			t.Error("a look that was stopped must be reported as could not be read, not as no change (FR-032)")
		}
	})
	t.Run("zero_output_look_is_not_nothing_changed", func(t *testing.T) {
		f := geRow17Loop(t)
		childID, _ := f.admitIsolatedChild(t)
		resetGoalTriggerStateForTest()
		h := look1979HangGit(t, childID)
		empty := true
		look1979Within(t, h, look1979Bound, "the zero-output look", func() {
			empty = f.al.resolveGoalScopedDiffEmpty(childID, geRow17WSID)
		})
		if h.seen(t) == "" {
			t.Fatal("PRECONDITION: the look never ran git on the copy")
		}
		if empty {
			t.Error("a look that was stopped answered \"nothing changed\" (FR-032)")
		}
	})
}

// look1979SecondChild admits a second helper with its own copy.
func look1979SecondChild(t *testing.T, f *geRow17Fixture) string {
	t.Helper()
	res, err := f.l.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: f.steerer,
		TargetAgentID:     testDefaultAgentID,
		Task:              "produce a second artifact in your copy",
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-look-second"},
		Isolation:         &steer.IsolationRequest{Repo: "work/proj"},
	})
	if err != nil {
		t.Fatalf("Launch of the second helper: %v", err)
	}
	if _, derr := f.l.Dispatch(context.Background(), res.SessionID, res.Generation); derr != nil {
		t.Fatalf("Dispatch of the second helper: %v", derr)
	}
	iso1979WaitTurn(t, f.al, res.SessionID)
	return res.SessionID
}

func TestIsolationGoalLook1979_SweepLogsOnceAndContinues(t *testing.T) {
	f := geRow17Loop(t)
	// Two goals whose looks both hang: whichever the sweep takes first, the
	// second one shows that the sweep went on.
	first, _ := f.admitIsolatedChild(t)
	ids := []string{first, look1979SecondChild(t, f)}
	resetGoalTriggerStateForTest()
	t.Cleanup(resetGoalTriggerStateForTest)
	for _, id := range ids {
		const intent = "Produce the artifact in your copy."
		goalID := armGoalRecord(t, id, intent, recordedGoalCriteria(intent), 0, time.Now().Add(-time.Hour))
		f.al.recordGoalRouting(id, goalID, "webchat", "chat-"+id, "agent:"+testDefaultAgentID+":session:"+id, testDefaultAgentID)
	}
	h := look1979HangGit(t, ids...)
	logPath := filepath.Join(t.TempDir(), "agent.log")
	if err := logger.EnableFileLogging(logPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(logger.DisableFileLogging)

	look1979Within(t, h, 2*look1979Bound, "the first sweep", func() { f.al.goalQuietWindowSettle(time.Now()) })
	for _, id := range ids {
		if !strings.Contains(h.seen(t), id) {
			t.Fatalf("the sweep did not look at the goal of %s (hits %q): it must go on to the next goal (FR-032)", id, h.seen(t))
		}
	}
	look1979Within(t, h, 2*look1979Bound, "the second sweep", func() { f.al.goalQuietWindowSettle(time.Now()) })
	logger.DisableFileLogging()

	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range ids {
		n := 0
		for _, line := range strings.Split(string(data), "\n") {
			if strings.Contains(line, id) && strings.Contains(line, "could not be read") {
				n++
			}
		}
		if n != 1 {
			t.Errorf("goal of %s: %d \"could not be read\" log lines after two sweeps, want exactly 1 (FR-032)", id, n)
		}
		if got := goalRecordForSession(t, id).ZeroOutputPushes; got != 0 {
			t.Errorf("goal of %s: a look that could not be read counted as %d unproductive reminders", id, got)
		}
	}
}

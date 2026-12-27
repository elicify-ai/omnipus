// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979, spec "delegation-isolated-workspace-spec.md" FR-025, scenario "A live
// descendant behind a stopped borrower keeps the copy" (TDD rows 11 and 39): a
// stopped helper of the helper does not hide the helper below it. While that
// lower helper still runs in the same copy, the end of the owning run does no
// check, no removal and no hand-over, keeps the copy and says that something
// is still running in it.
//
// Neither of the two leaves a background command, so only looking past the
// stopped helper can find the one that still runs.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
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
	efMiddleTask = "ef1979 middle helper work"
	efLowerTask  = "ef1979 lower helper work"
)

// efStopAboveALiveHelper builds two levels under the held helper: a helper of
// it that inherits the copy and is then stopped, and a helper of that one,
// which keeps running in the same copy until release is called.
func efStopAboveALiveHelper(t *testing.T, r *efRun) (lowerID string, release func()) {
	t.Helper()
	middleIn, lowerIn := make(chan struct{}), make(chan struct{})
	middleHold, lowerHold := make(chan struct{}), make(chan struct{})
	var middleEntered, lowerEntered, middleReleased, lowerReleased sync.Once
	releaseMiddle := func() { middleReleased.Do(func() { close(middleHold) }) }
	release = func() { lowerReleased.Do(func() { close(lowerHold) }) }
	t.Cleanup(releaseMiddle)
	t.Cleanup(release)

	lowerFolder := make(chan string, 1)
	var mu sync.Mutex
	lowerCalls := 0
	prev := r.f.prov.script
	r.f.prov.script = func(msgs []providers.Message, defs []providers.ToolDefinition) *providers.LLMResponse {
		asked := func(task string) bool {
			for _, m := range msgs {
				if m.Role == "user" && strings.Contains(m.Content, task) {
					return true
				}
			}
			return false
		}
		switch {
		case len(defs) > 0 && asked(efLowerTask):
			mu.Lock()
			lowerCalls++
			n := lowerCalls
			mu.Unlock()
			if n == 1 {
				args := map[string]any{"action": "run", "command": "pwd"}
				raw, err := json.Marshal(args)
				if err != nil {
					panic(err)
				}
				return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
					ID: "ef1979-lower-1", Type: "function", Name: "bash", Arguments: args,
					Function: &providers.FunctionCall{Name: "bash", Arguments: string(raw)},
				}}}
			}
			for _, m := range msgs {
				if m.Role == "tool" {
					select {
					case lowerFolder <- m.Content:
					default:
					}
				}
			}
			lowerEntered.Do(func() { close(lowerIn) })
			<-lowerHold
			return &providers.LLMResponse{Content: "ef1979 lower helper done"}
		case len(defs) > 0 && asked(efMiddleTask):
			middleEntered.Do(func() { close(middleIn) })
			<-middleHold
			return &providers.LLMResponse{Content: "ef1979 middle helper done"}
		}
		return prev(msgs, defs)
	}

	start := func(parent, task, callID string, entered <-chan struct{}) string {
		t.Helper()
		res, err := r.f.l.Launch(context.Background(), steer.LaunchRequest{
			SteeringSessionID: parent,
			TargetAgentID:     testDefaultAgentID,
			Task:              task,
			Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: callID},
		})
		if err != nil {
			t.Fatalf("Launch %s: %v", callID, err)
		}
		dr, dispatchErr := r.f.l.Dispatch(context.Background(), res.SessionID, res.Generation)
		if dispatchErr != nil || dr.State != steer.DispatchRunning {
			t.Fatalf("Dispatch %s = %+v, %v; want running", callID, dr, dispatchErr)
		}
		select {
		case <-entered:
		case <-time.After(30 * time.Second):
			t.Fatalf("PRECONDITION: the helper of %s never reached its model", callID)
		}
		return res.SessionID
	}
	middleID := start(r.childID, efMiddleTask, "call-ef1979-middle", middleIn)
	lowerID = start(middleID, efLowerTask, "call-ef1979-lower", lowerIn)
	select {
	case out := <-lowerFolder:
		if !strings.Contains(out, r.copyDir) {
			t.Fatalf("PRECONDITION: the lower helper does not work in the helper's copy %s: %q", r.copyDir, out)
		}
	default:
		t.Fatal("PRECONDITION: no result of the lower helper's folder command")
	}

	if _, err := r.al.StopSession(context.Background(), StopRequest{SessionID: middleID, By: w1hOwner("ef1979-owner")}); err != nil {
		t.Fatalf("StopSession(middle helper): %v", err)
	}
	releaseMiddle()
	efWait(t, "the middle helper's stop", 20*time.Second, func() bool {
		rec, err := r.al.GetSessionLifecycleStore().Load(middleID)
		return err == nil && rec.State == session.LifecycleStopped
	})
	for _, id := range []string{middleID, lowerID} {
		if n := tools.GetSharedSessionManager().CountRunningBackgroundCommands(id); n != 0 {
			t.Fatalf("PRECONDITION: helper %s has %d background commands, want none", id, n)
		}
	}
	if !efHelperRuns(t, r.al, lowerID) {
		t.Fatal("PRECONDITION: the lower helper is not running after the stop above it")
	}
	return lowerID, release
}

// efHelperRuns reports whether the helper's record says running and its turn
// is alive.
func efHelperRuns(t *testing.T, al *AgentLoop, id string) bool {
	t.Helper()
	rec, err := al.GetSessionLifecycleStore().Load(id)
	if err != nil {
		t.Fatalf("Load(%s): %v", id, err)
	}
	turn := al.getActiveTurnState(id)
	return rec.State == session.LifecycleRunning && turn != nil && turn.IsAlive()
}

func TestIsolationRunEnd_LiveHelperBelowAStoppedHelperBlocksRemovalAndHandover(t *testing.T) {
	for _, tc := range efCopyStates {
		t.Run("still running/"+tc.name, func(t *testing.T) {
			f := geRow17Loop(t)
			r := efStart(t, f, "")
			lowerID, _ := efStopAboveALiveHelper(t, r)
			if tc.changed {
				efCommitInCopy(t, r.copyDir)
			}
			// The copy check lists the folder's files with git; count those calls.
			checks := efWrapGit(t, "ls-files", "count")
			r.finish(t)

			text := efInboxText(t, f.al, f.steerer)
			efAssertStillInUse(t, f, r, text)
			if n := checks.count(t); n != 0 {
				t.Errorf("the copy was checked while a helper still runs in it: %d git ls-files calls", n)
			}
			if efSourceHasBranch(t, f.proj, r.branch()) {
				t.Errorf("the branch was handed over while a helper still runs in the copy")
			}
			if strings.Contains(text, efRemovedClaim) {
				t.Errorf("a removal is claimed: %s", text)
			}
			if !efHelperRuns(t, f.al, lowerID) {
				t.Errorf("the lower helper no longer runs after the owning run's end")
			}
		})

		// Control: the same two levels with nothing left running releases the
		// copy, so the stopped helper alone does not hold it.
		t.Run("all gone/"+tc.name, func(t *testing.T) {
			f := geRow17Loop(t)
			r := efStart(t, f, "")
			lowerID, release := efStopAboveALiveHelper(t, r)
			release()
			efWait(t, "the lower helper's end", 30*time.Second, func() bool {
				rec, err := f.al.GetSessionLifecycleStore().Load(lowerID)
				return err == nil && rec.Terminal()
			})
			if tc.changed {
				efCommitInCopy(t, r.copyDir)
			}
			checks := efWrapGit(t, "ls-files", "count")
			r.finish(t)

			text := efInboxText(t, f.al, f.steerer)
			if strings.Contains(text, efInUseText) {
				t.Errorf("the copy is reported as in use with nothing running: %s", text)
			}
			if tc.changed {
				if !efSourceHasBranch(t, f.proj, r.branch()) {
					t.Errorf("the changed copy was not handed over: %s", text)
				}
				return
			}
			if _, err := os.Lstat(r.copyDir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the clean copy was not removed (%v): %s", err, text)
			}
			// The count of zero above means something only if this count is not.
			if checks.count(t) == 0 {
				t.Errorf("no git ls-files call was counted during a check that ran")
			}
		})
	}
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-029: the copy is checked before EVERY turn, not only at admission.
//
// Case covered: a helper that is still running but has no turn in flight (it
// waits for its own helper) gets a new message, so the message is taken by a
// NEW turn that starts after the earlier one ended. Not covered: a message
// that arrives while a turn is running may join that turn, which starts no new
// turn and therefore no new check.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestIsolationTurnCheck1979_NewMessageToRunningHelperIsRefusedWhenCopyUnsafe(t *testing.T) {
	f := geRow17Loop(t)
	r := efStart(t, f, "")
	pwWireRuntime(t, f.al)
	runCtx, stopRun := context.WithCancel(context.Background())
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		_ = f.al.Run(runCtx)
	}()
	t.Cleanup(func() {
		stopRun()
		<-runDone
	})
	_, releaseHelper := efBorrow(t, r, "47.197907")

	close(r.release)
	iso1979WaitTurn(t, f.al, r.childID)
	if rec := r.record(t); rec.Terminal() || f.al.getActiveTurnState(r.childID) != nil {
		t.Fatalf("PRECONDITION: want a running helper between turns, got state %q, turn active %v",
			rec.State, f.al.getActiveTurnState(r.childID) != nil)
	}

	// The copy stops being a plain copy of its own.
	alternates := filepath.Join(r.copyDir, ".git", "objects", "info", "alternates")
	if err := os.MkdirAll(filepath.Dir(alternates), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(alternates, []byte(filepath.Join(f.proj+"-other", ".git", "objects")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Count the helper's own model calls from here on: a refused turn has none.
	previous := f.prov.script
	var childCalls atomic.Int32
	f.prov.script = func(msgs []providers.Message, defs []providers.ToolDefinition) *providers.LLMResponse {
		child, other := false, false
		for _, m := range msgs {
			if m.Role == "user" && strings.Contains(m.Content, efBorrowerTask) {
				other = true
			}
			if strings.Contains(m.Content, efRunTask) {
				child = true
			}
		}
		if child && !other && len(defs) > 0 {
			childCalls.Add(1)
		}
		return previous(msgs, defs)
	}

	ctx := tools.WithTranscriptSessionID(context.Background(), f.steerer)
	sent := delegateToolFor(t, f.al).Execute(ctx, map[string]any{
		"action": "steer", "session_id": r.childID, "text": "ef1979 next instruction",
	})
	if sent.IsError {
		t.Fatalf("PRECONDITION: the new message was not accepted: %s", sent.ForLLM)
	}

	// Spec, "Turn text (no helper work starts)". The reason is the observed
	// failure and is not fixed by the spec.
	opening := "The helper's turn was refused: its isolated copy at " + r.copyDir + " could not be checked safely ("
	closing := "). The copy stays at " + r.copyDir + ". Delegate new work instead."
	refused := func() bool {
		for _, text := range efInboxStrings(t, f.al, f.steerer) {
			at := strings.Index(text, opening)
			if at >= 0 && strings.Index(text[at:], closing) > len(opening) {
				return true
			}
		}
		return false
	}
	waitRefusal := func(limit time.Duration) {
		for deadline := time.Now().Add(limit); !refused() && time.Now().Before(deadline); {
			time.Sleep(50 * time.Millisecond)
		}
	}
	// The message may start the turn at once, or with the own helper's result.
	waitRefusal(5 * time.Second)
	releaseHelper()
	waitRefusal(30 * time.Second)

	if !refused() {
		rec := r.record(t)
		t.Errorf("the parent got no turn refusal %q...%q (helper state %q, generation %d): %s",
			opening, closing, rec.State, rec.Generation, efInboxText(t, f.al, f.steerer))
	}
	if n := childCalls.Load(); n != 0 {
		t.Errorf("the helper's model was called %d time(s) for a turn in an unsafe copy", n)
	}
	if _, err := os.Stat(alternates); err != nil {
		t.Errorf("the copy must stay as it is: %v", err)
	}
	if rec := r.record(t); rec.Isolation == nil || !rec.Isolation.Bound() || rec.Isolation.Path != r.copyDir || rec.Isolation.PartlyRemoved {
		t.Errorf("isolation after the refusal = %+v, want the binding unchanged", rec.Isolation)
	}
	if efSourceHasBranch(t, f.proj, r.branch()) {
		t.Errorf("the project gained branch %s from an unsafe copy", r.branch())
	}
}

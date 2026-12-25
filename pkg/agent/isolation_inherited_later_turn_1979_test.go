//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979, spec "delegation-isolated-workspace-spec.md" FR-011 and FR-029, the
// turn text and acceptance scenario 7: a helper that works in its owner's copy
// (it has none of its own) has that copy checked before every turn. An earlier
// successful check is not proof for a later turn.
//
// The helper first runs a command in the intact copy and then waits for its
// own helper. The copy's .git is then replaced by a link, and the result of its
// own helper starts its next turn. That turn is refused: no model call, no tool
// run, nothing written, and the copy stays.

import (
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// later1979Shell is a model answer that runs one shell command.
func later1979Shell(callID, command string) *providers.LLMResponse {
	args := map[string]any{"action": "run", "command": command}
	raw, err := json.Marshal(args)
	if err != nil {
		panic(err)
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: callID, Type: "function", Name: "bash", Arguments: args,
		Function: &providers.FunctionCall{Name: "bash", Arguments: string(raw)},
	}}}
}

// later1979ToolRuns counts the tool runs started since it was last called.
func later1979ToolRuns(sub EventSubscription) (n int) {
	for {
		select {
		case ev, open := <-sub.C:
			if !open {
				return n
			}
			if ev.Kind == EventKindToolExecStart {
				n++
			}
		default:
			return n
		}
	}
}

func later1979Await(t *testing.T, what string, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(30 * time.Second):
		t.Fatalf("PRECONDITION: %s did not happen within 30 s", what)
	}
}

// later1979Written returns every file called name below the roots.
func later1979Written(t *testing.T, name string, roots ...string) []string {
	t.Helper()
	var found []string
	for _, root := range roots {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.Name() == name {
				found = append(found, p)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("look for %s under %s: %v", name, root, err)
		}
	}
	return found
}

func TestIsolationRefusalMatrix1979_InheritedLaterTurn(t *testing.T) {
	const ownHelperTask = "refusal1979 work handed on by the inheriting helper"

	secondIn, ownIn := make(chan struct{}), make(chan struct{})
	secondHold, ownHold := make(chan struct{}), make(chan struct{})
	releaseSecond := sync.OnceFunc(func() { close(secondHold) })
	releaseOwn := sync.OnceFunc(func() { close(ownHold) })
	ownEntered := sync.OnceFunc(func() { close(ownIn) })
	var innerCalls atomic.Int32
	// What the tool told the helper in its first turn.
	toolSaid := make(chan string, 1)

	model := &geRow17Provider{script: func(msgs []providers.Message, defs []providers.ToolDefinition) *providers.LLMResponse {
		if len(defs) == 0 {
			return nil
		}
		// A session's history starts with its own task.
		task := ""
		for _, m := range msgs {
			if m.Role != "user" {
				continue
			}
			if strings.Contains(m.Content, refusal1979InnerTask) {
				task = refusal1979InnerTask
				break
			}
			if strings.Contains(m.Content, ownHelperTask) {
				task = ownHelperTask
				break
			}
		}
		switch task {
		case refusal1979InnerTask:
			switch innerCalls.Add(1) {
			case 1:
				return later1979Shell("later1979-1", "echo turn-one > turn-one.txt")
			case 2:
				for _, m := range msgs {
					if m.Role == "tool" {
						select {
						case toolSaid <- m.Content:
						default:
						}
					}
				}
				close(secondIn)
				<-secondHold
				return &providers.LLMResponse{Content: "waiting for my own helper"}
			case 3:
				// Reached only when the later turn is not refused.
				return later1979Shell("later1979-2", "echo turn-two > turn-two.txt")
			}
		case ownHelperTask:
			ownEntered()
			<-ownHold
			return &providers.LLMResponse{Content: "own helper done"}
		}
		return nil
	}}

	f := newRefusal1979Tree(t)
	// Registered after the loop's cleanup, so held calls are let go first.
	t.Cleanup(releaseSecond)
	t.Cleanup(releaseOwn)
	// The owner is held in its first call; only later calls use this model.
	inst, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("setup: test agent is not registered")
	}
	inst.Provider = model
	// The agent may run shell commands, so the helper's commands really run.
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{
		"bash": config.ToolPolicyAllow,
	}})
	runs := f.al.SubscribeEvents(1024)
	t.Cleanup(func() { f.al.UnsubscribeEvents(runs.ID) })

	// First turn, in the intact copy.
	inner := refusal1979Delegate(t, f.al, f.helper.id, refusal1979InnerTask, nil)
	refusal1979Dispatch(t, inner)
	later1979Await(t, "the inheriting helper's command", secondIn)
	if _, err := os.Stat(filepath.Join(f.copyDir, "turn-one.txt")); err != nil {
		said := "(no tool result)"
		select {
		case said = <-toolSaid:
		default:
		}
		t.Fatalf("PRECONDITION: the first command did not run in the owner's copy: %v; written at %v; tool result: %s",
			err, later1979Written(t, "turn-one.txt", omnipusHome()), said)
	}
	own := refusal1979Delegate(t, f.al, inner.id, ownHelperTask, nil)
	refusal1979Dispatch(t, own)
	later1979Await(t, "the start of its own helper", ownIn)
	releaseSecond()
	iso1979WaitTurn(t, f.al, inner.id)
	rec, err := f.al.GetSessionLifecycleStore().Load(inner.id)
	if err != nil || rec.Terminal() || f.al.getActiveTurnState(inner.id) != nil {
		t.Fatalf("PRECONDITION: want the inheriting helper running between turns, got %+v, %v", rec, err)
	}
	if n := innerCalls.Load(); n != 2 {
		t.Fatalf("PRECONDITION: %d model calls in the first turn, want 2", n)
	}
	if n := later1979ToolRuns(runs); n != 1 {
		t.Fatalf("PRECONDITION: %d tool runs counted in the first turn, want 1", n)
	}

	// The copy stops being safe: its .git is now a link.
	gitDir := filepath.Join(f.copyDir, ".git")
	if err := os.Rename(gitDir, gitDir+"-real"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(gitDir+"-real", gitDir); err != nil {
		t.Fatal(err)
	}
	shared := runEnd1979Files(t, f.proj)
	was := refusal1979Capture(t, f.al, f.helper.id, f.copyDir, f.proj)

	// Its own helper's result starts the next turn.
	releaseOwn()
	texts := func() []string { return runEnd1979ParentTexts(t, inner) }
	refusal1979Await(t, f.copyDir, texts, func() bool { return innerCalls.Load() > 2 })
	iso1979WaitTurn(t, f.al, inner.id)
	refusal1979Messages(t, texts(), f.copyDir, "its .git folder is a link", "")

	if n := innerCalls.Load(); n != 2 {
		t.Errorf("the model was called %d times, want only the 2 calls of the first turn", n)
	}
	if n := later1979ToolRuns(runs); n != 0 {
		t.Errorf("%d tool runs in the refused turn, want none", n)
	}
	if !maps.Equal(shared, runEnd1979Files(t, f.proj)) {
		t.Errorf("the shared project folder %s changed", f.proj)
	}
	if found := later1979Written(t, "turn-two.txt", omnipusHome(), f.proj, f.copyDir); len(found) > 0 {
		t.Errorf("the refused turn wrote %v", found)
	}
	refusal1979CheckKept(t, f.al, f.helper.id, f.copyDir, f.proj, was)
}

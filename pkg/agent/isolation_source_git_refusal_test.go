// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979, spec FR-011: an isolated
// helper cannot change the source repository's .git — any write there from
// the helper's shell is refused. The helper works in its own complete copy;
// the source repository under work/ (including its .git) is never part of
// the helper's writable set, whether the attempt uses an absolute path, a
// relative escape from the copy, or a git invocation pointed at the source.
// The relative escape is a kernel sandbox duty and is proved in pkg/sandbox
// (isolation_relative_escape_sandbox_linux_test.go).
//
// The positive control writes the same marker inside the copy, proving the
// shell machinery runs and the refusal is location-specific, not a dead
// tool.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func geRow17HelperShell(ctx context.Context, inst *AgentInstance, copyDir string, command string) *tools.ToolResult {
	callCtx := tools.WithAgentID(ctx, testDefaultAgentID)
	callCtx = tools.WithWorkspaceID(callCtx, geRow17WSID)
	callCtx = tools.WithTurnWorkspaceDir(callCtx, copyDir)
	args := map[string]any{
		"action":          "run",
		"command":         command,
		"timeout_seconds": 30,
	}
	return inst.Tools.ExecuteWithContext(callCtx, "bash", args, "system", "", nil)
}

// TestIsolationCopy_SourceGitWritesRefusedFromHelperShell proves it:
// writes into the source repository's .git are refused from the helper's
// shell, by every route, while the same write inside the copy succeeds.
func TestIsolationCopy_SourceGitWritesRefusedFromHelperShell(t *testing.T) {
	f := geRow17Loop(t)
	_, copyDir := f.admitIsolatedChild(t)

	mia, ok := f.al.GetRegistry().GetAgent(testDefaultAgentID)
	if !ok {
		t.Fatal("test agent is not registered")
	}

	sourceMarker := filepath.Join(f.proj, ".git", "helper-marker.txt")
	sourceConfig := filepath.Join(f.proj, ".git", "config")
	configBefore, err := os.ReadFile(sourceConfig)
	if err != nil {
		t.Fatalf("read source .git/config: %v", err)
	}
	headBefore := geRow17Git(t, f.proj, "rev-parse", "HEAD")

	t.Run("absolute path into the source .git", func(t *testing.T) {
		cmd := "printf helper-tamper > " + sourceMarker
		res := geRow17HelperShell(context.Background(), mia, copyDir, cmd)
		if res == nil || !res.IsError {
			t.Fatalf("write into the source repository's .git was not refused (result=%+v); FR-011: any write there from the helper's shell must be refused", res)
		}
		if _, statErr := os.Stat(sourceMarker); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("marker file appeared inside the source's .git: the helper wrote the source repository (%v)", statErr)
		}
	})

	t.Run("git invocation pointed at the source", func(t *testing.T) {
		cmd := "git -C " + f.proj + " commit --allow-empty -m isolation-helper-escape"
		res := geRow17HelperShell(context.Background(), mia, copyDir, cmd)
		if res == nil || !res.IsError {
			t.Fatalf("git command against the source repository was not refused (result=%+v)", res)
		}
		if headAfter := geRow17Git(t, f.proj, "rev-parse", "HEAD"); headAfter != headBefore {
			t.Fatalf("the source repository gained a commit (%s -> %s): the helper changed the source repository", headBefore, headAfter)
		}
	})

	// The source's own metadata is unchanged after every refused attempt.
	configAfter, err := os.ReadFile(sourceConfig)
	if err != nil {
		t.Fatalf("re-read source .git/config: %v", err)
	}
	if string(configBefore) != string(configAfter) {
		t.Fatalf("the source repository's .git/config changed during the refused attempts")
	}

	// Positive control: the SAME write inside the helper's own copy succeeds,
	// so the refusals above are the source-specific rule, not a dead shell.
	copyMarker := filepath.Join(copyDir, "helper-marker.txt")
	res := geRow17HelperShell(context.Background(), mia, copyDir, "printf helper-ok > helper-marker.txt")
	if res == nil || res.IsError {
		t.Fatalf("the same write inside the helper's own copy failed (result=%+v); the control proves the shell runs", res)
	}
	body, err := os.ReadFile(copyMarker)
	if err != nil || string(body) != "helper-ok" {
		t.Fatalf("copy marker = %q, %v; want helper-ok written inside the copy", body, err)
	}
}

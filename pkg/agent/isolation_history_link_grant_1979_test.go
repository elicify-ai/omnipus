//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 the turn of a helper in a copy gets read access to the project's
// objects folder, and only when the copy passed its check: a refused turn
// gets none (spec "delegation-isolated-workspace-spec.md" FR-029 as amended).

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// historyLink1979TurnRoot puts the helper's copy c onto a turn context, with
// the check every turn gets.
func historyLink1979TurnRoot(t *testing.T, c session.IsolationCopy) (context.Context, error) {
	t.Helper()
	al, _ := newSteerAL(t)
	rec := &session.LifecycleRecord{
		SessionID: historyLink1979Session, Generation: 1, State: session.LifecycleRunning,
		OwnerScopeKind: session.OwnerScopeHuman, WorkspaceID: "ws-1", AgentID: testDefaultAgentID, Isolation: &c,
	}
	if err := al.GetSessionLifecycleStore().Persist(rec); err != nil {
		t.Fatalf("setup: seed: %v", err)
	}
	return al.withIsolationTurnRoot(context.Background(), rec)
}

func TestIsolationHistoryLink1979_ReadAccessOnlyForACheckedCopy(t *testing.T) {
	t.Run("checked_copy", func(t *testing.T) {
		c, _ := historyLink1979Copy(t)
		want := historyLink1979ProjectObjects(t, c.SourceRepo)

		ctx, err := historyLink1979TurnRoot(t, c)
		if err != nil {
			t.Fatalf("setup: the turn was refused: %v", err)
		}

		got := tools.IsolationProjectObjectsDir(ctx)
		if resolved, resolveErr := filepath.EvalSymlinks(got); resolveErr != nil || resolved != want {
			t.Errorf("the turn may read %q (%v), want the project's objects folder %q", got, resolveErr, want)
		}
	})
	for _, row := range []struct {
		name  string
		spoil func(t *testing.T, c session.IsolationCopy)
	}{
		{"changed_link", func(t *testing.T, c session.IsolationCopy) {
			gitdir1979Write(t, historyLink1979File(c.Path), historyLink1979Other(t, c.SourceRepo)+"\n")
		}},
		{"objects_folder_is_a_link", func(t *testing.T, c session.IsolationCopy) {
			historyLink1979LinkObjects(t, c.SourceRepo)
		}},
		{"moved_project", func(t *testing.T, c session.IsolationCopy) {
			if err := os.Rename(c.SourceRepo, c.SourceRepo+"-moved"); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(row.name, func(t *testing.T) {
			c, _ := historyLink1979Copy(t)
			row.spoil(t, c)

			ctx, err := historyLink1979TurnRoot(t, c)
			if err == nil {
				t.Fatal("the turn was accepted in a copy that cannot be used")
			}

			if got := tools.IsolationProjectObjectsDir(ctx); got != "" {
				t.Errorf("a refused turn may read %q, want nothing", got)
			}
		})
	}
}

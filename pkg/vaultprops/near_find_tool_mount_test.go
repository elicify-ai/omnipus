// Omnipus — a near question through the REAL tool over a REAL mounted vault.
//
// The unit tests around the walk control their own stores; this file is the
// reachability half: notes written to an on-disk collection, both indexes
// synced the way the app syncs them, and the question asked through
// FindTool.Execute the way an agent asks it. It covers a subfolder and its
// neighbouring folder — edges cross both — and a zero-byte note as the near
// anchor: a note with no bytes is still a real note, and near must answer it
// by name, not refuse it.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package vaultprops

import (
	"context"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/stretchr/testify/require"
)

// mountNearVault builds the on-disk vault and leaves both indexes current.
func mountNearVault(t *testing.T) (string, string) {
	t.Helper()
	home := f9Home(t)
	ws := f9Workspace(t, home)

	col, err := knowledge.CreateInWorkspace(home, ws, "kb", knowledge.Marker{DisplayName: "KB"})
	require.NoError(t, err)
	root := col.Root()

	f9Note(t, root, "sub/Anchor.md", "---\nrelated: \"[[Sub Header]]\"\n---\n\nthe anchor walks to [[Sub Neighbour]] and across the folder boundary to [[Far Neighbour]].\n")
	f9Note(t, root, "sub/Sub Neighbour.md", "the neighbour, quiet tonight.\n")
	f9Note(t, root, "sub/Sub Header.md", "the header target, quiet tonight.\n")
	f9Note(t, root, "other/Far Neighbour.md", "the far neighbour, in the neighbouring folder.\n")
	f9Note(t, root, "sub/Empty [draft].md", "")

	ix, err := knowledge.OpenIndex(home, root)
	require.NoError(t, err)
	_, err = knowledge.SyncTracked(context.Background(), ix,
		knowledge.SharedProgressTracker(root), knowledge.SyncOptions{})
	require.NoError(t, err)
	require.NoError(t, ix.Close())
	_, err = Sync(context.Background(), home, root, SyncOptions{})
	require.NoError(t, err)
	return home, ws
}

func TestFindTool_NearWalksAMountedVaultEndToEnd(t *testing.T) {
	home, ws := mountNearVault(t)
	findTool := NewFindTool(home)

	t.Run("a near over a subfolder with a neighbouring folder", func(t *testing.T) {
		res := findTool.Execute(f9Ctx("mia", ws), map[string]any{"near": "sub/Anchor.md", "hops": 1})
		require.NotNil(t, res)
		if res.IsError {
			t.Fatalf("a near over a mounted vault refused; the agent's own question must answer:\n%s", res.ForLLM)
		}
		for _, want := range []string{
			"sub/Anchor.md", "sub/Sub Neighbour.md", "sub/Sub Header.md", "other/Far Neighbour.md",
		} {
			if !strings.Contains(res.ForLLM, want) {
				t.Fatalf("the near answer does not name %s — one hop from the anchor must reach the body "+
					"link, the header-field link and the neighbour folder alike; got:\n%s", want, res.ForLLM)
			}
		}
	})

	t.Run("a zero-byte note is a legal near anchor", func(t *testing.T) {
		res := findTool.Execute(f9Ctx("mia", ws), map[string]any{"near": "sub/Empty [draft].md", "hops": 1})
		require.NotNil(t, res)
		if res.IsError {
			t.Fatalf("a zero-byte note refused as a near anchor — a note with no bytes is still a real "+
				"note the walk must answer by name; got:\n%s", res.ForLLM)
		}
		if !strings.Contains(res.ForLLM, "sub/Empty [draft].md") {
			t.Fatalf("the near answer does not name the zero-byte start note itself (hop 0):\n%s", res.ForLLM)
		}
		if strings.Contains(res.ForLLM, "sub/Anchor.md") {
			t.Fatalf("the zero-byte note carries no links, yet the answer names other notes:\n%s", res.ForLLM)
		}
	})
}

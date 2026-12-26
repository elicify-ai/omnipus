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

// renderedRowPaths reads the row identities out of the compact text the tool
// hands the model. Each row line starts with its identity (for a plain note,
// its path), padded, then two spaces and the title; the QUERY line above and
// any note text are not rows. Reading the rows this way — rather than searching
// the whole answer for a path — is the point: the near path echoed in QUERY
// would otherwise count as a hit even when no row came back.
func renderedRowPaths(t *testing.T, text string) []string {
	t.Helper()
	lines := strings.Split(text, "\n")
	// render.go's writeHeader writes non-empty lines, then writeRows opens the
	// row block with one blank line.
	start := 0
	for start < len(lines) && lines[start] != "" {
		start++
	}
	if start == len(lines) {
		t.Fatalf("no blank line separates the header from a row block in:\n%s", text)
	}
	var paths []string
	for _, line := range lines[start+1:] {
		if line == "" || strings.HasPrefix(line, "TOTALS: ") || line == "GROUPS" ||
			strings.HasPrefix(line, "PLAN ") || strings.HasPrefix(line, "PROBLEMS (") ||
			line == "NEXT" || strings.HasPrefix(line, "… ") {
			break
		}
		end := strings.Index(line, "  ")
		if end < 0 {
			paths = append(paths, strings.TrimRight(line, " "))
			continue
		}
		paths = append(paths, line[:end])
	}
	return paths
}

// requireCompleteRows demands that the answer reports itself complete and that
// its row set is EXACTLY want — every wanted path once, and no extra row. A
// path that appears only in QUERY or in a note's text is not a row.
func requireCompleteRows(t *testing.T, text string, want []string) {
	t.Helper()
	verdict, _, _ := strings.Cut(text, "\n")
	if !strings.HasPrefix(verdict, "COMPLETE: yes") {
		t.Fatalf("the answer does not report itself complete (first line = %q):\n%s", verdict, text)
	}
	if strings.Contains(verdict, "more: cursor") {
		t.Fatalf("the complete verdict still carries a cursor — the answer is only partial: %q", verdict)
	}
	got := renderedRowPaths(t, text)
	seen := make(map[string]int, len(got))
	for _, p := range got {
		seen[p]++
	}
	inWant := make(map[string]bool, len(want))
	for _, w := range want {
		inWant[w] = true
		if seen[w] == 0 {
			t.Fatalf("the row set does not name %q as a row path — one hop from the anchor must reach the "+
				"body link, the header-field link and the neighbour folder alike; rows seen: %v\nfull answer:\n%s",
				w, got, text)
		}
	}
	for p, n := range seen {
		if !inWant[p] {
			t.Fatalf("the row set carries %q, which is not one of the %d expected rows %v — a path in the "+
				"QUERY text or in a note is not a hit; rows seen: %v\nfull answer:\n%s",
				p, len(want), want, got, text)
		}
		if n != 1 {
			t.Fatalf("row path %q appears %d times, want once; rows seen: %v\nfull answer:\n%s", p, n, got, text)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("the row set has %d rows %v, want exactly %d %v\nfull answer:\n%s", len(got), got, len(want), want, text)
	}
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
		// Exactly the anchor and its three one-hop neighbours. The zero-byte
		// sub/Empty [draft].md note is linked from nowhere, so it must not be a
		// row, and sub/Anchor.md echoed in the QUERY line alone is not enough.
		requireCompleteRows(t, res.ForLLM, []string{
			"sub/Anchor.md", "sub/Sub Neighbour.md", "sub/Sub Header.md", "other/Far Neighbour.md",
		})
	})

	t.Run("a zero-byte note is a legal near anchor", func(t *testing.T) {
		res := findTool.Execute(f9Ctx("mia", ws), map[string]any{"near": "sub/Empty [draft].md", "hops": 1})
		require.NotNil(t, res)
		if res.IsError {
			t.Fatalf("a zero-byte note refused as a near anchor — a note with no bytes is still a real "+
				"note the walk must answer by name; got:\n%s", res.ForLLM)
		}
		// Exactly the zero-byte start note itself (hop 0) — the anchor has no
		// links, so no other note is a row, and the path echoed in QUERY does
		// not by itself count as the row.
		requireCompleteRows(t, res.ForLLM, []string{"sub/Empty [draft].md"})
	})
}

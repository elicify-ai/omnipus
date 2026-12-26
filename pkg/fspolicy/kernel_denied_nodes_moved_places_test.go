// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package fspolicy

// The pure-function half of the move: with the workspace
// env and the per-turn document cache at their MOVED places —
//
//	<home>/toolchains/environment/local/<key>/env
//	<home>/cache/documents/<key>
//
// — nothing runtime-owned sits below the working folder any more, so the
// working folder drops OFF the denied-node list by itself ("no stopAt, no
// special case per operating system"). These rows call only the pure
// functions, so the same lists hold on Linux and macOS alike; nothing here
// needs a Mac to run.
//
// The expected lists are exact: the functions are pure, so every case pins
// the full returned slice, in order. A mirror row pins today's in-work shape
// (the working folder ON the list) — the instrument proof that these rows
// can see the difference the move makes.

import (
	"path/filepath"
	"reflect"
	"testing"
)

func movedNodesFixture(t *testing.T) (home, work string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home = filepath.Join(base, "data")
	work = filepath.Join(home, "workspaces", "w1", "work")
	return home, work
}

func assertMovedNodeList(t *testing.T, got, want []string) {
	t.Helper()
	if reflect.DeepEqual(got, want) {
		return
	}
	t.Fatalf("denied nodes mismatch\n want: %q\n  got: %q", want, got)
}

// With both runtime places moved out of the working folder, the working
// folder itself is NOT a never-granted node: the expanded rules grant it
// wholesale (write included), so a shell can create entries at its top. The
// exact list still carries every chain directory of the two new branch
// roots — including toolchains/environment/local itself, which is therefore
// never granted wholesale: no grant on local/.
func TestKernelDeniedNodesFor_MovedPlacesLeaveWorkOffTheList(t *testing.T) {
	home, work := movedNodesFixture(t)
	envRoot := filepath.Join(home, "toolchains", "environment", "local", "workspaces", "w1", "work", "env")
	docCache := filepath.Join(home, "cache", "documents", "workspaces", "w1", "work")

	got := KernelDeniedNodesFor(home, work, envRoot, docCache)

	assertMovedNodeList(t, got, []string{
		home,
		filepath.Join(home, "workspaces"),
		filepath.Join(home, "workspaces", "w1"),
		// env branch chain, stopping before its root.
		filepath.Join(home, "toolchains"),
		filepath.Join(home, "toolchains", "environment"),
		filepath.Join(home, "toolchains", "environment", "local"),
		filepath.Join(home, "toolchains", "environment", "local", "workspaces"),
		filepath.Join(home, "toolchains", "environment", "local", "workspaces", "w1"),
		filepath.Join(home, "toolchains", "environment", "local", "workspaces", "w1", "work"),
		// document-cache branch chain, stopping before its root.
		filepath.Join(home, "cache"),
		filepath.Join(home, "cache", "documents"),
		filepath.Join(home, "cache", "documents", "workspaces"),
		filepath.Join(home, "cache", "documents", "workspaces", "w1"),
	})
	for _, node := range got {
		if node == work {
			t.Fatalf("the working folder %q is on the denied-node list; with the runtime places moved out "+
				"it must drop off by itself", work)
		}
	}
}

// Mirror row (the instrument): with TODAY's in-work places — the workspace
// env under <work>/.omnipus/env and the cache at
// <work>/.omnipus-document-cache — the working folder IS on the list, which
// is exactly why a shell cannot create entries at its top. Pinning it keeps
// the mechanism honest across the move.
func TestKernelDeniedNodesFor_OldInWorkPlacesPutWorkOnTheList(t *testing.T) {
	home, work := movedNodesFixture(t)
	oldEnvRoot := filepath.Join(work, ".omnipus", "env")
	oldCache := filepath.Join(work, ".omnipus-document-cache")

	got := KernelDeniedNodesFor(home, work, oldEnvRoot, oldCache)

	assertMovedNodeList(t, got, []string{
		home,
		filepath.Join(home, "workspaces"),
		filepath.Join(home, "workspaces", "w1"),
		work, // today: the working folder itself is a never-granted node
		filepath.Join(work, ".omnipus"),
	})
}

// Every <key> shape this change covers is accepted as runtime input at both new
// bases (toolchains/ and cache/documents/): workspace work folders, child
// work folders, agent homes and external keys. Dropped runtime input would
// silently vanish from the turn's policy, so acceptance is part of the
// contract, not an implementation detail.
func TestRuntimeAllowanceInventoryAcceptsEveryMovedKeyShape(t *testing.T) {
	home, _ := movedNodesFixture(t)
	cases := []struct {
		name, rel string
	}{
		{"workspace env root", "toolchains/environment/local/workspaces/w1/work/env"},
		{"workspace env cache", "toolchains/environment/local/workspaces/w1/work/env/cache"},
		{"workspace env tmp", "toolchains/environment/local/workspaces/w1/work/env/tmp"},
		{"workspace doc cache", "cache/documents/workspaces/w1/work"},
		{"child workspace env root", "toolchains/environment/local/workspaces/w1/children/c1/work/env"},
		{"child workspace doc cache", "cache/documents/workspaces/w1/children/c1/work"},
		{"agent home env root", "toolchains/environment/local/agents/a1/env"},
		{"agent home doc cache", "cache/documents/agents/a1"},
		{"external env root", "toolchains/environment/local/external/9a72262121d67efd465dc1a2575a642f81a6b685deadbeefdeadbeefdeadbeefdeadbeef/env"},
		{"external doc cache", "cache/documents/external/9a72262121d67efd465dc1a2575a642f81a6b685deadbeefdeadbeefdeadbeefdeadbeef"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(home, filepath.FromSlash(tc.rel))
			if runtimeAllowanceOverridesInventory(home, p) {
				t.Fatalf("moved runtime shape %s must be accepted runtime input, not dropped", tc.rel)
			}
		})
	}
}

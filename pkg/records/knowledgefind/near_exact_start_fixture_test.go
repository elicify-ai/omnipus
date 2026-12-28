// Omnipus — the fixture's own lookup must send a near seed to the RIGHT note.
//
// PL-0001 and PL-0002 are shaped identically (both bed in Greenhouse), so a
// lookup that answers the id PL-0001 with PL-0002's note survives every
// question anchored at the shared bed: the neighbour rings overlap. The
// question that sees the difference is the one that STARTS at the id — hop 0
// is the start note itself, and its own neighbours are not the stand-in's.
//
// This file pins the behaviour through the fixture's own lookup (the same
// ResolveNear table every other near test here rides on); its companion in
// pkg/vaultprops pins it through the real resolver, so between the two the
// contract holds whether the fault is planted in a test fixture or in the
// production wiring.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind

import "testing"

func TestNear_StartAtPL0001LandsOnItsOwnNoteBareAndWikilink(t *testing.T) {
	f := gardenCorpus(t)
	want := []string{"PL-0001", "PL-0004"}
	for _, near := range []string{"PL-0001", "[[PL-0001]]"} {
		resp := mustFind(t, f.deps(), req(withType("plant"), withNear(near, 1)))
		got := rowIDs(resp)
		if !stringSliceEqual(got, want) {
			t.Fatalf("near=%q hops=1 type=plant: got %v, want exactly %v — the seed must resolve to "+
				"PL-0001's OWN note (hop 0 included) with its own neighbours; PL-0002's note, which "+
				"shares the Greenhouse ring, must never stand in for it", near, got, want)
		}
	}
}

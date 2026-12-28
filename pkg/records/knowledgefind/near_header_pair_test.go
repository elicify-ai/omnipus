// Omnipus — one header VALUE can hold two links, and both are edges.
//
// The header-field stream reads wikilinks out of a stored text value, so a
// single `related:` line spelling two targets ("see [[North Pier|pier]] and
// [[Mist Bell#Top]]") must lay TWO edges: the header note reaches both
// neighbours, and — the graph being undirected — each neighbour reaches back.
// Reading only the FIRST link of the value would answer a quieter vault than
// the one the user wrote.
//
// License: MIT
// Copyright (c) 2026 Omnipus contributors

//go:build !records_no_sqlite && !mipsle && !netbsd && !(freebsd && arm)

package knowledgefind_test

import "testing"

// headerPairEnv holds one note whose single header field carries both links
// in one sentence, and the two plain notes it names.
func headerPairEnv(t *testing.T) *linkEnv {
	b := newLinkEnvBuilder(t)
	b.write("Scrapbook.md", "---\nrelated: \"see [[North Pier|pier]] and [[Mist Bell#Top]]\"\n---\n\nthe scrapbook, plain body.\n")
	b.write("North Pier.md", "the pier, quiet tonight.\n")
	b.write("Mist Bell.md", "the bell, quiet tonight.\n")
	return b.finish()
}

func TestNear_TwoLinksInOneHeaderValueAreBothEdges(t *testing.T) {
	env := headerPairEnv(t)

	// Forward: both neighbours from the one header value, plus the start
	// note itself.
	resp := linkFind(t, env.deps, nearRequest("Scrapbook", 1))
	assertExactRows(t, "near Scrapbook hops=1 over a two-link header value", resp,
		[]string{"Mist Bell.md", "North Pier.md", "Scrapbook.md"})

	// The way back, for each neighbour in turn: the graph is undirected.
	resp = linkFind(t, env.deps, nearRequest("North Pier", 1))
	assertExactRows(t, "near North Pier hops=1 (the way back through the header value)", resp,
		[]string{"North Pier.md", "Scrapbook.md"})

	resp = linkFind(t, env.deps, nearRequest("Mist Bell", 1))
	assertExactRows(t, "near Mist Bell hops=1 (the way back through the header value)", resp,
		[]string{"Mist Bell.md", "Scrapbook.md"})
}

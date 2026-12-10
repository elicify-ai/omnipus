package omnpkg_test

// import_unverified_edges_test.go — epic #1094, B5 seam 2 edge cases (CA
// rulings 78 and 80): the path checks of KeepUnverified at their limits and
// ListLeftovers at the cap of 50.
//
// Developer seam tests, to be replaced or adopted by the test author.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// T1: a path over 512 bytes, with a NUL, a bare "." (alone or as a
// segment) or an empty segment ("a//b", a trailing "/") is refused; a path
// of exactly 512 bytes is accepted.
func TestImportUnverified_PathLimits(t *testing.T) {
	at512 := "memories/" + strings.Repeat("a", 512-len("memories/"))
	over512 := at512 + "b"
	require.Len(t, at512, 512)
	require.Len(t, over512, 513)
	refused := []string{over512, "memories/a\x00.tmp", ".", "memories/./a.tmp", "a//b", "memories/"}
	f, loop := newUnverifiedFixture(t, map[string][]string{"agent_memory:m1": append(append([]string{}, refused...), at512)})
	require.Empty(t, loop.Undo(context.Background(), undoAll))
	require.Len(t, f.errs, len(refused)+1)
	for i, p := range refused {
		require.ErrorIs(t, f.errs[i], omnpkg.ErrUnsafeUnverifiedPath, "%q is refused", p)
	}
	require.NoError(t, f.errs[len(refused)], "exactly 512 bytes is accepted")
	require.Equal(t, []string{"unverified_addition:agent_memory:m1/" + at512}, loop.UnverifiedAdditions(),
		"only the accepted path is listed")
}

// T2: exactly 50 entries are all listed; 51 list the first 50 and count 51.
func TestListLeftovers_AtTheCap(t *testing.T) {
	entries := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("unverified_addition:agent_memory:m1/memories/%02d.tmp", i)
		}
		return out
	}
	all50 := entries(50)
	listed, count := omnpkg.ListLeftovers(all50)
	require.Equal(t, all50, listed, "50: every entry is listed")
	require.Equal(t, 50, count)

	all51 := entries(51)
	listed, count = omnpkg.ListLeftovers(all51)
	require.Equal(t, all51[:50], listed, "51: the first 50 are listed")
	require.Equal(t, 51, count, "51: the count is the full number")
}

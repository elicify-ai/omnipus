package omnpkg

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

// B8T-31 / DB8-9 / D8-1: candidate validation must still accept a valid
// person pick beyond the display prefix. The displayed cap assertion lives
// at the real HTTP boundary in TestB8Size_TargetChoicesPublicCap, not on this
// internal matching helper (the spec does not assign display capping to it).
func TestB8TargetChoices_DisplayCapDoesNotLimitValidPicks(t *testing.T) {
	for _, tc := range []struct{ count, shown int }{{0, 0}, {1, 0}, {2, 2}, {19, 19}, {20, 20}, {21, 20}} {
		t.Run(fmt.Sprintf("%d_candidates", tc.count), func(t *testing.T) {
			candidates := make([]ItemTargetChoice, tc.count)
			for i := range candidates {
				candidates[i] = ItemTargetChoice{ID: fmt.Sprintf("target-%02d", i), Name: "Writer"}
			}
			before := append([]ItemTargetChoice(nil), candidates...)
			run := &RunContext{Mode: "replace", Decisions: map[string]Decision{}}
			if tc.count > 1 {
				run.Decisions["future:writer"] = Decision{Ref: "future:writer", Action: "replace", TargetID: fmt.Sprintf("target-%02d", tc.count-1)}
			}
			got, err := matchExisting(run, "future:writer", candidates)
			require.NoError(t, err)
			// The identical 0/1/2/19/20/21 case table and public at-most-20
			// bound are retained at the HTTP boundary; no internal cap
			// placement or minimum display count is invented here.
			if tc.count == 0 {
				require.Equal(t, "add", got.Action)
				require.Empty(t, got.Target)
			} else {
				require.Equal(t, "replace", got.Action)
				require.Equal(t, fmt.Sprintf("target-%02d", tc.count-1), got.Target, "all true candidates remain valid")
			}
			for _, choice := range got.Choices {
				require.Contains(t, candidates, choice, "displayed choices must be actual candidates")
			}
			require.Equal(t, before, append([]ItemTargetChoice(nil), candidates...), "planning does not mutate live candidate order")
		})
	}
}

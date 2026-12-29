package gateway

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// TestAppendWarningsOnce_Rulings187189204 uses CA189's "one code per ref"
// and CA187's "exactly one skill_renamed per renamed skill" as its oracles.
// CA204 commissions this direct boundary; it does not prove route parity.
func TestAppendWarningsOnce_Rulings187189204(t *testing.T) {
	droppedA := packageWarning{
		Code: omnpkg.WarnToolPolicyDropped, ElementSourceID: "writer-a",
		Ref: "agent:writer-a", Items: []string{"retired-tool"},
	}
	droppedB := packageWarning{
		Code: omnpkg.WarnToolPolicyDropped, ElementSourceID: "writer-b",
		Ref: "agent:writer-b", Items: []string{"retired-tool"},
	}
	fieldNotCarriedA := packageWarning{
		Code: omnpkg.WarnFieldNotCarried, ElementSourceID: "writer-a",
		Ref: "agent:writer-a", Items: []string{"retired-tool"},
	}
	renamedDrafts := packageWarning{
		Code: omnpkg.WarnSkillRenamed, Ref: "skill:drafts",
		Items: []string{"drafts", "drafts-2"},
	}
	mappedDrafts := packageWarning{
		Code: omnpkg.WarnSkillRenamed, ElementSourceID: "writer-a",
		Items: []string{"drafts", "drafts-2"},
	}
	renamedReview := packageWarning{
		Code: omnpkg.WarnSkillRenamed, Ref: "skill:review",
		Items: []string{"review", "review-2"},
	}
	mappedReview := packageWarning{
		Code: omnpkg.WarnSkillRenamed, ElementSourceID: "writer-b",
		Items: []string{"review", "review-2"},
	}

	cases := []struct {
		name string
		dst  []packageWarning
		add  []packageWarning
		want []packageWarning
	}{
		{
			name: "same_code_same_ref_once",
			dst:  []packageWarning{droppedA},
			add:  []packageWarning{droppedA},
			want: []packageWarning{droppedA},
		},
		{
			name: "same_code_other_ref_both",
			dst:  []packageWarning{droppedA},
			add:  []packageWarning{droppedB},
			want: []packageWarning{droppedA, droppedB},
		},
		{
			name: "other_code_same_ref_both",
			dst:  []packageWarning{droppedA},
			add:  []packageWarning{fieldNotCarriedA},
			want: []packageWarning{droppedA, fieldNotCarriedA},
		},
		{
			// CA187: the kind-plan row and agent-mapping row for one
			// rename are one warning; another renamed skill keeps its row.
			name: "rename_by_items_keeps_own_row",
			dst:  []packageWarning{renamedDrafts},
			add:  []packageWarning{mappedDrafts, renamedReview, mappedReview},
			want: []packageWarning{renamedDrafts, renamedReview},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := appendWarningsOnce(tc.dst, tc.add...)
			require.Equal(t, tc.want, got,
				"CA204/CA189/CA187: preserve the complete ruled warning rows")
		})
	}
}

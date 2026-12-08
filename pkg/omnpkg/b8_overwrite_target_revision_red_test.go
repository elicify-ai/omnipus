package omnpkg_test

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// CA66 / O-PLAN, inventory row 3: the engine's Replace target revision must
// bind the overwrite list presented to the person. The payload is unchanged;
// only a previously absent destination file appears between the two previews.
// This probe does not replace TestB6OverwritePlanDigestApplyBoundary.
func TestB8OverwriteTargetRevisionChangesWithOverwriteList(t *testing.T) {
	c := oeNew(t, omnpkg.ElementTypeWorkFiles, omnpkg.ItemActionReplace,
		map[string]string{"a.txt": "person A"},
		map[string]string{"a.txt": "bundle A", "b.txt": "bundle B"})
	preview := func() *omnpkg.ImportPlan {
		t.Helper()
		before := oeTree(t, c.h.Home())
		plan, err := omnpkg.PlanKinds(context.Background(), c.h, []omnpkg.ItemKind{c.kind},
			[]omnpkg.ManifestElement{c.el}, c.payload, true)
		require.NoError(t, err)
		require.Len(t, plan.Items, 1)
		require.Len(t, plan.Rows, 1)
		require.Equal(t, omnpkg.ItemActionReplace, plan.Items[0].Action)
		require.Equal(t, before, oeTree(t, c.h.Home()), "preview changes no live file")
		return plan
	}
	first := preview()
	oeWantDisclosure(t, first.Rows[0], []string{"a.txt"})
	wiPut(t, c.h.Home(), "s1", "b.txt", "new person B, never approved for overwrite")
	second := preview()
	oeWantDisclosure(t, second.Rows[0], []string{"a.txt", "b.txt"})
	require.Equal(t, first.Items[0].Ref, second.Items[0].Ref)
	require.Equal(t, first.Items[0].Target, second.Items[0].Target)
	assert.NotEmpty(t, first.Items[0].TargetRevision, "CA66: Replace must expose the overwrite list through the digest-bound revision")
	assert.NotEqual(t, first.Items[0].TargetRevision, second.Items[0].TargetRevision,
		"CA66: adding a colliding destination file changes TargetRevision before any write")
	require.Equal(t, "new person B, never approved for overwrite", oeRead(t, c.path("b.txt")))
}

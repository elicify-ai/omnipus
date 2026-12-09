package gateway

import (
	"net/http"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// CA66 / Q3 B / D8-5: consent is for the preview's exact overwrite set.
// A local file that appears afterwards must not be overwritten under old consent.
// The real-kind TargetRevision companion has the same name in pkg/omnpkg.
func TestB6OverwritePlanDigestApplyBoundary(t *testing.T) {
	for _, appeared := range []bool{false, true} {
		name := "unchanged_overwrite_list_applies"
		if appeared {
			name = "new_collision_refuses_before_writing"
		}
		t.Run(name, func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			work := filepath.Join(workspace.WorkspaceDir(f.api.homePath, f.ws), "work")
			b6Write(t, filepath.Join(work, "clash.txt"), []byte("local work\n"))
			bundle := b8ExtendedBundle(t, []string{specSourceID}, []string{"Overwrite Writer"},
				b8WorkspaceElement(t, "b8-overwrite", "B8 destination", []string{specSourceID}),
				b8WorkElement("b8-overwrite", map[string][]byte{"clash.txt": []byte("incoming work\n"), "new.txt": []byte("added work\n")}))
			b8UploadBundle(t, f, bundle)
			first := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
			row := b8Row(t, first.Items, "work_files:b8-overwrite/work")
			require.Equal(t, "replace", string(row.Action))
			require.NotNil(t, first.PlanDigest)
			require.NotNil(t, row.Overwrites)
			require.Equal(t, []string{"clash.txt"}, *row.Overwrites)
			require.NotNil(t, row.OverwriteCount)
			require.Equal(t, 1, *row.OverwriteCount)
			if appeared {
				b6Write(t, filepath.Join(work, "new.txt"), []byte("local file after preview\n"))
				changed := b8Preview(t, b8Replan(t, f, f.first, "replace", nil))
				changedRow := b8Row(t, changed.Items, "work_files:b8-overwrite/work")
				require.NotNil(t, changedRow.Overwrites)
				require.Equal(t, []string{"clash.txt", "new.txt"}, *changedRow.Overwrites)
				require.NotNil(t, changedRow.OverwriteCount)
				require.Equal(t, 2, *changedRow.OverwriteCount)
				require.NotNil(t, changed.PlanDigest)
				require.NotEqual(t, *first.PlanDigest, *changed.PlanDigest, "new overwrite needs new consent")
			}
			before := b2WriteImage(t, f.api.homePath)
			got := b8Apply(t, f, f.first, "replace", first.PlanDigest, nil)
			if appeared {
				requirePackageStatus(t, got, http.StatusConflict, omnpkg.CodePlanDigestMismatch)
				require.Equal(t, before, b2WriteImage(t, f.api.homePath), "old consent is refused before every target write")
				require.Equal(t, "local work\n", string(fileBytes(t, filepath.Join(work, "clash.txt"))))
				require.Equal(t, "local file after preview\n", string(fileBytes(t, filepath.Join(work, "new.txt"))))
			} else {
				require.Equal(t, http.StatusOK, got.Code, "unchanged consent applies; body=%s", got.Body)
				require.Equal(t, "incoming work\n", string(fileBytes(t, filepath.Join(work, "clash.txt"))))
				require.Equal(t, "added work\n", string(fileBytes(t, filepath.Join(work, "new.txt"))))
			}
		})
	}
}

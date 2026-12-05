package gateway

// packages_export_download_stale_test.go — the plan binding of the file
// route (large files DLJ-4, base I17): the review holds its capture digest
// with the plan, and the export compares it. Internal: it reads and changes
// the held plan. The real shape change (a skill used since the review) is
// TestPackageExportDownload's DLJ-4 subtest; the shape rule itself is pinned
// in pkg/omnpkg TestLJReviewDigest.

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestPackageExportDownload_PlanBinding(t *testing.T) {
	t.Run("DLJ-4 the review holds a capture digest and its selection", func(t *testing.T) {
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		planID, _ := dlReview(t, api)
		held, ok := api.loadPackagePlan(planID)
		require.True(t, ok)
		require.Regexp(t, `^[0-9a-f]{64}$`, held.digest)
		require.Equal(t, []string{specSourceID}, held.sel.AgentIDs)
		require.Equal(t, planID, held.wire.PlanId.String())
	})

	t.Run("DLJ-4 a held digest that differs from the export's is 409 plan_stale with no audit entry", func(t *testing.T) {
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		planID, _ := dlReview(t, api)
		api.packages.mu.Lock()
		held := api.packages.plans.plans[planID]
		held.digest = strings.Repeat("0", 64)
		api.packages.plans.plans[planID] = held
		api.packages.mu.Unlock()
		before := readAudit(t, api.homePath)

		got := callPackageDownload(t, api, planID)
		requirePackageStatus(t, got, http.StatusConflict, omnpkg.CodePlanStale)
		require.Empty(t, dlAuditExports(t, api.homePath, before))
		require.Empty(t, dlRunFolders(t, api.homePath))
	})
}

package gateway

// packages_export_ledger_test.go — the disk ledger on the review and on the
// export file route (epic #1094 large files DLJ-20 phases 3 and 4, LJ-36;
// base r5: 507 insufficient_disk on review and export). A refusal answers
// 507 with needed_bytes before any capture, bundle byte or audit entry, and
// leaves no run folder.

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestPackageExportLedger(t *testing.T) {
	t.Run("DLJ-20 the review is 507 insufficient_disk when the capture reservation does not fit", func(t *testing.T) {
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		// Ruling 138: derive this selection's estimate before HTTP admission;
		// needed_bytes must include those item bytes as well as the margin.
		fixturePlan, err := omnpkg.BuildExportPlan(api.newPackageHost("", nil), &packageExportSource{a: api},
			omnpkg.Selection{Scope: omnpkg.PlanScopeAgents, AgentIDs: []string{specSourceID}}, packageNow())
		require.NoError(t, err, "fixture: build the seeded agent's estimate outside HTTP admission")
		estimate := fixturePlan.SizeEstimateBytes()
		require.Positive(t, estimate, "fixture: the seeded agent must reserve nonzero item bytes")
		t.Logf("fixture items estimate=%d; margin=%d", estimate, omnpkg.LedgerMarginBytes)
		t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
			return omnpkg.LedgerMarginBytes - 1, nil
		}))
		got := callPackagePlanCreate(t, api, `{"scope":"agents","agent_ids":["`+specSourceID+`"]}`)
		er := requirePackageStatus(t, got, http.StatusInsufficientStorage, omnpkg.CodeInsufficientDisk)
		require.NotNil(t, er.Details, "body=%s", got.Body)
		require.Equal(t, strconv.FormatInt(estimate+omnpkg.LedgerMarginBytes, 10), (*er.Details)["needed_bytes"],
			"CA ruling 138: the capture reservation needs the items estimate plus the margin")
		require.Empty(t, dlRunFolders(t, api.homePath), "the refused review leaves no run folder")
		require.Zero(t, api.packageLedger().Reserved(), "nothing stays reserved")
	})

	t.Run("DLJ-20 the file route is 507 insufficient_disk with no bundle byte and no audit entry", func(t *testing.T) {
		api := packageAPI(t)
		b1SeedMainWriter(t, api, specSourceID, "Writer")
		planID, _ := dlReview(t, api)
		before := readAudit(t, api.homePath)
		// Room for the capture reservation (the margin, no estimate) but
		// not for packing: the refusal comes from the packing reservation.
		t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
			return omnpkg.LedgerMarginBytes, nil
		}))
		got := callPackageDownload(t, api, planID)
		requirePackageStatus(t, got, http.StatusInsufficientStorage, omnpkg.CodeInsufficientDisk)
		require.NotContains(t, string(got.Body), "\x28\xb5\x2f\xfd", "no zstd bundle byte")
		require.Empty(t, dlAuditExports(t, api.homePath, before), "no export audit entry")
		require.Empty(t, dlRunFolders(t, api.homePath), "the run folder is removed")
		require.Zero(t, api.packageLedger().Reserved(), "nothing stays reserved")

		// With room again the same plan downloads.
		t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 1 << 40, nil }))
		got = callPackageDownload(t, api, planID)
		require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
	})
}

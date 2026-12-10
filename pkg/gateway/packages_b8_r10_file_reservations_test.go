package gateway

// Brief12 / DLJ-20 phases 3 and 4, DLJ-17, A2, LJ-06/10/12, CA73.
// Real signed-in review/file routes, captures, ledger, packing and response.
// Only free-space readings and the external audit sink are controlled edges.
// Error JSON is allowed; successful file headers/package bytes are not.
// Production mutants and proof-of-failability belong to independent CHECK.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func b8R10DiskNeeded(t *testing.T, got packageHTTP, free int64) int64 {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(got.Body, &body))
	details, ok := body["details"].(map[string]any)
	require.True(t, ok, "A2: exact disk-admission details, not a generic failure")
	require.Equal(t, strconv.FormatInt(free, 10), details["free_bytes"])
	text, ok := details["needed_bytes"].(string)
	require.True(t, ok, "A2: needed_bytes describes the refused reservation")
	needed, err := strconv.ParseInt(text, 10, 64)
	require.NoError(t, err)
	return needed
}

func b8R10SmallDownload(t *testing.T, got packageHTTP, name string, ids ...string) {
	t.Helper()
	planIDRequireDownload(t, got, name)
	manifest, files := decodePackageBytes(t, got.Body)
	require.Equal(t, map[string]any{"agent": float64(len(ids))}, manifest["counts"])
	for _, id := range ids {
		require.Equal(t, d1Body(2000), files[agentSoulPath(id)], "the real source was packed, not an error body")
	}
}

func b8R10ReviewAgents(t *testing.T, chain http.Handler, owner string, ids ...string) gen.PackageExportPlan {
	t.Helper()
	got := bindingCall(t, chain, owner, http.MethodPost, "/api/v1/packages/export/plan",
		string(b8JSON(t, map[string]any{"scope": "agents", "agent_ids": ids})))
	require.Equal(t, http.StatusCreated, got.Code, "actual signed-in review; body=%s", got.Body)
	var plan gen.PackageExportPlan
	require.NoError(t, json.Unmarshal(got.Body, &plan))
	require.NotNil(t, plan.SizeEstimateBytes)
	return plan
}

func TestB8R10ExportFile_PackingReservationRefusesAfterCaptureFits(t *testing.T) {
	api, chain, owner, _ := bindingFixture(t)
	plan, _ := bindingCreate(t, chain, owner)
	require.NotNil(t, plan.SizeEstimateBytes)
	require.Positive(t, *plan.SizeEstimateBytes, "CA73: this nonempty review estimates actual item bytes")
	path := "/api/v1/packages/export/plan/" + plan.PlanId.String() + "/file"
	audits := 0
	var operation, auditPlan, auditSHA string
	packageT5.AuditWrite = func(op string, fields map[string]string) error {
		audits++
		operation, auditPlan, auditSHA = op, fields["plan_id"], fields["package_sha256"]
		return nil
	}
	// Control FIRST: real auth, observer, package generation and audit sink.
	control := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
	ready := b8ObservedFileGET(t, chain, owner, path, control)
	b8R10SmallDownload(t, ready, plan.FileName, specSourceID)
	require.Equal(t, 1, audits)
	require.Equal(t, "export", operation)
	require.Equal(t, plan.PlanId.String(), auditPlan)
	require.Equal(t, sha256hex(ready.Body), auditSHA)
	require.Contains(t, control.events, "header:200")
	require.Contains(t, control.events, "body")
	require.Zero(t, api.packageLedger().Reserved())
	audits, auditSHA = 0, ""

	// CA73 excludes archive overhead from this estimate. DLJ-20 admits
	// capture at equality, then requires MORE for the separate packing phase.
	free := omnpkg.LedgerMarginBytes + *plan.SizeEstimateBytes
	var readings []int64
	t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
		readings = append(readings, free)
		return free, nil
	}))
	w := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
	got := b8ObservedFileGET(t, chain, owner, path, w)
	b8R8RequireFileRefusal(t, got, w, http.StatusInsufficientStorage, omnpkg.CodeInsufficientDisk)
	require.Greater(t, b8R10DiskNeeded(t, got, free), free,
		"packing's payload-plus-overhead, not a capture-extension refusal")
	require.Equal(t, []int64{free, free}, readings, "capture was admitted, then the separate packing admission refused")
	require.Equal(t, 0, audits, "DLJ-17: packing refusal precedes the export audit")
	require.Empty(t, auditSHA)
	require.Empty(t, dlRunFolders(t, api.homePath))
	require.Zero(t, api.packageLedger().Reserved())
}

func TestB8R10ExportFile_CaptureReservationRefusesWhenPackingFits(t *testing.T) {
	api, chain, owner, _ := bindingFixture(t)
	const second = "91919191-9191-4191-8191-919191919191"
	b1SeedMainWriter(t, api, second, "Editor")
	ids := []string{specSourceID, second}
	for _, id := range ids {
		require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "agents", id, "SOUL.md"),
			d1Body(omnpkg.MaxAgentFileBytes), 0o600))
	}
	large := b8R10ReviewAgents(t, chain, owner, ids...)
	// Independently chosen finite space between the old two-MiB estimate
	// and the now-small payload. The fresh-plan download below proves its
	// actual packing bound fits; no production packBound is copied here.
	const headroom int64 = 3 << 19 // 1.5 MiB above DLJ-20's untouched margin.
	free := omnpkg.LedgerMarginBytes + headroom
	require.Greater(t, *large.SizeEstimateBytes, headroom)
	for _, id := range ids {
		require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "agents", id, "SOUL.md"), d1Body(2000), 0o600))
	}
	// DLJ-4: shrinking the SAME files changes no selection/shape digest.
	fresh := b8R10ReviewAgents(t, chain, owner, ids...)
	require.NotEqual(t, large.PlanId, fresh.PlanId)
	require.Less(t, *fresh.SizeEstimateBytes, headroom)
	audits := 0
	var auditPlan, auditSHA string
	packageT5.AuditWrite = func(_ string, fields map[string]string) error {
		audits++
		auditPlan, auditSHA = fields["plan_id"], fields["package_sha256"]
		return nil
	}
	var readings []int64
	t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
		readings = append(readings, free)
		return free, nil
	}))
	// Control FIRST at the SAME finite space: packing really can pass.
	control := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
	ready := b8ObservedFileGET(t, chain, owner, "/api/v1/packages/export/plan/"+fresh.PlanId.String()+"/file", control)
	b8R10SmallDownload(t, ready, fresh.FileName, ids...)
	require.Equal(t, []int64{free, free}, readings, "both actual small capture and packing admissions fit")
	require.Equal(t, 1, audits)
	require.Equal(t, fresh.PlanId.String(), auditPlan)
	require.Equal(t, sha256hex(ready.Body), auditSHA)
	require.Zero(t, api.packageLedger().Reserved())
	audits, auditSHA, readings = 0, "", nil

	// Low ONLY on the first admission; later admissions are ample. Even
	// packing's first finite reading fits if initial capture is bypassed.
	t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
		available := int64(1 << 40)
		if len(readings) == 0 {
			available = free
		}
		readings = append(readings, available)
		return available, nil
	}))
	oldPath := "/api/v1/packages/export/plan/" + large.PlanId.String() + "/file"
	w := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
	got := b8ObservedFileGET(t, chain, owner, oldPath, w)
	b8R8RequireFileRefusal(t, got, w, http.StatusInsufficientStorage, omnpkg.CodeInsufficientDisk)
	require.Equal(t, omnpkg.LedgerMarginBytes+*large.SizeEstimateBytes, b8R10DiskNeeded(t, got, free),
		"the refused amount is EXACTLY the old capture estimate plus margin")
	require.Equal(t, []int64{free}, readings, "capture refuses before any packing admission")
	require.Equal(t, 0, audits, "DLJ-17: no audit for a refused initial capture")
	require.Empty(t, auditSHA)
	require.Empty(t, dlRunFolders(t, api.homePath))
	require.Zero(t, api.packageLedger().Reserved())

	// The old review/link itself is valid; content/size is not plan_stale.
	t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 1 << 40, nil }))
	reuse := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
	again := b8ObservedFileGET(t, chain, owner, oldPath, reuse)
	b8R10SmallDownload(t, again, large.FileName, ids...)
	require.Equal(t, 1, audits)
	require.Equal(t, large.PlanId.String(), auditPlan)
	require.Equal(t, sha256hex(again.Body), auditSHA)
	require.Empty(t, dlRunFolders(t, api.homePath))
	require.Zero(t, api.packageLedger().Reserved())
}

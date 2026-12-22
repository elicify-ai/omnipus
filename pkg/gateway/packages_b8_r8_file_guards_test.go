package gateway

// Report8 task6 / DLJ-4, DLJ-20, LJ-36 / base I17,I26,I34. Use actual
// registered file routes, cookie auth, review, capture, ledger and stream.
// Free-space and audit sinks are controlled process edges. Error JSON bytes
// are permitted; "no bytes" means no package stream or success commitment.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func b8R8RequireFileRefusal(t *testing.T, got packageHTTP, w *b8FileWriteObserver, status int, code string) {
	t.Helper()
	requirePackageStatus(t, got, status, code)
	require.True(t, json.Valid(got.Body), "refusal is only complete coded JSON, never JSON appended after package bytes")
	require.Empty(t, got.Hdr.Get("Content-Disposition"))
	require.Contains(t, got.Hdr.Get("Content-Type"), "application/json")
	require.NotContains(t, got.Hdr.Get("Content-Type"), "octet-stream")
	require.NotContains(t, w.events, "header:200", "file refusal must not commit successful headers")
	require.NotContains(t, string(got.Body), "\x28\xb5\x2f\xfd", "no zstd package bytes")
}

func TestB8R8ExportFile_LowDiskRefuses507BeforePackageOrAudit(t *testing.T) {
	for _, tc := range []struct {
		name string
		free int64
	}{
		{"capture_has_no_room", 0},
		{"packing_has_only_margin", omnpkg.LedgerMarginBytes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api, chain, owner, _ := bindingFixture(t)
			plan, _ := bindingCreate(t, chain, owner) // the review has ample space
			path := "/api/v1/packages/export/plan/" + plan.PlanId.String() + "/file"
			calls := 0
			t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) {
				calls++
				return tc.free, nil
			}))
			audits := 0
			var auditSHA string
			packageT5.AuditWrite = func(operation string, fields map[string]string) error {
				audits++
				require.Equal(t, "export", operation)
				require.Equal(t, plan.PlanId.String(), fields["plan_id"])
				auditSHA = fields["package_sha256"]
				return nil
			}
			w := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
			got := b8ObservedFileGET(t, chain, owner, path, w)
			require.Positive(t, calls, "control: download consulted the NEW low-space probe, not the ample review probe")
			b8R8RequireFileRefusal(t, got, w, http.StatusInsufficientStorage, omnpkg.CodeInsufficientDisk)
			require.Equal(t, 0, audits, "file route: low disk must refuse507 BEFORE any export audit")
			require.Empty(t, dlRunFolders(t, api.homePath))
			require.Zero(t, api.packageLedger().Reserved(), "disk refusal must release the real ledger reservation")

			// The same authenticated link is usable once disk space is available:
			// this controls auth, observer, package generation and audit counting.
			t.Cleanup(omnpkg.SetFreeBytesForTest(func(string) (int64, error) { return 1 << 40, nil }))
			control := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
			again := b8ObservedFileGET(t, chain, owner, path, control)
			planIDRequireDownload(t, again, plan.FileName)
			require.Equal(t, 1, audits)
			require.Equal(t, sha256hex(again.Body), auditSHA)
			require.Contains(t, control.events, "header:200")
			require.Contains(t, control.events, "body")
			manifest, files := decodePackageBytes(t, again.Body)
			require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"])
			require.Equal(t, d1Body(2000), files[agentSoulPath(specSourceID)])
			require.Empty(t, dlRunFolders(t, api.homePath))
			require.Zero(t, api.packageLedger().Reserved())
		})
	}
}

func TestB8R8ExportFile_ChangedCapturedShapeRefuses409PlanStale(t *testing.T) {
	api, chain, owner, _ := bindingFixture(t)
	plan, _ := bindingCreate(t, chain, owner)
	path := "/api/v1/packages/export/plan/" + plan.PlanId.String() + "/file"
	audits := 0
	var auditCounts, auditPlan, auditSHA string
	packageT5.AuditWrite = func(operation string, fields map[string]string) error {
		audits++
		require.Equal(t, "export", operation)
		auditCounts, auditPlan, auditSHA = fields["counts"], fields["plan_id"], fields["package_sha256"]
		return nil
	}
	initial := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
	before := b8ObservedFileGET(t, chain, owner, path, initial)
	planIDRequireDownload(t, before, plan.FileName)
	manifest, _ := decodePackageBytes(t, before.Body)
	require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"])
	require.Equal(t, 1, audits)
	audits = 0

	// DLJ-4 excludes content/size. Add an ACTUAL required skill element;
	// changing SOUL.md bytes alone would deliberately not stale the review.
	const skill = "---\nname: proofread\ndescription: Checks spelling and grammar\n---\n# Proofread\n\nRead the draft twice.\n"
	skillDir := filepath.Join(api.homePath, "skills", "proofread")
	require.NoError(t, os.MkdirAll(skillDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte(skill), 0o600))
	recPath := filepath.Join(api.homePath, "entities", "agents", specSourceID+".json")
	raw, err := os.ReadFile(recPath)
	require.NoError(t, err)
	var record map[string]any
	require.NoError(t, json.Unmarshal(raw, &record))
	record["skills"] = []string{"proofread"}
	raw, err = json.Marshal(record)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(recPath, raw, 0o600))

	w := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
	got := b8ObservedFileGET(t, chain, owner, path, w)
	b8R8RequireFileRefusal(t, got, w, http.StatusConflict, omnpkg.CodePlanStale)
	require.Equal(t, 0, audits, "file route: changed capture shape must be409 plan_stale before audit/stream")
	require.Empty(t, dlRunFolders(t, api.homePath))
	require.Zero(t, api.packageLedger().Reserved())

	fresh, _ := bindingCreate(t, chain, owner)
	control := &b8FileWriteObserver{packageDeadlineRecorder: newPackageDeadlineRecorder()}
	again := b8ObservedFileGET(t, chain, owner, "/api/v1/packages/export/plan/"+fresh.PlanId.String()+"/file", control)
	planIDRequireDownload(t, again, fresh.FileName)
	require.Equal(t, 1, audits)
	require.Equal(t, "agent=1,skill=1", auditCounts)
	require.Equal(t, fresh.PlanId.String(), auditPlan)
	require.Equal(t, sha256hex(again.Body), auditSHA)
	manifest, files := decodePackageBytes(t, again.Body)
	require.Equal(t, map[string]any{"agent": float64(1), "skill": float64(1)}, manifest["counts"],
		"control: the source shape really changed and the new review captures it")
	require.Equal(t, []byte(skill), files["omnipus/skills/proofread/SKILL.md"])
	require.Contains(t, control.events, "header:200")
	require.Empty(t, dlRunFolders(t, api.homePath))
	require.Zero(t, api.packageLedger().Reserved())
}

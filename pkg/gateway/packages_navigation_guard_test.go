package gateway

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// CA215 RED B / DLJ-17: exercise the page's plain link with a real created
// plan, registered routes and all six production middleware. Header oracles
// live in TestPackageDownloadAttachmentHeaders, independently of this guard.
func TestPackageDownloadDocumentNavigation_Registered(t *testing.T) {
	f := newPackageNavigationFixture(t)
	plan := f.createPlan(t, f.owner)
	got, reached := f.call(t, http.MethodGet, packageNavigationFilePath(plan), f.owner, "document", nil)
	require.Equal(t, http.StatusOK, got.Code, "CA215 T1: document GET must reach the plan-file handler, not NavigationGuard403; actual status=%d body=%.300s", got.Code, got.Body)
	require.Equal(t, 1, reached, "T1: exactly one admission to the real registered API mux")
	manifest, files := decodePackageBytes(t, got.Body)
	require.Equal(t, map[string]any{"agent": float64(1)}, manifest["counts"], "the handler exports the reviewed selection, not a sentinel response")
	require.Equal(t, d1Body(2000), files[agentSoulPath(specSourceID)], "real exported source bytes")
}

// CA215's exact GET-only shape excludes every sibling and malformed segment.
// A non-document control reaches the same observed mux before each refusal.
func TestPackageDownloadDocumentNavigation_RejectsNearMatches(t *testing.T) {
	f := newPackageNavigationFixture(t)
	plan := f.createPlan(t, f.owner)
	base := "/api/v1/packages/export/plan/" + plan.PlanId.String()
	for _, tc := range []struct{ name, method, path string }{
		{"T2_POST_file", http.MethodPost, base + "/file"},
		{"T3_plan_without_file", http.MethodGet, base},
		{"T3_catalog", http.MethodGet, "/api/v1/packages/catalog"},
		{"T3_file_extra", http.MethodGet, base + "/file/extra"},
		{"T3_empty_id", http.MethodGet, "/api/v1/packages/export/plan//file"},
		{"T3_slash_in_id", http.MethodGet, base + "/part/file"},
		{"T3_encoded_slash_in_id", http.MethodGet, base + "%2Fpart/file"},
		{"T3_embedded_path_zz", http.MethodGet, "/api/v1/zz" + base + "/file"},
		{"T3_embedded_path_nested", http.MethodGet, "/api/v1/other/prefix" + base + "/file"},
		{"T3_trailing_slash", http.MethodGet, base + "/file/"},
		{"T3_double_slash_before_file", http.MethodGet, base + "//file"},
		{"T5_unrelated_API", http.MethodGet, "/api/v1/agents"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, control := f.call(t, tc.method, tc.path, f.owner, "", nil)
			require.Equal(t, 1, control, "instrument control: this exact method/path enters the real mux without document metadata")
			got, reached := f.call(t, tc.method, tc.path, f.owner, "document", nil)
			requirePackageNavigationRefusal(t, got, reached)
		})
	}
}

// downloadPackageExport binds a plan to a signed-in USER, not a browser
// session. The foreign cookie below is a different authenticated person.
// Ordinary requests pin downstream protections separately from guard admission.
func TestPackageDownloadDocumentNavigation_AuthAndPlanGuards(t *testing.T) {
	for _, mode := range []struct{ name, dest string }{{"ordinary", ""}, {"document", "document"}} {
		t.Run(mode.name, func(t *testing.T) {
			f := newPackageNavigationFixture(t)
			plan := f.createPlan(t, f.owner)
			otherPlan := f.createPlan(t, f.other) // proves the other cookie authenticates
			const unknownID = "0b907f55-11da-4a34-a35b-408604f70ff1"
			require.NotEqual(t, unknownID, plan.PlanId.String(), "only the two newly created plans exist")
			require.NotEqual(t, unknownID, otherPlan.PlanId.String())
			for _, tc := range []struct {
				name, cookie, path string
				status             int
			}{
				{"no_login", "", packageNavigationFilePath(plan), http.StatusUnauthorized},
				{"unknown_plan", f.owner, "/api/v1/packages/export/plan/" + unknownID + "/file", http.StatusConflict},
				{"other_user_plan", f.other, packageNavigationFilePath(plan), http.StatusConflict},
			} {
				t.Run(tc.name, func(t *testing.T) {
					got, reached := f.call(t, http.MethodGet, tc.path, tc.cookie, mode.dest, nil)
					require.Equal(t, tc.status, got.Code, "CA215 T4: handler protection after navigation admission (%s); actual status=%d body=%s", mode.name, got.Code, got.Body)
					require.Equal(t, 1, reached, "the protection must be enforced inside the real registered route")
					if tc.status == http.StatusConflict {
						er := decodePackageErr(t, got.Body)
						require.Equal(t, "plan_stale", packageErrCode(er), "downloadPackageExport: one code, never foreign-plan bytes")
					}
					require.Equal(t, "", got.Hdr.Get("Content-Disposition"), "refusals never start an attachment")
					require.NotEqual(t, "application/octet-stream", got.Hdr.Get("Content-Type"), "refusals never stream bundle bytes")
				})
			}
		})
	}
}

// ADR-094 Q3 / FR-010 / SC-007: this is an admission-boundary regression,
// not a claim that arbitrary library/media files exist or have been rendered.
func TestPackageDownloadDocumentNavigation_ExistingExemptions(t *testing.T) {
	f := newPackageNavigationFixture(t)
	for _, tc := range []struct{ name, path string }{
		{"library_download", "/api/v1/library/fixture-workspace/download?path=note.txt"},
		{"workspace_media", "/api/v1/media/workspace/fixture-workspace/note.txt"},
		{"legacy_media", "/api/v1/media/483920a8-6074-47e1-a59f-59b82e7997c0"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("GET_passes", func(t *testing.T) {
				_, control := f.call(t, http.MethodGet, tc.path, f.owner, "", nil)
				require.Equal(t, 1, control, "ordinary request proves the same admission observer can fire")
				got, reached := f.call(t, http.MethodGet, tc.path, f.owner, "document", nil)
				require.Equal(t, 1, reached, "FR-010 existing GET exemption must still enter the registered mux; status=%d body=%s", got.Code, got.Body)
			})
			t.Run("POST_refused", func(t *testing.T) {
				_, control := f.call(t, http.MethodPost, tc.path, f.owner, "", nil)
				require.Equal(t, 1, control, "valid CSRF proves the later gate cannot mask a widened navigation exemption")
				got, reached := f.call(t, http.MethodPost, tc.path, f.owner, "document", nil)
				requirePackageNavigationRefusal(t, got, reached)
			})
		})
	}
}

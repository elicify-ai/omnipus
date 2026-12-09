package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/stretchr/testify/require"
)

// Request fixtures are keyed by discovered operationId, NOT used as the route
// inventory. A newly registered/contracted operation without a valid fixture
// fails rather than disappearing from the guard's sweep.
func baseCutRequest(t *testing.T, f *b8GatewayFixture, op baseCutOperation, mode string) *http.Request {
	t.Helper()
	path := strings.ReplaceAll(op.path, "{staging_id}", f.id)
	contentType := "application/json"
	var body []byte
	switch op.id {
	case "getPackageCatalog", "listPackageImports", "getPackageImport", "cancelPackageImport":
		// GETs need only the real session; cancel uses the actual ready upload.
	case "uploadPackage":
		body, contentType = validMainPackage(t), "application/octet-stream"
	case "exportPackage", "createPackageExportPlan", "getPackageExportPlan", "downloadPackageExport":
		// Seed the actual roster and disk record without a create-agent config
		// update replacing this fixture's in-memory signed-in users.
		id := specSourceID
		seedListedAgent(t, f.api, config.AgentConfig{ID: id, Name: "Cut export writer", Type: "custom", Description: "A writer selected for the cut guard."})
		selection := gen.PackageExportPlanRequest{Scope: "agents", AgentIds: []string{id}}
		switch op.id {
		case "exportPackage":
			body = b8JSON(t, gen.PackageExportRequest{AgentIds: []string{id}})
		case "createPackageExportPlan":
			body = b8JSON(t, selection)
		default:
			got := b8SessionCall(t, f.chain, f.first, http.MethodPost, "/api/v1/packages/export/plan", contentType, b8JSON(t, selection))
			require.Equal(t, http.StatusCreated, got.Code, "BASE-19 valid review prerequisite; body=%s", got.Body)
			var plan gen.PackageExportPlan
			require.NoError(t, json.Unmarshal(got.Body, &plan))
			path = strings.ReplaceAll(path, "{plan_id}", plan.PlanId.String())
		}
	case "replanPackageImport":
		body = b8JSON(t, gen.PackageImportPlanRequest{Mode: "new"})
	case "applyPackageImport":
		if mode != "new" {
			b8SeedSkill(t, f.api.homePath)
		}
		b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"Cut imported writer"}, b8SkillElement()))
		path = strings.ReplaceAll(op.path, "{staging_id}", f.id)
		preview := b8Preview(t, b8Replan(t, f, f.first, mode, nil))
		body = b8JSON(t, gen.PackageImportApplyRequest{
			Mode: gen.PackageImportApplyRequestMode(mode), WorkspaceId: &f.ws, PlanDigest: preview.PlanDigest,
		})
	case "undoPackageImport":
		got := b8Apply(t, f, f.first, "new", nil, nil)
		require.Equal(t, http.StatusOK, got.Code, "BASE-19 valid committed import prerequisite; body=%s", got.Body)
	default:
		t.Fatalf("BASE-19: registered operation %s (%s %s) needs a valid request fixture", op.id, op.method, op.path)
	}
	require.NotContains(t, path, "{", "BASE-19: unresolved path parameter is not a valid request")
	req := httptest.NewRequest(op.method, path, bytes.NewReader(body)).WithContext(packageCtx(t))
	req.Header.Set("Content-Type", contentType)
	req.AddCookie(&http.Cookie{Name: middleware.SessionCookieName, Value: f.first})
	req.AddCookie(&http.Cookie{Name: "csrf", Value: "base-cut-csrf"})
	req.Header.Set("X-Csrf-Token", "base-cut-csrf")
	return req
}

func baseCutRequireSkillAction(t *testing.T, got packageHTTP, mode string) {
	t.Helper()
	var result gen.PackageImportResult
	require.NoError(t, json.Unmarshal(got.Body, &result))
	row := b8Row(t, result.Items, "skill:B8-Notes")
	want := mode
	if mode == "new" {
		want = "add"
	}
	require.Equal(t, want, string(row.Action), "BASE-19 caller probe must cover the real accepted skill action")
	t.Logf("BASE-19 real skill action=%s ref=%s", row.Action, row.Ref)
}

// The skill Write fallback is for actions outside the contract enum. These
// caller probes show that neither registered decision-taking route accepts
// such an action; the valid three actions are exercised by the cut sweep.
func TestBaseCutSkillUnknownActionRefusedAtRoutes(t *testing.T) {
	for _, suffix := range []string{"preview", "apply"} {
		for _, action := range []string{"skip", "not-a-contract-action"} {
			t.Run(suffix+"/"+action, func(t *testing.T) {
				f := newB8GatewayFixture(t, false)
				b8UploadBundle(t, f, b8ExtendedBundle(t, []string{specSourceID}, []string{"Cut writer"}, b8SkillElement()))
				decisions := []gen.PackageImportDecision{{Ref: "skill:B8-Notes", Action: gen.PackageImportDecisionAction(action)}}
				var request any = gen.PackageImportPlanRequest{Mode: "replace", Decisions: &decisions}
				if suffix == "apply" {
					request = gen.PackageImportApplyRequest{Mode: "replace", WorkspaceId: &f.ws, Decisions: &decisions}
				}
				path := "/api/v1/packages/import/" + f.id + "/" + suffix
				got := b8SessionCall(t, f.chain, f.first, http.MethodPost, path, "application/json", b8JSON(t, request))
				require.Equal(t, http.StatusBadRequest, got.Code, "contract action enum must refuse before kind Write; body=%s", got.Body)
				answer := decodePackageErr(t, got.Body)
				require.Equal(t, "decisions", packageErrField(answer))
				require.Empty(t, packageErrCode(answer), "the request-level refusal is not a not_built response")
				t.Logf("BASE-19 invalid skill action=%s refused by POST %s status=%d", action, path, got.Code)
			})
		}
	}
}

package gateway

// BASE-T24 — replan, digest and reauth binding (spec-base.md r3 BASE-23,
// Part 2.3 replanPackageImport, I15/I19, grill GB-04, B8 D8-7). Oracles:
//
//   - replan is POST /packages/import/{staging_id}/preview with body
//     {mode, decisions}; it writes nothing and returns `plan_digest`;
//   - the digest binds exactly one plan: the same mode and decisions give
//     the same digest; a different mode or a different decision set gives a
//     different one (the digest is sha256 over the canonical plan — D8-7;
//     its exact byte serialization is the spec's canonical form, so the
//     digest is asserted as per-plan, not re-derived here);
//   - apply with `replace` needs `plan_digest`: absent → 400
//     `plan_digest_required`; a digest that is not the current plan's → 409
//     `plan_digest_mismatch`, nothing written, staging stays usable;
//   - apply with `replace` needs `X-Reauth-Token`: missing → 403
//     (requireReAuth) BEFORE any write; the staging stays `ready`.
//
// The full replace/merge kind behaviour is B8; this file stops at the
// BASE-23 binding refusals and deliberately asserts no replace outcome.
// target_ambiguous/target_not_allowed need a bundle with target choices
// (B8 picker surface) — their status mapping is the T15 codes test's
// subject; driving them live is reported as a B8 re-point.

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// baseReplanPost drives the r3 replan operation and returns the response.
func baseReplanPost(t *testing.T, api *restAPI, staging, body string) packageHTTP {
	t.Helper()
	req := packageAuthRequest(t, http.MethodPost, "/api/v1/packages/import/"+staging+"/preview",
		strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return serveRegisteredPackage(t, api, req)
}

// baseReplaceApplyBody is an apply body for the replace mode with an
// explicit plan_digest member (applyBody carries no digest — the landed B2
// shape predates the binding).
func baseReplaceApplyBody(workspaceID, digest string) string {
	b := `{"mode":"replace","workspace_id":` + packageJSONString(workspaceID)
	if digest == "" {
		return b + `}`
	}
	return b + `,"plan_digest":` + packageJSONString(digest) + `}`
}

func TestBaseReplanReturnsAPerPlanDigest(t *testing.T) {
	resetBaseGWKinds(t)
	api := packageAPI(t)
	usePackageSeams(t)
	raw := baseGWV3WithKinds(t, []string{"b2-source-00"}, []string{"Base Agent"}, nil)
	staging := baseStagedUpload(t, api, raw)

	got := baseReplanPost(t, api, staging, `{"mode":"new","decisions":[]}`)
	require.Equal(t, http.StatusOK, got.Code,
		"r3 I15: the replan answers 200 (POST preview); body=%s", got.Body)
	var preview map[string]any
	require.NoError(t, json.Unmarshal(got.Body, &preview), "the replan answer is JSON")
	digest, _ := preview["plan_digest"].(string)
	require.Regexp(t, regexp.MustCompile(`^[0-9a-f]{64}$`), digest,
		"D8-7: plan_digest is a sha256 (64 lowercase hex characters)")

	// The same plan again: the same digest (per-plan, deterministic).
	again := baseReplanPost(t, api, staging, `{"mode":"new","decisions":[]}`)
	require.Equal(t, http.StatusOK, again.Code, "body=%s", again.Body)
	var againPreview map[string]any
	require.NoError(t, json.Unmarshal(again.Body, &againPreview))
	require.Equal(t, digest, againPreview["plan_digest"],
		"BASE-23: the same mode and decisions give the same digest")

	// A different mode is a different plan.
	replacePlan := baseReplanPost(t, api, staging, `{"mode":"replace","decisions":[]}`)
	require.Equal(t, http.StatusOK, replacePlan.Code, "body=%s", replacePlan.Body)
	var replacePreview map[string]any
	require.NoError(t, json.Unmarshal(replacePlan.Body, &replacePreview))
	require.NotEqual(t, digest, replacePreview["plan_digest"],
		"BASE-23: the digest binds the mode — replace is a different plan")

	// A different decision set is a different plan.
	decided := baseReplanPost(t, api, staging,
		`{"mode":"new","decisions":[{"ref":"agent:b2-source-00","action":"add"}]}`)
	require.Equal(t, http.StatusOK, decided.Code, "body=%s", decided.Body)
	var decidedPreview map[string]any
	require.NoError(t, json.Unmarshal(decided.Body, &decidedPreview))
	require.NotEqual(t, digest, decidedPreview["plan_digest"],
		"BASE-23: the digest binds the decisions")
}

func TestBaseApplyReplaceRequiresDigestAndReauthBeforeAnyWrite(t *testing.T) {
	resetBaseGWKinds(t)
	api := packageAPI(t)
	usePackageSeams(t)
	ws := createWorkspaceViaAPI(t, api, "BaseBinding", "")
	raw := baseGWV3WithKinds(t, []string{"b2-source-00"}, []string{"Base Agent"}, nil)
	staging := baseStagedUpload(t, api, raw)

	replan := baseReplanPost(t, api, staging, `{"mode":"replace","decisions":[]}`)
	require.Equal(t, http.StatusOK, replan.Code, "body=%s", replan.Body)
	var replanAnswer map[string]any
	require.NoError(t, json.Unmarshal(replan.Body, &replanAnswer))
	digest, _ := replanAnswer["plan_digest"].(string)
	require.NotEmpty(t, digest, "the replan digest is available")

	t.Run("apply_replace_without_digest_is_400_plan_digest_required", func(t *testing.T) {
		got := callPackageApply(t, api, staging, applyBody("replace", ws))
		require.Equal(t, http.StatusBadRequest, got.Code,
			"BASE-23: replace without plan_digest is 400; body=%s", got.Body)
		require.Contains(t, got.Body, "plan_digest_required", "the frozen code names the refusal")
		require.NoFileExists(t, b2JournalPath(api.homePath, staging),
			"the refusal happens before any write")
	})

	t.Run("apply_replace_with_a_wrong_digest_is_409_plan_digest_mismatch", func(t *testing.T) {
		got := callPackageApply(t, api, staging,
			baseReplaceApplyBody(ws, "0000000000000000000000000000000000000000000000000000000000000000"))
		require.Equal(t, http.StatusConflict, got.Code,
			"BASE-23: a digest that is not the current plan's is 409; body=%s", got.Body)
		require.Contains(t, got.Body, "plan_digest_mismatch", "the frozen code names the refusal")
		require.NoFileExists(t, b2JournalPath(api.homePath, staging),
			"nothing was written on a digest mismatch")
		// The staging stays usable: the replan still answers.
		still := baseReplanPost(t, api, staging, `{"mode":"replace","decisions":[]}`)
		require.Equal(t, http.StatusOK, still.Code,
			"the staging stays usable after a digest mismatch")
	})

	t.Run("apply_replace_without_reauth_token_is_403_before_any_write", func(t *testing.T) {
		// A correct digest but no X-Reauth-Token: requireReAuth refuses with
		// 403 before any write and the staging stays ready.
		req := packageAuthRequest(t, http.MethodPost, "/api/v1/packages/import/"+staging+"/apply",
			strings.NewReader(baseReplaceApplyBody(ws, digest)))
		req.Header.Set("Content-Type", "application/json")
		req = withReAuthAdminNoToken(req)
		w := serveRegisteredPackage(t, api, req)
		require.Equal(t, http.StatusForbidden, w.Code,
			"BASE-23: replace needs X-Reauth-Token; body=%s", w.Body)
		require.NoFileExists(t, b2JournalPath(api.homePath, staging),
			"the reauth refusal happens before any write")
		still := baseReplanPost(t, api, staging, `{"mode":"replace","decisions":[]}`)
		require.Equal(t, http.StatusOK, still.Code, "the staging stays ready")
	})

	t.Run("apply_replace_with_digest_and_reauth_passes_the_binding_gate", func(t *testing.T) {
		// With the digest AND the token the binding gate passes; the full
		// replace outcome is B8's surface, so nothing about the result's
		// items is asserted — only that neither binding refusal fires.
		req := packageAuthRequest(t, http.MethodPost, "/api/v1/packages/import/"+staging+"/apply",
			strings.NewReader(baseReplaceApplyBody(ws, digest)))
		req.Header.Set("Content-Type", "application/json")
		req = withReAuthAdmin(t, api, req)
		w := serveRegisteredPackage(t, api, req)
		require.NotEqual(t, http.StatusBadRequest, w.Code, "the digest was accepted; body=%s", w.Body)
		require.NotEqual(t, http.StatusForbidden, w.Code, "the reauth token was accepted; body=%s", w.Body)
	})
}

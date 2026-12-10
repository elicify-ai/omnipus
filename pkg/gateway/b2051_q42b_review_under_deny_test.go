//go:build goolm && stdjson

package gateway

// Oracle: founder Q42 B 1580129922607878148; CA d885e671; Skills & Tools
// US4 AS2/AS3, S-27/S-28 and C-13. Review is not publication. In particular,
// allowing the review under Deny must not allow either an install or a load.
// Real handlers, filesystem and registered agent Skill; only catalog I/O is fake.
import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

const q42bSkillName = "q42b-review-helper"
const q42bBodyMarker = "Q42B-STAGED-INSTRUCTIONS-MUST-NOT-BE-AVAILABLE"
const q42bMarkdown = "---\nname: " + q42bSkillName + "\ndescription: Use when testing a staged install review.\nmetadata:\n  category: research\n---\n\n" + q42bBodyMarker + "\n"

func q42bUpload(t *testing.T, api *restAPI) string {
	t.Helper()
	return uat2StoreUpload(t, api, q42bSkillName+".zip", uat2BuildZip(t, []uat2ZipEntry{
		{name: "SKILL.md", mode: 0o644, body: q42bMarkdown},
	}))
}

func q42bReview(t *testing.T, api *restAPI, source map[string]any) gen.SkillInstallReview {
	t.Helper()
	w := uat2PostSkills(t, api, "/api/v1/skills/install/review", source)
	require.Equal(t, http.StatusOK, w.Code,
		"Q42 B / S-27: an unverified skill opens a review, even under Deny; got %d: %s", w.Code, w.Body.String())
	var review gen.SkillInstallReview
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &review), "C-13: the answer is a review, not a refusal")
	require.NotEmpty(t, review.ReviewId, "C-13: returned review has an id")
	require.False(t, review.Verified, "Q42 B: this fixture is unverified")
	require.Equal(t, gen.SkillInstallReviewVerificationNoRegistryHash, review.Verification)
	require.Regexp(t, "^[a-f0-9]{64}$", review.Revision, "C-13: review binds a content revision")
	return review
}

func q42bNotPublished(t *testing.T, api *restAPI, name string) {
	t.Helper()
	_, err := os.Stat(filepath.Join(api.homePath, "skills", name))
	require.ErrorIs(t, err, os.ErrNotExist, "S-28/C-13: no published folder for %s", name)
}

func q42bDenyRefusal(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, http.StatusForbidden, w.Code, "S-28: install under Deny is 403: %s", w.Body.String())
	var refusal gen.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &refusal))
	// The literal oracle is copied from S-28/C-3, not from a production constant.
	require.Equal(t, c3DenyInstallRefusal, refusal.Error, "S-28: the exact refusal sentence survives")
}

func TestB2051Q42BReviewUnderDenyUpload(t *testing.T) {
	api := trustDenyAPI(t)
	ref := q42bUpload(t, api)
	review := q42bReview(t, api, map[string]any{"upload_id": ref})
	require.Equal(t, q42bSkillName, review.Name)
	q42bNotPublished(t, api, q42bSkillName)
}

func TestB2051Q42BReviewUnderDenyCatalog(t *testing.T) {
	api := trustDenyAPI(t)
	review := q42bReview(t, api, map[string]any{"slug": q42bSkillName})
	require.Equal(t, q42bSkillName, review.Name)
	q42bNotPublished(t, api, q42bSkillName)
}

func TestB2051Q42BReviewedInstallUnderDenyRefused(t *testing.T) {
	api := trustDenyAPI(t)
	ref := q42bUpload(t, api)
	// This prerequisite is deliberately under Deny: a review staged under Allow
	// would not exercise the founder's newly reachable path.
	review := q42bReview(t, api, map[string]any{"upload_id": ref})
	stageDir := q42bStagedPath(t, api, review)
	q42bNotPublished(t, api, q42bSkillName)
	w := uat2PostSkills(t, api, "/api/v1/skills/install", map[string]any{
		"upload_id": ref, "review_id": review.ReviewId, "category": "research",
	})
	q42bDenyRefusal(t, w)
	q42bNotPublished(t, api, q42bSkillName)
	_, err := os.Stat(stageDir)
	require.ErrorIs(t, err, os.ErrNotExist, "C-13: the Deny refusal removes the original review stage folder")

	// The POST /skills/install contract names 409 for an already-failed review.
	w = uat2PostSkills(t, api, "/api/v1/skills/install", map[string]any{
		"upload_id": ref, "review_id": review.ReviewId, "category": "research",
	})
	require.Equal(t, http.StatusConflict, w.Code, "C-13: retrying the failed Deny review is refused: %s", w.Body.String())
	// C-13 fixes the repeated reason, not the HTTP error's prefix/punctuation.
	var retry gen.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &retry), "C-13: retry returns a JSON error")
	require.Contains(t, retry.Error, strings.TrimSuffix(c3DenyInstallRefusal, "."), "C-13: retry retains the original S-28 Deny refusal")
	require.NotContains(t, retry.Error, "The skill changed after review", "C-13: a failed review must not turn into a stale-review refusal")
	q42bNotPublished(t, api, q42bSkillName)
}

func TestB2051Q42BStagedDenyReviewNotListedOrAgentLoadable(t *testing.T) {
	// This fixture has a real registered agent and an installed, granted control.
	// The simpler trustDenyAPI has no roster and cannot prove a nonempty listing.
	h := newNativeSkillHarness(t, "deny", "allow")
	api := h.api
	inst, ok := api.agentLoop.GetRegistry().GetAgent("test-agent")
	require.True(t, ok, "instrument: a real agent is registered")
	tool, ok := inst.Tools.Get("Skill")
	require.True(t, ok, "instrument: use the actual registered Skill, no injected resolver")
	meta, err := api.agentLoop.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", inst.ID)
	require.NoError(t, err)
	ctx := tools.WithTranscriptSessionID(tools.WithAgentID(context.Background(), inst.ID), meta.ID)
	// A positive load with the very same tool proves an error is not an unwired
	// resolver. Return to Deny before opening the review or observing its copy.
	api.agentLoop.GetConfig().Sandbox.SkillTrust = config.SkillTrustAllow
	control := tool.Execute(ctx, map[string]any{"name": "notes-helper"})
	require.False(t, control.IsError, "instrument: installed/granted control loads: %s", control.ForLLM)
	require.Contains(t, control.ForLLM, "F18-NOTES-R1-INSTRUCTIONS-9Z")
	api.agentLoop.GetConfig().Sandbox.SkillTrust = config.SkillTrustDeny
	ref := q42bUpload(t, api)
	review := q42bReview(t, api, map[string]any{"upload_id": ref})

	// Prove that this is a real staged package, not the vacuous absence of both
	// staged and published content. Never synthesize a review record in the test.
	api.installReviews.mu.Lock()
	rv := api.installReviews.byID[review.ReviewId]
	api.installReviews.mu.Unlock()
	require.NotNil(t, rv, "C-13: an actual review owns the staged copy")
	staged, err := os.ReadFile(filepath.Join(rv.stageDir, "SKILL.md"))
	require.NoError(t, err)
	require.Equal(t, q42bMarkdown, string(staged), "the review really holds the uploaded bytes")
	q42bNotPublished(t, api, q42bSkillName)

	w := httptest.NewRecorder()
	api.HandleSkills(w, httptest.NewRequest(http.MethodGet, "/api/v1/skills", nil))
	require.Equal(t, http.StatusOK, w.Code, "GET skills is healthy: %s", w.Body.String())
	var listed []gen.Skill
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listed))
	ids := make([]string, 0, len(listed))
	for _, skill := range listed {
		ids = append(ids, skill.Id)
	}
	require.Contains(t, ids, "notes-helper", "instrument: GET skills sees the installed control")
	require.NotContains(t, ids, q42bSkillName, "CA condition: staged skill is not listed")
	loaded := tool.Execute(ctx, map[string]any{"name": q42bSkillName})
	require.True(t, loaded.IsError, "CA condition: an agent cannot load the staged skill: %s", loaded.ForLLM)
	require.NotContains(t, loaded.ForLLM, q42bBodyMarker, "staged instructions never reach the agent")
}

func TestB2051Q42BDirectInstallUnderDenyStillRefused(t *testing.T) {
	t.Run("REST upload without review", func(t *testing.T) {
		api := trustDenyAPI(t)
		zip := uat2BuildZip(t, []uat2ZipEntry{{name: "SKILL.md", mode: 0o644, body: q42bMarkdown}})
		q42bDenyRefusal(t, uat2InstallZip(t, api, q42bSkillName, zip))
		q42bNotPublished(t, api, q42bSkillName)
	})
	t.Run("install_skill", func(t *testing.T) {
		api := trustDenyAPI(t)
		root := filepath.Join(api.homePath, "skills")
		manager := skills.NewRegistryManager()
		manager.AddRegistry(&fakeSkillRegistry{})
		tool := tools.NewInstallSkillTool(manager, root)
		tool.SetSkillTrust(func() config.SkillTrustLevel { return config.SkillTrustDeny })
		result := tool.Execute(context.Background(), map[string]any{"slug": q42bSkillName, "registry": "fake"})
		require.True(t, result.IsError, "S-28b: agent install refuses under Deny: %s", result.ForLLM)
		require.Equal(t, c3DenyInstallRefusal, installRefusalReason(result.ForLLM))
		require.Equal(t, c3DenyInstallRefusal, installRefusalErrorMessage(result.ForLLM))
		q42bNotPublished(t, api, q42bSkillName)
	})
}

func TestB2051Q42BMalwareBlockedReviewStillRefused(t *testing.T) {
	for _, trust := range []config.SkillTrustLevel{config.SkillTrustDeny, config.SkillTrustAsk, config.SkillTrustAllow} {
		t.Run(string(trust), func(t *testing.T) {
			api := trustDenyAPI(t)
			api.agentLoop.GetConfig().Sandbox.SkillTrust = trust
			api.skillRegistry = &fakeSkillRegistry{installRes: &skills.InstallResult{IsMalwareBlocked: true}}
			w := uat2PostSkills(t, api, "/api/v1/skills/install/review", map[string]any{"slug": q42bSkillName})
			require.Equal(t, http.StatusForbidden, w.Code, "moderation must refuse before offering a review: %s", w.Body.String())
			require.Empty(t, api.installReviews.byID, "malware-blocked content is never offered for review")
			q42bNotPublished(t, api, q42bSkillName)
		})
	}
}

func TestB2051Q42BAskAndAllowReviewedInstallUnchanged(t *testing.T) {
	for _, trust := range []config.SkillTrustLevel{config.SkillTrustAsk, config.SkillTrustAllow} {
		t.Run(string(trust), func(t *testing.T) {
			api := trustDenyAPI(t)
			api.agentLoop.GetConfig().Sandbox.SkillTrust = trust
			ref := q42bUpload(t, api)
			review := q42bReview(t, api, map[string]any{"upload_id": ref})
			q42bNotPublished(t, api, q42bSkillName)
			w := uat2PostSkills(t, api, "/api/v1/skills/install", map[string]any{
				"upload_id": ref, "review_id": review.ReviewId, "category": "research",
			})
			require.Equal(t, http.StatusOK, w.Code, "C-3/C-13: reviewed Ask/Allow still installs: %s", w.Body.String())
			var installed gen.Skill
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &installed))
			require.Equal(t, q42bSkillName, installed.Id)
			require.Equal(t, review.Revision, installed.Revision, "C-13: exactly the reviewed content is published")
			body, err := os.ReadFile(filepath.Join(api.homePath, "skills", q42bSkillName, "SKILL.md"))
			require.NoError(t, err)
			require.Equal(t, q42bMarkdown, string(body))
		})
	}
}

// q42bStagedPath saves the original path before cleanup can clear it. A real
// staged payload is the positive control for the later absence assertion.
func q42bStagedPath(t *testing.T, api *restAPI, review gen.SkillInstallReview) string {
	t.Helper()
	api.installReviews.mu.Lock()
	rv := api.installReviews.byID[review.ReviewId]
	var stageDir string
	if rv != nil {
		stageDir = rv.stageDir
	}
	api.installReviews.mu.Unlock()
	require.NotNil(t, rv, "C-13: the returned review owns an actual staged copy")
	require.NotEmpty(t, stageDir, "instrument: capture the stage path before cleanup")
	body, err := os.ReadFile(filepath.Join(stageDir, "SKILL.md"))
	require.NoError(t, err, "instrument: the staged file exists before cleanup")
	require.Equal(t, q42bMarkdown, string(body), "instrument: this is the reviewed upload, not an empty directory")
	return stageDir
}

func q42bNotListed(t *testing.T, api *restAPI) {
	t.Helper()
	w := httptest.NewRecorder()
	api.HandleSkills(w, httptest.NewRequest(http.MethodGet, "/api/v1/skills", nil))
	require.Equal(t, http.StatusOK, w.Code, "C-13: GET skills remains healthy: %s", w.Body.String())
	var listed []gen.Skill
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &listed))
	ids := make([]string, 0, len(listed))
	for _, skill := range listed {
		ids = append(ids, skill.Id)
	}
	require.Contains(t, ids, "notes-helper", "instrument: the installed control is still listed")
	require.NotContains(t, ids, q42bSkillName, "C-13: discarded staged content is not an installed skill")
}

func q42bReviewStatus(t *testing.T, api *restAPI, review gen.SkillInstallReview, want gen.SkillInstallReviewStatusState) {
	t.Helper()
	w := httptest.NewRecorder()
	api.HandleSkills(w, httptest.NewRequest(http.MethodGet, "/api/v1/skills/install/review/"+review.ReviewId, nil))
	require.Equal(t, http.StatusOK, w.Code, "C-13/FR-068: the operation record remains readable: %s", w.Body.String())
	var status gen.SkillInstallReviewStatus
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &status))
	require.Equal(t, review.ReviewId, status.ReviewId, "C-13: status belongs to this review")
	require.Equal(t, review.Revision, status.Revision, "C-13: status retains the reviewed revision")
	require.Equal(t, want, status.State, "C-13: staged and terminal operation states must not be confused")
}

// C-13/FR-068 and CA Q42 B: opening a review under Deny does not change Cancel.
func TestB2051Q42BDenyStagedReviewCancelDiscardsCopy(t *testing.T) {
	api := newNativeSkillHarness(t, "deny", "allow").api
	ref := q42bUpload(t, api)
	review := q42bReview(t, api, map[string]any{"upload_id": ref})
	stageDir := q42bStagedPath(t, api, review)
	q42bNotPublished(t, api, q42bSkillName)

	w := httptest.NewRecorder()
	api.HandleSkills(w, httptest.NewRequest(http.MethodDelete, "/api/v1/skills/install/review/"+review.ReviewId, nil))
	require.Equal(t, http.StatusNoContent, w.Code, "C-13: Cancel discards the Deny-staged review: %s", w.Body.String())
	require.Empty(t, w.Body.String(), "C-13: DELETE 204 has no response body")
	_, err := os.Stat(stageDir)
	require.ErrorIs(t, err, os.ErrNotExist, "C-13: Cancel removes the original stage folder, not merely its record")
	q42bNotPublished(t, api, q42bSkillName)
	q42bNotListed(t, api)
	// The staged review is gone, but C-13 keeps its cancelled operation record
	// for 15 minutes. A 404 expectation here would contradict that contract.
	q42bReviewStatus(t, api, review, gen.SkillInstallReviewStatusStateCancelled)

	w = uat2PostSkills(t, api, "/api/v1/skills/install", map[string]any{
		"upload_id": ref, "review_id": review.ReviewId, "category": "research",
	})
	require.Equal(t, http.StatusConflict, w.Code, "C-13: a cancelled review cannot be submitted: %s", w.Body.String())
	q42bNotPublished(t, api, q42bSkillName)
}

// C-13 specifies a 15-minute staging lifetime, not a sleep or the implementation's
// own TTL constant. Observe just before, at and just after that independent limit.
func TestB2051Q42BDenyStagedReviewExpiresAndDiscardsCopy(t *testing.T) {
	api := newNativeSkillHarness(t, "deny", "allow").api
	start := time.Date(2026, time.December, 9, 10, 0, 0, 0, time.UTC)
	now := start
	restore := api.setInstallReviewClock(func() time.Time { return now })
	defer restore()
	ref := q42bUpload(t, api)
	review := q42bReview(t, api, map[string]any{"upload_id": ref})
	stageDir := q42bStagedPath(t, api, review)
	q42bNotPublished(t, api, q42bSkillName)

	now = start.Add(15*time.Minute - time.Nanosecond)
	q42bReviewStatus(t, api, review, gen.SkillInstallReviewStatusStateStaged)
	require.DirExists(t, stageDir, "C-13: the review must not expire before its 15 minutes")

	now = start.Add(15 * time.Minute)
	q42bReviewStatus(t, api, review, gen.SkillInstallReviewStatusStateExpired)
	_, err := os.Stat(stageDir)
	require.ErrorIs(t, err, os.ErrNotExist, "C-13: reaching 15 minutes removes the original stage folder")
	q42bNotPublished(t, api, q42bSkillName)
	q42bNotListed(t, api)

	now = start.Add(15*time.Minute + time.Nanosecond)
	w := uat2PostSkills(t, api, "/api/v1/skills/install", map[string]any{
		"upload_id": ref, "review_id": review.ReviewId, "category": "research",
	})
	require.Equal(t, http.StatusGone, w.Code, "C-13: an expired Deny review cannot install: %s", w.Body.String())
	var refusal gen.ErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &refusal))
	require.Equal(t, "This review expired. Open the skill again to review it.", refusal.Error, "C-13: exact expiry refusal")
	q42bNotPublished(t, api, q42bSkillName)
}

// C-13 publish-time recheck, S-27 confirmation and S-28/C-3: the trust value
// recorded when opening the review must not outlive a real permission change.
func TestB2051Q42BTrustChangedToDenyDuringReviewRefusesInstall(t *testing.T) {
	for _, trust := range []config.SkillTrustLevel{config.SkillTrustAllow, config.SkillTrustAsk} {
		t.Run(string(trust)+" to deny", func(t *testing.T) {
			api := newNativeSkillHarness(t, string(trust), "allow").api
			t.Setenv("OMNIPUS_BEARER_TOKEN", permissionsTestBearer)
			routes := routeTable{}
			api.registerAdditionalEndpoints(routes)
			w := getPermissions(t, api, routes)
			require.Equal(t, http.StatusOK, w.Code, "instrument: read the real starting trust: %s", w.Body.String())
			var before gen.PermissionSettings
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &before))
			require.Equal(t, gen.ToolPolicy(trust), before.SkillTrust, "instrument: review starts under the requested Allow/Ask value")

			ref := q42bUpload(t, api)
			review := q42bReview(t, api, map[string]any{"upload_id": ref})
			stageDir := q42bStagedPath(t, api, review)
			q42bNotPublished(t, api, q42bSkillName)
			w = patchPermissions(t, api, routes, `{"skill_trust":"deny"}`)
			require.Equal(t, http.StatusOK, w.Code, "C-2/C-13: trust changes through the registered PATCH route: %s", w.Body.String())
			w = getPermissions(t, api, routes)
			require.Equal(t, http.StatusOK, w.Code, "instrument: read back trust after PATCH: %s", w.Body.String())
			var after gen.PermissionSettings
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &after))
			require.Equal(t, gen.ToolPolicy("deny"), after.SkillTrust, "C-2/C-13: the stored trust really changed to Deny")

			w = uat2PostSkills(t, api, "/api/v1/skills/install", map[string]any{
				"upload_id": ref, "review_id": review.ReviewId, "category": "research",
			})
			q42bDenyRefusal(t, w)
			q42bNotPublished(t, api, q42bSkillName)
			_, err := os.Stat(stageDir)
			require.ErrorIs(t, err, os.ErrNotExist, "C-13: the Deny refusal removes the original review stage folder")

			// The POST /skills/install contract names 409 for an already-failed review.
			w = uat2PostSkills(t, api, "/api/v1/skills/install", map[string]any{
				"upload_id": ref, "review_id": review.ReviewId, "category": "research",
			})
			require.Equal(t, http.StatusConflict, w.Code, "C-13: retrying the failed Deny review is refused: %s", w.Body.String())
			// C-13 fixes the repeated reason, not the HTTP error's prefix/punctuation.
			var retry gen.ErrorResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &retry), "C-13: retry returns a JSON error")
			require.Contains(t, retry.Error, strings.TrimSuffix(c3DenyInstallRefusal, "."), "C-13: retry retains the original S-28 Deny refusal")
			require.NotContains(t, retry.Error, "The skill changed after review", "C-13: a failed review must not turn into a stale-review refusal")
			q42bNotPublished(t, api, q42bSkillName)
		})
	}
}

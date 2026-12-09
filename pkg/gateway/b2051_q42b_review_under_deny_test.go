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
	"testing"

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
	q42bNotPublished(t, api, q42bSkillName)
	w := uat2PostSkills(t, api, "/api/v1/skills/install", map[string]any{
		"upload_id": ref, "review_id": review.ReviewId, "category": "research",
	})
	q42bDenyRefusal(t, w)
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

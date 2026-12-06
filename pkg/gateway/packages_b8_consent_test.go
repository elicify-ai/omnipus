package gateway

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B8T-05 / D8-4: resolved replace/merge needs explicit plan consent, not
// another password. Expected status/code comes from the spec, never a stub.
func TestB8Consent_MissingAndChangedDigest(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode+"_missing", func(t *testing.T) {
			f := newB8GatewayFixture(t, true)
			before := b2WriteImage(t, f.api.homePath)
			got := b8Apply(t, f, f.first, mode, nil, nil)
			require.Equal(t, before, b2WriteImage(t, f.api.homePath))
			state, err := f.api.packageRegistry().State(f.id)
			require.NoError(t, err)
			require.Equal(t, omnpkg.StagingReady, state)
			requirePackageStatus(t, got, http.StatusBadRequest, "plan_digest_required")
		})
		t.Run(mode+"_changed", func(t *testing.T) {
			f := newB8GatewayFixture(t, true)
			p, _ := b8AgentRow(t, b8Replan(t, f, f.first, mode, nil))
			require.NotNil(t, p.PlanDigest)
			require.Regexp(t, `^[a-f0-9]{64}$`, *p.PlanDigest)
			wrong := []byte(*p.PlanDigest)
			if wrong[0] == '0' {
				wrong[0] = '1'
			} else {
				wrong[0] = '0'
			}
			digest := string(wrong)
			before := b2WriteImage(t, f.api.homePath)
			got := b8Apply(t, f, f.first, mode, &digest, nil)
			require.Equal(t, before, b2WriteImage(t, f.api.homePath))
			requirePackageStatus(t, got, http.StatusConflict, "plan_digest_mismatch")
			state, err := f.api.packageRegistry().State(f.id)
			require.NoError(t, err)
			require.Equal(t, omnpkg.StagingReady, state, "mismatch leaves the staged upload usable")
		})
	}
}

// CA146 supersedes the earlier wrong-person-denied oracle: import staging
// has no per-person ownership. Both cookie sessions are authenticated for real.
func TestB8Consent_SecondSignedInPersonCanReplanAndApply(t *testing.T) {
	f := newB8GatewayFixture(t, true) // uploaded by first person
	before := b2WriteImage(t, f.api.homePath)
	first, row := b8AgentRow(t, b8Replan(t, f, f.first, "replace", nil))
	require.Equal(t, "replace", string(row.Action))
	require.NotNil(t, first.PlanDigest)
	second, row := b8AgentRow(t, b8Replan(t, f, f.other, "replace", nil))
	require.NotNil(t, row.TargetId)
	require.Equal(t, b8LiveAgentID, *row.TargetId)
	require.Equal(t, first.PlanDigest, second.PlanDigest, "identity is not an import-plan input")
	require.Equal(t, before, b2WriteImage(t, f.api.homePath), "both replans are read-only")
	got := b8Apply(t, f, f.other, "replace", second.PlanDigest, nil)
	require.Equal(t, http.StatusOK, got.Code, "CA146: another signed-in person is allowed, no reauth token/password; body=%s", got.Body)
	var result gen.PackageImportResult
	require.NoError(t, json.Unmarshal(got.Body, &result))
	require.Equal(t, "replace", string(result.Mode))
	agent, err := agentstore.New(f.api.homePath).Get(b8LiveAgentID)
	require.NoError(t, err)
	require.Equal(t, "Drafts", agent.Description, "bundle description reached the actual target")
	require.Equal(t, " writer ", agent.Name, "Replace retains the live name")
}

func TestB8Consent_AllAddNewNeedsNoDigestAndNoSignInIs401(t *testing.T) {
	t.Run("new_all_add", func(t *testing.T) {
		f := newB8GatewayFixture(t, false)
		got := b8Apply(t, f, f.other, "new", nil, nil)
		require.Equal(t, http.StatusOK, got.Code, "all-add new remains digest optional; body=%s", got.Body)
		var result gen.PackageImportResult
		require.NoError(t, json.Unmarshal(got.Body, &result))
		require.Equal(t, "new", string(result.Mode))
		require.Len(t, result.Created, 1)
		require.Equal(t, specSourceID, result.Created[0].SourceId)
		_, err := agentstore.New(f.api.homePath).Get(result.Created[0].NewId)
		require.NoError(t, err, "not only a success response: the added agent exists")
	})
	t.Run("no_sign_in_valid_csrf", func(t *testing.T) {
		f := newB8GatewayFixture(t, true)
		before := b2WriteImage(t, f.api.homePath)
		got := b8Apply(t, f, "", "replace", nil, nil)
		require.Equal(t, http.StatusUnauthorized, got.Code, "valid CSRF reaches the auth refusal; body=%s", got.Body)
		require.Equal(t, before, b2WriteImage(t, f.api.homePath))
		state, err := f.api.packageRegistry().State(f.id)
		require.NoError(t, err)
		require.Equal(t, omnpkg.StagingReady, state)
	})
}

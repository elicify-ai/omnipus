package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/stretchr/testify/require"
)

func laneB2ReservedProviderCall(t *testing.T, f *laneB2ImageRESTFixture, method, subpath, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1/providers/"+subpath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+laneB2Bearer)
	r = r.WithContext(context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, f.api.agentLoop.GetConfig()))
	r = withReAuthAdmin(t, f.api, r)
	w := httptest.NewRecorder()
	// Use the generic dispatcher: the exact /providers/image-model route is
	// allowed to handle its own PUT/DELETE and is tested separately in T-04.
	f.api.HandleProviders(w, isolateRateLimit(t, r))
	return w
}

func laneB2ReservedProviderCallUnsigned(t *testing.T, f *laneB2ImageRESTFixture, method, subpath, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1/providers/"+subpath, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r = r.WithContext(context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, f.api.agentLoop.GetConfig()))
	w := httptest.NewRecorder()
	f.api.HandleProviders(w, isolateRateLimit(t, r))
	return w
}

func laneB2ExpectReservedID(t *testing.T, w *httptest.ResponseRecorder, id string) {
	t.Helper()
	e := laneB2ImageError(t, w, http.StatusBadRequest)
	require.Equal(t, fmt.Sprintf("unknown provider %q", id), e.Error)
	require.Equal(t, new("id"), e.Field)
}

// FR-10: both exact route words are reserved, not their prefixes/suffixes.
// Seed old rows directly so DELETE cannot pass simply because a row is absent.
func TestLaneB22310ImagePathsAreNotProviderIDsInGenericSettings(t *testing.T) {
	allowLoopbackProviderEndpoints(t)
	up := startProbeUpstream(t)
	rows := make([]*config.ModelConfig, 0, 3)
	rows = append(rows, deleteTestAnthropicRow())
	const fixtureRef = "B2_RESERVED_IMAGE_ID_FIXTURE"
	for _, id := range []string{"image-model", "image-models"} {
		row := laneB2ImageProvider(id, "fixture-chat", fixtureRef)
		row.APIBase, row.Protocol, row.Custom = up.URL, "openai-compatible", true
		rows = append(rows, row)
	}
	f := newLaneB2ImageREST(t, rows, fixtureRef)
	before := f.raw(t)
	t.Run("unsigned delete is refused", func(t *testing.T) {
		removed := laneB2ReservedProviderCallUnsigned(t, f, http.MethodDelete, "anthropic", "")
		require.Equal(t, http.StatusUnauthorized, removed.Code, removed.Body.String())
		require.Equal(t, "authentication required", laneB2ImageError(t, removed, http.StatusUnauthorized).Error)
		require.Equal(t, before, f.raw(t), "an unsigned delete must not change provider rows")
	})
	body := fmt.Sprintf(`{"api_base":%q,"protocol":"openai-compatible","model":"fixture-chat","api_key":"fixture-only"}`, up.URL)
	for _, id := range []string{"image-model", "image-models"} {
		t.Run(id, func(t *testing.T) {
			laneB2ExpectReservedID(t, laneB2ReservedProviderCall(t, f, http.MethodPut, id, body), id)
			removed := laneB2ReservedProviderCall(t, f, http.MethodDelete, id, "")
			require.Equal(t, "provider not found", laneB2ImageError(t, removed, http.StatusNotFound).Error)
			entitlement := laneB2ReservedProviderCall(t, f, http.MethodPost, id+"/entitlement", "")
			require.Equal(t, fmt.Sprintf("unknown provider %q", id), laneB2ImageError(t, entitlement, http.StatusNotFound).Error)
			require.Equal(t, before, f.raw(t), "no reserved provider mutation")
			require.Zero(t, up.requests(), "no reserved name reached the local provider")
		})
	}
	for _, id := range []string{"my-image-model", "image-models-alt"} {
		t.Run(id, func(t *testing.T) {
			put := laneB2ReservedProviderCall(t, f, http.MethodPut, id, body)
			require.Equal(t, http.StatusOK, put.Code, put.Body.String())
			var saved gen.Provider
			require.NoError(t, json.Unmarshal(put.Body.Bytes(), &saved))
			require.Equal(t, id, saved.Id)
			require.Contains(t, diskProviderIDs(t, f.api.homePath), id)
			// With no catalogue loaded, admission does not mark the row custom.
			// FR-021 lists this row live over its saved OpenAI-compatible endpoint.
			require.Nil(t, saved.Custom)
			beforeListing := up.requests()
			entitlement := laneB2ReservedProviderCall(t, f, http.MethodPost, id+"/entitlement", "")
			require.NotContains(t, entitlement.Body.String(), fmt.Sprintf("unknown provider %q", id))
			got := entitlementBody(t, entitlement)
			require.False(t, got.Cached)
			require.False(t, got.CheckedAt.IsZero())
			require.Equal(t, []gen.EntitlementModel{{Id: "live-model", Entitled: true, Limits: gen.EntitlementModelLimitsUnknown}}, got.Models)
			require.Equal(t, beforeListing+1, up.requests(), "entitlement used the ordinary live listing once")
			removed := laneB2ReservedProviderCall(t, f, http.MethodDelete, id, "")
			require.Equal(t, http.StatusOK, removed.Code, removed.Body.String())
			require.Equal(t, true, deleteRespBody(t, removed)["deleted"])
			require.NotContains(t, diskProviderIDs(t, f.api.homePath), id)
		})
	}
}

func TestLaneB22310ImagePathsAreNotProviderIDsInOnboarding(t *testing.T) {
	withEdition(t, config.EditionHosted)
	allowLoopbackProviderEndpoints(t)
	up := startProbeUpstream(t)
	const similar = "image-models-alt"
	for _, id := range []string{"image-model", "image-models", " image-model ", " image-models ", similar} {
		t.Run(id, func(t *testing.T) {
			api, home := newAuthMethodOnboardingAPI(t)
			count := up.requests()
			before := diskConfig(t, home)
			if id == strings.TrimSpace(id) { // the probe contract takes the id as sent
				body := fmt.Sprintf(`{"id":%q,"auth":"api_key","api_key":"fixture-only","protocol":"openai-compatible","api_base":%q,"model":"fixture-chat"}`, id, up.URL)
				req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/probe-provider", strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				w := httptest.NewRecorder()
				api.HandleOnboardingProbeProvider(w, isolateRateLimit(t, signedIn(req)))
				if id == similar {
					require.Equal(t, http.StatusOK, w.Code, w.Body.String())
					var probe gen.ProbeProviderResponse
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &probe))
					require.True(t, probe.Success, w.Body.String())
					require.Greater(t, up.requests(), count, "positive control reached the fixture server")
				} else {
					laneB2ExpectReservedID(t, w, id)
				}
			}
			body := fmt.Sprintf(`{"provider":{"id":%q,"auth_method":"api_key","api_key":"fixture-only","model":"fixture-chat","protocol":"openai-compatible","endpoint":%q}}`, id, up.URL)
			complete := postOnboardingComplete(api, body)
			if id == similar {
				require.Equal(t, http.StatusOK, complete.Code, complete.Body.String())
				require.Contains(t, diskProviderIDs(t, home), id)
			} else {
				laneB2ExpectReservedID(t, complete, strings.TrimSpace(id))
				require.Equal(t, before, diskConfig(t, home))
				require.Equal(t, count, up.requests(), "reserved id was refused before any provider request")
			}
		})
	}
}

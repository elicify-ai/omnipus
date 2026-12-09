package gateway

import (
	"net/http"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// B8T-01, D8-3. Literal 3x3 matrix from the spec; no production validator
// provides the expected status. Both real HTTP entry points are exercised.
func TestB8Matrix_ModeActionAtReplanAndApply(t *testing.T) {
	cases := []struct {
		mode, action string
		allowed      bool
	}{
		{"new", "add", true}, {"new", "replace", false}, {"new", "merge", false},
		{"replace", "add", true}, {"replace", "replace", true}, {"replace", "merge", false},
		{"merge", "add", true}, {"merge", "replace", false}, {"merge", "merge", true},
	}
	for _, tc := range cases {
		t.Run(tc.mode+"_"+tc.action, func(t *testing.T) {
			for _, entry := range []string{"replan", "apply"} {
				t.Run(entry, func(t *testing.T) {
					f := newB8GatewayFixture(t, true)
					decision := gen.PackageImportDecision{Ref: "agent:" + specSourceID, Action: gen.PackageImportDecisionAction(tc.action)}
					if tc.action != "add" {
						id := b8LiveAgentID
						decision.TargetId = &id
					}
					d := []gen.PackageImportDecision{decision}
					before := b2WriteImage(t, f.api.homePath)
					if entry == "apply" && tc.allowed {
						p, _ := b8AgentRow(t, b8Replan(t, f, f.first, tc.mode, d))
						require.NotNil(t, p.PlanDigest)
						got := b8Apply(t, f, f.first, tc.mode, p.PlanDigest, d)
						require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
						return
					}
					var got packageHTTP
					if entry == "replan" {
						got = b8Replan(t, f, f.first, tc.mode, d)
					} else {
						got = b8Apply(t, f, f.first, tc.mode, nil, d)
					}
					require.Equal(t, before, b2WriteImage(t, f.api.homePath), "matrix/replan must not write managed content")
					state, err := f.api.packageRegistry().State(f.id)
					require.NoError(t, err)
					require.Equal(t, omnpkg.StagingReady, state)
					if !tc.allowed {
						er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "target_not_allowed")
						require.NotNil(t, er.Details)
						require.Equal(t, "action_not_in_mode", (*er.Details)["reason"])
						return
					}
					p, row := b8AgentRow(t, got)
					require.NotNil(t, p.Mode)
					require.Equal(t, tc.mode, string(*p.Mode))
					require.Equal(t, tc.action, string(row.Action))
					if tc.action == "add" {
						require.Nil(t, row.TargetId)
					} else {
						require.NotNil(t, row.TargetId)
						require.Equal(t, b8LiveAgentID, *row.TargetId)
					}
				})
			}
		})
	}
}

func TestB8Matrix_AgentNameKeyAndAmbiguousPick(t *testing.T) {
	t.Run("zero_matches_adds", func(t *testing.T) {
		f := newB8GatewayFixture(t, false)
		_, row := b8AgentRow(t, b8Replan(t, f, f.first, "replace", nil))
		require.Equal(t, "add", string(row.Action))
		require.Nil(t, row.TargetId)
	})
	t.Run("one_case_space_match", func(t *testing.T) {
		f := newB8GatewayFixture(t, true) // bundle Writer, live ' writer '
		_, row := b8AgentRow(t, b8Replan(t, f, f.first, "replace", nil))
		require.Equal(t, "replace", string(row.Action))
		require.NotNil(t, row.TargetId)
		require.Equal(t, b8LiveAgentID, *row.TargetId)
	})
	t.Run("many_require_pick_or_explicit_add", func(t *testing.T) {
		f := newB8GatewayFixture(t, true)
		const second = "82828282-8282-4282-8282-828282828282"
		seedListedAgent(t, f.api, config.AgentConfig{ID: second, Name: "WRITER", Type: "custom"})
		before := b2WriteImage(t, f.api.homePath)
		er := requirePackageStatus(t, b8Replan(t, f, f.first, "replace", nil), http.StatusUnprocessableEntity, "target_ambiguous")
		require.NotNil(t, er.Details)
		require.Equal(t, "no_pick", (*er.Details)["reason"])
		require.Equal(t, before, b2WriteImage(t, f.api.homePath))
		id := second
		_, row := b8AgentRow(t, b8Replan(t, f, f.first, "replace", []gen.PackageImportDecision{{Ref: "agent:" + specSourceID, Action: "replace", TargetId: &id}}))
		require.NotNil(t, row.TargetId)
		require.Equal(t, second, *row.TargetId, "the person's pick, not first candidate")
		_, row = b8AgentRow(t, b8Replan(t, f, f.first, "replace", []gen.PackageImportDecision{{Ref: "agent:" + specSourceID, Action: "add"}}))
		require.Equal(t, "add", string(row.Action))
		require.Nil(t, row.TargetId)
	})
}

func TestB8Matrix_InvalidDecisionDoesNotWrite(t *testing.T) {
	for _, reason := range []string{"unknown_ref", "duplicate_ref", "not_a_candidate"} {
		t.Run(reason, func(t *testing.T) {
			f := newB8GatewayFixture(t, true)
			id := b8LiveAgentID
			d := []gen.PackageImportDecision{{Ref: "agent:" + specSourceID, Action: "replace", TargetId: &id}}
			switch reason {
			case "unknown_ref":
				d[0].Ref = "agent:missing"
			case "duplicate_ref":
				d = append(d, d[0])
			case "not_a_candidate":
				other := "83838383-8383-4383-8383-838383838383"
				d[0].TargetId = &other
			}
			before := b2WriteImage(t, f.api.homePath)
			for _, got := range []packageHTTP{b8Replan(t, f, f.first, "replace", d), b8Apply(t, f, f.first, "replace", nil, d)} {
				er := requirePackageStatus(t, got, http.StatusUnprocessableEntity, "target_not_allowed")
				require.NotNil(t, er.Details)
				require.Equal(t, reason, (*er.Details)["reason"])
			}
			require.Equal(t, before, b2WriteImage(t, f.api.homePath))
		})
	}
}

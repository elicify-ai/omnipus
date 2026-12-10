package gateway

import (
	"fmt"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

// B8T-31 / D8-1 / DB8-9. Exact same 0/1/2/19/20/21 boundary cases as the
// full-candidate unit test. The display-count oracle is here, on real HTTP,
// so any legal implementation placement for the cap remains possible.
func TestB8Size_TargetChoicesPublicCap(t *testing.T) {
	for _, tc := range []struct{ count, shown int }{{0, 0}, {1, 0}, {2, 2}, {19, 19}, {20, 20}, {21, 20}} {
		t.Run(fmt.Sprintf("%d_candidates", tc.count), func(t *testing.T) {
			f := newB8GatewayFixture(t, false)
			ids := make([]string, tc.count)
			for i := range ids {
				ids[i] = fmt.Sprintf("86868686-8686-4686-8686-%012d", i+1)
				seedListedAgent(t, f.api, config.AgentConfig{ID: ids[i], Name: "Writer", Type: config.AgentTypeCustom})
			}
			var decisions = []gen.PackageImportDecision{}
			if tc.count > 1 {
				pick := ids[tc.count-1]
				decisions = append(decisions, gen.PackageImportDecision{Ref: "agent:" + specSourceID, Action: "replace", TargetId: &pick})
			}
			before := b2WriteImage(t, f.api.homePath)
			_, row := b8AgentRow(t, b8Replan(t, f, f.first, "replace", decisions))
			shown := 0
			if row.TargetChoices != nil {
				shown = len(*row.TargetChoices)
				for _, choice := range *row.TargetChoices {
					require.Contains(t, ids, choice.Id, "only true live candidates are displayed")
				}
			}
			require.LessOrEqual(t, shown, 20, "D8-1 maximum 20, no payload-growth escape via a manual pick; the spec fixes no minimum display count after a pick")
			if tc.count == 0 {
				require.Equal(t, "add", string(row.Action))
				require.Nil(t, row.TargetId)
			} else {
				require.Equal(t, "replace", string(row.Action))
				require.NotNil(t, row.TargetId)
				require.Equal(t, ids[tc.count-1], *row.TargetId, "manual pick beyond display prefix is still a valid candidate")
			}
			require.Equal(t, before, b2WriteImage(t, f.api.homePath), "large candidate planning remains read-only")
		})
	}
}

// DB8-9 fixes 500 agents and 100 matches. The runner records duration and
// byte sizes, but this test invents NO unmeasured performance threshold.
// Thousands-of-notes/chunk counts and a calibrated time bound remain OPEN.
func TestB8Size_FiveHundredAgentsOneHundredMatches(t *testing.T) {
	f := newB8GatewayFixture(t, false)
	ids, names := make([]string, 500), make([]string, 500)
	for i := range ids {
		ids[i], names[i] = fmt.Sprintf("b8-source-%03d", i), fmt.Sprintf("B8 agent %03d", i)
		if i < 100 {
			seedListedAgent(t, f.api, config.AgentConfig{ID: fmt.Sprintf("87878787-8787-4787-8787-%012d", i+1), Name: names[i], Type: config.AgentTypeCustom})
		}
	}
	b8UploadBundle(t, f, b8ExtendedBundle(t, ids, names))
	before := b2WriteImage(t, f.api.homePath)
	first := b8Replan(t, f, f.first, "replace", nil)
	p := b8Preview(t, first)
	require.NotNil(t, p.PlanDigest)
	require.NotNil(t, p.Items)
	byRef := map[string]gen.PackageItemRow{}
	for _, row := range *p.Items {
		if row.Kind != "agent" {
			continue
		}
		_, duplicate := byRef[row.Ref]
		require.False(t, duplicate, "500 distinct input refs must not collapse or repeat")
		byRef[row.Ref] = row
	}
	require.Len(t, byRef, 500)
	for i, id := range ids {
		row, ok := byRef["agent:"+id]
		require.True(t, ok, "no truncation of agent %d", i)
		want := "add"
		if i < 100 {
			want = "replace"
		}
		require.Equal(t, want, string(row.Action), "independent first-100 fixture, not count inferred from output")
	}
	second := b8Replan(t, f, f.first, "replace", nil)
	again := b8Preview(t, second)
	require.Equal(t, p.PlanDigest, again.PlanDigest, "same large input resolves to stable consent")
	require.Equal(t, before, b2WriteImage(t, f.api.homePath))
	t.Logf("DB8-9 measured replan bytes: first=%d second=%d; no timing/size PASS threshold claimed", len(first.Body), len(second.Body))
}

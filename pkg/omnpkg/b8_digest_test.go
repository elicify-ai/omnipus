package omnpkg

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// B8T-02 / DB8-3 / CA145. These frozen spec vectors predate implementation.
// Original missing-API RED logs remain blocker proof, not behavioral proof.
func TestB8PlanDigest_GoldenAndSensitivity(t *testing.T) {
	const canonical = `{"package_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mode":"replace","rows":[["agent:writer","replace","w1","r1",""],["workspace:studio","add","","","Studio (imported)"]]}`
	const golden = "edbd8228f8fc6987abb45d9d58c97a882f544dc4503856794a3fb95abd112832"
	rows := []PlanDigestRow{
		{Ref: "agent:writer", Action: "replace", TargetID: "w1", TargetRevision: "r1"},
		{Ref: "workspace:studio", Action: "add", ProposedName: "Studio (imported)"},
	}
	cases := []struct {
		name   string
		mode   string
		change func(*string, []PlanDigestRow)
		same   bool
	}{
		{name: "golden_all_five_fields_including_empty", mode: "replace", same: true},
		{name: "identical_inputs", mode: "replace", same: true},
		{name: "reversed_row_arrival_order", mode: "replace", same: true, change: func(_ *string, rs []PlanDigestRow) { rs[0], rs[1] = rs[1], rs[0] }},
		{name: "unrelated_install_state", mode: "replace", same: true},
		{name: "mode_merge", mode: "merge"},
		{name: "decision_action_add", mode: "replace", change: func(_ *string, rs []PlanDigestRow) { rs[0].Action = "add" }},
		{name: "target_id_w2", mode: "replace", change: func(_ *string, rs []PlanDigestRow) { rs[0].TargetID = "w2" }},
		{name: "target_revision_r2", mode: "replace", change: func(_ *string, rs []PlanDigestRow) { rs[0].TargetRevision = "r2" }},
		{name: "proposed_name_changed", mode: "replace", change: func(_ *string, rs []PlanDigestRow) { rs[1].ProposedName = "Studio (imported 2)" }},
		{name: "package_sha256_changed", mode: "replace", change: func(hash *string, _ []PlanDigestRow) { *hash = strings.Repeat("b", 64) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rs := append([]PlanDigestRow(nil), rows...)
			hash := strings.Repeat("a", 64)
			if tc.name == "unrelated_install_state" {
				t.Setenv("OMNIPUS_HOME", t.TempDir())
			}
			if tc.change != nil {
				tc.change(&hash, rs)
			}
			before := append([]PlanDigestRow(nil), rs...)
			got := PlanDigest(hash, tc.mode, rs)
			require.Regexp(t, `^[a-f0-9]{64}$`, got)
			if tc.same {
				require.Equal(t, golden, got, "CA145 canonical input=%s", canonical)
			} else {
				require.NotEqual(t, golden, got, "DB8-3: changing this bound value changes the digest")
			}
			require.Equal(t, before, rs, "pure digest must not reorder/change caller rows")
			require.Equal(t, got, PlanDigest(hash, tc.mode, rs), "identical arguments give identical bytes")
		})
	}
	t.Run("equal_refs_keep_arrival_order", func(t *testing.T) {
		// CA145 explicitly specifies a stable sort by Ref, even though a valid
		// request separately rejects duplicate refs. Literal canonical bytes
		// and independent hash are preserved in the oracle receipt.
		const want = "80330b37cfd39530133d815220c03442f82bdf0a2fa98be9f158848a2b4415c9"
		got := PlanDigest(strings.Repeat("a", 64), "replace", []PlanDigestRow{
			{Ref: "agent:writer", Action: "replace", TargetID: "w2", TargetRevision: "r2"},
			{Ref: "agent:writer", Action: "replace", TargetID: "w1", TargetRevision: "r1"},
		})
		require.Equal(t, want, got, "CA145: Ref-only stable sort, not a secondary field sort")
	})
}

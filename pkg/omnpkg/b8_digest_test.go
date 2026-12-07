package omnpkg

import "testing"

// B8T-02 / DB8-3 / CA145. These are frozen spec vectors, not results from
// production. PlanDigest and PlanDigestRow do not exist at the RED base.
// This loud test is an implementation blocker, NOT behavioral RED proof.
// The same author must replace the blocker with calls to the specified API
// when it exists; no test-side digest implementation is a substitute.
func TestB8PlanDigest_GoldenAndSensitivity(t *testing.T) {
	const canonical = `{"package_sha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","mode":"replace","rows":[["agent:writer","replace","w1","r1",""],["workspace:studio","add","","","Studio (imported)"]]}`
	const golden = "edbd8228f8fc6987abb45d9d58c97a882f544dc4503856794a3fb95abd112832"
	cases := []struct {
		name string
		want string
	}{
		{"golden_all_five_fields_including_empty", golden},
		{"identical_inputs", golden},
		{"reversed_row_arrival_order", golden},
		{"unrelated_install_state", golden},
		{"mode_merge", "different from golden"},
		{"decision_action_add", "different from golden"},
		{"target_id_w2", "different from golden"},
		{"target_revision_r2", "different from golden"},
		{"proposed_name_changed", "different from golden"},
		{"package_sha256_changed", "different from golden"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Logf("CA145 canonical input=%s; spec expected=%s", canonical, tc.want)
			t.Fatal("BLOCKED: PlanDigest and PlanDigestRow not implemented - required by B8T-02 / DB8-3 / CA145")
		})
	}
}

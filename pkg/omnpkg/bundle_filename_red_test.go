package omnpkg_test

import (
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// TestBundleFileNameRED pins the independent R-B7-8/B3S-09 naming oracles.
// Source locators: spec-b7-everything-backup.md E7-8 (110), R-B7-8 (132),
// B7-T04 (733); spec-b3-skills.md B3S-09 (175); export-import-b1-spec.md
// B2A-05 (1765), Dataset D1 rows 17/18 (1464/1465); PackageExportPlan.yaml
// file_name (208-214: UTC date). Literal expected names are not generated
// by DownloadFileName or copied from production output.
//
// The lead confirmed BundleFileNameFor(names, allAgents, now) as the missing
// mixed-items seam. Its typed placeholder must be rebound by this same test
// author when production supplies it. Until then its rows are loudly BLOCKED,
// never a mock implementation that can pass. Existing single-item and agent
// rows call the real BundleFileName directly, as explicitly commissioned.
// These inputs are already top-level names: this unit does not claim that
// the real resolver, plan or gateway selects/counts top-level items correctly.
// Base Part 1 (249-254) makes memory, knowledge and work files owned kinds,
// not standalone roots; the eligible singles are agent/skill/connector/workspace.
func TestBundleFileNameRED(t *testing.T) {
	// Fixed fixture clocks, not wall time. The two offsets straddle UTC midnight
	// in both directions: 23:30-05:00 is next-day 04:30Z; 00:30+01:00 is
	// previous-day 23:30Z. Expected UTC dates remain literal below.
	fixedNow := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)
	nextUTCDay := time.Date(2026, time.December, 5, 23, 30, 0, 0, time.FixedZone("UTC-05", -5*60*60))
	previousUTCDay := time.Date(2026, time.December, 6, 0, 30, 0, 0, time.FixedZone("UTC+01", 60*60))
	cases := []struct {
		name          string
		names         []string
		now           time.Time
		needsKindRule bool
		want          string
		oracle        string
	}{
		{
			name: "one_agent_keeps_display_name", names: []string{"Writer"}, now: fixedNow,
			want: "Writer.omnpkg", oracle: "E7-8; R-B7-8; B2A-05",
		},
		{
			name: "one_skill_keeps_display_name", names: []string{"notes"}, now: fixedNow,
			want: "notes.omnpkg", oracle: "R-B7-8; B7-T04; B3S-09",
		},
		{
			name: "one_connector_keeps_display_name", names: []string{"github"}, now: fixedNow,
			want: "github.omnpkg", oracle: "R-B7-8; base Part 1 root kinds",
		},
		{
			name: "one_workspace_keeps_display_name", names: []string{"Studio"}, now: fixedNow,
			want: "Studio.omnpkg", oracle: "R-B7-8; base Part 1 root kinds",
		},
		{
			name: "unicode_name_uses_specified_underscores", names: []string{"Écrivain ✍"}, now: fixedNow,
			want: "_crivain _.omnpkg", oracle: "B1 Dataset D1 row 17; R-B7-8",
		},
		{
			name: "trim_to_empty_name_uses_specified_fallback", names: []string{".."}, now: fixedNow,
			want: "agent.omnpkg", oracle: "B1 Dataset D1 row 18; R-B7-8",
		},
		{
			name: "three_agents_keep_agent_count_and_fixed_date", names: []string{"Writer", "Editor", "Researcher"}, now: fixedNow,
			want: "omnipus-3-agents-2026-12-05.omnpkg", oracle: "E7-8; B2A-05; PackageExportPlan.file_name UTC date",
		},
		{
			name: "two_skills_count_items_not_agents", names: []string{"notes", "research"}, now: fixedNow, needsKindRule: true,
			want: "omnipus-2-items-2026-12-05.omnpkg", oracle: "R-B7-8; B7-T04; B3S-09",
		},
		{
			name: "mixed_selection_counts_all_three_top_level_items", names: []string{"Writer", "Editor", "notes"}, now: fixedNow, needsKindRule: true,
			want: "omnipus-3-items-2026-12-05.omnpkg", oracle: "R-B7-8; B7-T04",
		},
		{
			name: "mixed_utc_date_can_be_next_local_day", names: []string{"Writer", "notes"}, now: nextUTCDay, needsKindRule: true,
			want: "omnipus-2-items-2026-12-06.omnpkg", oracle: "R-B7-8; PackageExportPlan.file_name UTC date; 23:30-05:00 = next-day 04:30Z",
		},
		{
			name: "mixed_utc_date_can_be_previous_local_day", names: []string{"Writer", "notes"}, now: previousUTCDay, needsKindRule: true,
			want: "omnipus-2-items-2026-12-05.omnpkg", oracle: "R-B7-8; PackageExportPlan.file_name UTC date; 00:30+01:00 = previous-day 23:30Z",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Logf("oracle=%s; names=%q; now=%s; want=%q", tc.oracle, tc.names, tc.now.Format(time.RFC3339), tc.want)
			var got string
			if tc.needsKindRule {
				// R-B7-8: confirmed seam, absent at the RED base. The function
				// type preserves the real API for the same-author later binding.
				var fileNameFor func([]string, bool, time.Time) string = func(_ []string, _ bool, _ time.Time) string {
					t.Helper()
					t.Fatal("BLOCKED: omnpkg.BundleFileNameFor not built")
					return ""
				}
				got = fileNameFor(tc.names, false, tc.now)
			} else {
				got = omnpkg.BundleFileName(tc.names, tc.now)
			}
			if got != tc.want {
				t.Errorf("%s: download name for %q at %s: want %q; got %q", tc.oracle, tc.names, tc.now.Format(time.RFC3339), tc.want, got)
			}
		})
	}
}

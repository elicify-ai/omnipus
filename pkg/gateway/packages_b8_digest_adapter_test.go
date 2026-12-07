package gateway

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// D8-5 / CA145 / CA147 Q4: exercise the gateway adapter, not just the
// omnpkg hash function. Canonical expected bytes are literal spec vectors;
// no production canonicalizer, target selector or phase sorter builds them.
func TestB8DigestAdapter_TargetFieldsAndEarliestPhase(t *testing.T) {
	for _, tc := range []struct {
		name, mode, action, target, early, proposed, canonical string
		reverse                                                bool
	}{
		{"replace", "replace", "replace", "w1", "r1", "", `[["workspace:studio","replace","w1","r1",""]]`, false},
		{"merge", "merge", "merge", "w1", "r1", "", `[["workspace:studio","merge","w1","r1",""]]`, false},
		{"changed_target", "replace", "replace", "w2", "r1", "", `[["workspace:studio","replace","w2","r1",""]]`, false},
		{"changed_first_revision", "replace", "replace", "w1", "r2", "", `[["workspace:studio","replace","w1","r2",""]]`, false},
		{"reversed_phase_arrival", "replace", "replace", "w1", "r1", "", `[["workspace:studio","replace","w1","r1",""]]`, true},
		{"add_omits_target_fields", "new", "add", "not-an-add-target", "not-an-add-revision", "Studio (imported)", `[["workspace:studio","add","","","Studio (imported)"]]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := []omnpkg.JournalItem{
				{Ref: "workspace:studio", Phase: 60, TargetRevision: "later-phase-not-preview"},
				{Ref: "workspace:studio", Phase: 10, TargetRevision: tc.early},
				{Ref: "workspace:studio", Phase: 30, TargetRevision: "middle-phase-not-preview"},
			}
			if tc.reverse {
				items[0], items[2] = items[2], items[0]
			}
			row := omnpkg.ItemRow{Ref: "workspace:studio", Kind: "workspace", Action: tc.action, TargetID: tc.target, ProposedName: tc.proposed}
			plan := &omnpkg.ImportPlan{Items: items, Rows: []omnpkg.ItemRow{row, row, {Ref: "knowledge:excluded", Action: "export"}}}
			run := &packageApplyRun{packageSHA: strings.Repeat("a", 64), mode: tc.mode, kinds: &packageKinds{plan: plan}}
			canonical := `{"package_sha256":"` + strings.Repeat("a", 64) + `","mode":"` + tc.mode + `","rows":` + tc.canonical + `}`
			want := fmt.Sprintf("%x", sha256.Sum256([]byte(canonical)))
			beforeItems := append([]omnpkg.JournalItem(nil), items...)
			beforeRows := append([]omnpkg.ItemRow(nil), plan.Rows...)
			require.Equal(t, want, run.planDigest(), "one row per acted-on element, earliest previewed revision; canonical=%s", canonical)
			require.Equal(t, beforeItems, plan.Items, "digest adapter does not sort caller journal items in place")
			require.Equal(t, beforeRows, plan.Rows, "digest adapter does not change caller rows")
		})
	}
}

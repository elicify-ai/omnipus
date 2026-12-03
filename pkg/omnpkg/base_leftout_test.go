package omnpkg_test

// BASE-T12 — left-out claims and free-text nouns (spec-base.md BASE-12, K12,
// K13). Oracles: K12 (a registered kind claims the legacy left-out row types;
// the base writes a legacy row only while no kind claims it), K13
// (free_text_copied is built from "prompts", "instructions" plus present
// kinds' nouns; "prompts and instructions" alone is B1's text byte for byte —
// quoted from ADR D-E4 layer 3), BASE-12 (per-item rows carry ref).
//
// Flagged signature assumption (lane report): BuildExportPlan takes the Host
// first, as ResolveSelection does (S5's exact signature).

import (
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

func basePlan(t *testing.T, h *baseFakeHost, src *fakeSource, sel omnpkg.Selection) *omnpkg.ExportPlan {
	t.Helper()
	plan, err := omnpkg.BuildExportPlan(h, src, sel, time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	require.NoError(t, err, "the review builds")
	return plan
}

func TestBaseLegacyLeftOutWhileUnclaimed(t *testing.T) {
	resetBaseKinds(t)
	// No registered test kind claims a legacy row type (ClaimsLeftOut empty
	// everywhere), so an agents-only review carries exactly the landed rows.
	h := newBaseFakeHost(t)
	src := newFakeSource()
	src.withAgent(t, testSourceID, baseRecord(testSourceID), []byte(testSoulBody), []byte(testAgentBody))
	plan := basePlan(t, h, src, omnpkg.Selection{AgentIDs: []string{testSourceID}})
	b1FixedLeftOut(t, plan.LeftOut)
	b1FreeTextDisclosure(t, plan.Disclosures)
}

func TestBaseKindClaimsLeftOutRow(t *testing.T) {
	resetBaseKinds(t)
	h := newBaseFakeHost(t)
	src := newFakeSource()
	src.withAgent(t, testSourceID, baseRecord(testSourceID), []byte(testSoulBody), []byte(testAgentBody))

	// K12: a registered kind claims the legacy left-out row types it
	// replaces. The basememory kind claims agent_memory; session, work_files
	// and team are unclaimed and stay.
	prev := baseMem.info.ClaimsLeftOut
	baseMem.info.ClaimsLeftOut = []string{"agent_memory"}
	t.Cleanup(func() { baseMem.info.ClaimsLeftOut = prev })

	plan := basePlan(t, h, src, omnpkg.Selection{AgentIDs: []string{testSourceID}})
	for _, row := range plan.LeftOut {
		require.NotEqual(t, "agent_memory", row.Type,
			"K12: the claimed legacy memory row is not written while the kind is registered")
	}
	require.Len(t, plan.LeftOut, 3, "K12: only the unclaimed rows remain")
	for _, row := range plan.LeftOut {
		require.NotEqual(t, "agent_memory", row.Type)
	}
	// the unclaimed rows are exactly the landed ones, in landed order
	require.Equal(t, "session", plan.LeftOut[0].Type)
	require.Equal(t, "work_files", plan.LeftOut[1].Type)
	require.Equal(t, "team", plan.LeftOut[2].Type)
}

func TestBaseLeftOutPerItemRowsCarryRef(t *testing.T) {
	resetBaseKinds(t)
	h := newBaseFakeHost(t)
	src := newFakeSource()
	baseSeedAgent(t, src, "ag-a", "A", false)
	// BASE-12: per-item rows carry ref — the excluded dependency arrives as a
	// left-out row with ref dep:d1 (S-08).
	plan := basePlan(t, h, src, omnpkg.Selection{
		AgentIDs: []string{"ag-a"},
		Exclude:  baseRefs("dep:d1"),
	})
	var found bool
	for _, row := range plan.LeftOut {
		if row.Ref == "dep:d1" {
			found = true
			require.Equal(t, "excluded_by_user", row.Reason, "S-08: the left-out reason")
		}
	}
	require.True(t, found, "BASE-12: the per-item left-out row carries ref dep:d1")
}

func TestBaseFreeTextNouns(t *testing.T) {
	resetBaseKinds(t)
	h := newBaseFakeHost(t)
	src := newFakeSource()
	src.withAgent(t, testSourceID, baseRecord(testSourceID), []byte(testSoulBody), []byte(testAgentBody))

	t.Run("agents_only_is_b1s_text_byte_for_byte", func(t *testing.T) {
		// K13: "prompts and instructions" alone is B1's text byte for byte.
		plan := basePlan(t, h, src, omnpkg.Selection{AgentIDs: []string{testSourceID}})
		b1FreeTextDisclosure(t, plan.Disclosures)
	})

	t.Run("present_kind_nouns_join_the_list", func(t *testing.T) {
		// K13: the base builds free_text_copied from nouns that present kinds
		// add. With the workspace kind present (its noun "notes"), the
		// parenthetical lists three nouns; B1's two-noun form shows the join
		// convention ("a and b"), three nouns read "a, b and c".
		prevNoun := baseWS.info.FreeTextNoun
		baseWS.info.FreeTextNoun = "notes"
		t.Cleanup(func() { baseWS.info.FreeTextNoun = prevNoun })
		baseWS.install("w", "WS", "workspace body")

		plan := basePlan(t, h, src, omnpkg.Selection{
			Scope: "pick",
			Roots: append(baseRefs("workspace:w"), baseRef(omnpkg.ElementTypeAgent, testSourceID)),
		})
		require.Len(t, plan.Disclosures, 1, "still exactly one disclosure")
		require.Equal(t, "free_text_copied", plan.Disclosures[0].Code)
		require.Equal(t,
			"Text you wrote (prompts, instructions and notes) is copied exactly as it is. If you pasted a password or key into it, it goes with the bundle.",
			plan.Disclosures[0].Message,
			"K13: the noun of a present kind joins the noun list")
	})

	t.Run("noun_of_an_absent_kind_is_not_added", func(t *testing.T) {
		// The noun counts only while the kind contributes items to the
		// selection ("present kinds").
		prevNoun := baseWS.info.FreeTextNoun
		baseWS.info.FreeTextNoun = "notes"
		t.Cleanup(func() { baseWS.info.FreeTextNoun = prevNoun })
		baseWS.install("w", "WS", "workspace body")

		plan := basePlan(t, h, src, omnpkg.Selection{AgentIDs: []string{testSourceID}})
		b1FreeTextDisclosure(t, plan.Disclosures)
	})
}

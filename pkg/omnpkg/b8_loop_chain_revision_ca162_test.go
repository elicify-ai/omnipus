package omnpkg_test

// CA ruling 162 Q2, clarified by ruling 163; B8 D8-7/W-03 and base W9:
// the phase-60 workspace item must receive the previous returned revision of
// its own workspace, not a live reread, an older link or another workspace's
// link. The fingerprints below are distinct fixture values, not results read
// from the implementation. Phases 10/30/60 are the specified workspace phases.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// Only the workspace store adapter is a double. The real public ImportLoop
// chooses and hands off the revision; this adapter records the complete Write
// argument without computing, supplying or changing TargetRevision itself.
// Reuse the established loopKind harness rather than the direct kind harness
// that fills the phase-60 input's TargetRevision by hand.
type b8CA162WorkspaceWriter struct {
	*loopKind
	writes []omnpkg.JournalItem
}

func (k *b8CA162WorkspaceWriter) Write(_ context.Context, _ omnpkg.Host, it *omnpkg.JournalItem, _ omnpkg.PayloadSource) error {
	k.writes = append(k.writes, *it)
	return nil
}

func b8CA162LoopItem(source string, phase int, state, fingerprint string) omnpkg.JournalItem {
	return omnpkg.JournalItem{
		Ref:                "workspace:" + source,
		Kind:               omnpkg.ElementTypeWorkspace,
		Target:             "target-" + source,
		Action:             omnpkg.ItemActionAdd,
		State:              state,
		Phase:              phase,
		WrittenFingerprint: fingerprint,
	}
}

func b8CA162RunLast(t *testing.T, items []omnpkg.JournalItem) []omnpkg.JournalItem {
	t.Helper()
	var events []string
	k := &b8CA162WorkspaceWriter{loopKind: &loopKind{
		info: omnpkg.KindInfo{
			Type:         omnpkg.ElementTypeWorkspace,
			Order:        10,
			WritePhase:   omnpkg.PhaseWorkspace,
			Phases:       []int{omnpkg.PhaseBeforeAgents, omnpkg.PhaseWorkspace, omnpkg.PhaseLast},
			PublishPhase: omnpkg.PhaseLast,
		},
		log: &events,
	}}
	// Completed earlier items model the journal at the phase-60 boundary.
	// No RecordChainRevision call seeds the join cache: these rows exercise
	// the handoff from the earlier workspace items themselves.
	loop := omnpkg.NewImportLoop(newFakeHost(t), []omnpkg.ItemKind{k}, nil, items,
		func([]omnpkg.JournalItem) error { return nil })
	require.NoError(t, loop.RunPhase(context.Background(), omnpkg.PhaseLast),
		"CA162: the real loop must dispatch the planned phase-60 workspace items")
	return k.writes
}

func TestB8LoopChainRevision_CA162_LatestEarlierCompletedPhase(t *testing.T) {
	folder := b8CA162LoopItem("studio", omnpkg.PhaseBeforeAgents, omnpkg.ItemStateWritten, "studio-folder-r10")
	record := b8CA162LoopItem("studio", omnpkg.PhaseWorkspace, omnpkg.ItemStateWritten, "studio-record-r30")
	last := b8CA162LoopItem("studio", omnpkg.PhaseLast, omnpkg.ItemStatePlanned, "")

	for _, tc := range []struct {
		name    string
		earlier []omnpkg.JournalItem
	}{
		{name: "phase10_before_phase30", earlier: []omnpkg.JournalItem{folder, record}},
		{name: "phase30_before_phase10", earlier: []omnpkg.JournalItem{record, folder}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := append(append([]omnpkg.JournalItem(nil), tc.earlier...), last)
			// Only the expected argument is filled in; the loop input above
			// still has an empty TargetRevision. D8-7/W9 select phase 30,
			// the latest earlier mutation, regardless of journal ordering.
			want := last
			want.State = omnpkg.ItemStateApplying
			want.TargetRevision = "studio-record-r30"

			require.Equal(t, []omnpkg.JournalItem{want}, b8CA162RunLast(t, items),
				"CA162 A: phase-60 Write TargetRevision must be studio-record-r30, never the older studio-folder-r10 or empty")
		})
	}
}

func TestB8LoopChainRevision_CA162_EachWorkspaceReceivesItsOwnLink(t *testing.T) {
	alpha := b8CA162LoopItem("alpha", omnpkg.PhaseWorkspace, omnpkg.ItemStateWritten, "alpha-record-r30")
	beta := b8CA162LoopItem("beta", omnpkg.PhaseWorkspace, omnpkg.ItemStateWritten, "beta-record-r30")
	lastAlpha := b8CA162LoopItem("alpha", omnpkg.PhaseLast, omnpkg.ItemStatePlanned, "")
	lastBeta := b8CA162LoopItem("beta", omnpkg.PhaseLast, omnpkg.ItemStatePlanned, "")

	// Reverse the phase-60 dispatch order relative to the earlier links so
	// positional pairing cannot accidentally satisfy entity-specific W9.
	items := []omnpkg.JournalItem{alpha, beta, lastBeta, lastAlpha}
	wantBeta, wantAlpha := lastBeta, lastAlpha
	wantBeta.State, wantAlpha.State = omnpkg.ItemStateApplying, omnpkg.ItemStateApplying
	wantBeta.TargetRevision, wantAlpha.TargetRevision = "beta-record-r30", "alpha-record-r30"

	require.Equal(t, []omnpkg.JournalItem{wantBeta, wantAlpha}, b8CA162RunLast(t, items),
		"CA162 B: phase-60 Write TargetRevision must belong to its own workspace: beta-record-r30 for beta and alpha-record-r30 for alpha")
}

func TestB8LoopChainRevision_CA162_NoEarlierLinkLeavesRevisionEmpty(t *testing.T) {
	other := b8CA162LoopItem("other", omnpkg.PhaseWorkspace, omnpkg.ItemStateWritten, "other-record-r30")
	last := b8CA162LoopItem("missing", omnpkg.PhaseLast, omnpkg.ItemStatePlanned, "")
	want := last
	want.State = omnpkg.ItemStateApplying
	// Brief C's empty/none expectation: the initially empty revision stays
	// empty when no earlier link belongs to this workspace. The unrelated
	// completed workspace makes adopting any workspace's link observable.
	want.TargetRevision = ""

	require.Equal(t, []omnpkg.JournalItem{want}, b8CA162RunLast(t, []omnpkg.JournalItem{other, last}),
		"CA162 C: phase-60 Write TargetRevision must stay empty without an earlier link for workspace:missing, never other-record-r30")
}

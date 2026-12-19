package omnpkg

import "sort"

// Import modes (PackageImportApplyRequest.mode). Replace and merge share
// their words with ItemActionReplace and ItemActionMerge.
const importModeNew = "new"

// Values of details.reason on target_not_allowed raised by CheckDecisions
// (D8-3). The kinds raise action_not_in_mode and not_a_candidate per row
// with the same words.
const (
	decisionReasonUnknownRef      = "unknown_ref"
	decisionReasonOwnedRef        = "owned_ref"
	decisionReasonDuplicateRef    = "duplicate_ref"
	decisionReasonActionNotInMode = "action_not_in_mode"
	decisionReasonNotACandidate   = "not_a_candidate"
)

// modeActions is the D8-3 mode/action matrix: the per-row actions each mode
// accepts. A mode not listed accepts none.
var modeActions = map[string]map[string]bool{
	importModeNew:     {ItemActionAdd: true},
	ItemActionReplace: {ItemActionReplace: true, ItemActionAdd: true},
	ItemActionMerge:   {ItemActionMerge: true, ItemActionAdd: true},
}

// CheckDecisions is the request-level decisions check (D8-3, CA ruling 147),
// run before planning and the same on replan and on apply. elements is the
// package manifest's elements; decisions is the person's list as sent. It
// returns the map RunContext.Decisions uses, keyed by Ref.
//
// Refused with 422 target_not_allowed (details ref, target_id, reason):
// a ref no manifest element carries (unknown_ref), an owned element's ref
// (owned_ref), a ref listed more than once (duplicate_ref), an action the
// mode does not accept (action_not_in_mode; new: add; replace: replace or
// add; merge: merge or add) and an add that names a target_id
// (not_a_candidate: add has no candidates; never ignored).
//
// One error per answer: decisions are checked in Ref order (request order
// among equal refs) and the first refusal is returned; for one ref the rules
// are checked in the order above. Per-row candidate rules (not_a_candidate
// for a replace or merge target, no_pick, picked_twice, and zero candidates
// turning replace or merge into add) are the kinds' during Plan, not here.
func CheckDecisions(mode string, elements []ManifestElement, decisions []Decision) (map[string]Decision, error) {
	owner := make(map[string]string, len(elements))
	for _, e := range elements {
		if e.Ref != "" {
			owner[e.Ref] = e.Owner
		}
	}
	sorted := make([]Decision, len(decisions))
	copy(sorted, decisions)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Ref < sorted[j].Ref })

	allowed := modeActions[mode]
	out := make(map[string]Decision, len(sorted))
	for i, d := range sorted {
		refuse := func(reason string) error {
			return newErr(CodeTargetNotAllowed, "ref", d.Ref, "target_id", d.TargetID, "reason", reason)
		}
		own, known := owner[d.Ref]
		switch {
		case !known:
			return nil, refuse(decisionReasonUnknownRef)
		case own != "":
			return nil, refuse(decisionReasonOwnedRef)
		case i+1 < len(sorted) && sorted[i+1].Ref == d.Ref: // the first of equal refs is reached first
			return nil, refuse(decisionReasonDuplicateRef)
		case !allowed[d.Action]:
			return nil, refuse(decisionReasonActionNotInMode)
		case d.Action == ItemActionAdd && d.TargetID != "":
			return nil, refuse(decisionReasonNotACandidate)
		}
		out[d.Ref] = d
	}
	return out, nil
}

package omnpkg

// undo_agent.go — the one per-agent check of person undo for an agent the
// import added (epic #1094 U2a, U2c, U2f, D8-11; CA rulings 186, 191 item
// 3; spec S-22d). The live undo (the gateway) and start-up recovery
// (rollbackAgents) both call CheckAgentUndo, so a late edit keeps the agent
// whether or not the gateway restarted between the decision and the reverse
// step.

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// WorkspaceSessionPart is the prefix of a workspace footprint part that
// names one session (session:<sid>); the workspace undo marks it absent when
// its delete cascade removed the session.
const WorkspaceSessionPart = "session:"

// AgentUndoPart is the footprint part key of the added agent id:
// agent:<id>/<key>, for example agent:<id>/revision and
// agent:<id>/session:<sid>. AgentUndoPart(id, "") is the agent's scope.
func AgentUndoPart(id, key string) string { return ElementTypeAgent + ":" + id + "/" + key }

// AgentSessionMarks is marks plus, for each approved session part
// agent:<id>/session:<sid> of the agent, an absent end when the workspace
// undo already marked the workspace part session:<sid> absent: the
// workspace cascade removed that session, which belonged to the agent alone,
// so its absence is this undo's own step, not a person's change (U2a, U2f,
// D8-11, CA ruling 186). A session still live keeps the normal comparison
// with its approved state. marks is not changed.
func AgentSessionMarks(id string, approved UndoParts, marks UndoMarks) UndoMarks {
	prefix := AgentUndoPart(id, WorkspaceSessionPart)
	var out UndoMarks
	for p := range approved {
		sid, ok := strings.CutPrefix(p, prefix)
		if !ok || !slices.Contains(marks[WorkspaceSessionPart+sid], UndoEndAbsent) {
			continue
		}
		if out == nil {
			out = make(UndoMarks, len(marks)+1)
			for k, v := range marks {
				out[k] = v
			}
		}
		out[p] = append(slices.Clone(out[p]), UndoEndAbsent)
	}
	if out == nil {
		return marks
	}
	return out
}

// CheckAgentUndo is the guard check of one added agent decided undo: its
// live parts against the parts approved at the decision, inside the agent's
// scope, with the undo's persisted marks (and the workspace cascade's
// session marks, AgentSessionMarks) counting as this undo's own progress. A
// part changed since the approval returns an error that matches
// ErrChangedSinceApproval: the agent is kept (changed_during_undo).
func CheckAgentUndo(id string, approved UndoParts, marks UndoMarks, live UndoParts) error {
	return CheckUndoParts(approved, AgentSessionMarks(id, approved, marks), live, []string{AgentUndoPart(id, "")})
}

// AgentUndoPartsReader is the store edge that reads an added agent's live
// footprint parts for start-up recovery of a person undo (the same parts the
// live undo reads: agent:<id>/revision and one agent:<id>/session:<sid> per
// session of the agent alone). The gateway's RecoveryOps implements it;
// recovery of a person undo through ops that do not fails and keeps the
// journal for the next start, so no agent is removed unchecked.
type AgentUndoPartsReader interface {
	AgentUndoParts(agentID string) (UndoParts, error)
}

// personAgentStep is start-up recovery's per-agent step of a person undo,
// before rollbackAgents removes agent id (CA ruling 191 item 3, S-22d). It
// returns remove false for an agent the undo keeps:
//   - one the journal already lists as a kept agent item;
//   - one that owns a kept item (holds_changed_item, as the live
//     keepOwnedAgents does with KeptOwners);
//   - one without a baseline (final_state_not_recorded);
//   - one whose live parts fail CheckAgentUndo against its baseline parts
//     (changed_during_undo). The decision approved an agent only when its
//     live parts equalled the baseline exactly (CheckUndoParts with no
//     marks and no scope), so the baseline parts are the approved parts.
//
// A newly kept agent is written to the journal as a kept agent item before
// it returns. For an agent that stays removable and is published, every
// live part is marked absent and the journal written (synced) before the
// removal, as the live undo marks before its delete cascade. An agent no
// longer published has nothing live to compare; the removal path then only
// removes what is left of the import. An error (no reader, a failed read or
// write) removes nothing; the journal stays for the next start.
func personAgentStep(dir string, j *JournalFile, id string, published bool, ops RecoveryOps) (remove bool, err error) {
	ref, base := personAgentRef(j, id)
	for _, it := range j.Items {
		if it.State == ItemStateKept && it.Kind == ElementTypeAgent && it.Target == id {
			return false, nil
		}
	}
	for _, it := range j.Items {
		if it.State == ItemStateKept && it.Owner == ref && it.Ref != ref {
			return false, keepRecoveredAgent(dir, j, id, ref, UndoKeptHoldsChangedItem)
		}
	}
	if !published {
		return true, nil
	}
	if base == nil || base.Parts == nil {
		return false, keepRecoveredAgent(dir, j, id, ref, UndoKeptFinalStateMissing)
	}
	reader, ok := ops.(AgentUndoPartsReader)
	if !ok {
		return false, errors.New("these recovery operations cannot read the agent's parts, so the undo check cannot run")
	}
	live, err := reader.AgentUndoParts(id)
	if err != nil {
		return false, fmt.Errorf("read the agent's parts: %w", err)
	}
	if err := CheckAgentUndo(id, base.Parts, j.UndoMarks, live); err != nil {
		if errors.Is(err, ErrChangedSinceApproval) {
			return false, keepRecoveredAgent(dir, j, id, ref, UndoKeptChangedDuringUndo)
		}
		return false, err
	}
	next := make(UndoMarks, len(j.UndoMarks)+len(live))
	for p, ends := range j.UndoMarks {
		next[p] = slices.Clone(ends)
	}
	for p := range live {
		if !containsEnd(next[p], UndoEndAbsent) {
			next[p] = append(next[p], UndoEndAbsent)
		}
	}
	saved := j.UndoMarks
	j.UndoMarks = next
	if err := WriteJournal(dir, *j); err != nil {
		j.UndoMarks = saved
		return false, fmt.Errorf("write undo marks: %w", err)
	}
	return true, nil
}

// personAgentRef is the bundle ref (agent:<source_id>) of added agent id and
// its baseline, if the journal has one. Without a source ID the ref names id.
func personAgentRef(j *JournalFile, id string) (string, *AgentBaseline) {
	var base *AgentBaseline
	for i := range j.AgentBaselines {
		if j.AgentBaselines[i].NewID == id {
			base = &j.AgentBaselines[i]
			break
		}
	}
	src := j.AgentSources[id]
	if src == "" && base != nil {
		src = base.SourceID
	}
	if src == "" {
		src = id
	}
	return ElementTypeAgent + ":" + src, base
}

// keepRecoveredAgent adds a kept agent item for id with reason and writes the
// journal, the record the live undo writes for a kept agent (journalItems).
func keepRecoveredAgent(dir string, j *JournalFile, id, ref, reason string) error {
	j.Items = append(j.Items, JournalItem{Ref: ref, Kind: ElementTypeAgent, Target: id,
		Action: ItemActionAdd, State: ItemStateKept, KeptReason: reason})
	if err := WriteJournal(dir, *j); err != nil {
		return fmt.Errorf("write the kept agent: %w", err)
	}
	return nil
}

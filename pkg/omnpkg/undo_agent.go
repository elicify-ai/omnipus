package omnpkg

// undo_agent.go — the one per-agent check of person undo for an agent the
// import added (epic #1094 U2a, U2c, U2f, D8-11; CA rulings 186, 191 item
// 3 and 196 item 3; spec S-22d, U2a). The live undo (the gateway) and
// start-up recovery (rollbackAgents) both remove the agent through
// AgentGuardedRemover with AgentRemovalCheck (CheckAgentUndo, then the
// marks), in one hold of the agent store, so a late edit keeps the agent
// whether or not the gateway restarted between the decision and the reverse
// step.

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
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

// ErrUndoMarksNotWritten marks an AgentRemovalCheck error from the marks
// write (U2a step 2): nothing was removed and the undo stops as
// rollback_incomplete (L-R). A check difference matches
// ErrChangedSinceApproval instead.
var ErrUndoMarksNotWritten = errors.New("omnpkg: undo marks not written")

// AgentRemovalCheck is the U2a steps 1 and 2 of one added agent decided
// undo, for the one-hold removal (AgentGuardedRemover): CheckAgentUndo of
// the live parts against approved with the guard's marks, then the absent
// marks of every live part through guard.Mark (synced). The live undo and
// start-up recovery pass it; it is the one shared check (CA rulings 191
// item 3, 196 item 3).
func AgentRemovalCheck(id string, approved UndoParts, guard *UndoGuard) func(live UndoParts) error {
	return func(live UndoParts) error {
		if err := CheckAgentUndo(id, approved, guard.Marks, live); err != nil {
			return err
		}
		ends := make(map[string]string, len(live))
		for p := range live {
			ends[p] = UndoEndAbsent
		}
		if err := guard.Mark(ends); err != nil {
			return fmt.Errorf("%w: %w", ErrUndoMarksNotWritten, err)
		}
		return nil
	}
}

// AgentGuardedRemover is the store edge that removes an added agent decided
// undo under U2a (spec-base U2a; CA ruling 196 item 3): inside ONE hold of
// the agent store lock it (1) reads the agent's live footprint parts
// (agent:<id>/revision and one agent:<id>/session:<sid> per session of the
// agent alone), (2) calls check(live), which compares and writes the marks,
// and (3) only when check returned nil runs the delete cascade and removes
// the record with revision (the approved agent:<id>/revision), refusing
// before any destructive step when the record moved. check's error is
// returned unchanged with nothing removed. A record whose revision differs
// returns an error matching ErrChangedSinceApproval or
// agentstore.ErrRevisionConflict. A missing record counts as removed; the
// import's own files go after the record, files a person added stay. The
// gateway implements it for the live undo and for its RecoveryOps; recovery
// of a person undo through ops that do not fails and keeps the journal for
// the next start, so no agent is removed unchecked.
type AgentGuardedRemover interface {
	RemoveAgentGuarded(agentID, revision string, check func(live UndoParts) error) error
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
// it returns. A published agent that stays removable is removed here,
// through AgentGuardedRemover with AgentRemovalCheck (check, marks and
// removal in one hold of the agent store lock, revision-checked; U2a, CA
// ruling 196 item 3); a revision or part difference keeps it
// (changed_during_undo). An agent no longer published with a baseline
// goes through the same guarded removal (CA ruling 198: an absent record
// removes nothing by itself; the remover checks every other part and keeps
// a changed one). Only an agent no longer published without a baseline
// returns remove true, and rollbackAgents' existing path removes what is
// left of the import. An error (no remover, a failed marks
// write or removal) returns with the journal kept for the next start.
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
	if base == nil || base.Parts == nil {
		if !published {
			return true, nil
		}
		return false, keepRecoveredAgent(dir, j, id, ref, UndoKeptFinalStateMissing)
	}
	remover, ok := ops.(AgentGuardedRemover)
	if !ok {
		return false, errors.New("these recovery operations cannot remove an agent under the undo guard, so it is not removed")
	}
	guard := &UndoGuard{Approved: base.Parts, Marks: j.UndoMarks, Mark: journalMark(dir, j)}
	err = remover.RemoveAgentGuarded(id, base.Parts[AgentUndoPart(id, "revision")], AgentRemovalCheck(id, base.Parts, guard))
	switch {
	case err == nil:
		return false, nil
	case errors.Is(err, ErrChangedSinceApproval) || errors.Is(err, agentstore.ErrRevisionConflict):
		return false, keepRecoveredAgent(dir, j, id, ref, UndoKeptChangedDuringUndo)
	}
	return false, fmt.Errorf("remove agent %s: %w", id, err)
}

// journalMark is the UndoGuard.Mark of start-up recovery: j's marks plus
// ends, written to the journal (synced) and only then kept in j.
func journalMark(dir string, j *JournalFile) func(ends map[string]string) error {
	return func(ends map[string]string) error {
		next := make(UndoMarks, len(j.UndoMarks)+len(ends))
		for p, e := range j.UndoMarks {
			next[p] = slices.Clone(e)
		}
		for p, h := range ends {
			if !containsEnd(next[p], h) {
				next[p] = append(next[p], h)
			}
		}
		saved := j.UndoMarks
		j.UndoMarks = next
		if err := WriteJournal(dir, *j); err != nil {
			j.UndoMarks = saved
			return err
		}
		return nil
	}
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

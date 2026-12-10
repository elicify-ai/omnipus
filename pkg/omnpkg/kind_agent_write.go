package omnpkg

// kind_agent_write.go — Write, Publish and Present of the agent kind (epic
// #1094 B8: K-3, D8-6, D8-16, B8R-08c, B8R-12a; CA rulings 155 Q5/Q6, 156
// H3/H4). Phase 20: the before-image (one private RawState file named in
// Before, 0600), then the store call; its typed outcome decides the state
// (E1-E3). Phase 40: the join of the workspace the agent would join as an
// added agent; a done receipt only when the join added it.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// agentTeamEntry is the done receipt of a phase-40 join: the workspace the
// import added the agent to.
const agentTeamEntry = "team:"

// agentRefuse ends a step that wrote nothing: the item is refused and the
// step fails with err (target_changed answers 409; the import is undone).
func agentRefuse(h Host, it *JournalItem, err error) error {
	it.State = ItemStateRefused
	if cerr := h.Checkpoint(it); cerr != nil {
		return errors.Join(err, cerr)
	}
	return err
}

func agentTargetChanged(h Host, it *JournalItem) error {
	return agentRefuse(h, it, newErr(CodeTargetChanged, "target", it.Target, "reason", "target_changed"))
}

func (agentKind) Write(ctx context.Context, h Host, it *JournalItem, payload PayloadSource) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if it.Action != ItemActionReplace && it.Action != ItemActionMerge {
		return fmt.Errorf("omnpkg: %s: the agent kind writes only replace and merge, not %q", it.Ref, it.Action)
	}
	switch it.Phase {
	case PhaseAgentsPending:
		return writeAgentRecord(h, it, payload)
	case PhaseAgentsJoined:
		return writeAgentJoin(h, it)
	}
	return fmt.Errorf("omnpkg: %s: no agent step in phase %d", it.Ref, it.Phase)
}

// agentSourceID is the bundle source ID of an agent item.
func agentSourceID(it *JournalItem) (string, error) {
	src, ok := strings.CutPrefix(it.Ref, ElementTypeAgent+":")
	if !ok || src == "" {
		return "", fmt.Errorf("omnpkg: %s: not an agent ref", it.Ref)
	}
	return src, nil
}

// agentBundle is the bundle side of one replace or merge, mapped with the
// import's renames (CA ruling 156 H3).
type agentBundle struct {
	record  config.AgentConfig
	present map[string]any
	soul    *string
	agentMD *string
}

func readAgentBundle(h Host, it *JournalItem, payload PayloadSource) (agentBundle, error) {
	var b agentBundle
	src, err := agentSourceID(it)
	if err != nil {
		return b, err
	}
	raw, err := readAgentBundleRecord(payload, src)
	if err != nil {
		return b, err
	}
	mapped, err := h.Agents().MapAgent(raw, src, h.Run().Renames)
	if err != nil {
		return b, err
	}
	if b.record, b.present, err = decodeAgentRecord(mapped.Record, src); err != nil {
		return b, err
	}
	// Overwrite rule (B8R-08a): an absent or empty file keeps the target's.
	optional := func(name string) (*string, error) {
		body, rerr := readCapped(payload, agentBundleFile(src, name), MaxAgentFileBytes, false)
		if rerr != nil || len(strings.TrimSpace(string(body))) == 0 {
			return nil, rerr
		}
		s := string(body)
		return &s, nil
	}
	if b.soul, err = optional(AgentSoulName); err != nil {
		return b, err
	}
	b.agentMD, err = optional(AgentInstructionsNm)
	return b, err
}

// agentBeforeName names the before-image of a phase-20 item.
func agentBeforeName(it *JournalItem) string { return it.Receipts + ".before" }

// writeAgentBefore writes the exact before-image (B8R-12a, ruling 155 Q6):
// one private file with the three files and their presence. An image named
// in the item (a resumed step) is kept; a file left by a crash before its
// name was checkpointed is replaced, as nothing was written yet.
func writeAgentBefore(h Host, it *JournalItem, st agentstore.RawState) error {
	if it.Before != "" {
		return nil
	}
	p := h.Run().Private
	if p == nil {
		return errReceiptsUnnamed
	}
	name := agentBeforeName(it)
	if err := p.Remove(name); err != nil {
		return fmt.Errorf("omnpkg: %s: before-image: %w", it.Ref, err)
	}
	if err := writePrivateJSON(p, name, st); err != nil {
		return fmt.Errorf("omnpkg: %s: write before-image: %w", it.Ref, err)
	}
	it.Before = name
	return nil
}

// writeAgentRecord is the phase-20 step (K-3, D8-6, B8R-08c). The bundle is
// mapped first (a refusal there wrote nothing); the target must still have
// the planned revision; the before-image and applying are checkpointed
// before the store call; the call's outcome decides the state.
func writeAgentRecord(h Host, it *JournalItem, payload PayloadSource) error {
	agents := h.Agents()
	if agents == nil {
		return fmt.Errorf("omnpkg: %s: no agent access", it.Ref)
	}
	b, err := readAgentBundle(h, it, payload)
	if err != nil {
		return agentRefuse(h, it, err)
	}
	st, err := agents.ReadRaw(it.Target)
	if err != nil || it.TargetRevision == "" || st.Revision != it.TargetRevision {
		return agentTargetChanged(h, it)
	}
	var call func() (agentstore.MutationResult, error)
	switch it.Action {
	case ItemActionReplace:
		effective, tools := agents.ToolPolicies()
		if effective == nil {
			return agentRefuse(h, it, fmt.Errorf("omnpkg: %s: the tool permission resolver is not available", it.Ref))
		}
		call = func() (agentstore.MutationResult, error) {
			return agents.MutateStateWithAgentMD(it.Target, it.TargetRevision, func(a *config.AgentConfig) error {
				out, rerr := replaceAgentRecord(*a, b.record, b.present, effective, tools)
				if rerr != nil {
					return rerr
				}
				*a = out
				return nil
			}, b.soul, b.agentMD)
		}
	default:
		var target config.AgentConfig
		if jerr := json.Unmarshal(st.Entity.Bytes, &target); jerr != nil {
			return agentRefuse(h, it, fmt.Errorf("omnpkg: %s: read target record: %w", it.Ref, jerr))
		}
		names, mcp := mergeAgentAdds(target, b.record)
		if len(names) == 0 && len(mcp) == 0 {
			// S-03a: nothing to add, no store call.
			it.WrittenFingerprint, it.State = st.Revision, ItemStateUnchanged
			return h.Checkpoint(it)
		}
		root := skillsRoot(h)
		call = func() (res agentstore.MutationResult, err error) {
			res.PersistenceStatus = agentstore.PersistenceNone
			err = skills.WithMutationLock(root, func() error {
				grants, bindErr := skills.BindGrants(root, names)
				if bindErr != nil {
					return bindErr
				}
				add := make(map[string]string, len(names))
				for _, n := range names {
					add[n] = grants[skills.SkillKey(n)]
				}
				var addErr error
				res, addErr = agents.AddAssignments(it.Target, it.TargetRevision, add, mcp)
				return addErr
			})
			return res, err
		}
	}
	if err = writeAgentBefore(h, it, st); err != nil {
		return err
	}
	it.State = ItemStateApplying
	if err = h.Checkpoint(it); err != nil {
		return err
	}
	res, err := call()
	switch {
	case errors.Is(err, agentstore.ErrRevisionConflict) ||
		(err == nil && res.PersistenceStatus == agentstore.PersistenceNone):
		// E2 (CA 7 Dec 10:16Z): only the store's typed refused compare is
		// refused and answers 409 target_changed. Any other store error with
		// nothing persisted (a field-rule refusal from the mutate callback, a
		// BindGrants failure) falls through to E3 below: the item stays
		// applying and the write fails, so automatic undo runs.
		return agentRefuse(h, it, newErr(CodeTargetChanged, "target", it.Target, "reason", "target_changed"))
	case res.PersistenceStatus == agentstore.PersistenceComplete || res.PersistenceStatus == agentstore.PersistencePartial:
		// E1: the store says it wrote; owned, restored on undo.
		it.WrittenFingerprint, it.State = res.Revision, ItemStateWritten
		if cerr := h.Checkpoint(it); cerr != nil {
			return errors.Join(err, cerr)
		}
		if err != nil || res.PersistenceStatus == agentstore.PersistencePartial {
			return fmt.Errorf("omnpkg: %s: agent write %s: %w", it.Ref, res.PersistenceStatus, errors.Join(err, errors.New(res.Message)))
		}
		return nil
	}
	// E3: the store cannot say; the item stays applying (kept and listed on
	// undo, never restored over a possible competing save).
	if err == nil {
		err = fmt.Errorf("persistence %q", res.PersistenceStatus)
	}
	return fmt.Errorf("omnpkg: %s: agent write: %w", it.Ref, err)
}

// writeAgentJoin is the phase-40 step (CA rulings 155 Q5, 156 H4, 159 Q2
// and Q4, 161 QA): an agent no bundle workspace names joins the import's
// destination workspace, with the team-member check an added agent gets (a
// named one has no phase-40 item: DropBundleJoinedAgentJoins). The plan entry "team:<ws>" is
// written before the call, so a crash between the join and its done
// receipt leaves an unfinished join that undo lists by name as an
// unverified addition (limit L-O). Only a join that added the agent (added,
// decided under the workspace lock) gets the done receipt and is the
// import's; an agent already on the team is unchanged and nothing is
// recorded for it.
func writeAgentJoin(h Host, it *JournalItem) error {
	ws := h.Run().DestinationWorkspaceID
	if ws == "" {
		it.State = ItemStateUnchanged
		return h.Checkpoint(it)
	}
	wa := h.Workspaces()
	if wa == nil {
		return fmt.Errorf("omnpkg: %s: no workspace access", it.Ref)
	}
	if err := wa.TeamMemberCheck(it.Target); err != nil {
		return agentRefuse(h, it, newErr(CodeElementNotCreatable, "ref", it.Ref, "reason", "team_member", "detail", err.Error()))
	}
	rl := h.Run().Receipts(it)
	if err := rl.Plan([]string{agentTeamEntry + ws}); err != nil {
		return fmt.Errorf("omnpkg: %s: plan the join of %s: %w", it.Ref, ws, err)
	}
	added, err := wa.JoinTeam(ws, it.Target)
	if added {
		if derr := rl.Done([]string{agentTeamEntry + ws}); derr != nil {
			return errors.Join(err, derr)
		}
		it.State = ItemStateWritten
		if cerr := h.Checkpoint(it); cerr != nil {
			return errors.Join(err, cerr)
		}
		return err
	}
	if errors.Is(err, workspace.ErrRevisionConflict) {
		// CA ruling 165 Q4: the chain compare runs inside the join's lock
		// hold before any write, so a join it refused is known not written:
		// the item is refused (target_changed, nothing to undo, not listed),
		// never left applying.
		var pe *PackageError
		if !errors.As(err, &pe) || pe.Code != CodeTargetChanged {
			pe = newErr(CodeTargetChanged, "target", ws, "reason", "team_changed")
		}
		return agentRefuse(h, it, pe)
	}
	if err != nil {
		return fmt.Errorf("omnpkg: %s: join workspace %s: %w", it.Ref, ws, err)
	}
	it.State = ItemStateUnchanged
	return h.Checkpoint(it)
}

// agentJoinedWorkspaces is the workspaces the phase-40 item's done receipts
// say the import added the agent to.
func agentJoinedWorkspaces(h Host, it *JournalItem) ([]string, error) {
	if it.Receipts == "" {
		return nil, nil
	}
	done, err := h.Run().Receipts(it).Completed()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range done {
		if ws, ok := strings.CutPrefix(e, agentTeamEntry); ok && ws != "" {
			out = append(out, ws)
		}
	}
	return out, nil
}

// agentUnfinishedJoins is the workspaces the phase-40 item planned to join
// with no done receipt (CA ruling 159 Q4, limit L-O): the join may have
// added the agent before a crash, or not. Undo keeps such a membership and
// lists it; it never leaves a team it cannot prove it joined.
func agentUnfinishedJoins(h Host, it *JournalItem) ([]string, error) {
	if it.Receipts == "" {
		return nil, nil
	}
	planned, err := h.Run().Receipts(it).Planned()
	if err != nil {
		return nil, err
	}
	done, err := agentJoinedWorkspaces(h, it)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range planned {
		if ws, ok := strings.CutPrefix(e, agentTeamEntry); ok && ws != "" && !slices.Contains(done, ws) {
			out = append(out, ws)
		}
	}
	return out, nil
}

// isTeamMember reports whether agentID is on workspace wsID's team; a
// workspace that is gone has no members.
func isTeamMember(home, wsID, agentID string) (bool, error) {
	w, err := workspace.LoadRecord(home, wsID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	for _, id := range w.CoreTeam {
		if id == agentID {
			return true, nil
		}
	}
	return false, nil
}

// Publish is a no-op: the store calls publish (B8 kind table).
func (agentKind) Publish(context.Context, Host, *JournalItem) error { return nil }

// Present answers whether the item's own step is in place (base I5): phase
// 20 the revision the store returned; phase 40 the membership the receipt
// names.
func (agentKind) Present(_ context.Context, h Host, it JournalItem) (bool, error) {
	switch it.Phase {
	case PhaseAgentsPending:
		if it.WrittenFingerprint == "" {
			return false, nil
		}
		st, err := h.Agents().ReadRaw(it.Target)
		if errors.Is(err, entity.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return st.Revision == it.WrittenFingerprint, nil
	case PhaseAgentsJoined:
		joined, err := agentJoinedWorkspaces(h, &it)
		if err != nil {
			return false, err
		}
		for _, ws := range joined {
			if ok, err := isTeamMember(h.Home(), ws, it.Target); err != nil || !ok {
				return false, err
			}
		}
		return true, nil
	}
	return false, fmt.Errorf("omnpkg: %s: no agent step in phase %d", it.Ref, it.Phase)
}

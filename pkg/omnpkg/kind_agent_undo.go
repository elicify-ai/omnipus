package omnpkg

// kind_agent_undo.go — Undo and the person-undo footprint of the agent kind
// (epic #1094 B8: K-4, D8-8, D8-11, D8-16, B8R-08d, B8R-12a; CA rulings 155
// Q4, 156 H4). Automatic undo restores every owned record from its
// before-image whatever was edited since; person undo compares each file
// with its approved part inside RestoreExact's lock hold (beforeWrite) and
// marks it with the before-image's hash, so a restore cut between files
// continues and an outside edit keeps the agent. The phase-40 join is left
// only for its done receipt, before the record is restored (newest first).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
)

// Agent footprint parts the kind adds to the gateway's AgentFootprint
// (B8R-12a: one part per stored file; ruling 156 H4: the team line).
const (
	agentPartFile = "/file:"
	agentPartTeam = "/team:"
)

// agentFiles are the RestoreExact file names, in its publication order.
var agentFiles = []string{"entity", "soul", "agent_md"}

func agentFilePart(id, file string) string { return ElementTypeAgent + ":" + id + agentPartFile + file }
func agentTeamPart(id, ws string) string   { return ElementTypeAgent + ":" + id + agentPartTeam + ws }

// agentRawFile is file of st.
func agentRawFile(st agentstore.RawState, file string) agentstore.RawFile {
	switch file {
	case "entity":
		return st.Entity
	case "soul":
		return st.Soul
	}
	return st.AgentMD
}

// agentFileHash is the part hash of one stored file; an absent file has no
// part (UndoEndAbsent as an end).
func agentFileHash(f agentstore.RawFile) string {
	if !f.Present {
		return UndoEndAbsent
	}
	sum := sha256.Sum256(f.Bytes)
	return hex.EncodeToString(sum[:])
}

// agentFileParts is the file parts of st (absent files have none).
func agentFileParts(id string, st agentstore.RawState) UndoParts {
	out := UndoParts{}
	for _, f := range agentFiles {
		if h := agentFileHash(agentRawFile(st, f)); h != UndoEndAbsent {
			out[agentFilePart(id, f)] = h
		}
	}
	return out
}

// Undo is the one undo of an agent item, live and at start-up; idempotent.
// Only an item that reached applying or later is the import's; planned,
// refused and unchanged items wrote nothing.
func (agentKind) Undo(ctx context.Context, h Host, it JournalItem) error {
	switch it.State {
	case ItemStateApplying, ItemStateWritten, ItemStatePublished:
	default:
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var err error
	switch it.Phase {
	case PhaseAgentsJoined:
		err = undoAgentJoin(h, it)
	case PhaseAgentsPending:
		if it.State == ItemStateApplying {
			if it.Before == "" {
				// The before-image is checkpointed before the store call,
				// so the call never ran: nothing was written.
				break
			}
			// D8-16, L-O: an in-place change without proof is kept and listed.
			it.State, it.KeptReason = ItemStateKept, UndoKeptUnverifiedItem
			return h.Checkpoint(&it)
		}
		err = restoreAgentBefore(h, it)
	default:
		return fmt.Errorf("omnpkg: %s: no agent step in phase %d", it.Ref, it.Phase)
	}
	if err != nil {
		return err
	}
	it.State = ItemStateUndone
	return h.Checkpoint(&it)
}

// undoAgentJoin leaves every workspace the done receipts name (CA rulings
// 156 H4, 159 Q4). Under person undo LeaveTeam checks and marks the team
// part inside its own workspace lock hold (AgentTeamGuard). A planned join
// without a done receipt (a crash between the join and its receipt, limit
// L-O) is not left: it is listed by name as an unverified addition
// ("team:<workspace id>"), so a member someone else added is never removed.
func undoAgentJoin(h Host, it JournalItem) error {
	unfinished, err := agentUnfinishedJoins(h, &it)
	if err != nil {
		return fmt.Errorf("omnpkg: %s: read join receipts: %w", it.Ref, err)
	}
	for _, ws := range unfinished {
		if kerr := h.Run().KeepUnverified(agentTeamEntry + ws); kerr != nil {
			return fmt.Errorf("omnpkg: %s: list unfinished join of %s: %w", it.Ref, ws, kerr)
		}
	}
	joined, err := agentJoinedWorkspaces(h, &it)
	if err != nil || len(joined) == 0 {
		return err
	}
	wa := h.Workspaces()
	if wa == nil {
		return fmt.Errorf("omnpkg: %s: no workspace access", it.Ref)
	}
	for _, ws := range joined {
		if _, err := wa.LeaveTeam(ws, it.Target, h.Run().Guard); err != nil {
			return fmt.Errorf("omnpkg: %s: leave workspace %s: %w", it.Ref, ws, err)
		}
	}
	return nil
}

// AgentTeamGuard is the person-undo check of one team leave (CA ruling 159
// Q4): WorkspaceAccess.LeaveTeam calls it inside its workspace lock hold
// with whether agentID is on workspaceID's team now. The team part
// "agent:<id>/team:<workspace id>" must still be approved (or already
// marked absent); it is then marked absent before the leave writes. A
// difference returns an error wrapping ErrChangedSinceApproval.
//
// It is AgentTeamGuardLeave without the after-leave marks (kept for its
// existing callers).
func AgentTeamGuard(g *UndoGuard, agentID, workspaceID string, member bool) error {
	_, err := AgentTeamGuardLeave(g, "", agentID, workspaceID, member)
	return err
}

// AgentTeamGuardLeave is AgentTeamGuard for a leave that also changes the
// workspace's parts ws:record and ws:instructions (its team and delegation
// lines), which the workspace kind's own undo compares later in the same
// undo. It returns afterLeave, which LeaveTeam calls in the same lock hold
// right after the leave wrote: it marks those parts with their after-leave
// hashes (home is the data directory), so that later step does not read
// this undo's own leave as an outside change (CA ruling 165 Q2). A crash
// between the leave and that mark leaves the parts unmarked: the later step
// then keeps the workspace (the safe side), it never overwrites it. With no
// guard (automatic undo) there is nothing to check or mark and afterLeave
// does nothing.
func AgentTeamGuardLeave(g *UndoGuard, home, agentID, workspaceID string, member bool) (afterLeave func() error, err error) {
	if g == nil {
		return func() error { return nil }, nil
	}
	part := agentTeamPart(agentID, workspaceID)
	live := UndoParts{}
	if member {
		live[part] = "member"
	}
	if err := CheckUndoParts(g.Approved, g.Marks, live, []string{part}); err != nil {
		return nil, err
	}
	if g.Mark == nil {
		return nil, fmt.Errorf("omnpkg: undo guard of %s: no mark function", part)
	}
	if err := g.Mark(map[string]string{part: UndoEndAbsent}); err != nil {
		return nil, fmt.Errorf("omnpkg: mark undo part %s: %w", part, err)
	}
	return func() error {
		ends, err := workspaceLiveParts(home, workspaceID)
		if err != nil {
			return fmt.Errorf("omnpkg: undo parts of workspace %s after the leave of %s: %w", workspaceID, agentID, err)
		}
		if len(ends) == 0 {
			return nil // the workspace is gone: no part to mark
		}
		if err := g.Mark(ends); err != nil {
			return fmt.Errorf("omnpkg: mark undo parts of workspace %s after the leave of %s: %w", workspaceID, agentID, err)
		}
		return nil
	}, nil
}

// agentRestoreAttempts bounds the read-then-restore retries when the record
// changes between the read of its revision and RestoreExact's lock.
const agentRestoreAttempts = 3

// restoreAgentBefore puts the before-image back (B8R-12a). Automatic undo
// passes the revision read now (no check against later edits, D8-8). Person
// undo passes the guard as beforeWrite: inside the store's lock, before each
// file, the file's part must be approved or marked (CheckUndoParts), then it
// is marked with the before-image's hash. A record already equal to the
// image needs no call.
func restoreAgentBefore(h Host, it JournalItem) error {
	if it.Before == "" {
		return fmt.Errorf("omnpkg: before_image_missing:%s", it.Ref)
	}
	var img agentstore.RawState
	if err := readPrivateJSON(h.Run().Private, it.Before, &img); err != nil {
		return fmt.Errorf("omnpkg: before_image_missing:%s: %w", it.Ref, err)
	}
	agents := h.Agents()
	if agents == nil {
		return fmt.Errorf("omnpkg: %s: no agent access", it.Ref)
	}
	var beforeWrite func(string, agentstore.RawState) error
	if g := h.Run().Guard; g != nil {
		beforeWrite = agentRestoreGuard(g, it.Target, img)
	}
	var err error
	for range agentRestoreAttempts {
		var live agentstore.RawState
		if live, err = agents.ReadRaw(it.Target); err != nil {
			return fmt.Errorf("omnpkg: %s: read agent: %w", it.Ref, err)
		}
		if live.Revision == img.Revision && sameAgentFiles(live, img) {
			return nil
		}
		if _, err = agents.RestoreExact(it.Target, live.Revision, img, beforeWrite); !errors.Is(err, agentstore.ErrRevisionConflict) {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("omnpkg: %s: restore before-image: %w", it.Ref, err)
	}
	return nil
}

func sameAgentFiles(a, b agentstore.RawState) bool {
	for _, f := range agentFiles {
		if agentFileHash(agentRawFile(a, f)) != agentFileHash(agentRawFile(b, f)) ||
			agentRawFile(a, f).Present != agentRawFile(b, f).Present {
			return false
		}
	}
	return true
}

// agentRestoreGuard is the person-undo guard of one RestoreExact (U2a, U2f):
// called under the entity lock with the live state before each file.
func agentRestoreGuard(g *UndoGuard, id string, img agentstore.RawState) func(string, agentstore.RawState) error {
	return func(file string, live agentstore.RawState) error {
		part := agentFilePart(id, file)
		if err := CheckUndoParts(g.Approved, g.Marks, agentFileParts(id, live), []string{part}); err != nil {
			return err
		}
		return g.Mark(map[string]string{part: agentFileHash(agentRawFile(img, file))})
	}
}

// Changed implements ChangeChecker (I30): the gateway's agent footprint
// (revision and sole-agent sessions), one part per stored file and one part
// per workspace the import joined. Without a Baseline it only returns the
// parts; with one, any part added, removed or changed is a change.
func (agentKind) Changed(ctx context.Context, h Host, it JournalItem) (bool, string, UndoParts, error) {
	if err := ctx.Err(); err != nil {
		return false, "", nil, err
	}
	agents := h.Agents()
	if agents == nil {
		return false, "", nil, fmt.Errorf("omnpkg: %s: no agent access", it.Ref)
	}
	parts, err := agents.AgentFootprint(it.Target)
	if err != nil {
		return false, "", nil, err
	}
	out := cloneParts(parts)
	if out == nil {
		out = UndoParts{}
	}
	st, err := agents.ReadRaw(it.Target)
	if err != nil {
		return false, "", nil, err
	}
	for p, v := range agentFileParts(it.Target, st) {
		out[p] = v
	}
	join := it
	join.Phase, join.Receipts = PhaseAgentsJoined, agentReceiptsName(it.Ref, PhaseAgentsJoined)
	joined, err := agentJoinedWorkspaces(h, &join)
	if err != nil {
		return false, "", nil, err
	}
	for _, ws := range joined {
		member, err := isTeamMember(h.Home(), ws, it.Target)
		if err != nil {
			return false, "", nil, err
		}
		if member {
			out[agentTeamPart(it.Target, ws)] = "member"
		}
	}
	if it.Baseline == nil {
		return false, "", out, nil
	}
	var pc *PartChangedError
	switch err := CheckUndoParts(it.Baseline, nil, out, nil); {
	case err == nil:
		return false, "", out, nil
	case errors.As(err, &pc):
		return true, "changed after the import: " + pc.Part, out, nil
	default:
		return false, "", nil, err
	}
}

package omnpkg

// kind_workspace_import_undo.go — Undo of the workspace kind (epic #1094,
// B6 D6-12, B6R-05; B8 W-05, D8-8, D8-11, D8-16; base U1, U2a, U2f, U2h,
// I38, I41). One function for the automatic undo and for "Undo this import";
// they differ only in h.Run().Guard (nil under UndoAutomatic). Owned by the
// workspace-kinds lane (BE4); the write side is kind_workspace_import.go.
//
// New workspace (add, ownership by the minted ID): phase 60 has nothing of
// its own (the graph goes with the workspace); phase 30 writes the cleanup
// manifest once as its ReceiptLog plan and then calls
// WorkspaceAccess.DeleteWorkspace with the guard, which runs it inside
// removeRecord's own LockID hold (this file never takes LockID around it);
// phase 10 removes the reserved folder and its two stores when the folder
// is still there.
//
// Existing workspace (replace, merge): phase 60 and then phase 30 put back
// their before-images (C to B, then B to A) in one LockID hold each; under
// person undo each restore first compares the live parts with
// CheckUndoParts and marks them with the before-image's hashes, so the
// first restore is own progress for the second. An existing workspace is
// never deleted.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"sort"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// Lines of the cleanup manifest (D6-12; read by the gateway's
// DeleteWorkspace).
const (
	wsManifestWorkspace = "workspace:"
	wsManifestAgent     = "agent:"
	wsManifestMailbox   = "mailbox:"
)

// Footprint part prefixes the phase-10 removal changes (host.go,
// WorkspaceAccess.WorkspaceFootprint).
var wsFolderPartPrefixes = []string{"file:", "media:", "mount:", "delegation:", workPartPrefix}

// Undo is the one undo of a workspace item (D6-12, B6R-05, W-05), live and
// at start-up; idempotent. Only an item that reached applying or later is
// the import's; every other state is never touched.
func (workspaceKind) Undo(ctx context.Context, h Host, it JournalItem) error {
	switch it.State {
	case ItemStateApplying, ItemStateWritten, ItemStatePublished:
	default:
		return nil // planned, refused, unchanged: nothing written; kept, undone: settled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if ok, _ := SafeFileName(it.Target); !ok {
		return fmt.Errorf("omnpkg: %s: unsafe workspace id %q", it.Ref, it.Target)
	}
	var err error
	switch {
	case it.Action == ItemActionAdd && it.Phase == PhaseLast:
		// Nothing of its own: the graph goes with the workspace (D6-12).
	case it.Action == ItemActionAdd && it.Phase == PhaseWorkspace:
		err = undoNewWorkspace(ctx, h, it)
	case it.Action == ItemActionAdd && it.Phase == PhaseBeforeAgents:
		err = undoWorkspaceFolder(ctx, h, it)
	case it.Action == ItemActionReplace || it.Action == ItemActionMerge:
		if it.Phase != PhaseWorkspace && it.Phase != PhaseLast {
			return fmt.Errorf("omnpkg: %s: no workspace step in phase %d", it.Ref, it.Phase)
		}
		if it.State == ItemStateApplying {
			// D8-16, L-O: an in-place change without proof is kept and listed.
			it.State, it.KeptReason = ItemStateKept, UndoKeptUnverifiedItem
			return h.Checkpoint(&it)
		}
		err = restoreWorkspaceBefore(ctx, h, it)
	default:
		return fmt.Errorf("omnpkg: %s: no workspace undo for %s in phase %d", it.Ref, it.Action, it.Phase)
	}
	if err != nil {
		return err
	}
	it.State = ItemStateUndone
	return h.Checkpoint(&it)
}

// undoNewWorkspace is the phase-30 item of a new workspace: the cleanup
// manifest first (written once, a resumed call reads it back), then the
// delete cascade with the person-undo guard (nil under automatic undo).
// ErrChangedSinceApproval, ErrWorkspaceCleanupIncomplete and
// ErrNeedsRunningGateway are returned as they are: the item is not undone.
func undoNewWorkspace(ctx context.Context, h Host, it JournalItem) error {
	ws := h.Workspaces()
	if ws == nil {
		return fmt.Errorf("omnpkg: %s: no workspace access", it.Ref)
	}
	manifest, err := workspaceCleanupManifest(h, &it)
	if err != nil {
		return err
	}
	// expectedRevision "": under automatic undo nothing is compared (host.go);
	// under person undo the guard compares the whole footprint inside the
	// stage's hold, which covers the record and the instructions.
	if _, err := ws.DeleteWorkspace(ctx, it.Target, "", manifest, h.Run().Guard); err != nil {
		return fmt.Errorf("omnpkg: %s: delete workspace %s: %w", it.Ref, it.Target, err)
	}
	return nil
}

// workspaceCleanupManifest returns the plan of the item's ReceiptLog, and
// writes it first when there is none (D6-12): "workspace:<id>", then
// "agent:<id>" for every team member of the record and every agent with a
// mailbox bound to the workspace, then "mailbox:<credential key>" for each
// such mailbox, each group sorted. It is derived once from the live state
// and never again.
func workspaceCleanupManifest(h Host, it *JournalItem) ([]string, error) {
	rl := h.Run().Receipts(it)
	planned, err := rl.Planned()
	if err != nil {
		return nil, fmt.Errorf("omnpkg: %s: read cleanup manifest: %w", it.Ref, err)
	}
	if planned != nil {
		return planned, nil
	}
	agents := map[string]bool{}
	st, err := workspace.ReadState(h.Home(), it.Target)
	switch {
	case err == nil:
		for _, id := range st.Workspace.CoreTeam {
			agents[id] = true
		}
	case errors.Is(err, os.ErrNotExist):
		// The record was never written (or is gone): no team to list.
	default:
		return nil, fmt.Errorf("omnpkg: %s: read workspace %s for the cleanup manifest: %w", it.Ref, it.Target, err)
	}
	creds := map[string]bool{}
	if cfg := h.RunningConfig(); cfg != nil {
		for agentID, boxes := range cfg.Mailboxes {
			box, ok := boxes[it.Target]
			if !ok {
				continue
			}
			agents[agentID] = true
			if box.PasswordRef != "" {
				creds[box.PasswordRef] = true
			}
		}
	}
	lines := make([]string, 0, 1+len(agents)+len(creds))
	lines = append(lines, wsManifestWorkspace+it.Target)
	lines = append(lines, prefixedSorted(wsManifestAgent, agents)...)
	lines = append(lines, prefixedSorted(wsManifestMailbox, creds)...)
	if err := rl.Plan(lines); err != nil {
		return nil, fmt.Errorf("omnpkg: %s: write cleanup manifest: %w", it.Ref, err)
	}
	return lines, nil
}

func prefixedSorted(prefix string, set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		if k != "" {
			out = append(out, prefix+k)
		}
	}
	sort.Strings(out)
	return out
}

// undoWorkspaceFolder is the phase-10 item of a new workspace (D6-12): a
// folder that is gone needs only its installed programs and document cache
// removed; else the folder of the minted ID, its mount and delegation stores
// and those two are removed. Under person undo the live
// footprint is first compared with the approved parts and the parts the
// removal changes are marked absent (U2a, U2f).
func undoWorkspaceFolder(ctx context.Context, h Host, it JournalItem) error {
	home := h.Home()
	dir := workspace.WorkspaceDir(home, it.Target)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return removeWorkspacePlaces(home, it) // a retry may still find these
	} else if err != nil {
		return fmt.Errorf("omnpkg: %s: workspace folder: %w", it.Ref, err)
	}
	if g := h.Run().Guard; g != nil {
		ws := h.Workspaces()
		if ws == nil {
			return fmt.Errorf("omnpkg: %s: no workspace access", it.Ref)
		}
		live, err := ws.WorkspaceFootprint(ctx, it.Target, nil)
		if err != nil {
			return fmt.Errorf("omnpkg: %s: workspace footprint: %w", it.Ref, err)
		}
		if err := CheckUndoParts(g.Approved, g.Marks, live, nil); err != nil {
			return err
		}
		ends := map[string]string{}
		for p := range live {
			if inUndoScope(p, wsFolderPartPrefixes) {
				ends[p] = UndoEndAbsent
			}
		}
		if len(ends) > 0 {
			if err := g.Mark(ends); err != nil {
				return fmt.Errorf("omnpkg: %s: mark undo parts: %w", it.Ref, err)
			}
		}
	}
	for _, store := range []func(home, id string) (string, error){workspace.MountStorePath, workspace.DelegationStorePath} {
		p, err := store(home, it.Target)
		if err != nil {
			return fmt.Errorf("omnpkg: %s: %w", it.Ref, err)
		}
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("omnpkg: %s: remove %s: %w", it.Ref, p, err)
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("omnpkg: %s: remove workspace folder: %w", it.Ref, err)
	}
	return removeWorkspacePlaces(home, it)
}

// removeWorkspacePlaces removes the installed programs and document caches of
// the workspace's work folders, which live beside the workspace folder.
func removeWorkspacePlaces(home string, it JournalItem) error {
	if err := environmentsetup.RemoveWorkdirPlaces(home, environmentsetup.WorkspaceKey(it.Target)); err != nil {
		return fmt.Errorf("omnpkg: %s: remove installed programs and document cache: %w", it.Ref, err)
	}
	return nil
}

// restoreWorkspaceBefore puts back the item's before-image (record,
// delegation store, instructions) in one LockID hold (B6R-05, W-05, D8-8).
// Under automatic undo it overwrites whatever is there (CA ruling 1). Under
// person undo, in the same hold, the live parts ws:record and
// ws:instructions are compared with CheckUndoParts and marked with the
// before-image's hashes as end hashes (U2f), then the restore runs.
func restoreWorkspaceBefore(_ context.Context, h Host, it JournalItem) error {
	if it.Before == "" {
		return fmt.Errorf("omnpkg: before_image_missing:%s", it.Ref)
	}
	var raw workspace.RawState
	if err := readPrivateJSON(h.Run().Private, it.Before, &raw); err != nil {
		return fmt.Errorf("omnpkg: before_image_missing:%s: %w", it.Ref, err)
	}
	g := h.Run().Guard
	var ends map[string]string
	if g != nil {
		var err error
		if ends, err = workspaceRawParts(h.Home(), it.Target, raw); err != nil {
			return fmt.Errorf("omnpkg: %s: before-image parts: %w", it.Ref, err)
		}
	}
	home := h.Home()
	unlock := workspace.LockID(it.Target)
	defer unlock()
	if g != nil {
		live, err := workspaceLiveParts(home, it.Target)
		if err != nil {
			return fmt.Errorf("omnpkg: %s: %w", it.Ref, err)
		}
		scope := []string{workspacePartRecord, workspacePartInstructions}
		if err := CheckUndoParts(g.Approved, g.Marks, live, scope); err != nil {
			return err
		}
		if err := g.Mark(ends); err != nil {
			return fmt.Errorf("omnpkg: %s: mark undo parts: %w", it.Ref, err)
		}
	}
	if err := workspace.RestoreRawLocked(home, it.Target, raw); err != nil {
		return fmt.Errorf("omnpkg: %s: restore before-image: %w", it.Ref, err)
	}
	return nil
}

// workspaceLiveParts reads the parts ws:record and ws:instructions of an
// existing workspace while the caller holds LockID(id). A record that is
// gone has no parts (CheckUndoParts then reports the approved part).
func workspaceLiveParts(home, id string) (UndoParts, error) {
	st, err := workspace.ReadImportStateLocked(home, id)
	if errors.Is(err, os.ErrNotExist) {
		return UndoParts{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read workspace %s: %w", id, err)
	}
	return UndoParts{
		workspacePartRecord:       st.Revision,
		workspacePartInstructions: workspace.RevisionForInstructions(st.Instructions),
	}, nil
}

// workspaceRawParts is the footprint parts of a before-image: the same
// revisions the workspace kind's Changed reads (workspace.CaptureForExport,
// through captureWorkspace), computed over the image's bytes. It takes
// LockID(id) itself, so it runs before the caller's hold.
func workspaceRawParts(home, id string, raw workspace.RawState) (map[string]string, error) {
	files := map[string][]byte{path.Join("workspaces", id+".json"): raw.Record}
	if raw.HasDelegation {
		files[path.Join("entities", "delegation", id+".json")] = raw.Delegation
	}
	if raw.HasInstructions {
		files[path.Join("workspaces", id, "AGENT.md")] = raw.Instructions
	}
	st, err := workspace.CaptureForExport(home, id, func(rel string) ([]byte, error) {
		b, ok := files[rel]
		if !ok {
			return nil, fs.ErrNotExist
		}
		return b, nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]string{
		workspacePartRecord:       st.StateRevision,
		workspacePartInstructions: st.InstructionsRevision,
	}, nil
}

package omnpkg

// kind_workspace_undo.go — the person-undo footprint of the workspace kind
// (epic #1094 landing 1, B6 D6-12; base U2b/I39, U2g/I40, I30; CA ruling
// 111). Owned by the workspace-kinds lane (BE4).

import (
	"context"
	"errors"
	"fmt"
	"maps"
)

// Footprint parts of an existing workspace (Replace/Merge): its delete
// cascade never runs, so only the record (with the graph) and the
// instructions are compared (D6-12).
const (
	workspacePartRecord       = "ws:record"
	workspacePartInstructions = "ws:instructions"
)

// WorkspaceMemoryFolderPart names the full .omnipus tree in one workspace's
// delete footprint. The workspace ID keeps an Undo mark local to that room.
func WorkspaceMemoryFolderPart(id string) string { return "file:" + id + "/" + memoryRoomDir }

// scopeWorkspaceMemoryFolder carries forward the same hash from older local
// journals. Never carry forward an unscoped mark: it has no workspace ID.
func scopeWorkspaceMemoryFolder(parts UndoParts, id string) UndoParts {
	const legacy = "file:" + memoryRoomDir
	if hash, ok := parts[legacy]; ok {
		parts = maps.Clone(parts)
		key := WorkspaceMemoryFolderPart(id)
		if _, present := parts[key]; !present {
			parts[key] = hash
			delete(parts, legacy)
		}
	}
	return parts
}

// Changed implements ChangeChecker (I30) for the workspace kind. The three
// phase items of a new workspace share one footprint: the whole delete
// cascade, read by the gateway's WorkspaceFootprint, the same function the
// guard inside DeleteWorkspace uses. Without a Baseline (TakeBaseline) it
// only returns the parts; with one, any part added, removed or changed is a
// change, named in the reason.
func (workspaceKind) Changed(ctx context.Context, h Host, it JournalItem) (bool, string, UndoParts, error) {
	parts, err := workspaceUndoParts(ctx, h, it)
	if err != nil {
		return false, "", nil, err
	}
	if it.Baseline == nil {
		return false, "", parts, nil
	}
	var pc *PartChangedError
	switch err := CheckUndoParts(it.Baseline, nil, parts, nil); {
	case err == nil:
		return false, "", parts, nil
	case errors.As(err, &pc):
		return true, "changed after the import: " + pc.Part, parts, nil
	default:
		return false, "", nil, err
	}
}

// workspaceUndoParts reads the live footprint of the item's workspace.
func workspaceUndoParts(ctx context.Context, h Host, it JournalItem) (UndoParts, error) {
	if it.Action == ItemActionAdd {
		ws := h.Workspaces()
		if ws == nil {
			return nil, fmt.Errorf("omnpkg: workspace footprint %s: no workspace access", it.Target)
		}
		return ws.WorkspaceFootprint(ctx, it.Target, nil)
	}
	st, err := captureWorkspace(h, it.Target)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: workspace footprint %s: %w", it.Target, err)
	}
	return UndoParts{
		workspacePartRecord:       st.StateRevision,
		workspacePartInstructions: st.InstructionsRevision,
	}, nil
}

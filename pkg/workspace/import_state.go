// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

// import_state.go — the reads and the revision the package import (epic
// #1094 B6, D6-11, B8 W-01) compares a workspace with. Owned by the
// workspace-kinds lane (BE4).

// LoadRecord reads workspace id's record (no lock; status defaults to
// active, as every reader sees it).
func LoadRecord(home, id string) (Workspace, error) { return loadWorkspaceRecord(home, id) }

// ImportState is a workspace's record, lines and exact instructions read in
// one LockID hold, with the combined revision of B8 W-01 and B6 D6-11.
type ImportState struct {
	State
	Instructions string
	Combined     string
}

// ReadImportStateLocked reads id while the caller holds LockID(id). The
// instructions are the exact editable bytes (an oversized file is an
// error, never a truncated view), so the revision covers what a write
// would replace.
func ReadImportStateLocked(home, id string) (ImportState, error) {
	st, err := ReadStateLocked(home, id)
	if err != nil {
		return ImportState{}, err
	}
	instr, err := ReadInstructionsForManagement(home, id)
	if err != nil {
		return ImportState{}, err
	}
	return ImportState{State: st, Instructions: instr, Combined: CombinedRevision(st.Revision, RevisionForInstructions(instr))}, nil
}

// ReadImportState takes LockID(id) for ReadImportStateLocked.
func ReadImportState(home, id string) (ImportState, error) {
	unlock := LockID(id)
	defer unlock()
	return ReadImportStateLocked(home, id)
}

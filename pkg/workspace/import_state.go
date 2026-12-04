// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

// import_state.go — the reads and the revision the package import (epic
// #1094 B6, D6-11, B8 W-01) compares a workspace with. Owned by the
// workspace-kinds lane (BE4).

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/fileutil"
)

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

// RawState is the exact bytes of a workspace's record, delegation store and
// instructions: the before-image an import restores (B6R-02, B8 W-03, base
// U1). Has* false means the file did not exist.
type RawState struct {
	Record          []byte `json:"record"`
	Delegation      []byte `json:"delegation,omitempty"`
	HasDelegation   bool   `json:"has_delegation"`
	Instructions    []byte `json:"instructions,omitempty"`
	HasInstructions bool   `json:"has_instructions"`
}

func recordPath(home, id string) string { return filepath.Join(dirFor(home), id+".json") }

func readOptional(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

// ReadRawLocked reads the exact bytes of id's record, delegation store and
// instructions while the caller holds LockID(id). A missing record is an
// error (os.ErrNotExist).
func ReadRawLocked(home, id string) (RawState, error) {
	if !safeID(id) {
		return RawState{}, fmt.Errorf("%w: %q", ErrInvalidWorkspaceID, id)
	}
	var raw RawState
	var ok bool
	var err error
	if raw.Record, ok, err = readOptional(recordPath(home, id)); err != nil {
		return RawState{}, fmt.Errorf("workspace: read record %s: %w", id, err)
	} else if !ok {
		return RawState{}, fmt.Errorf("workspace: %q: %w", id, os.ErrNotExist)
	}
	storePath, err := DelegationStorePath(home, id)
	if err != nil {
		return RawState{}, err
	}
	if raw.Delegation, raw.HasDelegation, err = readOptional(storePath); err != nil {
		return RawState{}, fmt.Errorf("workspace: read delegation store %s: %w", id, err)
	}
	if raw.Instructions, raw.HasInstructions, err = readOptional(instructionsPath(home, id)); err != nil {
		return RawState{}, fmt.Errorf("workspace: read instructions %s: %w", id, err)
	}
	return raw, nil
}

// RestoreRawLocked writes raw back exactly, while the caller holds
// LockID(id): each file atomically under the same sidecar lock its normal
// writer takes; a file that did not exist in raw is removed.
func RestoreRawLocked(home, id string, raw RawState) error {
	if !safeID(id) {
		return fmt.Errorf("%w: %q", ErrInvalidWorkspaceID, id)
	}
	if len(raw.Record) == 0 {
		return fmt.Errorf("workspace: restore %s: the before-image has no record", id)
	}
	if err := os.MkdirAll(dirFor(home), 0o700); err != nil {
		return fmt.Errorf("workspace: mkdir %s: %w", dirFor(home), err)
	}
	rec := recordPath(home, id)
	if err := fileutil.WithFlock(fileutil.SidecarLockPath(rec), func() error {
		return writeFileAtomicFn(rec, raw.Record, 0o600)
	}); err != nil {
		return fmt.Errorf("workspace: restore record %s: %w", id, err)
	}
	store, err := DelegationStorePath(home, id)
	if err != nil {
		return err
	}
	if raw.HasDelegation {
		if err := os.MkdirAll(filepath.Dir(store), 0o700); err != nil {
			return fmt.Errorf("workspace: restore delegation store %s: %w", id, err)
		}
		if err := fileutil.WithFlock(fileutil.SidecarLockPath(store), func() error {
			return writeFileAtomicFn(store, raw.Delegation, 0o600)
		}); err != nil {
			return fmt.Errorf("workspace: restore delegation store %s: %w", id, err)
		}
	} else if err := fileutil.RemoveLocked(store); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("workspace: restore delegation store %s: %w", id, err)
	}
	instr := instructionsPath(home, id)
	if raw.HasInstructions {
		if err := os.MkdirAll(WorkspaceDir(home, id), 0o700); err != nil {
			return fmt.Errorf("workspace: restore instructions %s: %w", id, err)
		}
		if err := fileutil.WriteFileAtomic(instr, raw.Instructions, 0o600); err != nil {
			return fmt.Errorf("workspace: restore instructions %s: %w", id, err)
		}
	} else if err := os.Remove(instr); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("workspace: restore instructions %s: %w", id, err)
	}
	return nil
}

// ReadImportState takes LockID(id) for ReadImportStateLocked.
func ReadImportState(home, id string) (ImportState, error) {
	unlock := LockID(id)
	defer unlock()
	return ReadImportStateLocked(home, id)
}

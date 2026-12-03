// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strings"
)

// Export capture for the workspace bundle kind (#1094 B6, B6W-02, D6-4).
//
// Everything here reads; nothing writes. The bundle kind in pkg/omnpkg turns
// the capture into bundle files (export_record.go holds the allow-list).

// ErrRecordUnreadable: the record file exists but cannot be read or parsed.
// The export answers 422 workspace_not_exportable, reason record_unreadable.
var ErrRecordUnreadable = errors.New("workspace: record is unreadable")

// ErrInstructionsUnreadable: AGENT.md exists but is a link, not a regular
// file, or cannot be read. Never followed: a sandboxed child can write the
// workspace folder, so a link planted as AGENT.md could otherwise carry any
// file of the install (credentials included) into a bundle.
var ErrInstructionsUnreadable = errors.New("workspace: instructions file is unreadable")

// ExportCapture is one coherent read of a workspace for export: the record,
// its delegation lines and its instructions, all taken inside one LockID hold
// so no writer (REST PUT, delegation PUT, instructions PUT, the workspace
// tools) can change one of them between the reads (ADR D-E3.2, spec P3).
// Workspace is the record as stored; only ProjectForExport decides what of it
// travels.
type ExportCapture struct {
	Workspace            Workspace
	Delegation           []DelegationEdge
	Instructions         string
	StateRevision        string // RevisionForState of Workspace and Delegation
	InstructionsRevision string // RevisionForInstructions of Instructions
}

// captureHeldHook runs inside the lock hold, before the reads. Test seam
// only; production never sets it.
var captureHeldHook func()

// CaptureForExport reads workspace id under one LockID hold and releases the
// lock before returning; it takes no other lock. Errors:
//   - ErrInvalidWorkspaceID for an id that could leave the workspaces root;
//   - os.ErrNotExist (wrapped) when no record exists (404 workspace_not_found);
//   - ErrRecordUnreadable, ErrDelegationUnreadable, ErrInstructionsTooLarge,
//     ErrInstructionsUnreadable for the 422 workspace_not_exportable reasons.
func CaptureForExport(home, id string) (ExportCapture, error) {
	if !safeID(id) {
		return ExportCapture{}, fmt.Errorf("%w: %q", ErrInvalidWorkspaceID, id)
	}
	unlock := LockID(id)
	defer unlock()
	if captureHeldHook != nil {
		captureHeldHook()
	}

	state, err := ReadStateLocked(home, id)
	switch {
	case err == nil:
	case errors.Is(err, os.ErrNotExist), errors.Is(err, ErrDelegationUnreadable):
		return ExportCapture{}, err
	default:
		return ExportCapture{}, fmt.Errorf("%w: %w", ErrRecordUnreadable, err)
	}
	instructions, err := readInstructionsForExport(home, id)
	if err != nil {
		return ExportCapture{}, err
	}
	return ExportCapture{
		Workspace:            state.Workspace,
		Delegation:           state.Delegation,
		Instructions:         instructions,
		StateRevision:        state.Revision,
		InstructionsRevision: RevisionForInstructions(instructions),
	}, nil
}

// readInstructionsForExport reads AGENT.md without following a link, as a
// regular file only, at most maxInstructionsBytes. Absent means empty.
func readInstructionsForExport(home, id string) (string, error) {
	path := instructionsPath(home, id)
	unreadable := func(why string) error {
		return fmt.Errorf("%w: %s: %s", ErrInstructionsUnreadable, id, why)
	}
	before, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", unreadable(err.Error())
	}
	if !before.Mode().IsRegular() {
		return "", unreadable("not a regular file")
	}
	if before.Size() > maxInstructionsBytes {
		return "", fmt.Errorf("%w: existing file is larger than %d bytes", ErrInstructionsTooLarge, maxInstructionsBytes)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", unreadable(err.Error())
	}
	defer f.Close()
	after, err := f.Stat()
	if err != nil {
		return "", unreadable(err.Error())
	}
	if !os.SameFile(before, after) {
		return "", unreadable("replaced while being opened")
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(maxInstructionsBytes)+1))
	if err != nil {
		return "", unreadable(err.Error())
	}
	if len(data) > maxInstructionsBytes {
		return "", fmt.Errorf("%w: existing file is larger than %d bytes", ErrInstructionsTooLarge, maxInstructionsBytes)
	}
	return string(data), nil
}

// ExportSummary is one workspace in the export catalog.
type ExportSummary struct {
	ID        string
	Name      string
	Status    string // "active" | "archived"
	IsDefault bool
}

// ExportListing is every workspace of the install for the export catalog and
// the "One workspace" choice. Unreadable names the record files that could
// not be parsed: they are reported, never silently hidden.
type ExportListing struct {
	Workspaces []ExportSummary // default first, then by name ignoring case, then by ID
	Unreadable []string
}

// ListForExport lists the workspaces under home. A home without a
// workspaces folder has none.
func ListForExport(home string) (ExportListing, error) {
	ids, err := ListWorkspaceIDs(home)
	if err != nil {
		return ExportListing{}, err
	}
	var out ExportListing
	for _, id := range ids {
		w, err := loadWorkspaceRecord(home, id)
		if err != nil {
			out.Unreadable = append(out.Unreadable, id)
			continue
		}
		out.Workspaces = append(out.Workspaces, ExportSummary{ID: id, Name: w.Name, Status: w.Status, IsDefault: w.IsDefault})
	}
	sort.SliceStable(out.Workspaces, func(i, j int) bool {
		a, b := out.Workspaces[i], out.Workspaces[j]
		if a.IsDefault != b.IsDefault {
			return a.IsDefault
		}
		if la, lb := strings.ToLower(a.Name), strings.ToLower(b.Name); la != lb {
			return la < lb
		}
		return a.ID < b.ID
	})
	return out, nil
}

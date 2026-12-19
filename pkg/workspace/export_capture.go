// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// Export capture for the workspace bundle kind (#1094 B6, B6W-02, D6-4).
//
// This file opens nothing. Every byte comes from the caller's ReadFunc and
// every folder listing from its ListFunc: in production both are BE2's
// no-follow helpers of base S6 (a component-by-component open that never
// follows a link and never opens a link's target), supplied by pkg/omnpkg.
// pkg/workspace keeps only what it owns: which files make up a workspace,
// how they decode (exactly as the landed loaders do) and the lock.

// ReadFunc returns the bytes of the file at rel, a slash-separated path
// relative to the install home. A missing file is an error wrapping
// fs.ErrNotExist; a link, special file or unreadable file is any other error,
// which the capture wraps unchanged so the caller can name the reason.
type ReadFunc func(rel string) ([]byte, error)

// ListFunc lists the folder at rel (slash-separated, relative to the install
// home) without following links: an entry's type is that of the entry
// itself. A missing folder is an error wrapping fs.ErrNotExist.
type ListFunc func(rel string) ([]fs.DirEntry, error)

// ErrRecordUnreadable: the record file exists but cannot be read or decoded
// (422 workspace_not_exportable, reason record_unreadable, or link when the
// wrapped reader error says so).
var ErrRecordUnreadable = errors.New("workspace: record is unreadable")

// ErrInstructionsUnreadable: AGENT.md exists but the reader refused it (a
// link or special file, or unreadable). Its target is never opened.
var ErrInstructionsUnreadable = errors.New("workspace: instructions file is unreadable")

// ExportState is one coherent read of a workspace for export: the record,
// its delegation lines and its instructions, read inside one LockID hold so
// no writer (REST PUTs, delegation PUT, instructions PUT, the workspace
// tools) changes one of them between the reads (ADR D-E3.2, spec P3).
// Workspace is the record as stored; ProjectForExport decides what travels.
type ExportState struct {
	Workspace            Workspace
	Delegation           []DelegationEdge
	Instructions         string
	StateRevision        string // RevisionForState(Workspace, Delegation)
	InstructionsRevision string // RevisionForInstructions(Instructions)
}

// CombinedRevision is the one value of record, lines and instructions
// together (B8 W-01, B6 D6-11): SHA-256 over the two revisions.
func (s ExportState) CombinedRevision() string {
	return CombinedRevision(s.StateRevision, s.InstructionsRevision)
}

// CombinedRevision hashes a state revision and an instructions revision into
// one value (B8 W-01; the revision chain of B6 D6-11).
func CombinedRevision(stateRevision, instructionsRevision string) string {
	return RevisionForInstructions(stateRevision + "\n" + instructionsRevision)
}

// captureHeldHook runs inside the lock hold, before the reads. Test seam only.
var captureHeldHook func()

// Paths of a workspace's state files, relative to the install home.
func recordRel(id string) string       { return path.Join("workspaces", id+".json") }
func delegationRel(id string) string   { return path.Join("entities", "delegation", id+".json") }
func instructionsRel(id string) string { return path.Join("workspaces", id, instructionsFileName) }

// CaptureForExport reads workspace id through read under one LockID hold and
// releases the lock before returning; it takes no other lock. It decodes the
// bytes exactly as ReadStateLocked and ReadInstructionsForManagement do.
// home names the install the reader is anchored at (B6W-02 signature); the
// capture itself opens nothing, so home only has to be non-empty.
// Errors:
//   - ErrInvalidWorkspaceID for an id that could leave the workspaces root;
//   - fs.ErrNotExist (wrapped) when there is no record (404 workspace_not_found);
//   - ErrRecordUnreadable, ErrDelegationUnreadable, ErrInstructionsTooLarge,
//     ErrInstructionsUnreadable (422 workspace_not_exportable reasons); a
//     reader error is wrapped too, so a link refusal stays visible.
func CaptureForExport(home, id string, read ReadFunc) (ExportState, error) {
	if home == "" || read == nil {
		return ExportState{}, errors.New("workspace: CaptureForExport needs a home and a reader")
	}
	if !safeID(id) {
		return ExportState{}, fmt.Errorf("%w: %q", ErrInvalidWorkspaceID, id)
	}
	unlock := LockID(id)
	defer unlock()
	if captureHeldHook != nil {
		captureHeldHook()
	}

	raw, err := read(recordRel(id))
	if errors.Is(err, fs.ErrNotExist) {
		return ExportState{}, fmt.Errorf("workspace: %q: %w", id, fs.ErrNotExist)
	}
	if err != nil {
		return ExportState{}, fmt.Errorf("%w: %w", ErrRecordUnreadable, err)
	}
	w, err := decodeRecord(raw)
	if err != nil {
		return ExportState{}, fmt.Errorf("%w: %w", ErrRecordUnreadable, err)
	}

	edges, err := readDelegationForExport(id, read)
	if err != nil {
		return ExportState{}, err
	}
	instructions, err := readInstructionsForExport(id, read)
	if err != nil {
		return ExportState{}, err
	}
	revision, err := RevisionForState(w, edges)
	if err != nil {
		return ExportState{}, err
	}
	return ExportState{
		Workspace:            w,
		Delegation:           edges,
		Instructions:         instructions,
		StateRevision:        revision,
		InstructionsRevision: RevisionForInstructions(instructions),
	}, nil
}

// decodeRecord decodes a record as loadWorkspaceRecord does.
func decodeRecord(raw []byte) (Workspace, error) {
	var w Workspace
	if err := json.Unmarshal(raw, &w); err != nil {
		return Workspace{}, err
	}
	if w.Status == "" {
		w.Status = "active"
	}
	return w, nil
}

// readDelegationForExport decodes the delegation store as loadDelegationStore
// does: absent = no lines; unreadable, malformed or naming another workspace
// = ErrDelegationUnreadable; an edge failing ValidateShape or repeating a
// pair is dropped (the landed loader logs it; here the drop is the same and
// silent, because the export only mirrors what the runtime gate trusts).
func readDelegationForExport(id string, read ReadFunc) ([]DelegationEdge, error) {
	raw, err := read(delegationRel(id))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDelegationUnreadable, err)
	}
	var rec delegationStoreRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrDelegationUnreadable, err)
	}
	if rec.WorkspaceID != "" && rec.WorkspaceID != id {
		return nil, fmt.Errorf("%w: store names workspace %q", ErrDelegationUnreadable, rec.WorkspaceID)
	}
	var out []DelegationEdge
	seen := map[string]bool{}
	for _, e := range rec.Delegation {
		key := e.FromAgent + "\x00" + e.ToAgent
		if e.ValidateShape() != nil || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, e)
	}
	return out, nil
}

// readInstructionsForExport returns AGENT.md as ReadInstructionsForManagement
// does: absent = empty, over maxInstructionsBytes = ErrInstructionsTooLarge.
func readInstructionsForExport(id string, read ReadFunc) (string, error) {
	raw, err := read(instructionsRel(id))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInstructionsUnreadable, err)
	}
	if len(raw) > maxInstructionsBytes {
		return "", fmt.Errorf("%w: existing file is larger than %d bytes", ErrInstructionsTooLarge, maxInstructionsBytes)
	}
	return string(raw), nil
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
// not be read or decoded: they are reported, never silently hidden.
type ExportListing struct {
	Workspaces []ExportSummary // default first, then by name ignoring case, then by ID
	Unreadable []string
}

// ListForExport lists the workspaces through list and read. A home without a
// workspaces folder has none. A record that is a link or not a regular file
// is listed as unreadable; its target is never opened (the reader refuses it).
func ListForExport(list ListFunc, read ReadFunc) (ExportListing, error) {
	entries, err := list("workspaces")
	if errors.Is(err, fs.ErrNotExist) {
		return ExportListing{}, nil
	}
	if err != nil {
		return ExportListing{}, fmt.Errorf("workspace: list workspaces: %w", err)
	}
	var out ExportListing
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		id := strings.TrimSuffix(name, ".json")
		if !safeID(id) {
			continue
		}
		raw, rerr := read(recordRel(id))
		if rerr != nil {
			out.Unreadable = append(out.Unreadable, id)
			continue
		}
		w, derr := decodeRecord(raw)
		if derr != nil {
			out.Unreadable = append(out.Unreadable, id)
			continue
		}
		out.Workspaces = append(out.Workspaces, ExportSummary{ID: id, Name: w.Name, Status: w.Status, IsDefault: w.IsDefault})
	}
	sort.Strings(out.Unreadable)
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

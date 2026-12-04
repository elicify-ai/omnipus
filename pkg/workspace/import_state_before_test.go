// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// The before-image of an import (B6R-02): the exact bytes of a workspace's
// record, delegation store and instructions, restored byte for byte, with a
// file that did not exist removed again.

func rawFixture(t *testing.T, home, id string) {
	t.Helper()
	if err := SaveRecord(home, Workspace{ID: id, Name: "Research", Status: "active", CoreTeam: []string{"a1", "a2"}}); err != nil {
		t.Fatalf("SaveRecord: %v", err)
	}
	if err := SaveDelegation(home, id, []DelegationEdge{{FromAgent: "a1", ToAgent: "a2", Modes: []DelegationMode{ModeDirect}}}); err != nil {
		t.Fatalf("SaveDelegation: %v", err)
	}
	if err := WriteInstructions(home, id, "Be brief.\n"); err != nil {
		t.Fatalf("WriteInstructions: %v", err)
	}
}

func readBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return b
}

func TestImportRaw_RestoreIsByteExact(t *testing.T) {
	home := t.TempDir()
	const id = "01JTESTRAWRESTORE000000000"
	rawFixture(t, home, id)
	store, err := DelegationStorePath(home, id)
	if err != nil {
		t.Fatal(err)
	}
	wantRec := readBytes(t, filepath.Join(home, "workspaces", id+".json"))
	wantDel := readBytes(t, store)
	wantInstr := readBytes(t, instructionsPath(home, id))

	raw, err := ReadRawLocked(home, id)
	if err != nil {
		t.Fatalf("ReadRawLocked: %v", err)
	}
	if !raw.HasDelegation || !raw.HasInstructions {
		t.Fatalf("presence flags = %v/%v, want true/true", raw.HasDelegation, raw.HasInstructions)
	}

	// Change all three.
	if err := SaveRecord(home, Workspace{ID: id, Name: "Other", Status: "archived"}); err != nil {
		t.Fatal(err)
	}
	if err := SaveDelegation(home, id, []DelegationEdge{{FromAgent: "a2", ToAgent: "a1", Modes: []DelegationMode{ModeTask}}}); err != nil {
		t.Fatal(err)
	}
	if err := WriteInstructions(home, id, "Be long.\n"); err != nil {
		t.Fatal(err)
	}

	if err := RestoreRawLocked(home, id, raw); err != nil {
		t.Fatalf("RestoreRawLocked: %v", err)
	}
	if got := readBytes(t, filepath.Join(home, "workspaces", id+".json")); !bytes.Equal(got, wantRec) {
		t.Errorf("record = %q, want %q", got, wantRec)
	}
	if got := readBytes(t, store); !bytes.Equal(got, wantDel) {
		t.Errorf("delegation = %q, want %q", got, wantDel)
	}
	if got := readBytes(t, instructionsPath(home, id)); !bytes.Equal(got, wantInstr) {
		t.Errorf("instructions = %q, want %q", got, wantInstr)
	}
}

func TestImportRaw_AbsentFilesAreRemovedOnRestore(t *testing.T) {
	home := t.TempDir()
	const id = "01JTESTRAWABSENT0000000000"
	if err := SaveRecord(home, Workspace{ID: id, Name: "Bare", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	raw, err := ReadRawLocked(home, id)
	if err != nil {
		t.Fatalf("ReadRawLocked: %v", err)
	}
	if raw.HasDelegation || raw.HasInstructions {
		t.Fatalf("presence flags = %v/%v, want false/false", raw.HasDelegation, raw.HasInstructions)
	}
	// The import adds lines and instructions; the restore takes both away.
	if err := SaveDelegation(home, id, []DelegationEdge{{FromAgent: "a1", ToAgent: "a2", Modes: []DelegationMode{ModeDirect}}}); err != nil {
		t.Fatal(err)
	}
	if err := WriteInstructions(home, id, "New.\n"); err != nil {
		t.Fatal(err)
	}
	if err := RestoreRawLocked(home, id, raw); err != nil {
		t.Fatalf("RestoreRawLocked: %v", err)
	}
	store, err := DelegationStorePath(home, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(store); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("delegation store still there after restore: %v", err)
	}
	if _, err := os.Stat(instructionsPath(home, id)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("instructions still there after restore: %v", err)
	}
}

func TestImportRaw_MissingRecordAndEmptyImageRefused(t *testing.T) {
	home := t.TempDir()
	const id = "01JTESTRAWMISSING000000000"
	if _, err := ReadRawLocked(home, id); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("ReadRawLocked on a missing record = %v, want os.ErrNotExist", err)
	}
	if err := RestoreRawLocked(home, id, RawState{}); err == nil {
		t.Error("RestoreRawLocked with no record bytes = nil, want an error")
	}
	if _, err := os.Stat(filepath.Join(home, "workspaces", id+".json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused restore wrote a record: %v", err)
	}
	if _, err := ReadRawLocked(home, "../x"); !errors.Is(err, ErrInvalidWorkspaceID) {
		t.Errorf("ReadRawLocked(../x) = %v, want ErrInvalidWorkspaceID", err)
	}
}

package gateway

// Epic #1094, B5-17/B5-RM-01 and CA rulings 66/67: a memory Replace is
// add-only at the real kind, loop, generated row converter and Undo row boundary.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

type authorMMemoryPayload map[string][]byte

func (p authorMMemoryPayload) Open(name string) (io.ReadCloser, error) {
	raw, ok := p[name]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}

func (p authorMMemoryPayload) Size(name string) (int64, bool) {
	raw, ok := p[name]
	return int64(len(raw)), ok
}

func (p authorMMemoryPayload) Paths() []string {
	out := make([]string, 0, len(p))
	for name := range p {
		out = append(out, name)
	}
	return out
}

type authorMMemoryTargets map[string]string

func (m authorMMemoryTargets) TargetOf(ref string) (string, bool) {
	id, ok := m[ref]
	return id, ok
}

func authorMNoWireOverwrites(t *testing.T, row gen.PackageItemRow) {
	t.Helper()
	require.Nil(t, row.Overwrites)
	require.Nil(t, row.OverwriteCount)
	raw, err := json.Marshal(row)
	require.NoError(t, err)
	var fields map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(raw, &fields))
	require.NotContains(t, fields, "overwrites", "ruling 67: absent on the actual generated wire")
	require.NotContains(t, fields, "overwrite_count")
}

func TestB5MemoryRowsNeverAdvertiseOverwritesOnWire(t *testing.T) {
	// Positive control: this exact converter/encoder can expose both fields;
	// their absence for real memory rows is not a blind serialization check.
	control := packageItemRowWire(omnpkg.ItemRow{Ref: "work_files:studio/work", Kind: omnpkg.ElementTypeWorkFiles,
		Action: omnpkg.ItemActionReplace, Overwrites: []string{"n1.md"}, OverwriteCount: 1})
	require.NotNil(t, control.Overwrites)
	require.Equal(t, []string{"n1.md"}, *control.Overwrites)
	require.NotNil(t, control.OverwriteCount)
	require.Equal(t, 1, *control.OverwriteCount)
	controlJSON, err := json.Marshal(control)
	require.NoError(t, err)
	require.Contains(t, string(controlJSON), `"overwrites":["n1.md"]`)
	require.Contains(t, string(controlJSON), `"overwrite_count":1`)

	home := t.TempDir()
	journalDir := filepath.Join(home, "journal")
	require.NoError(t, os.MkdirAll(journalDir, 0o700))
	store, err := omnpkg.OpenDirStore(filepath.Join(home, "private"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	h := &packageHost{d: packageHostDeps{home: home}, run: &omnpkg.RunContext{
		Op: omnpkg.RunOpApply, Mode: "replace", UndoPolicy: omnpkg.UndoAutomatic, Private: store,
		Targets:   authorMMemoryTargets{"workspace:studio": "here-studio"},
		Decisions: map[string]omnpkg.Decision{"workspace:studio": {Action: omnpkg.ItemActionReplace, TargetID: "here-studio"}},
	}}
	room := filepath.Join(home, "workspaces", "here-studio", ".omnipus", "memories")
	require.NoError(t, os.MkdirAll(room, 0o700))
	mine := []byte("person's bytes, never overwritten")
	require.NoError(t, os.WriteFile(filepath.Join(room, "n1.md"), mine, 0o600))
	prefix := "omnipus/memory/workspace/studio/memories/"
	payload := authorMMemoryPayload{
		prefix + "n1.md": []byte("---\nid: n1\n---\nbundle one"),
		prefix + "n2.md": []byte("---\nid: n2\n---\nbundle two"),
	}
	el := omnpkg.ManifestElement{Type: omnpkg.ElementTypeAgentMemory, Schema: 1,
		SourceID: "workspace:studio", Ref: "agent_memory:workspace:studio", Owner: "workspace:studio", Name: "Studio",
		Files: []string{prefix + "n1.md", prefix + "n2.md"}}
	// CA195 / CA175: Replace targets a stored owner, not only its memory folder.
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{ID: "here-studio", Name: "Studio", Status: "active"}))
	require.FileExists(t, filepath.Join(home, "workspaces", "here-studio.json"), "fixture: real matching stored Replace target")
	kind, ok := omnpkg.KindOf(omnpkg.ElementTypeAgentMemory)
	require.True(t, ok, "the real memory kind is registered")
	plan, err := kind.Plan(context.Background(), h, []omnpkg.ManifestElement{el}, payload, false)
	require.NoError(t, err)
	require.Len(t, plan.Rows, 1)
	require.Len(t, plan.Items, 1)
	require.Equal(t, omnpkg.ItemActionMerge, plan.Rows[0].Action)
	authorMNoWireOverwrites(t, packageItemRowWire(plan.Rows[0]))

	save := func(items []omnpkg.JournalItem) error {
		return omnpkg.WriteJournal(journalDir, omnpkg.JournalFile{State: omnpkg.JournalStarted,
			Version: omnpkg.JournalVersionItems, Mode: "replace", Items: items})
	}
	loop := omnpkg.NewImportLoop(h, []omnpkg.ItemKind{kind}, payload, plan.Items, save)
	loop.SetTarget("workspace:studio", "here-studio")
	h.checkpoint = func() error { return save(loop.Items()) }
	require.NoError(t, loop.RunPhase(context.Background(), omnpkg.PhaseAgentsPending))
	rows, warnings, causes := loop.Results(context.Background(), plan.Rows)
	require.Empty(t, causes)
	require.Len(t, rows, 1)
	require.Equal(t, 1, rows[0].Counts["notes"])
	require.Equal(t, 1, rows[0].Counts["kept_yours"])
	require.Len(t, warnings, 1)
	authorMNoWireOverwrites(t, packageItemRowWire(rows[0]))

	require.Empty(t, loop.Undo(context.Background(), func(int) bool { return true }))
	undo := packageUndoRun{loop: loop}
	removed, kept := undo.rows()
	require.Empty(t, kept)
	require.Len(t, removed, 1, "the real Undo renderer returns the memory row")
	require.Equal(t, el.Ref, removed[0].Ref)
	authorMNoWireOverwrites(t, removed[0])
	stillMine, err := os.ReadFile(filepath.Join(room, "n1.md"))
	require.NoError(t, err)
	require.Equal(t, mine, stillMine, "Replace and Undo both preserve the existing note")
	_, err = os.Stat(filepath.Join(room, "n2.md"))
	require.True(t, errors.Is(err, fs.ErrNotExist), "Undo removes only the addition")
}

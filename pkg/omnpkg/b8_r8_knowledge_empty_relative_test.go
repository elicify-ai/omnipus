package omnpkg

// Report8 task3 / WP5 M10 / CA123,149. The one-shot PrivateStore.List
// edge supplies an unverified-note candidate while the REAL knowledge Undo
// wrapper and REAL ImportLoop collector are active. It does not replace
// either component or claim the ordinary filesystem reader emits this path.

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type b8R8NoteListStore struct {
	PrivateStore
	run       *RunContext
	candidate string
	fired     bool
	probeErr  error
}

func (s *b8R8NoteListStore) List(prefix string) ([]string, error) {
	if !s.fired {
		s.fired = true
		// Enter the installed kind wrapper directly: KeepUnverified has an
		// earlier general path validator which would mask this guard.
		// This is an internal defensive-branch probe, not a public-path claim.
		s.probeErr = s.run.unverified(s.candidate)
		if s.probeErr != nil {
			return nil, s.probeErr
		}
	}
	return s.PrivateStore.List(prefix)
}

type b8R8NoteHost struct {
	Host // unused services must not manufacture a success
	run  RunContext
	home string
}

func (h *b8R8NoteHost) Home() string                { return h.home }
func (h *b8R8NoteHost) Run() *RunContext            { return &h.run }
func (*b8R8NoteHost) Checkpoint(*JournalItem) error { return nil }

func TestB8R8WP5M10_EmptyRelativeNoteErrorsInsteadOfTrailingSlashLeftover(t *testing.T) {
	for _, tc := range []struct {
		name, candidate string
		invalid         bool
	}{
		{"empty_relative", "kb/", true},
		{"named_note_control", "kb/note.md", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			private, err := OpenDirStore(t.TempDir())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, private.Close()) })
			h := &b8R8NoteHost{home: t.TempDir()}
			store := &b8R8NoteListStore{PrivateStore: private, run: &h.run, candidate: tc.candidate}
			h.run.Private = store
			it := JournalItem{Ref: "knowledge:src/kb", Kind: ElementTypeKnowledge, Owner: "workspace:src",
				Target: "s1", Action: ItemActionAdd, State: ItemStateApplying,
				Phase: PhaseLast, Receipts: "knowledge-note"}
			dir := t.TempDir()
			j := JournalFile{Version: JournalVersionItems, State: JournalRollingBack, Items: []JournalItem{it}}
			require.NoError(t, WriteJournal(dir, j))
			loop := NewImportLoop(h, []ItemKind{knowledgeKind{}}, nil, j.Items, func(items []JournalItem) error {
				j.Items = items
				return WriteJournal(dir, j)
			})
			errs := loop.Undo(context.Background(), func(int) bool { return true })
			require.True(t, store.fired, "control: the candidate reached the active real kind wrapper")
			if tc.invalid {
				require.Error(t, store.probeErr,
					"WP5 M10: empty relative note must error, not list unverified_addition:workspace:src/kb/")
				require.Len(t, errs, 1, "WP5 M10: malformed note is an inverse error, not a successful leftover")
				require.ErrorIs(t, errs[0], store.probeErr, "the failure must come from the real relative-note guard")
				require.Empty(t, loop.UnverifiedAdditions(), "WP5 M10: no empty-name/trailing-slash leftover")
			} else {
				require.NoError(t, store.probeErr)
				require.Empty(t, errs)
				require.Equal(t, []string{"unverified_addition:workspace:src/kb/note.md"}, loop.UnverifiedAdditions(),
					"control: real collector and formatter record an actual nonempty relative note")
			}
			saved, err := ReadJournal(dir)
			require.NoError(t, err)
			require.Len(t, saved.Items, 1)
			if tc.invalid {
				require.Equal(t, it, saved.Items[0], "WP5 M10: invalid candidate must not persist a fabricated addition or undone state")
			} else {
				require.Equal(t, []string{"note.md"}, saved.Items[0].Unverified)
				require.Equal(t, ItemStateUndone, saved.Items[0].State)
			}
		})
	}
}

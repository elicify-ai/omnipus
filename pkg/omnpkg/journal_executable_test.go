// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package omnpkg_test

// journal_executable_test.go — epic #1094 landing 1, Chief Architect rulings
// 51 (G2 C) and 52: a kind keeps the executable paths of its item in the
// journal item, so a write after a crash restores the same executable bits.
// The field survives a journal write and read, and an item without
// executable files writes no "executable" key, so journals written before the
// field read the same.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestJournalItemExecutableRoundTrip(t *testing.T) {
	dir := t.TempDir()
	j := omnpkg.NewImportJournal(omnpkg.JournalStarted, "11111111-2222-3333-4444-555555555555", "", nil)
	j.Items = []omnpkg.JournalItem{
		{Ref: "workspace:w1", Kind: "workspace", Target: "w1", Action: "add", State: omnpkg.ItemStateApplying,
			Executable: []string{"bin/run.sh", "tools/x"}},
		{Ref: "workspace:w2", Kind: "workspace", Target: "w2", Action: "add", State: omnpkg.ItemStateApplying},
	}
	require.NoError(t, omnpkg.WriteJournal(dir, j))

	got, err := omnpkg.ReadJournal(dir)
	require.NoError(t, err)
	require.Len(t, got.Items, 2)
	require.Equal(t, []string{"bin/run.sh", "tools/x"}, got.Items[0].Executable)
	require.Empty(t, got.Items[1].Executable)

	raw, err := os.ReadFile(filepath.Join(dir, omnpkg.JournalName))
	require.NoError(t, err)
	require.Equal(t, 1, strings.Count(string(raw), `"executable"`),
		"only the item with executable files writes the key; an empty list is left out")
}

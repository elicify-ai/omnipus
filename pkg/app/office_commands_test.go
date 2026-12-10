//go:build goolm && stdjson

package app

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// FR-042: the operator command family exposes registration and removal.
func TestComponentCommands_RegisterAndUnregister(t *testing.T) {
	for _, family := range []string{"pdf-renderer"} {
		for _, verb := range []string{"register", "unregister"} {
			t.Run(family+"/"+verb, func(t *testing.T) {
				root := NewRootCommand()
				cmd, rest, err := root.Find([]string{family, verb})
				require.NoError(t, err)
				require.Empty(t, rest)
				require.Equal(t, "omnipus "+family+" "+verb, cmd.CommandPath())
			})
		}
	}
}

// Test-only command-tree control, NOT an implementation mutation or CHECK.
// A missing family must not still resolve to its registration command.
func TestComponentCommands_ControlDetectsRemovedFamily(t *testing.T) {
	for _, family := range []string{"pdf-renderer"} {
		t.Run(family, func(t *testing.T) {
			root := NewRootCommand()
			cmd, _, err := root.Find([]string{family})
			require.NoError(t, err)
			require.Equal(t, "omnipus "+family, cmd.CommandPath())
			root.RemoveCommand(cmd)
			got, _, findErr := root.Find([]string{family, "register"})
			if findErr == nil {
				require.NotEqual(t, "omnipus "+family+" register", got.CommandPath(), "removed family falsely resolved")
			}
		})
	}
}

// Stage 3 (#2054) S15: `omnipus office` no longer exists; the root command
// lists only the PDF renderer family.
func TestComponentCommands_OfficeFamilyIsGone(t *testing.T) {
	root := NewRootCommand()
	names := make([]string, 0, len(root.Commands()))
	for _, c := range root.Commands() {
		names = append(names, c.Name())
	}
	require.Contains(t, names, "pdf-renderer", "control: the renderer family is still registered")
	require.NotContains(t, names, "office")
	got, _, err := root.Find([]string{"office", "register"})
	if err == nil {
		require.NotEqual(t, "omnipus office register", got.CommandPath())
	}
}

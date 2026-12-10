// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package omnpkg_test

// element_executables_test.go — epic #1094 landing 1, Chief Architect ruling
// 51 (G2 C) and ruling 52: ElementExecutables is the set of an element's
// executable paths (manifest field executable, base S2), so a kind can
// restore the executable bit of exactly those files.

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestElementExecutables(t *testing.T) {
	t.Run("lists_exactly_the_executable_paths", func(t *testing.T) {
		el := omnpkg.ManifestElement{
			Ref:        "workspace:w1",
			Files:      []string{"omnipus/w/a.sh", "omnipus/w/b.txt", "omnipus/w/c"},
			Executable: []string{"omnipus/w/a.sh", "omnipus/w/c"},
		}
		got := omnpkg.ElementExecutables(el)
		require.Equal(t, map[string]bool{"omnipus/w/a.sh": true, "omnipus/w/c": true}, got)
		require.False(t, got["omnipus/w/b.txt"], "a file not listed as executable is not executable")
	})
	t.Run("none_is_an_empty_non_nil_set", func(t *testing.T) {
		got := omnpkg.ElementExecutables(omnpkg.ManifestElement{Ref: "skill:s1", Files: []string{"omnipus/s/x.md"}})
		require.NotNil(t, got)
		require.Empty(t, got)
	})
	t.Run("duplicate_entries_collapse", func(t *testing.T) {
		got := omnpkg.ElementExecutables(omnpkg.ManifestElement{Executable: []string{"p/x", "p/x"}})
		require.Equal(t, map[string]bool{"p/x": true}, got)
	})
}

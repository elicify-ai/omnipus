package mcp

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestRemovalCleanup_KeepsWhatAnotherRemovalLeft: while one clean-up deletes
// stored secrets, another removal of a server with the same name cannot delete
// one. The first clean-up does not forget that one.
func TestRemovalCleanup_KeepsWhatAnotherRemovalLeft(t *testing.T) {
	setup := func(t *testing.T) (first, second RemovalCleanup) {
		t.Helper()
		folder := t.TempDir()
		settings := filepath.Join(folder, "config.json")
		require.NoError(t, os.WriteFile(settings, []byte(`{"version":1}`), 0o600))
		first = RemovalCleanup{DataFolder: folder, ConfigPath: settings, Name: "wiki", DeleteSecret: func(string) error { return nil }}
		second = first
		second.DeleteSecret = func(string) error { return errors.New("the store is locked") }
		return first, second
	}
	fails := func(t *testing.T, second RemovalCleanup, ref string) {
		t.Helper()
		left, err := second.DeleteSecrets(map[string]string{ref: "header"})
		require.Error(t, err)
		require.Equal(t, map[string]string{ref: "header"}, left, "instrument: the second removal left a secret")
	}
	finishes := func(t *testing.T, first RemovalCleanup, want string) {
		t.Helper()
		require.True(t, first.Unfinished(), "what the second removal left is still to be done")
		var deleted []string
		first.DeleteSecret = func(ref string) error { deleted = append(deleted, ref); return nil }
		left, err := first.DeleteSecrets(nil)
		require.NoError(t, err)
		require.Empty(t, left)
		require.Equal(t, []string{want}, deleted)
		require.False(t, first.Unfinished())
	}
	t.Run("the same secret, right after the settings are unlocked", func(t *testing.T) {
		first, second := setup(t)
		first.LockSettings = func() func() { return func() { fails(t, second, "mcp_wiki_KEY") } }
		_, err := first.DeleteSecrets(map[string]string{"mcp_wiki_KEY": "header"})
		require.NoError(t, err)
		first.LockSettings = nil
		finishes(t, first, "mcp_wiki_KEY")
	})
	t.Run("another secret, during the deletion", func(t *testing.T) {
		first, second := setup(t)
		first.DeleteSecret = func(string) error { fails(t, second, "mcp_wiki_OTHER"); return nil }
		_, err := first.DeleteSecrets(map[string]string{"mcp_wiki_KEY": "header"})
		require.NoError(t, err)
		finishes(t, first, "mcp_wiki_OTHER")
	})
}

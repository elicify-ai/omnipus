package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const (
	p12305MountLargeNote = "This folder is large, and you can now change files in all of it. " +
		"Change only what the task needs. If a smaller folder would have been enough, " +
		"tell the user, who can unmount this one."
	p12305MountDataNote = "This folder contains the data folder of Omnipus itself: leave that alone. " +
		"Change only what the task needs."
)

func p12305MountWorkspaceRecord(t *testing.T, home string) string {
	t.Helper()
	wsID := "p1-mount-large-ws"
	require.NoError(t, os.MkdirAll(filepath.Join(home, "workspaces", wsID, "work"), 0o700))
	now := time.Now().UTC().Format(time.RFC3339)
	rec := map[string]any{
		"id": wsID, "name": "Mount Large Test", "status": "active",
		"created_at": now, "updated_at": now,
	}
	data, err := json.MarshalIndent(rec, "", "  ")
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(home, "workspaces", wsID+".json"), data, 0o600))
	return wsID
}

func p12305MountExpectedPrefix(t *testing.T, target string) (string, string) {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(target)
	require.NoError(t, err)
	return resolved, fmt.Sprintf("Mounted %q at work/%s — you can now read and write there.",
		resolved, filepath.Base(resolved))
}

// Row 8 (#2305 package 1): request_mount on a large folder puts the exact
// agent sentence in the tool result; a folder that also contains the Omnipus
// data directory adds the data-folder sentence, and a folder containing the
// data directory without being large gets the shorter note.
func TestP12305RequestMountLargeFolderNoteForAgent(t *testing.T) {
	t.Run("large", func(t *testing.T) {
		base := t.TempDir()
		home := filepath.Join(base, "omnipus-data")
		wsID := p12305MountWorkspaceRecord(t, home)
		target := filepath.Join(base, "wide-folder")
		require.NoError(t, os.MkdirAll(target, 0o700))
		t.Setenv("HOME", target)
		t.Setenv("USERPROFILE", target)

		resolved, prefix := p12305MountExpectedPrefix(t, target)
		require.True(t, workspace.IsBroadMountTarget(resolved), "instrument: the target is a large (own home) folder")
		require.False(t, workspace.MountTargetContainsHome(resolved, home), "instrument: the data directory is not inside the target")
		_, warning, err := workspace.CheckMountTarget(target, home)
		require.NoError(t, err)
		require.NotEmpty(t, warning, "instrument: CheckMountTarget warns on this folder")

		res := NewRequestMountTool(home).Execute(WithWorkspaceID(context.Background(), wsID), map[string]any{
			"host_path": target,
			"reason":    "work in a large folder",
		})
		require.False(t, res.IsError, "a large folder is allowed with a warning: %s", res.ForLLM)
		require.Equal(t, prefix+"\n\nNote: "+p12305MountLargeNote, res.ForLLM,
			"the agent receives the exact large-folder sentence")
	})

	t.Run("large_and_contains_data_folder", func(t *testing.T) {
		base := t.TempDir()
		target := filepath.Join(base, "wide-parent")
		require.NoError(t, os.MkdirAll(target, 0o700))
		home := filepath.Join(target, "omnipus-data")
		wsID := p12305MountWorkspaceRecord(t, home)
		t.Setenv("HOME", target)
		t.Setenv("USERPROFILE", target)

		resolved, prefix := p12305MountExpectedPrefix(t, target)
		require.True(t, workspace.IsBroadMountTarget(resolved), "instrument: the target is a large (own home) folder")
		require.True(t, workspace.MountTargetContainsHome(resolved, home), "instrument: the data directory is inside the target")
		_, warning, err := workspace.CheckMountTarget(target, home)
		require.NoError(t, err)
		require.NotEmpty(t, warning, "instrument: CheckMountTarget warns on this folder")

		res := NewRequestMountTool(home).Execute(WithWorkspaceID(context.Background(), wsID), map[string]any{
			"host_path": target,
			"reason":    "work in a large folder with Omnipus data",
		})
		require.False(t, res.IsError, "a large folder containing the data directory is allowed with a warning: %s", res.ForLLM)
		require.Equal(t, prefix+"\n\nNote: "+p12305MountLargeNote+
			" It also contains the data folder of Omnipus itself: leave that alone.", res.ForLLM,
			"the agent receives both the large-folder sentence and the data-folder sentence")
	})

	t.Run("contains_data_folder_not_large", func(t *testing.T) {
		base := t.TempDir()
		target := filepath.Join(base, "ordinary-parent")
		require.NoError(t, os.MkdirAll(target, 0o700))
		home := filepath.Join(target, "omnipus-data")
		wsID := p12305MountWorkspaceRecord(t, home)
		otherHome := t.TempDir()
		t.Setenv("HOME", otherHome)
		t.Setenv("USERPROFILE", otherHome)

		resolved, prefix := p12305MountExpectedPrefix(t, target)
		require.False(t, workspace.IsBroadMountTarget(resolved), "instrument: the target is not a large folder")
		require.True(t, workspace.MountTargetContainsHome(resolved, home), "instrument: the data directory is inside the target")
		_, warning, err := workspace.CheckMountTarget(target, home)
		require.NoError(t, err)
		require.NotEmpty(t, warning, "instrument: CheckMountTarget warns on this folder")

		res := NewRequestMountTool(home).Execute(WithWorkspaceID(context.Background(), wsID), map[string]any{
			"host_path": target,
			"reason":    "work in the folder containing Omnipus data",
		})
		require.False(t, res.IsError, "a folder containing the data directory is allowed with a warning: %s", res.ForLLM)
		require.Equal(t, prefix+"\n\nNote: "+p12305MountDataNote, res.ForLLM,
			"the agent receives the data-folder sentence without the large-folder wording")
	})

	t.Run("neither_large_nor_contains_data_folder", func(t *testing.T) {
		base := t.TempDir()
		home := filepath.Join(base, "omnipus-data")
		wsID := p12305MountWorkspaceRecord(t, home)
		target := filepath.Join(base, "ordinary-folder")
		require.NoError(t, os.MkdirAll(target, 0o700))
		otherHome := t.TempDir()
		t.Setenv("HOME", otherHome)
		t.Setenv("USERPROFILE", otherHome)

		resolved, prefix := p12305MountExpectedPrefix(t, target)
		require.False(t, workspace.IsBroadMountTarget(resolved), "instrument: the target is not a large folder")
		require.False(t, workspace.MountTargetContainsHome(resolved, home), "instrument: the data directory is not inside the target")
		_, warning, err := workspace.CheckMountTarget(target, home)
		require.NoError(t, err)
		require.Empty(t, warning, "instrument: CheckMountTarget does not warn on an ordinary folder")

		res := NewRequestMountTool(home).Execute(WithWorkspaceID(context.Background(), wsID), map[string]any{
			"host_path": target,
			"reason":    "work in an ordinary folder",
		})
		require.False(t, res.IsError, "an ordinary folder is allowed: %s", res.ForLLM)
		require.Equal(t, prefix, res.ForLLM, "an ordinary folder result has no note")
	})
}

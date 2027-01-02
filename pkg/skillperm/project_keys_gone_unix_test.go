//go:build unix

package skillperm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func TestGoneProjectKeysLinks(t *testing.T) {
	for _, kind := range []string{"candidate", "file", "folder", "mount", "inside"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("OMNIPUS_HOME", home)
			now := time.Now().UTC().Format(time.RFC3339)
			ws := workspace.Workspace{ID: "test", Name: "Test", Status: "active", CreatedAt: now, UpdatedAt: now}
			require.NoError(t, workspace.SaveRecord(home, ws))
			mount, _, err := workspace.CreateMount(home, ws.ID, "garden", t.TempDir())
			require.NoError(t, err)
			if kind == "inside" {
				// Exercise a saved mount without changing the new-mount policy.
				mount.HostPath = filepath.Join(home, "project")
				record, pathErr := workspace.MountStorePath(home, ws.ID)
				require.NoError(t, pathErr)
				data, marshalErr := json.Marshal(map[string]any{"workspace_id": ws.ID, "mounts": []workspace.Mount{mount}})
				require.NoError(t, marshalErr)
				require.NoError(t, os.WriteFile(record, data, 0o600))
			}
			path := filepath.Join(mount.HostPath, ".claude", "skills")
			switch kind {
			case "candidate":
				path = filepath.Join(path, "linked")
			case "file":
				path = filepath.Join(path, "linked", "SKILL.md")
			case "mount":
				path = mount.HostPath
				require.NoError(t, os.Rename(path, path+".old"))
			}
			require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
			switch kind {
			case "inside":
				dir := filepath.Join(path, "linked")
				require.NoError(t, os.MkdirAll(dir, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("blue"), 0o600))
			case "file":
				target := filepath.Join(t.TempDir(), "SKILL.md")
				require.NoError(t, os.WriteFile(target, []byte("red"), 0o600))
				require.NoError(t, os.Symlink(target, path))
			default:
				require.NoError(t, os.Symlink(t.TempDir(), path))
			}
			linked := config.ProjectSkillKey(ws.ID, "linked")
			missing := config.ProjectSkillKey(ws.ID, "missing")
			gone, err := GoneProjectKeys(home, []string{linked, missing})
			require.NoError(t, err)
			if kind == "candidate" {
				require.Contains(t, gone, linked)
			} else {
				require.NotContains(t, gone, linked)
			}
			if kind == "candidate" || kind == "file" || kind == "inside" {
				require.Contains(t, gone, missing)
			} else {
				require.Empty(t, gone)
			}
		})
	}
}

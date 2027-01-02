//go:build unix

package systools

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/skills"
	workspacepkg "github.com/elicify-ai/omnipus/pkg/workspace"
)

func TestManagementProjectDescription(t *testing.T) {
	for _, kind := range []string{"error", "changed"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			now := time.Now().UTC().Format(time.RFC3339)
			ws := workspacepkg.Workspace{ID: "test", Name: "Test", Status: "active", CreatedAt: now, UpdatedAt: now}
			require.NoError(t, workspacepkg.SaveRecord(home, ws))
			mount, _, err := workspacepkg.CreateMount(home, ws.ID, "garden", t.TempDir())
			require.NoError(t, err)
			dir := filepath.Join(mount.HostPath, ".claude", "skills", "leaf")
			require.NoError(t, os.MkdirAll(dir, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: leaf\ndescription: discovered\n---\nBody"), 0o600))
			wantRevision := ""
			old := observeProjectListRow
			t.Cleanup(func() { observeProjectListRow = old })
			if kind == "error" {
				observeProjectListRow = func(skills.SkillInfo, string) (string, string, error) {
					return "partial", "unconfined", errors.New("observation failed")
				}
			} else {
				wantRevision = "revision"
				observeProjectListRow = func(skills.SkillInfo, string) (string, string, error) {
					return wantRevision, "unconfined", nil
				}
			}
			tool := NewSkillListTool(&Deps{Home: home, SkillsLoader: skills.NewSkillsLoader("", t.TempDir(), "")})
			result := tool.executeManagement(ws.ID, "session")
			require.False(t, result.IsError, result.ForLLM)
			var body struct {
				Skills []map[string]any `json:"skills"`
			}
			require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &body))
			require.Len(t, body.Skills, 1)
			require.Equal(t, "leaf", body.Skills[0]["id"])
			require.Equal(t, "discovered", body.Skills[0]["description"])
			require.Equal(t, wantRevision, body.Skills[0]["revision"])
		})
	}
}

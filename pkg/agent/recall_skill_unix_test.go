//go:build unix

package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

func TestSeededSkillFiles(t *testing.T) {
	for _, kind := range []string{"ordinary", "link", "oversized", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv(config.EnvHome, home)
			path := filepath.Join(home, "skills", "define-goal", "SKILL.md")
			log := captureLogFile(t, logger.WARN)
			checkTextRead(t, path, filepath.Join(home, "outside"), " pear ", skills.MaxSkillMarkdownBytes, kind, func() bool {
				content := loadDefineGoalSkillContent()
				if kind == "ordinary" {
					return content == "pear"
				}
				return content == ""
			})
			if kind != "ordinary" {
				require.Contains(t, log(), path)
				require.NotContains(t, log(), "pear")
			}
		})
	}
}

func TestSeededSkillRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	outside := filepath.Join(home, "outside")
	dir := filepath.Join(outside, "define-goal")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("pear"), 0o600))
	require.NoError(t, os.Symlink(outside, filepath.Join(home, "skills")))
	require.Equal(t, "pear", loadDefineGoalSkillContent())
}

//go:build unix

package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

func checkTextRead(t *testing.T, path, outside, content string, limit int, kind string, check func() bool) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	switch kind {
	case "ordinary":
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	case "directory":
		dir := filepath.Dir(path)
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
		require.NoError(t, os.Rename(dir, outside))
		require.NoError(t, os.Symlink(outside, dir))
	case "link":
		require.NoError(t, os.WriteFile(outside, []byte(content), 0o600))
		require.NoError(t, os.Symlink(outside, path))
	case "oversized":
		content += strings.Repeat("a", limit+1-len(content))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	case "fifo":
		require.NoError(t, unix.Mkfifo(path, 0o600))
	}
	done := make(chan bool, 1)
	go func() { done <- check() }()
	select {
	case ok := <-done:
		require.True(t, ok)
	case <-time.After(2 * time.Second):
		t.Fatal("read blocked")
	}
}

func TestTextReadSoul(t *testing.T) {
	for _, kind := range []string{"ordinary", "link", "directory", "oversized", "fifo"} {
		t.Run(kind, func(t *testing.T) {
			parent := t.TempDir()
			t.Setenv(config.EnvHome, parent)
			dir := filepath.Join(parent, "agent")
			path := filepath.Join(dir, "SOUL.md")
			cfg := &config.Config{}
			cfg.Agents.List = []config.AgentConfig{{ID: "leaf", Home: dir}}
			loop := &AgentLoop{cfg: cfg}
			checkTextRead(t, path, filepath.Join(parent, "outside"), "blue", 1<<20, kind, func() bool {
				soul := loadAgentDefinition(dir).Soul
				delegate := resolveDelegateSoul(loop, "leaf")
				err := SeedSystemAgentSoulFile(dir, coreagent.IDJudge)
				if kind == "ordinary" || kind == "directory" {
					return soul != nil && soul.Content == "blue" && delegate == "blue" && err == nil
				}
				if soul != nil || delegate != "" || err != nil {
					return false
				}
				data, err := os.ReadFile(path)
				if kind == "oversized" {
					return err == nil && string(data) == "blue"+strings.Repeat("a", (1<<20)+1-4)
				}
				return err == nil && string(data) == coreagent.SystemAgentDefaultSoul(coreagent.IDJudge)
			})
		})
	}
}

func TestSoulSeed(t *testing.T) {
	for _, kind := range []string{"link", "fifo", "directory"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "SOUL.md")
			outside := filepath.Join(t.TempDir(), "outside")
			require.NoError(t, os.WriteFile(outside, []byte("blue"), 0o600))
			switch kind {
			case "link":
				require.NoError(t, os.Symlink(outside, path))
			case "fifo":
				require.NoError(t, unix.Mkfifo(path, 0o600))
			case "directory":
				require.NoError(t, os.Mkdir(path, 0o700))
			}
			err := SeedSystemAgentSoulFile(dir, coreagent.IDJudge)
			info, statErr := os.Lstat(path)
			require.NoError(t, statErr)
			if kind == "directory" {
				require.Error(t, err)
				require.NotContains(t, err.Error(), dir)
				require.True(t, info.IsDir())
				return
			}
			require.NoError(t, err)
			require.True(t, info.Mode().IsRegular())
			data, err := os.ReadFile(path)
			require.NoError(t, err)
			require.Equal(t, coreagent.SystemAgentDefaultSoul(coreagent.IDJudge), string(data))
			data, err = os.ReadFile(outside)
			require.NoError(t, err)
			require.Equal(t, "blue", string(data))
		})
	}
}

func TestSoulRead(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	path := filepath.Join(dir, "SOUL.md")
	require.NoError(t, os.Mkdir(path, 0o700))
	logPath := filepath.Join(t.TempDir(), "log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	soul := loadAgentDefinition(dir).Soul
	logger.DisableFileLogging()
	log, logErr := os.ReadFile(logPath)
	require.NoError(t, logErr)
	require.Equal(t, 1, strings.Count(string(log), path))
	require.Contains(t, string(log), "not a regular file")
	require.Nil(t, soul)
}

func TestSoulSeedOversizedWarning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "SOUL.md")
	body := strings.Repeat("x", 1<<20+1)
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	logPath := filepath.Join(t.TempDir(), "log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	err := SeedSystemAgentSoulFile(dir, coreagent.IDJudge)
	logger.DisableFileLogging()
	require.NoError(t, err)
	log, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(log), "too large")
	require.Contains(t, string(log), "left in place")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, body, string(data))
}

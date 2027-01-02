//go:build unix

package systools_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/logger"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestToolsRefusedAgentFiles(t *testing.T) {
	for _, name := range []string{"SOUL.md", "AGENT.md"} {
		for _, kind := range []string{"link", "dangling", "fifo", "large", "directory"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				deps, _ := newTestDeps(t)
				home, id := deps.Home, "leaf"
				store := agentstore.New(home)
				require.NoError(t, store.Create(id, &config.AgentConfig{ID: id, Name: "Leaf"}))
				revision, revErr := store.PeekRevision(id)
				require.NoError(t, revErr)
				path := filepath.Join(home, "agents", id, name)
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
				outside := filepath.Join(home, "outside")
				install := func() {
					switch kind {
					case "link", "dangling":
						if kind == "link" {
							require.NoError(t, os.WriteFile(outside, []byte("private"), 0o600))
						}
						require.NoError(t, os.Symlink(outside, path))
					case "fifo":
						require.NoError(t, unix.Mkfifo(path, 0o600))
					case "large":
						require.NoError(t, os.WriteFile(path, []byte(strings.Repeat("x", 1<<20+1)), 0o600))
					case "directory":
						require.NoError(t, os.Mkdir(path, 0o700))
						require.NoError(t, os.WriteFile(filepath.Join(path, "keep"), nil, 0o600))
					}
				}
				install()
				execute := func(tool tools.Tool, args map[string]any) string {
					done := make(chan *tools.ToolResult, 1)
					go func() { done <- tool.Execute(context.Background(), args) }()
					select {
					case result := <-done:
						require.False(t, result.IsError, result.ForLLM)
						return result.ForLLM
					case <-time.After(5 * time.Second):
						t.Fatal("blocked", tool.Name())
						return ""
					}
				}
				logPath := filepath.Join(t.TempDir(), "log")
				require.NoError(t, logger.EnableFileLogging(logPath))
				defer logger.DisableFileLogging()
				list := tools.NewAgentListTool(func() []tools.AgentInfo {
					agents, _, _ := store.List()
					infos := make([]tools.AgentInfo, 0, len(agents))
					for _, a := range agents {
						infos = append(infos, tools.AgentInfo{ID: a.ID, Name: a.Name})
					}
					return infos
				})
				require.Contains(t, execute(list, nil), id)
				get := func() string {
					return execute(systools.NewAgentGetTool(deps), map[string]any{"id": id, "fields": []any{"soul", "agent_md"}})
				}
				body := get()
				require.Contains(t, body, revision)
				require.NotContains(t, body, "private")
				logger.DisableFileLogging()
				log, logErr := os.ReadFile(logPath)
				require.NoError(t, logErr)
				require.Contains(t, string(log), path)
				field := "soul"
				if name == "AGENT.md" {
					field = "agent_md"
				}
				execute(systools.NewAgentUpdateTool(deps), map[string]any{"id": id, "revision": revision, field: "repaired"})
				require.Contains(t, get(), "repaired")
				{
					info, err := os.Lstat(path)
					require.NoError(t, err)
					require.True(t, info.Mode().IsRegular())
					if kind == "link" {
						data, readErr := os.ReadFile(outside)
						require.NoError(t, readErr)
						require.Equal(t, "private", string(data))
					}
					data, err := os.ReadFile(path)
					require.NoError(t, err)
					require.Equal(t, "repaired", string(data))
					if kind == "directory" {
						saved, err := filepath.Glob(path + ".replaced-*/keep")
						require.NoError(t, err)
						require.Len(t, saved, 1)
					}
					require.NoError(t, os.Rename(path, path+".fixed"))
					install()
				}
				revision, revErr = store.PeekRevision(id)
				require.NoError(t, revErr)
				execute(systools.NewAgentDeleteTool(deps), map[string]any{"id": id, "revision": revision, "confirm": true})
				_, err := store.PeekRevision(id)
				require.ErrorIs(t, err, entity.ErrNotFound)
				info, err := os.Lstat(path)
				if kind == "link" || kind == "dangling" || name == "SOUL.md" && kind != "directory" {
					require.ErrorIs(t, err, os.ErrNotExist)
				} else {
					require.NoError(t, err)
					switch kind {
					case "directory":
						require.True(t, info.IsDir())
						_, statErr := os.Stat(filepath.Join(path, "keep"))
						require.NoError(t, statErr)
					case "fifo":
						require.NotZero(t, info.Mode()&os.ModeNamedPipe)
					case "large":
						require.True(t, info.Mode().IsRegular())
						require.Equal(t, int64(1<<20+1), info.Size())
					}
				}
				if kind == "link" {
					data, err := os.ReadFile(outside)
					require.NoError(t, err)
					require.Equal(t, "private", string(data))
				}
			})
		}
	}
}

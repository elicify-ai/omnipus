//go:build unix

package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/entity"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

func TestRESTRefusedAgentFiles(t *testing.T) {
	for _, name := range []string{"SOUL.md", "AGENT.md"} {
		for _, kind := range []string{"link", "dangling", "fifo", "large", "directory"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				api := buildExecutorTestAPI(t)
				home, id := api.homePath, "test-agent"
				store := agentstore.New(home)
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
				request := func(method, url, body string) string {
					w := httptest.NewRecorder()
					r := httptest.NewRequest(method, "/api/v1/agents"+url, strings.NewReader(body))
					r.Header.Set("Content-Type", "application/json")
					done := make(chan struct{})
					go func() {
						api.HandleAgents(w, r)
						close(done)
					}()
					select {
					case <-done:
					case <-time.After(5 * time.Second):
						t.Fatal("blocked", method)
					}
					require.Equal(t, http.StatusOK, w.Code, w.Body.String())
					return w.Body.String()
				}
				if name != "SOUL.md" || kind != "link" && kind != "fifo" {
					logPath := filepath.Join(t.TempDir(), "log")
					require.NoError(t, logger.EnableFileLogging(logPath))
					defer logger.DisableFileLogging()
					for _, url := range []string{"", "/test-agent"} {
						body := request(http.MethodGet, url, "")
						require.Contains(t, body, revision)
						require.NotContains(t, body, "private")
					}
					logger.DisableFileLogging()
					log, logErr := os.ReadFile(logPath)
					require.NoError(t, logErr)
					require.Contains(t, string(log), path)
				}
				update := func(soul string) {
					body, err := json.Marshal(map[string]string{"revision": revision, "description": "changed", "soul": soul})
					require.NoError(t, err)
					request(http.MethodPut, "/test-agent", string(body))
					revision, revErr = store.PeekRevision(id)
					require.NoError(t, revErr)
				}
				if name == "AGENT.md" || kind == "large" {
					before, err := os.Lstat(path)
					require.NoError(t, err)
					update("")
					after, err := os.Lstat(path)
					require.NoError(t, err)
					require.True(t, os.SameFile(before, after))
					require.Equal(t, before.Size(), after.Size())
				}
				if name == "SOUL.md" {
					update("repaired")
					require.Contains(t, request(http.MethodGet, "/test-agent", ""), "repaired")
				}
				if name == "SOUL.md" {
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
				request(http.MethodDelete, "/test-agent?revision="+revision, "")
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

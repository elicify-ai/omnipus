//go:build unix

package agentstore

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/agentmutation"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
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

func TestTextReadState(t *testing.T) {
	for _, name := range []string{"SOUL.md", "AGENT.md"} {
		for _, kind := range []string{"ordinary", "link", "directory", "oversized", "fifo"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				parent := t.TempDir()
				path := filepath.Join(parent, "agent", name)
				checkTextRead(t, path, filepath.Join(parent, "outside"), "blue", 1<<20, kind, func() bool {
					data, err := readOptional(path, name)
					raw, rawErr := readRawOptional(path, name)
					if kind == "ordinary" || kind == "directory" {
						return err == nil && rawErr == nil && raw.Present && string(data) == "blue" && string(raw.Bytes) == "blue"
					}
					return errors.Is(err, fspolicy.ErrRefused) && errors.Is(rawErr, fspolicy.ErrRefused) && data == nil && !raw.Present
				})
			})
		}
	}
}

func TestStateWithPipe(t *testing.T) {
	home := t.TempDir()
	store := New(home)
	require.NoError(t, store.Create("leaf", &config.AgentConfig{Name: "Leaf"}))
	dir := filepath.Join(home, "agents", "leaf")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	for _, name := range []string{"SOUL.md", "AGENT.md"} {
		require.NoError(t, unix.Mkfifo(filepath.Join(dir, name), 0o600))
	}
	state, err := store.ReadState("leaf")
	require.NoError(t, err)
	require.Empty(t, state.Soul)
	require.Empty(t, state.AgentMD)
	_, err = store.ReadRaw("leaf")
	require.ErrorIs(t, err, fspolicy.ErrRefused)
}

func TestStateWithLink(t *testing.T) {
	home := t.TempDir()
	store := New(home)
	require.NoError(t, store.Create("leaf", &config.AgentConfig{Name: "Leaf"}))
	revision, err := store.PeekRevision("leaf")
	require.NoError(t, err)
	record := filepath.Join(store.inner.Dir(), "leaf.json")
	path := store.soulPath("leaf")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	outside := filepath.Join(home, "outside")
	require.NoError(t, os.WriteFile(outside, []byte("blue"), 0o600))
	require.NoError(t, os.Symlink(outside, path))
	logPath := filepath.Join(t.TempDir(), "log")
	require.NoError(t, logger.EnableFileLogging(logPath))
	state, err := store.ReadState("leaf")
	logger.DisableFileLogging()
	log, logErr := os.ReadFile(logPath)
	require.NoError(t, logErr)
	require.Equal(t, 1, strings.Count(string(log), path))
	require.Contains(t, string(log), "link or path outside allowed folder")
	require.NoError(t, err)
	require.Empty(t, state.Soul)
	require.Equal(t, revision, state.Revision)
	_, err = store.ReadRaw("leaf")
	require.ErrorIs(t, err, fspolicy.ErrRefused)
	got, err := store.PeekRevision("leaf")
	require.NoError(t, err)
	require.Equal(t, revision, got)
	newSoul := "green"
	_, err = store.MutateState("leaf", revision, func(cfg *config.AgentConfig) error {
		cfg.Name = "changed"
		return nil
	}, &newSoul)
	require.NoError(t, err)
	after, err := os.ReadFile(record)
	require.NoError(t, err)
	require.Contains(t, string(after), "changed")
	repaired, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, newSoul, string(repaired))
	data, err := os.ReadFile(outside)
	require.NoError(t, err)
	require.Equal(t, "blue", string(data))
}

func TestStateWriteLimit(t *testing.T) {
	check := func(result MutationResult, err error, field string) {
		t.Helper()
		require.Equal(t, PersistenceNone, result.PersistenceStatus)
		require.Equal(t, &agentmutation.FieldError{
			Code: agentmutation.InvalidInput, Fields: []string{field},
			Message: field + " is too long: the limit is 1 MiB (1,048,576 bytes). Shorten the text and save again.",
		}, err)
	}
	store := New(t.TempDir())
	large := strings.Repeat("x", 1<<20+1)
	agent := &config.AgentConfig{Name: "Leaf"}
	result, err := store.CreateState("leaf", agent, large)
	check(result, err, "soul")
	require.NoFileExists(t, filepath.Join(store.Dir(), "leaf.json"))
	require.NoFileExists(t, store.soulPath("leaf"))
	require.NoFileExists(t, store.agentMDPath("leaf"))
	require.NoError(t, store.Create("leaf", agent))
	revision, err := store.PeekRevision("leaf")
	require.NoError(t, err)
	store.stageFile = func(string, []byte, os.FileMode) (string, error) {
		t.Fatal("staged before checking size")
		return "", nil
	}
	for field, values := range map[string][2]*string{"soul": {&large, nil}, "agent_md": {nil, &large}} {
		result, err = store.MutateStateWithAgentMD("leaf", revision, func(cfg *config.AgentConfig) error {
			cfg.Name = "changed"
			return nil
		}, values[0], values[1])
		check(result, err, field)
		state, readErr := store.ReadState("leaf")
		require.NoError(t, readErr)
		require.Equal(t, revision, state.Revision)
		require.NoFileExists(t, store.soulPath("leaf"))
		require.NoFileExists(t, store.agentMDPath("leaf"))
	}
}

func TestStateWriteAtLimit(t *testing.T) {
	store := New(t.TempDir())
	text := strings.Repeat("x", 1<<20)
	result, err := store.CreateState("leaf", &config.AgentConfig{Name: "Leaf"}, text)
	require.NoError(t, err)
	state, err := store.ReadState("leaf")
	require.NoError(t, err)
	require.Equal(t, text, state.Soul)

	soul := strings.Repeat("y", 1<<20)
	result, err = store.MutateStateWithAgentMD("leaf", result.Revision, nil, &soul, nil)
	require.NoError(t, err)
	_, err = store.MutateStateWithAgentMD("leaf", result.Revision, nil, nil, &text)
	require.NoError(t, err)
	state, err = store.ReadState("leaf")
	require.NoError(t, err)
	require.Equal(t, soul, state.Soul)
	require.Equal(t, text, state.AgentMD)
}

func TestStateDirectoryRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SOUL.md")
	require.NoError(t, os.Mkdir(path, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(path, "keep"), nil, 0o600))
	store := New(t.TempDir())
	store.replaceFile = func(_, target string) error {
		_, err := os.Lstat(target)
		require.ErrorIs(t, err, os.ErrNotExist)
		return os.ErrPermission
	}
	require.ErrorIs(t, store.replaceUpdatedText(path+".missing", path), os.ErrPermission)
	_, err := os.Stat(filepath.Join(path, "keep"))
	require.NoError(t, err)
}

func TestDeleteStateLinks(t *testing.T) {
	for _, kind := range []string{"link", "dangling", "failure"} {
		t.Run(kind, func(t *testing.T) {
			home := t.TempDir()
			store := New(home)
			require.NoError(t, store.Create("leaf", &config.AgentConfig{Name: "Leaf"}))
			target := filepath.Join(home, "outside")
			if kind != "dangling" {
				require.NoError(t, os.WriteFile(target, []byte("private"), 0o600))
			}
			soul, agent := store.soulPath("leaf"), store.agentMDPath("leaf")
			require.NoError(t, os.MkdirAll(filepath.Dir(soul), 0o700))
			require.NoError(t, os.Symlink(target, soul))
			require.NoError(t, os.Symlink(target, agent))
			revision, err := store.PeekRevision("leaf")
			require.NoError(t, err)
			if kind == "failure" {
				remove := store.removeFile
				store.removeFile = func(path string) error {
					if path == agent {
						return os.ErrPermission
					}
					return remove(path)
				}
			}
			result, err := store.DeleteState("leaf", revision)
			_, statErr := os.Lstat(soul)
			require.ErrorIs(t, statErr, os.ErrNotExist)
			if kind == "failure" {
				require.ErrorIs(t, err, os.ErrPermission)
				require.Equal(t, PersistencePartial, result.PersistenceStatus)
				require.Equal(t, "remove_agent_md", result.ErrorStage)
				require.Empty(t, result.Revision)
				return
			}
			require.NoError(t, err)
			require.Contains(t, result.ChangedFields, "agent_md")
			_, err = os.Lstat(agent)
			require.ErrorIs(t, err, os.ErrNotExist)
			if kind != "dangling" {
				data, err := os.ReadFile(target)
				require.NoError(t, err)
				require.Equal(t, "private", string(data))
			}
		})
	}
}

func TestGuardedDeleteDirectory(t *testing.T) {
	store := New(t.TempDir())
	require.NoError(t, store.Create("leaf", &config.AgentConfig{Name: "Leaf"}))
	revision, err := store.PeekRevision("leaf")
	require.NoError(t, err)
	path := store.soulPath("leaf")
	require.NoError(t, os.MkdirAll(filepath.Join(path, "keep"), 0o700))
	_, err = store.MutateState("leaf", strings.Repeat("a", 64), nil, nil)
	require.Error(t, err)
	require.NotErrorIs(t, err, ErrRevisionConflict)
	_, err = store.DeleteStateGuarded("leaf", revision, func() error { return nil })
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(path, "keep"))
	require.NoError(t, err)
}

func TestRestoreWriteLimit(t *testing.T) {
	store := New(t.TempDir())
	require.NoError(t, store.Create("leaf", &config.AgentConfig{Name: "Leaf"}))
	img, err := store.ReadRaw("leaf")
	require.NoError(t, err)
	img.AgentMD = RawFile{Present: true, Bytes: make([]byte, 1<<20+1)}
	img.Revision = revisionFor(img.Entity.Bytes, img.Soul.Bytes, img.AgentMD.Bytes)
	current, err := store.PeekRevision("leaf")
	require.NoError(t, err)
	_, err = store.RestoreExact("leaf", current, img, nil)
	require.ErrorIs(t, err, fspolicy.ErrConfinedTooLarge)
	_, err = store.ReadRaw("leaf")
	require.NoError(t, err)
}

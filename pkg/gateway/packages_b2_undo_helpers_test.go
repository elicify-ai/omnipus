package gateway

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/require"
)

// b2OnFirstJournal runs fn once, at the first directory sync of the import's
// staging folder after which the journal is readable: B2A-15 writes the journal
// with WriteFileAtomicSyncDir before the first pending create, so the hook sees
// it before any agent write. The hook runs on the request goroutine and never
// fails a sync, so fn may use require.
func b2OnFirstJournal(t *testing.T, api *restAPI, stagingID string, fn func(doc map[string]any)) {
	t.Helper()
	journalPath := b2JournalPath(api.homePath, stagingID)
	stagingDir := filepath.Dir(journalPath)
	fired := false
	// CHECK F7: only "the journal does not exist yet" lets a sync pass
	// unobserved; a journal that exists and cannot be read or decoded is noted
	// and fails the test at cleanup instead of silently skipping fn.
	obs := &b2Observer{}
	t.Cleanup(fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if dir != stagingDir || fired {
			return nil
		}
		doc, present, err := b2ReadJSONIfPresent(journalPath)
		obs.note(err)
		if !present {
			return nil
		}
		fired = true
		fn(doc)
		return nil
	}))
	t.Cleanup(func() { obs.check(t, "b2OnFirstJournal: the journal") })
}

// b2PlantPending takes the pending-record name of id before the import can
// write it, so the import's pending create for that item fails for real (the
// store refuses a name that already exists).
func b2PlantPending(t *testing.T, api *restAPI, id string) {
	t.Helper()
	path := filepath.Join(agentstore.RecordsDir(api.homePath), id+".pending")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, []byte(`{"planted":"a name the import cannot take"}`), 0o600))
}

// b2WriteImage records size, modification time and content hash of every file
// under the agent record, agent home and workspace stores. A rewrite of
// identical bytes still changes the image, which a content-only image misses.
func b2WriteImage(t *testing.T, home string) map[string]string {
	t.Helper()
	image := map[string]string{}
	for _, root := range []string{"entities/agents", "agents", "workspaces"} {
		base := filepath.Join(home, root)
		if _, err := os.Stat(base); errors.Is(err, os.ErrNotExist) {
			continue
		}
		require.NoError(t, filepath.WalkDir(base, func(path string, e fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if e.IsDir() || strings.HasSuffix(path, ".lock") {
				return nil
			}
			info, err := e.Info()
			if err != nil {
				return err
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			image[path] = fmt.Sprintf("%d:%d:%s", info.Size(), info.ModTime().UnixNano(), sha256hex(raw))
			return nil
		}))
	}
	return image
}

// b2EditPrompt is a person's edit of the agent's prompt: the settings record
// and SOUL.md change together, as the agent update path writes them.
func b2EditPrompt(t *testing.T, api *restAPI, id string) {
	t.Helper()
	store := agentstore.New(api.homePath)
	rev, err := store.PeekRevision(id)
	require.NoError(t, err)
	soul := "A person rewrote this prompt while the import ran."
	_, err = store.MutateState(id, rev, func(*config.AgentConfig) error { return nil }, &soul)
	require.NoError(t, err)
	require.Equal(t, soul, string(fileBytes(t, filepath.Join(api.homePath, "agents", id, "SOUL.md"))), "fixture: the prompt edit reached SOUL.md")
}

// b2CurrentAgent is the agent whose publication a PublishRename hook runs
// for: the harness appends it to calls before the hook.
func (r *b2UndoRun) current() string { return r.calls[len(r.calls)-1] }

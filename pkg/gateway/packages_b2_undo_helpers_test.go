package gateway

import (
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/stretchr/testify/require"
)

// b2OnFirstRecord runs fn once, at the first directory sync of the operation
// folder after which the record is readable: write-ahead W1, after the
// record's rename and before any agent write. The hook runs on the request
// goroutine and never fails a sync, so fn may use require.
func b2OnFirstRecord(t *testing.T, api *restAPI, fn func(doc map[string]any)) {
	t.Helper()
	opPath := b2OperationPath(api.homePath, b2ApplyID)
	opDir := filepath.Dir(opPath)
	fired := false
	// CHECK F7: only "the record does not exist yet" lets a sync pass unobserved; a
	// record that exists and cannot be read or decoded is noted and fails the test
	// at cleanup instead of silently skipping fn.
	obs := &b2Observer{}
	t.Cleanup(fileutil.SetDirSyncFaultForTest(func(dir string) error {
		if dir != opDir || fired {
			return nil
		}
		doc, present, err := b2ReadJSONIfPresent(opPath)
		obs.note(err)
		if !present {
			return nil
		}
		fired = true
		fn(doc)
		return nil
	}))
	t.Cleanup(func() { obs.check(t, "b2OnFirstRecord: the operation record") })
}

// b2DocItemID is the new_id of item i (0-based) of a stored operation record.
func b2DocItemID(t *testing.T, doc map[string]any, i int) string {
	t.Helper()
	items, ok := doc["items"].([]any)
	require.True(t, ok, "the record lists its items")
	require.Greater(t, len(items), i, "the record lists item %d", i)
	row, ok := items[i].(map[string]any)
	require.True(t, ok, "item %d is an object", i)
	return b2String(t, row, "new_id")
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

// b2LeftInPlace lists, sorted, the left_in_place kinds the operation reports
// for agent id.
func b2LeftInPlace(wire map[string]any, id string) []string {
	rows, _ := wire["left_in_place"].([]any)
	out := []string{}
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row["new_id"] == id {
			what, _ := row["what"].(string)
			out = append(out, what)
		}
	}
	sort.Strings(out)
	return out
}

// b2Remaining lists, sorted, the undo.remaining kinds reported for agent id.
func b2Remaining(wire map[string]any, id string) []string {
	undo, _ := wire["undo"].(map[string]any)
	rows, _ := undo["remaining"].([]any)
	out := []string{}
	for _, raw := range rows {
		row, _ := raw.(map[string]any)
		if row["new_id"] == id {
			what, _ := row["what"].(string)
			out = append(out, what)
		}
	}
	sort.Strings(out)
	return out
}

// b2WriteImage records size, modification time and content hash of every file
// under the agent record, agent home and workspace stores. A rewrite of
// identical bytes still changes the image, which a content-only image misses.
func b2WriteImage(t *testing.T, home string) map[string]string {
	t.Helper()
	image := map[string]string{}
	for _, root := range []string{"entities/agents", "agents", "workspaces"} {
		base := filepath.Join(home, root)
		if _, err := os.Stat(base); os.IsNotExist(err) {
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

// b2FinishCleanup calls the Finish clean-up route of an operation.
func b2FinishCleanup(t *testing.T, api *restAPI, id string) packageHTTP {
	t.Helper()
	return b2Request(t, api, http.MethodPost, "/api/v1/packages/imports/"+id+"/finish-cleanup", `{}`)
}

// b2Settle runs one settling pass over the recovery fixture: a Finish clean-up
// request (the live path, with a session store) or a restart (start-up
// recovery, before the roster).
func b2Settle(t *testing.T, f *b2RecoveryFixture, via string) {
	t.Helper()
	if via == "restart" {
		f.boot(t)
		return
	}
	got := b2FinishCleanup(t, f.api, f.id)
	require.Equal(t, http.StatusOK, got.Code, "Finish clean-up; body=%s", got.Body)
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

package gateway

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/stretchr/testify/require"
)

// b2ApplyID is the client-supplied import_id every B2 apply and recovery test
// uses (spec B2-S-055: the client UUID is the durable operation identity).
const b2ApplyID = "66666666-6666-4666-8666-666666666666"

// b2ApplyIDBody is the apply request body naming b2ApplyID, with no plan digest.
func b2ApplyIDBody(t *testing.T, ws string) string {
	t.Helper()
	return b2ApplyBody(t, ws, b2ApplyID, "")
}

// b2ListDir lists the entry names of dir, sorted. Only a directory that does not
// exist is empty ("nothing was written there yet"); every other read problem
// (an obstruction where the directory should be, a permission failure, an I/O
// error) is returned, so it can never read as "no writes" in a before/after
// comparison. CHECK F7: the first version returned an empty list for every
// error.
func b2ListDir(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names, nil
}

// b2DirNames is b2ListDir for the test goroutine: any problem but absence fails
// the test. A seam callback calls b2ListDir and notes the error (b2Observer).
func b2DirNames(t *testing.T, dir string) []string {
	t.Helper()
	names, err := b2ListDir(dir)
	require.NoError(t, err, "the directory could be observed")
	return names
}

// b2ReadJSONIfPresent reads the JSON object stored at path. A file that does not
// exist (yet) is (nil, false, nil); a file that exists and cannot be read or
// decoded is an error, never "absent". It never fails a test, so a seam callback
// can call it.
func b2ReadJSONIfPresent(path string) (doc map[string]any, present bool, err error) {
	doc, _, present, err = b2ReadRawJSONIfPresent(path)
	return doc, present, err
}

// b2ReadRawJSONIfPresent is b2ReadJSONIfPresent that also returns the exact bytes
// the document was decoded from, so a scan for a secret reads the same bytes the
// assertions read (CHECK F4, B2-S-058: the operation record holds no D6 canary).
func b2ReadRawJSONIfPresent(path string) (doc map[string]any, raw []byte, present bool, err error) {
	raw, err = os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, false, fmt.Errorf("decode %s: %w", path, err)
	}
	return doc, raw, true, nil
}

// not-wire-format: bookkeeping of observations made inside seam callbacks.
//
// b2Observer collects the errors of observations a seam callback makes, where a
// failed require would run on a goroutine that is not the test's. The test
// goroutine asserts it after the run. CHECK F7: an observation that could not be
// made is a failure of the test, never a clean reading.
type b2Observer struct {
	mu   sync.Mutex
	errs []error
}

// note records err when it is not nil.
func (o *b2Observer) note(err error) {
	if err == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.errs = append(o.errs, err)
}

// err joins every noted error, or returns nil.
func (o *b2Observer) err() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return errors.Join(o.errs...)
}

// require fails the test now when an observation could not be made.
func (o *b2Observer) require(t *testing.T, what string) {
	t.Helper()
	require.NoError(t, o.err(), "%s could be observed (an unreadable observation is not a clean one)", what)
}

// check is require for a cleanup function: it reports the failure without
// stopping the test goroutine.
func (o *b2Observer) check(t *testing.T, what string) {
	t.Helper()
	if err := o.err(); err != nil {
		t.Errorf("%s could not be observed (an unreadable observation is not a clean one): %v", what, err)
	}
}

// b2RequireApplyItemsGone asserts that none of the record's items leaves a
// record, a pending record, a folder or a team entry behind.
func b2RequireApplyItemsGone(t *testing.T, api *restAPI, ws string, doc map[string]any) {
	t.Helper()
	rows, ok := doc["items"].([]any)
	require.True(t, ok, "the record lists its items")
	for _, raw := range rows {
		id := b2String(t, raw.(map[string]any), "new_id")
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(api.homePath), id+".json"))
		require.NoFileExists(t, filepath.Join(agentstore.RecordsDir(api.homePath), id+".pending"))
		require.NoDirExists(t, filepath.Join(api.homePath, "agents", id))
		require.NotContains(t, workspaceTeam(t, api.homePath, ws), id)
		b2RequireNoEdges(t, api.homePath, ws, id)
	}
}

// Snapshot only stores that prepare is forbidden to change, not staging (which
// legitimately changes on upload), temporary files or lock sidecars.
func b2StoreImage(t *testing.T, home string) map[string]string {
	t.Helper()
	image := map[string]string{}
	for _, root := range []string{"entities/agents", "agents", "workspaces", "entities/workspaces", "entities/delegation", "backups/.imports"} {
		path := filepath.Join(home, root)
		if _, err := os.Stat(path); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(path, func(path string, e fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if e.IsDir() || strings.HasSuffix(path, ".lock") {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			image[path] = sha256hex(raw)
			return nil
		})
		require.NoError(t, err)
	}
	return image
}

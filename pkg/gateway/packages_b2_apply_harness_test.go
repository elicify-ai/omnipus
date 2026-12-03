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

	"github.com/stretchr/testify/require"
)

// b2FixtureStagingID is the staging folder of every B2 fixture that stands for
// an interrupted import; its journal lives at
// backups/.staging/b2FixtureStagingID/journal.json (B2A-15). An apply run uses
// the real staging ID its upload created; this constant is only for fixtures
// the tests write by hand.
const b2FixtureStagingID = "22222222-2222-4222-8222-222222222222"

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

// Snapshot only stores that prepare is forbidden to change, temporary files or
// lock sidecars. backups/.staging is watched because a refusal must leave no
// journal behind either (B2A-13: nothing written and no journal kept); the
// staging registry itself is in memory, so the folder only changes when the
// import writes the journal.
func b2StoreImage(t *testing.T, home string) map[string]string {
	t.Helper()
	image := map[string]string{}
	for _, root := range []string{"entities/agents", "agents", "workspaces", "entities/workspaces", "entities/delegation", "backups/.staging"} {
		path := filepath.Join(home, root)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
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

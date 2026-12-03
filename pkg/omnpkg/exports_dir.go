package omnpkg

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"
)

// ExportsDir is the root of the request-scoped export and verify folders,
// $OMNIPUS_HOME/backups/.exports (DLJ-2). It is never inside .staging/.
func ExportsDir(home string) string { return filepath.Join(home, "backups", ".exports") }

// NewExportRun creates a fresh run folder backups/.exports/<run_id>/ (0700)
// for one export or verify request and returns its path. The caller removes
// it when the response ends (DLJ-1, DLJ-2).
func NewExportRun(home string) (string, error) {
	root := ExportsDir(home)
	if err := os.MkdirAll(root, 0o700); err != nil {
		return "", fmt.Errorf("%w: omnpkg: create the exports folder: %w", newErr(codeExportWriteFailed), err)
	}
	dir := filepath.Join(root, uuid.NewString())
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", fmt.Errorf("%w: omnpkg: create the export run folder: %w", newErr(codeExportWriteFailed), err)
	}
	return dir, nil
}

// WipeExports removes every entry under backups/.exports/ (LJ-11, DLJ-2):
// called at gateway start, when no export can be running. It never touches
// .staging/ or .imports/. A missing exports folder is not an error. It tries
// every entry and returns the joined errors of those it could not remove, so
// the caller logs them and the next start retries.
func WipeExports(home string) error {
	root := ExportsDir(home)
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("omnpkg: read %s: %w", root, err)
	}
	var errs []error
	for _, e := range entries {
		if rerr := os.RemoveAll(filepath.Join(root, e.Name())); rerr != nil {
			errs = append(errs, fmt.Errorf("omnpkg: remove export run %s: %w", e.Name(), rerr))
		}
	}
	return errors.Join(errs...)
}

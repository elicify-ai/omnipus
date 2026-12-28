package browser

// downloads_staging.go: every direct file call on the staging folder, which lies in
// the browser's own profile and never in a working folder.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// clearLeftDownloads empties the staging folders that an earlier run of the
// program left behind. refused names the workspaces that another running program
// holds; theirs stay.
func (p *BrowserPool) clearLeftDownloads(refused []string) {
	root := p.profileRoot()
	profiles, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil {
		logger.WarnCF("browser", "Could not look for unfinished downloads of an earlier run",
			map[string]any{"error": err.Error()})
		return
	}
	for _, profile := range profiles {
		workspace, ok := strings.CutPrefix(profile.Name(), browsingProfileSegmentPrefix)
		if !ok || !profile.IsDir() {
			continue
		}
		key, err := newBrowsingKey(workspace)
		if err != nil || slices.Contains(refused, key.String()) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(root, profile.Name(), downloadStagingFolder)); err != nil {
			logger.WarnCF("browser", "Could not remove unfinished downloads of an earlier run",
				map[string]any{"workspace": workspace, "error": err.Error()})
		}
	}
}

// makeStaging makes the staging folder. With empty, what an earlier run left in it
// goes first.
func makeStaging(staging string, empty bool) error {
	if empty {
		if err := os.RemoveAll(staging); err != nil {
			return fmt.Errorf("unfinished downloads of an earlier run could not be removed: %w", err)
		}
	}
	return os.MkdirAll(staging, 0o700)
}

// removeStaged removes what the browser wrote for a download, complete or not.
func (d *downloads) removeStaged(it *download) {
	for _, name := range []string{it.guid, it.guid + ".crdownload"} {
		if err := removeStagedFile(filepath.Join(d.staging, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.WarnCF("browser", "An unfinished download could not be removed from the staging folder",
				map[string]any{"file": it.name, "error": err.Error()})
		}
	}
}

// openStaged opens one file that the browser wrote, to read it.
func openStaged(staged string) (*os.File, error) {
	return os.Open(staged)
}

// removeStagedFile removes one file that the browser wrote.
func removeStagedFile(staged string) error {
	return os.Remove(staged)
}

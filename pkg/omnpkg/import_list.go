package omnpkg

// import_list.go — the imports that can still be undone (epic #1094 landing
// 1, CA ruling on wireframe Q2; contract PackageImportSummary, GET
// /packages/imports): read from the finished-import journals under the
// staging root, so the Import page finds a finished import from a new tab or
// another browser. Reads only; writes nothing.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/google/uuid"
)

// Import list states (PackageImportSummary.state; same meaning as
// PackageImportState.state).
const (
	ImportListApplying  = "applying"  // a person undo of this import is running or is finished at the next start
	ImportListCommitted = "committed" // done; Undo is offered
	ImportListUndone    = "undone"    // "Undo this import" finished
)

// ImportSummary is one listed import.
type ImportSummary struct {
	ID         string // the staging_id
	ImportedAt time.Time
	UndoUntil  time.Time
	State      string
	Counts     map[string]int // added or changed items per element type
}

// ImportListSkip is a staging folder whose journal could not be read; it is
// not listed and the caller reports it.
type ImportListSkip struct {
	ID  string
	Err error
}

// ListUndoableImports lists the imports under base (the staging root) that
// were committed less than UndoWindow before now, newest first. Listed:
// committed or done (committed, also after a person undo that stopped before
// it changed anything, CA ruling 45), a person undo running or incomplete
// (applying), a person undo finished (undone). Not listed: applies that are
// running, failed or rolled back automatically, journals without a commit
// time, uploads without a journal, folders that are not staging IDs. A
// missing base is an empty list; a base that cannot be read is an error.
func ListUndoableImports(base string, now time.Time) ([]ImportSummary, []ImportListSkip, error) {
	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		return []ImportSummary{}, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("omnpkg: list imports: %w", err)
	}
	out := []ImportSummary{}
	var skipped []ImportListSkip
	for _, de := range entries {
		id := de.Name()
		if !de.IsDir() {
			continue
		}
		if _, perr := uuid.Parse(id); perr != nil {
			continue
		}
		j, jerr := ReadJournal(filepath.Join(base, id))
		if errors.Is(jerr, fs.ErrNotExist) {
			continue
		}
		if jerr != nil {
			skipped = append(skipped, ImportListSkip{ID: id, Err: jerr})
			continue
		}
		state, ok := importListState(j)
		if !ok || j.CommittedAt == nil {
			continue
		}
		at := j.CommittedAt.UTC()
		until := at.Add(UndoWindow)
		if !now.Before(until) {
			continue
		}
		out = append(out, ImportSummary{ID: id, ImportedAt: at, UndoUntil: until, State: state, Counts: importCounts(j)})
	}
	sort.SliceStable(out, func(a, b int) bool {
		if !out[a].ImportedAt.Equal(out[b].ImportedAt) {
			return out[a].ImportedAt.After(out[b].ImportedAt)
		}
		return out[a].ID < out[b].ID
	})
	return out, skipped, nil
}

// importListState maps a journal onto the listed state; ok is false for a
// journal that is not a committed import.
func importListState(j JournalFile) (string, bool) {
	switch j.State {
	case JournalCommitted, JournalDone:
		return ImportListCommitted, true
	}
	if j.UndoPolicy != UndoPerson {
		return "", false
	}
	switch j.State {
	case JournalRollingBack, JournalRollbackIncomplete:
		return ImportListApplying, true
	case JournalRolledBack:
		return ImportListUndone, true
	}
	return "", false
}

// importCounts counts the agents and the items the import added or changed,
// per element type (planned, refused and unchanged items are left out).
func importCounts(j JournalFile) map[string]int {
	counts := map[string]int{}
	if n := len(j.IDs()); n > 0 {
		counts[ElementTypeAgent] = n
	}
	for _, it := range j.Items {
		switch it.State {
		case ItemStatePlanned, ItemStateRefused, ItemStateUnchanged:
			continue
		}
		counts[it.Kind]++
	}
	return counts
}

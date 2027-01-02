package omnpkg

// import_list.go — the finished imports the staging root still holds (epic
// #1094 landing 1, CA ruling on wireframe Q2; contract PackageImportSummary,
// GET /packages/imports): read from the finished-import journals, so the
// Import page finds a finished import from a new tab or another browser. The
// state of each is derived by the server, with the same meaning as the
// readback's PackageImportState.state (CA rulings 79, 80, 81). Reads only;
// writes nothing.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
)

// Import list states (PackageImportSummary.state; same meaning as
// PackageImportState.state).
const (
	ImportListApplying     = "applying"      // a person undo of this import is running or is finished at the next start
	ImportListCommitted    = "committed"     // done; Undo is offered (now before undo_until)
	ImportListExpired      = "expired"       // done, and undo_until has passed (ruling 79 boundary: at undo_until it is closed)
	ImportListUndone       = "undone"        // "Undo this import" finished and removed everything
	ImportListPartlyUndone = "partly_undone" // "Undo this import" finished and kept at least one item (ruling 77)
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

// ListUndoableImports lists the committed imports whose journal the staging
// root under base still holds, newest first, each with the state the server
// derives at now (CA rulings 80, 81): committed or done is committed while
// now is before undo_until and expired from that instant on (ruling 79; also
// after a person undo that stopped before it changed anything, ruling 45); a
// person undo running or incomplete is applying; a finished person undo is
// partly_undone when it kept an item, else undone (ruling 77). The screen
// never decides from its own clock. Not listed: applies that are running,
// failed or rolled back automatically, journals without a commit time,
// uploads without a journal, folders that are not staging IDs. A missing
// base is an empty list; a base that cannot be read is an error.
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
		if j.CommittedAt == nil {
			continue
		}
		at := j.CommittedAt.UTC()
		until := at.Add(UndoWindow)
		state, ok := importListStateAt(j, now.Before(until))
		if !ok {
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

// importListStateAt is the listed state at read time, the same derivation as
// the readback (gateway packageImportState; CA rulings 77, 79, 80, 81): open
// is now before undo_until; a committed import is expired once it is not;
// a finished person undo that kept an item is partly_undone. ok is false for
// a journal that is not a committed import.
func importListStateAt(j JournalFile, open bool) (string, bool) {
	state, ok := importListState(j)
	switch {
	case !ok:
		return "", false
	case state == ImportListCommitted && !open:
		return ImportListExpired, true
	case state == ImportListUndone:
		for _, it := range j.Items {
			if it.State == ItemStateKept {
				return ImportListPartlyUndone, true
			}
		}
	}
	return state, true
}

// importListState maps a journal onto its coarse state, without the clock:
// committed, applying or undone (a partly undone import counts as undone);
// ok is false for a journal that is not a committed import. The staging
// retention rule (RetireFinishedStaging) uses it.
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
	newAgents := j.IDs()
	if len(newAgents) > 0 {
		counts[ElementTypeAgent] = len(newAgents)
	}
	seen := make(map[string]bool)
	for _, it := range j.Items {
		if seen[it.Ref] {
			continue
		}
		// A kept new agent is also listed in IDs. In-place changes aren't.
		if it.Kind == ElementTypeAgent && it.Action == ItemActionAdd && slices.Contains(newAgents, it.Target) {
			continue
		}
		switch it.State {
		case ItemStatePlanned, ItemStateRefused, ItemStateUnchanged:
			continue
		}
		seen[it.Ref] = true
		counts[it.Kind]++
	}
	return counts
}

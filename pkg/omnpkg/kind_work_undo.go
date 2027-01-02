package omnpkg

// kind_work_undo.go — undo, completion and the person-undo change check of
// the two file kinds of a workspace (epic #1094 landing 1, B6: D6-12, D6-13,
// B6R-05; base W5, W6, U2a, U2f, I30). Owned by the workspace-kinds lane
// (BE4). The write side is kind_work_import.go.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// workDone splits the done entries of it into files (rel → sha256) and
// folders. A damaged chunk ends the list: its additions are unrecorded and
// are reported as unverified (W5), never treated as done.
func workDone(h Host, it *JournalItem) (files map[string]string, dirs []string, err error) {
	entries, err := h.Run().Receipts(it).Completed()
	if err != nil && !errors.Is(err, ErrReceiptChunkDamaged) {
		return nil, nil, err
	}
	files = map[string]string{}
	for _, e := range entries {
		tag, sum, rel, ok := parseWorkEntry(e)
		switch {
		case !ok:
			return nil, nil, fmt.Errorf("omnpkg: %s: unreadable receipt entry", it.Ref)
		case tag == workEntryFile:
			files[rel] = sum
		default:
			dirs = append(dirs, rel)
		}
	}
	return files, dirs, nil
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// undoWorkItem is the one Undo of a file item (D6-12, B6R-05, W6): it
// removes the files a done entry names that are still regular files, the
// temp names its own Identity made, and the folders it created when they
// are empty. A planned path with no done entry stays; if it holds a file now
// it is listed by name through RunContext.KeepUnverified as an unverified
// addition (W5, CA rulings 78 and 123), with its path relative to work/; it
// never makes the undo incomplete, and a failed listing is the undo's
// error. Under
// UndoPerson the guard runs right before the first removal (U2a): the live
// parts must match the approved ones, and every removed part is marked
// absent first. Idempotent.
func undoWorkItem(h Host, it JournalItem) error {
	switch it.State {
	case ItemStateApplying, ItemStateWritten, ItemStatePublished:
	default:
		return nil // planned, refused, unchanged: nothing of the import's; undone, kept: finished
	}
	files, dirs, err := workDone(h, &it)
	if err != nil {
		return err
	}
	finish := func(unverified []string) error {
		for _, rel := range unverified {
			if kerr := h.Run().KeepUnverified(rel); kerr != nil {
				return fmt.Errorf("omnpkg: %s: list unverified addition %s: %w", it.Ref, rel, kerr)
			}
		}
		it.State = ItemStateUndone
		return h.Checkpoint(&it)
	}
	wsRoot, err := openWorkspaceDir(h.Home(), it.Target)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision) {
		// The workspace folder is gone (its own undo removed it) or is no
		// longer a real folder: nothing of this item can be reached.
		return finish(nil)
	}
	if err != nil {
		return err
	}
	defer wsRoot.Close()
	work, err := openRealDir(wsRoot, "work")
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision) {
		return finish(nil)
	}
	if err != nil {
		return err
	}
	defer work.Close()

	live := UndoParts{}
	var present []string
	for _, rel := range sortedKeys(files) {
		sum, ok, herr := hashAt(work, rel)
		if herr != nil {
			return herr
		}
		if ok {
			live[workPart(it.Target, rel)] = sum
			present = append(present, rel)
		}
	}
	if g := h.Run().Guard; g != nil && len(present) > 0 {
		scope := make([]string, 0, len(files))
		ends := map[string]string{}
		for rel := range files {
			scope = append(scope, workPart(it.Target, rel))
			ends[workPart(it.Target, rel)] = UndoEndAbsent
		}
		if err = CheckUndoParts(g.Approved, g.Marks, live, scope); err != nil {
			return err
		}
		if err = g.Mark(ends); err != nil {
			return fmt.Errorf("omnpkg: %s: mark undo parts: %w", it.Ref, err)
		}
	}
	for _, rel := range present {
		if err = work.Remove(filepath.FromSlash(rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("omnpkg: %s: remove %s: %w", it.Ref, rel, err)
		}
	}
	unverified, err := cleanPlanned(h, &it, work, files)
	if err != nil {
		return err
	}
	if err := removeOwnDirs(wsRoot, work, dirs); err != nil {
		return fmt.Errorf("omnpkg: %s: %w", it.Ref, err)
	}
	return finish(unverified)
}

// cleanPlanned removes the temp files the item's Identity made for its
// planned files and returns the planned files without a done entry that hold
// a regular file now (unverified additions, W5): kept, named, never removed.
func cleanPlanned(h Host, it *JournalItem, work *os.Root, done map[string]string) ([]string, error) {
	planned, err := h.Run().Receipts(it).Planned()
	if err != nil {
		return nil, err
	}
	var unverified []string
	for _, e := range planned {
		tag, _, rel, ok := parseWorkEntry(e)
		if !ok || tag != workEntryFile {
			continue
		}
		if err := removeOwnTemp(work, it.Identity, rel); err != nil {
			return nil, fmt.Errorf("omnpkg: %s: %w", it.Ref, err)
		}
		if _, isDone := done[rel]; isDone {
			continue
		}
		reg, err := regularAt(work, rel)
		if err != nil {
			return nil, err
		}
		if reg {
			unverified = append(unverified, rel)
		}
	}
	return unverified, nil
}

// removeOwnTemp removes the temp file the item's Identity names for rel, a
// leftover of a crash inside createFile.
func removeOwnTemp(work *os.Root, identity, rel string) error {
	if identity == "" {
		return nil
	}
	tmp := workTempName(identity, rel)
	reg, err := regularAt(work, tmp)
	if err != nil || !reg {
		return err
	}
	if err := work.Remove(filepath.FromSlash(tmp)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove temp of %s: %w", rel, err)
	}
	return nil
}

// removeIfEmpty removes the real folder rel below root when it is empty. A
// folder that holds something now belongs to that something and stays; a
// name that is no longer a real folder is not the import's folder.
func removeIfEmpty(root *os.Root, rel string) error {
	_, err := removeEmptyFolder(root, rel)
	return err
}

// removeEmptyFolder also says whether this call actually removed the folder.
func removeEmptyFolder(root *os.Root, rel string) (bool, error) {
	fi, err := root.Lstat(filepath.FromSlash(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
		return false, nil
	}
	d, err := root.Open(filepath.FromSlash(rel))
	if err != nil {
		return false, err
	}
	names, rerr := d.Readdirnames(1)
	_ = d.Close()
	if len(names) > 0 {
		return false, nil
	}
	if rerr != nil && !errors.Is(rerr, io.EOF) {
		return false, rerr
	}
	err = root.Remove(filepath.FromSlash(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("remove folder %s: %w", rel, err)
	}
	return true, nil
}

// removeOwnDirs removes the folders the import created, deepest first, each
// only when empty; the work folder itself (".") last.
func removeOwnDirs(wsRoot, work *os.Root, dirs []string) error {
	sorted := append([]string(nil), dirs...)
	sort.Slice(sorted, func(i, j int) bool {
		if a, b := strings.Count(sorted[i], "/"), strings.Count(sorted[j], "/"); a != b {
			return a > b
		}
		return sorted[i] > sorted[j]
	})
	self := false
	for _, d := range sorted {
		if d == workFolderSelf {
			self = true
			continue
		}
		if err := removeIfEmpty(work, d); err != nil {
			return err
		}
	}
	if self {
		return removeIfEmpty(wsRoot, "work")
	}
	return nil
}

// presentWorkItem: the step is complete when the item reached written (after
// the last done chunk) or unchanged (D6-13); no directory or content test.
func presentWorkItem(it JournalItem) bool {
	return it.State == ItemStateWritten || it.State == ItemStateUnchanged || it.State == ItemStatePublished
}

// changedWorkItem is the ChangeChecker of a file item (I30, D6-12): the
// footprint is its done files with their live hashes; a done file whose
// bytes differ from what the import wrote, or that is gone, keeps the item,
// and the reason names the paths (never content).
func changedWorkItem(h Host, it JournalItem) (bool, string, UndoParts, error) {
	switch it.State {
	case ItemStateApplying, ItemStateWritten, ItemStatePublished:
	default:
		return false, "", nil, nil
	}
	files, _, err := workDone(h, &it)
	if err != nil {
		return false, "", nil, err
	}
	if len(files) > MaxUndoPartsPerItem {
		return true, "too many files to check", nil, nil
	}
	work, closeWork, err := openWorkForCheck(h, it.Target)
	if err != nil {
		return false, "", nil, err
	}
	defer closeWork()
	parts := UndoParts{}
	var changed []string
	for _, rel := range sortedKeys(files) {
		var sum string
		var ok bool
		if work != nil {
			if sum, ok, err = hashAt(work, rel); err != nil {
				return false, "", nil, err
			}
		}
		if ok {
			parts[workPart(it.Target, rel)] = sum
		}
		if !ok || sum != files[rel] {
			changed = append(changed, rel)
		}
	}
	if len(changed) == 0 {
		return false, "", parts, nil
	}
	more := ""
	if len(changed) > workChangedNamesShown {
		more = " and " + strconv.Itoa(len(changed)-workChangedNamesShown) + " more"
		changed = changed[:workChangedNamesShown]
	}
	return true, "changed after the import: " + strings.Join(changed, ", ") + more, parts, nil
}

// openWorkForCheck opens the target's work folder for reading; nil when the
// folder is gone or is not a real folder (every done file then counts as
// gone).
func openWorkForCheck(h Host, target string) (*os.Root, func(), error) {
	wsRoot, err := openWorkspaceDir(h.Home(), target)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision) {
		return nil, func() {}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	work, err := openRealDir(wsRoot, "work")
	_ = wsRoot.Close()
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision) {
		return nil, func() {}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return work, func() { _ = work.Close() }, nil
}

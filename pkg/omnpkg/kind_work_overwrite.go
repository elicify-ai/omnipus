package omnpkg

// kind_work_overwrite.go — Replace of the two file kinds of a workspace,
// work_files and knowledge (epic #1094 Q3 B part 1, B6T-17; CA rulings 52,
// 66, 107, 67 and 118; founder Q3 B "but warn", Q2 A).
//
// Under Replace an incoming file whose path is an ordinary regular file in
// the target's work/ folder (reached through real folders only) is written
// over; a link, a file below a link and a special file stay as they are and
// are never written through. The preview lists those files (relative to the
// item's folder, "/" separators, sorted, at most 50, with the full count)
// and the item's fingerprint binds the list and the bytes of each listed
// file, so a target changed since the review refuses the step with
// target_changed before any write.
//
// Write saves the old bytes of every listed file into ONE private file (the
// item's Before, a tar stream) and closes it durably before the first
// overwrite; then each new file goes to a temp name with the ruling-52 mode
// and is renamed over the old one, and a done entry "o\t<sha256>\t<rel>"
// records it. Undo puts each recorded old file back (temp and rename); an
// unreadable saved copy is an error, never an undone item. An applying item
// whose saved copy names a file with no done entry may have been renamed
// over without proof: it is kept as unverified_item, never restored from
// the saved copy (CA ruling 107). Merge is unchanged and only adds.
//
// When Write finishes it records the target's title, the counts and the
// listed overwrites in the item's own typed private file
// (<receipts>.result), never in the done list; Result rebuilds the row from
// that record alone and errors when it is missing (CA ruling 121 C).

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	// workEntryOverwrite tags the done entry of a file this import wrote
	// over: "o\t<sha256 of the new bytes>\t<rel to work/>".
	workEntryOverwrite = "o"
	// workOverwritesShown is the most paths an overwrite list discloses
	// (contract PackageItemRow.overwrites maxItems; CA ruling 66).
	workOverwritesShown = 50
	// workBeforeSuffix names the item's saved copy in Run().Private.
	workBeforeSuffix = ".before"
	// workFingerprintSep joins the file-set fingerprint and the overwrite
	// digest in the fingerprint of a Replace item.
	workFingerprintSep = "+"
)

// workOverwrite is one file a Replace item writes over: rel to work/ and
// the sha256 of the bytes it holds now.
type workOverwrite struct {
	rel, sum string
}

// overwriteDigest is the digest of a Replace item's overwrite list: each
// path with the hash of its current bytes, in path order.
func overwriteDigest(list []workOverwrite) string {
	h := sha256.New()
	for _, o := range list {
		fmt.Fprintf(h, "%s\t%s\n", o.sum, o.rel)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// workItemFingerprint is the fingerprint of a file item: the file set's,
// and for Replace the overwrite digest after it (CA ruling 66: the plan
// covers the list).
func workItemFingerprint(set workSet, action string, list []workOverwrite) string {
	fp := set.fingerprint()
	if action != ItemActionReplace {
		return fp
	}
	return fp + workFingerprintSep + overwriteDigest(list)
}

// splitWorkFingerprint splits an item fingerprint into the file-set part
// and the overwrite digest ("" when the item is not a Replace).
func splitWorkFingerprint(fp string) (set, overwrites string) {
	set, overwrites, _ = strings.Cut(fp, workFingerprintSep)
	return set, overwrites
}

// workSetMatches reports whether set is the file set the item planned.
func workSetMatches(set workSet, it *JournalItem) bool {
	planned, _ := splitWorkFingerprint(it.Fingerprint)
	return set.fingerprint() == planned
}

// ownerAction is the resolved action of a matched owner, from the inputs the
// owner's own plan uses: its explicit decision when there is one, else the
// import's mode (matchAgent and matchWorkspace read the same two inputs, and
// refuse a decision whose action differs from the mode). The work-file and
// memory kinds share it (CA ruling 180 item 1); an owner being added has a
// fresh target and stays add, which each caller decides by the target
// existing.
func ownerAction(run *RunContext, ownerRef string) string {
	if d, ok := run.Decisions[ownerRef]; ok && d.Action != "" {
		return d.Action
	}
	return run.Mode
}

// workOverwrites lists the files of set that are ordinary regular files in
// the target's work/ folder now, with the hash of their bytes, in rel order.
func workOverwrites(wsRoot *os.Root, set workSet) ([]workOverwrite, error) {
	var out []workOverwrite
	for _, f := range set.files {
		sum, ok, err := hashAt(wsRoot, path.Join("work", f.rel))
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, workOverwrite{rel: f.rel, sum: sum})
		}
	}
	return out, nil
}

// planOverwrites is the overwrite list of a Replace item into existing
// workspace target (preview and apply plan alike).
func planOverwrites(home, target string, set workSet) ([]workOverwrite, error) {
	wsRoot, err := openWorkspaceDir(home, target)
	if err != nil {
		return nil, err
	}
	defer wsRoot.Close()
	return workOverwrites(wsRoot, set)
}

// overwriteRows fills the overwrite disclosure of row (CA ruling 66): the
// paths relative to the item's folder base, sorted, the lexicographically
// first 50 (CA ruling 118), and the full count. Nothing when the list is
// empty.
func overwriteRows(row *ItemRow, base string, rels []string) {
	if len(rels) == 0 {
		return
	}
	shown := make([]string, 0, len(rels))
	for _, rel := range rels {
		shown = append(shown, workItemRel(base, rel))
	}
	sort.Strings(shown)
	row.OverwriteCount = len(shown)
	if len(shown) > workOverwritesShown {
		shown = shown[:workOverwritesShown]
	}
	row.Overwrites = shown
}

// workItemRel is rel (to work/) relative to the item's folder base.
func workItemRel(base, rel string) string {
	if base == "" {
		return rel
	}
	return strings.TrimPrefix(rel, base+"/")
}

// workOverwritePathMax is the longest overwrite path, in characters,
// relative to the item's folder (contract PackageItemRow.overwrites
// maxLength; CA ruling 118 (b)).
const workOverwritePathMax = 512

// reasonOverwritePathTooLong is details.reason of a Replace refused because
// a colliding path is longer than workOverwritePathMax (CA ruling 118 (b)).
const reasonOverwritePathTooLong = "overwrite_path_too_long"

// checkOverwritePaths refuses a Replace item whose overwrite list holds a
// path longer than 512 characters, before any write (CA ruling 118 (b)):
// invalid_element with the item ref; the path itself is never in the error.
func checkOverwritePaths(ref, base string, list []workOverwrite) error {
	long := 0
	for _, o := range list {
		if utf8.RuneCountInString(workItemRel(base, o.rel)) > workOverwritePathMax {
			long++
		}
	}
	if long == 0 {
		return nil
	}
	return invalidElement(ManifestElement{Ref: ref}, reasonOverwritePathTooLong,
		strconv.Itoa(long)+" files to replace have a path longer than "+strconv.Itoa(workOverwritePathMax)+" characters")
}

func overwriteRels(list []workOverwrite) []string {
	out := make([]string, len(list))
	for i, o := range list {
		out[i] = o.rel
	}
	return out
}

// ---- write ----

// checkOverwrites is the apply-time check of a Replace item: the overwrite
// list and its bytes must be the ones the plan bound; otherwise the target
// changed since the review and the step is refused before any write.
func checkOverwrites(wsRoot *os.Root, set workSet, it *JournalItem) ([]workOverwrite, bool, error) {
	list, err := workOverwrites(wsRoot, set)
	if err != nil {
		return nil, false, err
	}
	_, planned := splitWorkFingerprint(it.Fingerprint)
	return list, overwriteDigest(list) == planned, nil
}

// saveBefore writes the current bytes of every listed file into one private
// file, a tar stream of (rel, mode, bytes), and closes it durably. It
// returns the file's name and false when a file's bytes are no longer the
// planned ones (the target changed). A storage error is returned as is.
func saveBefore(h Host, it *JournalItem, work *os.Root, list []workOverwrite) (string, bool, error) {
	name := it.Receipts + workBeforeSuffix
	w, err := h.Run().Private.Create(name)
	if err != nil {
		return "", false, fmt.Errorf("omnpkg: %s: save old files: %w", it.Ref, err)
	}
	tw := tar.NewWriter(w)
	same := true
	for _, o := range list {
		ok, serr := saveOne(tw, work, o)
		if serr != nil || !ok {
			_ = w.Close()
			if serr != nil {
				return "", false, fmt.Errorf("omnpkg: %s: save old files: %w", it.Ref, serr)
			}
			same = false
			break
		}
	}
	if !same {
		return "", false, nil
	}
	if err := tw.Close(); err != nil {
		_ = w.Close()
		return "", false, fmt.Errorf("omnpkg: %s: save old files: %w", it.Ref, err)
	}
	if err := w.Close(); err != nil {
		return "", false, fmt.Errorf("omnpkg: %s: save old files: %w", it.Ref, err)
	}
	return name, true, nil
}

// saveOne copies the regular file o.rel into tw; false when it is no longer
// a regular file with the planned bytes.
func saveOne(tw *tar.Writer, work *os.Root, o workOverwrite) (bool, error) {
	f, fi, ok, err := openRegular(work, o.rel)
	if err != nil || !ok {
		return false, err
	}
	defer f.Close()
	hdr := &tar.Header{Name: o.rel, Mode: int64(fi.Mode().Perm()), Size: fi.Size(), Typeflag: tar.TypeReg, Format: tar.FormatPAX}
	if err := tw.WriteHeader(hdr); err != nil {
		return false, err
	}
	h := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(tw, h), f, fi.Size()); err != nil {
		if errors.Is(err, io.EOF) {
			return false, nil // shrank while reading: changed
		}
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == o.sum, nil
}

// openRegular opens rel below work as a regular file reached through real
// folders, never through a link: the opened file must be the one Lstat saw.
func openRegular(work *os.Root, rel string) (*os.File, fs.FileInfo, bool, error) {
	reg, err := regularAt(work, rel)
	if err != nil || !reg {
		return nil, nil, false, err
	}
	lfi, err := work.Lstat(filepath.FromSlash(rel))
	if err != nil {
		return nil, nil, false, notExistIsChange(err)
	}
	f, err := work.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, nil, false, notExistIsChange(err)
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, false, err
	}
	if !os.SameFile(lfi, fi) || !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, nil, false, nil
	}
	return f, fi, true, nil
}

func notExistIsChange(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// replaceFile writes the payload file f over the regular file at f.rel: the
// bytes go to the item's temp name with the ruling-52 mode, synced, and the
// temp file is renamed over the old file. A path that is no longer a regular
// file reached through real folders is kept (false). It returns the sha256
// of the new bytes.
func replaceFile(work *os.Root, identity string, f workFile, payload PayloadSource) (string, bool, error) {
	if reg, err := regularAt(work, f.rel); err != nil || !reg {
		return "", false, err
	}
	mode := os.FileMode(0o600)
	if f.exec {
		mode = 0o700 // CA ruling 52
	}
	tmp := filepath.FromSlash(workTempName(identity, f.rel))
	out, err := work.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return "", false, fmt.Errorf("omnpkg: replace %s: %w", f.rel, err)
	}
	removeTmp := func() { _ = work.Remove(tmp) } // our own temp name (minted identity)
	sum, err := copyPayload(out, payload, f.pkg)
	if cerr := out.Close(); err == nil && cerr != nil {
		err = fmt.Errorf("omnpkg: write %s: %w", f.rel, cerr)
	}
	if err != nil {
		removeTmp()
		return "", false, err
	}
	if reg, rerr := regularAt(work, f.rel); rerr != nil || !reg {
		removeTmp() // became a link or a special file meanwhile: kept, never written through
		return "", false, rerr
	}
	if err := work.Rename(tmp, filepath.FromSlash(f.rel)); err != nil {
		removeTmp()
		return "", false, fmt.Errorf("omnpkg: place %s: %w", f.rel, err)
	}
	return sum, true, nil
}

// prepareReplace is the Replace part of Write before anything is written:
// the overwrite list must be the planned one, and the old bytes of every
// listed file are saved and closed durably (it.Before) first. ok false:
// the target changed since the review (refuse). A save failure is returned
// and nothing is written.
func prepareReplace(h Host, it *JournalItem, wsRoot *os.Root, set workSet) (map[string]bool, bool, error) {
	list, same, err := checkOverwrites(wsRoot, set, it)
	if err != nil {
		return nil, false, err
	}
	if err = checkOverwritePaths(it.Ref, set.base, list); err != nil {
		return nil, false, err // checked again at apply (CA ruling 118 (b))
	}
	if !same {
		return nil, false, nil
	}
	over := make(map[string]bool, len(list))
	for _, o := range list {
		over[o.rel] = true
	}
	if it.Before != "" || len(list) == 0 {
		return over, true, nil
	}
	work, err := openRealDir(wsRoot, "work")
	if err != nil {
		return nil, false, err
	}
	defer work.Close()
	name, same, err := saveBefore(h, it, work, list)
	if err != nil || !same {
		return nil, false, err
	}
	it.Before = name
	return over, true, nil
}

// ---- undo ----

// savedFile is one file of a saved copy.
type savedFile struct {
	rel  string
	mode os.FileMode
	data []byte
}

// readBefore reads the item's saved copy. An unreadable copy is an error.
func readBefore(h Host, it JournalItem) ([]savedFile, error) {
	r, err := h.Run().Private.Open(it.Before)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: %s: read saved old files: %w", it.Ref, err)
	}
	defer r.Close()
	tr := tar.NewReader(r)
	var out []savedFile
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("omnpkg: %s: read saved old files: %w", it.Ref, err)
		}
		if safe, _ := SafePackagePath(hdr.Name); hdr.Typeflag != tar.TypeReg || !safe || !workCarriable(hdr.Name) {
			return nil, fmt.Errorf("omnpkg: %s: saved old files are damaged", it.Ref)
		}
		data, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("omnpkg: %s: read saved old files: %w", it.Ref, err)
		}
		out = append(out, savedFile{rel: hdr.Name, mode: os.FileMode(hdr.Mode).Perm(), data: data})
	}
}

// workOverwritten lists the rel paths the item's done entries record as
// written over.
func workOverwritten(h Host, it *JournalItem) (map[string]bool, error) {
	entries, err := h.Run().Receipts(it).Completed()
	if err != nil && !errors.Is(err, ErrReceiptChunkDamaged) {
		return nil, err
	}
	out := map[string]bool{}
	for _, e := range entries {
		if tag, _, rel, ok := parseWorkEntry(e); ok && tag == workEntryOverwrite {
			out[rel] = true
		}
	}
	return out, nil
}

// undoFileItem is the Undo of a file item: for a Replace item it first puts
// the saved old bytes of each recorded overwrite back, then removes the
// additions (undoWorkItem). An applying Replace item whose saved copy names
// a file with no done entry is kept as unverified_item (CA ruling 107).
func undoFileItem(h Host, it JournalItem) error {
	if it.Action != ItemActionReplace || it.Before == "" {
		return undoWorkItem(h, it)
	}
	switch it.State {
	case ItemStateApplying, ItemStateWritten, ItemStatePublished:
	default:
		return undoWorkItem(h, it)
	}
	saved, err := readBefore(h, it)
	if err != nil {
		return err
	}
	done, err := workOverwritten(h, &it)
	if err != nil {
		return err
	}
	unrecorded := false
	for _, s := range saved {
		if !done[s.rel] {
			unrecorded = true
		}
	}
	if it.State == ItemStateApplying && unrecorded {
		// Renamed over or not, no proof: never restored from the copy.
		it.State, it.KeptReason = ItemStateKept, UndoKeptUnverifiedItem
		return h.Checkpoint(&it)
	}
	if err := restoreSaved(h, it, saved, done); err != nil {
		return err
	}
	return undoWorkItem(h, it)
}

// restoreSaved puts back the saved bytes of each recorded overwrite: temp
// file with the saved mode, synced, renamed over the current file. A path
// that is now a link or a special file is not written through: an error.
func restoreSaved(h Host, it JournalItem, saved []savedFile, done map[string]bool) error {
	wsRoot, err := openWorkspaceDir(h.Home(), it.Target)
	if err != nil {
		return fmt.Errorf("omnpkg: %s: restore old files: %w", it.Ref, err)
	}
	defer wsRoot.Close()
	work, err := openRealDir(wsRoot, "work")
	if err != nil {
		return fmt.Errorf("omnpkg: %s: restore old files: %w", it.Ref, err)
	}
	defer work.Close()
	for _, s := range saved {
		if !done[s.rel] {
			continue // never written over (kept meanwhile): it still holds its own bytes
		}
		if err := restoreOne(work, it.Identity, s); err != nil {
			return fmt.Errorf("omnpkg: %s: restore %s: %w", it.Ref, s.rel, err)
		}
	}
	return nil
}

func restoreOne(work *os.Root, identity string, s savedFile) error {
	if err := removeOwnTemp(work, identity, s.rel); err != nil {
		return err
	}
	if _, err := ensureDirs(work, path.Dir(s.rel)); err != nil {
		return err
	}
	fi, err := work.Lstat(filepath.FromSlash(s.rel))
	if err == nil && !fi.Mode().IsRegular() {
		return errWorkCollision
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp := filepath.FromSlash(workTempName(identity, s.rel))
	out, err := work.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, s.mode)
	if err != nil {
		return err
	}
	_, err = out.Write(s.data)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = work.Rename(tmp, filepath.FromSlash(s.rel))
	}
	if err != nil {
		_ = work.Remove(tmp) // our own temp name
	}
	return err
}

// ---- result ----

// workResultSuffix names the item's typed result record in Run().Private.
// The record is never a done entry: done entries are what Undo removes or
// restores (D6-12), so a kept path, the title or a count there could make
// Undo touch the person's file (CA ruling 121).
const workResultSuffix = ".result"

// workResultVersion is the version of workResultRecord.
const workResultVersion = 1

// workResultRecord is what a file item's Write did, recorded when it
// finished, before the written checkpoint (CA ruling 121 C): the target's
// title then, the counts and the listed overwrites. Result rebuilds the row
// from it alone, never from live files or the live title.
type workResultRecord struct {
	Version int `json:"version"`
	// TargetName is the target's title at write time (its ID when it had
	// none); empty for an item that added a new workspace.
	TargetName    string `json:"target_name,omitempty"`
	FilesAdded    int    `json:"files_added"`
	KeptYours     int    `json:"kept_yours"`
	FilesReplaced int    `json:"files_replaced"`
	// Overwrites is the disclosure of the files written over: relative to
	// the item's folder, sorted, at most workOverwritesShown; FilesReplaced
	// is the full count (CA rulings 66, 118).
	Overwrites []string `json:"overwrites,omitempty"`
}

// recordWorkResult writes the item's result record from its done entries:
// files added ("f"), files written over ("o"); every other planned file was
// kept as the person's. A second Write of the same item replaces its own
// earlier record.
func recordWorkResult(h Host, it *JournalItem, set workSet) error {
	entries, err := h.Run().Receipts(it).Completed()
	if err != nil {
		return fmt.Errorf("omnpkg: %s: result record: %w", it.Ref, err)
	}
	rec := workResultRecord{Version: workResultVersion}
	var over []string
	for _, e := range entries {
		tag, _, rel, ok := parseWorkEntry(e)
		switch {
		case !ok:
			return fmt.Errorf("omnpkg: %s: unreadable receipt entry", it.Ref)
		case tag == workEntryFile:
			rec.FilesAdded++
		case tag == workEntryOverwrite:
			over = append(over, rel)
		}
	}
	rec.FilesReplaced = len(over)
	rec.KeptYours = max(len(set.files)-rec.FilesAdded-rec.FilesReplaced, 0)
	var shown ItemRow
	overwriteRows(&shown, set.base, over)
	rec.Overwrites = shown.Overwrites
	if it.Action != ItemActionAdd {
		rec.TargetName = it.Target
		if title, _, ok := workspace.LoadTitle(h.Home(), it.Target); ok && title != "" {
			rec.TargetName = title
		}
	}
	name := it.Receipts + workResultSuffix
	if err := h.Run().Private.Remove(name); err != nil {
		return fmt.Errorf("omnpkg: %s: result record: %w", it.Ref, err)
	}
	if err := writePrivateJSON(h.Run().Private, name, rec); err != nil {
		return fmt.Errorf("omnpkg: %s: result record: %w", it.Ref, err)
	}
	return nil
}

// readWorkResult reads the item's result record. A missing or damaged
// record is an error: the counts are never guessed (CA ruling 121).
func readWorkResult(h Host, it JournalItem) (workResultRecord, error) {
	var rec workResultRecord
	if err := readPrivateJSON(h.Run().Private, it.Receipts+workResultSuffix, &rec); err != nil {
		return workResultRecord{}, fmt.Errorf("omnpkg: %s: no result record of the write: %w", it.Ref, err)
	}
	damaged := rec.Version != workResultVersion ||
		rec.FilesAdded < 0 || rec.KeptYours < 0 || rec.FilesReplaced < 0 ||
		len(rec.Overwrites) > workOverwritesShown || len(rec.Overwrites) > rec.FilesReplaced ||
		(it.Action != ItemActionAdd && rec.TargetName == "")
	if damaged {
		return workResultRecord{}, fmt.Errorf("omnpkg: %s: the result record of the write is damaged", it.Ref)
	}
	return rec, nil
}

// workResult is the result row of a file item from its result record only
// (CA rulings 67 and 121): read-only, no live file and no live title.
func workResult(h Host, it JournalItem, kindLabel, name string) (ItemRow, []Warning, error) {
	rec, err := readWorkResult(h, it)
	if err != nil {
		return ItemRow{}, nil, err
	}
	row := ItemRow{
		Ref: it.Ref, Kind: it.Kind, KindLabel: kindLabel, Name: name, FinalName: name,
		Action: it.Action, Owner: it.Owner, WorkspaceID: it.Target,
		Counts: map[string]int{"files_added": rec.FilesAdded},
	}
	if it.Action == ItemActionAdd {
		row.NewID = it.Target
		row.Details = []string{strconv.Itoa(rec.FilesAdded) + " files added"}
		return row, nil, nil
	}
	row.TargetID, row.TargetName = it.Target, rec.TargetName
	row.Counts["kept_yours"] = rec.KeptYours
	detail := strconv.Itoa(rec.FilesAdded) + " files added, "
	if it.Action == ItemActionReplace {
		row.Counts["files_replaced"] = rec.FilesReplaced
		detail += strconv.Itoa(rec.FilesReplaced) + " replaced, "
		if rec.FilesReplaced > 0 {
			row.OverwriteCount = rec.FilesReplaced
			row.Overwrites = append([]string(nil), rec.Overwrites...)
		}
	}
	row.Details = []string{detail + strconv.Itoa(rec.KeptYours) + " kept yours"}
	return row, nil, nil
}

// Result is the result row of a work files item (CA rulings 67, 121).
func (workFilesKind) Result(_ context.Context, h Host, it JournalItem) (ItemRow, []Warning, error) {
	return workResult(h, it, "work files", "Work files")
}

// Result is the result row of a knowledge base item (CA rulings 67, 121).
func (knowledgeKind) Result(_ context.Context, h Host, it JournalItem) (ItemRow, []Warning, error) {
	_, folder, _ := splitOwned(strings.TrimPrefix(it.Ref, ElementTypeKnowledge+":"))
	return workResult(h, it, "knowledge base", folder)
}

var _ ResultReporter = workFilesKind{}
var _ ResultReporter = knowledgeKind{}

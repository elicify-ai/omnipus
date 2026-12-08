package omnpkg

// kind_work_import.go — the import side shared by the two file kinds of a
// workspace, work_files and knowledge (epic #1094 landing 1, B6: D6-10,
// D6-12, D6-13, B6W-12, B6R-04, B6R-05; base W2, W5, W6, U2a, U2f, I9, I30).
// Owned by the workspace-kinds lane (BE4).
//
// One rule for a new and an existing workspace: every file is created
// exclusively under the target workspace's work/ folder, the item's
// ReceiptLog records each addition after it succeeded (done chunks of at
// most MaxReceiptChunkEntries), and undo removes only what a done entry
// names. A path that already exists, or sits below a link or a file, belongs
// to someone else: it is kept, never recorded and never removed ("kept
// yours"). Content equality is never ownership.
//
// Receipt entries (opaque to the ReceiptLog) are "<tag>\t<sha256>\t<rel>":
// tag "f" for a file (sha256 of the bytes written; "" in the plan), "d" for
// a folder the import created (sha256 ""), rel relative to work/ ("." is the
// work folder itself).

import (
	"context"
	"crypto/rand"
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

	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	workEntryFile = "f"
	workEntryDir  = "d"
	// workFolderSelf is the rel of the work folder itself in a "d" entry.
	workFolderSelf = "."
	// workPartPrefix starts a footprint part of a file item (U2f):
	// "work:<target workspace>/<rel>".
	workPartPrefix = "work:"
	// workChangedNamesShown caps the names in a Changed reason.
	workChangedNamesShown = 10
)

// errWorkCollision: the path or one of its folders exists as something this
// import may not write into (a file, a link, a special file). Kept yours.
var errWorkCollision = errors.New("omnpkg: path is taken on this install")

// workFile is one file an item writes: rel to work/, its bundle path, and
// whether the manifest marks it executable (CA ruling 52: written 0700,
// every other work file 0600, D6-10).
type workFile struct {
	rel, pkg string
	exec     bool
}

// workSet is what one file item writes into the target's work/ folder.
type workSet struct {
	dirs  []string // folders to create (knowledge base folder and markers), rel to work/
	files []workFile
	// base is the item's folder, rel to work/ ("" for work/ itself): the
	// overwrite list is relative to it (CA ruling 66).
	base string
}

// fingerprint is the pre-minted fingerprint of the item (r3 I3): the folders
// and file paths it will write, so Write can prove it is writing the planned
// set (content is checked by the payload reader at end of file).
func (s workSet) fingerprint() string {
	h := sha256.New()
	for _, d := range s.dirs {
		fmt.Fprintf(h, "d\t%s\n", d)
	}
	for _, f := range s.files {
		tag := "f"
		if f.exec {
			tag = "x"
		}
		fmt.Fprintf(h, "%s\t%s\n", tag, f.rel)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// withExecutables marks the files whose bundle path is in byPkg (the
// manifest's executable list, ElementExecutables) as executable.
func (s workSet) withExecutables(byPkg map[string]bool) workSet {
	files := make([]workFile, len(s.files))
	for i, f := range s.files {
		f.exec = byPkg[f.pkg]
		files[i] = f
	}
	s.files = files
	return s
}

// withExecutableRels marks the files whose rel path is in rels (the
// item's stored JournalItem.Executable) as executable.
func (s workSet) withExecutableRels(rels []string) workSet {
	set := make(map[string]bool, len(rels))
	for _, r := range rels {
		set[r] = true
	}
	files := make([]workFile, len(s.files))
	for i, f := range s.files {
		f.exec = set[f.rel]
		files[i] = f
	}
	s.files = files
	return s
}

// executableRels lists the rel paths of the executable files, sorted.
func (s workSet) executableRels() []string {
	var out []string
	for _, f := range s.files {
		if f.exec {
			out = append(out, f.rel)
		}
	}
	return out
}

func workEntry(tag, sum, rel string) string { return tag + "\t" + sum + "\t" + rel }

func parseWorkEntry(e string) (tag, sum, rel string, ok bool) {
	parts := strings.SplitN(e, "\t", 3)
	if len(parts) != 3 || (parts[0] != workEntryFile && parts[0] != workEntryDir && parts[0] != workEntryOverwrite) || parts[2] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

// workFilesUnder lists the payload files under prefix (rel to it), sorted.
func workFilesUnder(payload PayloadSource, prefix, relBase string) []workFile {
	var out []workFile
	for _, p := range payload.Paths() {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok || rest == "" {
			continue
		}
		out = append(out, workFile{rel: path.Join(relBase, rest), pkg: p})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out
}

// workCarriable reports whether rel (relative to work/) may be written by an
// import: never into a .git folder at any depth (a planted hook would run
// on the next git command) and never into the installed runtimes folder
// work/.omnipus (machine-specific, CA ruling 31). Export never carries
// either, so only a hand-made bundle can hold them.
func workCarriable(rel string) bool {
	parts := strings.Split(rel, "/")
	if parts[0] == workspace.RuntimesDirName {
		return false
	}
	for _, p := range parts {
		if p == ".git" {
			return false
		}
	}
	return true
}

func newWorkIdentity() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("omnpkg: mint identity: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// workReceiptsName is the item's ReceiptLog base name: one safe segment.
func workReceiptsName(kind, ref string) string {
	sum := sha256.Sum256([]byte(ref))
	return kind + "-" + hex.EncodeToString(sum[:8])
}

// workTempName is the temp name of rel's file (I9): in the same folder,
// carrying the item's minted Identity, short and deterministic, so undo can
// remove a temp file a crash left.
func workTempName(identity, rel string) string {
	sum := sha256.Sum256([]byte(rel))
	return path.Join(path.Dir(rel), ".omnipus-"+identity+"-"+hex.EncodeToString(sum[:6])+".tmp")
}

// workPart is the footprint part of a file of an item (U2f).
func workPart(target, rel string) string { return workPartPrefix + target + "/" + rel }

// ---- the no-follow walk (D6-4, D6-10) ----

// openRealDir opens the folder rel below base, component by component; each
// component must be a real folder (Lstat), never a link. A missing component
// is fs.ErrNotExist; anything else is errWorkCollision. Between the Lstat
// and the open a swap can only lead to another folder inside base (os.Root
// refuses an escape), so a write stays inside the folder base names.
func openRealDir(base *os.Root, rel string) (*os.Root, error) {
	cur := base
	owned := false
	for _, p := range strings.Split(rel, "/") {
		fi, err := cur.Lstat(p)
		if err == nil && (!fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0) {
			err = errWorkCollision
		}
		var next *os.Root
		if err == nil {
			next, err = cur.OpenRoot(p)
		}
		if owned {
			_ = cur.Close()
		}
		if err != nil {
			return nil, err
		}
		cur, owned = next, true
	}
	return cur, nil
}

// openWorkspaceDir opens workspaces/<id> of the install without following a
// link. Missing → fs.ErrNotExist.
func openWorkspaceDir(home, id string) (*os.Root, error) {
	rel, err := workspace.WorkRel(id)
	if err != nil {
		return nil, err
	}
	homeRoot, err := os.OpenRoot(home)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: open home: %w", err)
	}
	defer homeRoot.Close()
	return openRealDir(homeRoot, path.Dir(rel))
}

// ensureDirs makes every missing folder of rel (rel to root) with mode 0700,
// never through a link, and returns the folders it created, parents first.
// A component that exists as anything but a real folder is errWorkCollision.
func ensureDirs(root *os.Root, rel string) ([]string, error) {
	if rel == "." || rel == "" {
		return nil, nil
	}
	var created []string
	cur := ""
	for _, p := range strings.Split(rel, "/") {
		cur = path.Join(cur, p)
		fi, err := root.Lstat(filepath.FromSlash(cur))
		switch {
		case err == nil && fi.IsDir() && fi.Mode()&fs.ModeSymlink == 0:
			continue
		case err == nil:
			return created, errWorkCollision
		case !errors.Is(err, fs.ErrNotExist):
			return created, err
		}
		if err := root.Mkdir(filepath.FromSlash(cur), 0o700); err != nil {
			if errors.Is(err, fs.ErrExist) {
				return created, errWorkCollision // someone else made it meanwhile: theirs
			}
			return created, err
		}
		created = append(created, cur)
	}
	return created, nil
}

// pathTaken reports whether rel (rel to root) exists or sits below
// something that is not a real folder (kept yours).
func pathTaken(root *os.Root, rel string) (bool, error) {
	parts := strings.Split(rel, "/")
	cur := ""
	for i, p := range parts {
		cur = path.Join(cur, p)
		fi, err := root.Lstat(filepath.FromSlash(cur))
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if i == len(parts)-1 {
			return true, nil
		}
		if !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
			return true, nil
		}
	}
	return true, nil
}

// regularAt reports whether rel is a regular file reached through real
// folders only.
func regularAt(root *os.Root, rel string) (bool, error) {
	dir := path.Dir(rel)
	if dir != "." {
		parts := strings.Split(dir, "/")
		cur := ""
		for _, p := range parts {
			cur = path.Join(cur, p)
			fi, err := root.Lstat(filepath.FromSlash(cur))
			if errors.Is(err, fs.ErrNotExist) {
				return false, nil
			}
			if err != nil {
				return false, err
			}
			if !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
				return false, nil
			}
		}
	}
	fi, err := root.Lstat(filepath.FromSlash(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return fi.Mode().IsRegular(), nil
}

// hashAt returns the sha256 of the regular file rel; ok false when it is
// absent or not a regular file reached through real folders.
func hashAt(root *os.Root, rel string) (string, bool, error) {
	reg, err := regularAt(root, rel)
	if err != nil || !reg {
		return "", false, err
	}
	f, err := root.Open(filepath.FromSlash(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", false, err
	}
	return hex.EncodeToString(h.Sum(nil)), true, nil
}

// createFile writes the payload file f exclusively at f.rel (I9): the bytes
// go to a temp name carrying identity; after the payload reader reached end
// of file (and its integrity check passed) the temp file is linked to its
// final name, which fails when the name exists (never a replace), and the
// temp name is removed. It returns the created folders, the sha256 and
// whether the file was created (false: kept yours).
func createFile(root *os.Root, identity string, f workFile, payload PayloadSource) (dirs []string, sum string, created bool, err error) {
	dirs, err = ensureDirs(root, path.Dir(f.rel))
	if errors.Is(err, errWorkCollision) {
		return dirs, "", false, nil
	}
	if err != nil {
		return dirs, "", false, err
	}
	taken, err := pathTaken(root, f.rel)
	if err != nil || taken {
		return dirs, "", false, err
	}
	tmp := filepath.FromSlash(workTempName(identity, f.rel))
	mode := os.FileMode(0o600)
	if f.exec {
		mode = 0o700 // CA ruling 52: owner-executable, nothing for others
	}
	out, err := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return dirs, "", false, fmt.Errorf("omnpkg: create %s: %w", f.rel, err)
	}
	removeTmp := func() { _ = root.Remove(tmp) } // our own temp name (minted identity)
	sum, err = copyPayload(out, payload, f.pkg)
	if cerr := out.Close(); err == nil && cerr != nil {
		err = fmt.Errorf("omnpkg: write %s: %w", f.rel, cerr)
	}
	if err != nil {
		removeTmp()
		return dirs, "", false, err
	}
	if err := root.Link(tmp, filepath.FromSlash(f.rel)); err != nil {
		removeTmp()
		if errors.Is(err, fs.ErrExist) {
			return dirs, "", false, nil // created by someone else since the check: theirs
		}
		return dirs, "", false, fmt.Errorf("omnpkg: place %s: %w", f.rel, err)
	}
	if err := root.Remove(tmp); err != nil {
		return dirs, sum, true, fmt.Errorf("omnpkg: remove temp of %s: %w", f.rel, err)
	}
	return dirs, sum, true, nil
}

// copyPayload copies the bundle file pkg to w to its end, synced, and
// returns its sha256. The payload reader checks size and hash at end of file
// and on Close; either error fails the copy.
func copyPayload(w *os.File, payload PayloadSource, pkg string) (string, error) {
	rc, err := payload.Open(pkg)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(w, h), rc)
	if cerr := rc.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = w.Sync()
	}
	if err != nil {
		return "", fmt.Errorf("omnpkg: copy %s: %w", pkg, err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ---- plan ----

// planWorkItem plans one file item of element el owned by its workspace: the
// target is the owner's target (TargetOf), add for a new workspace; for an
// existing one replace when the person chose Replace for the owner (Q3 B:
// regular files at the same path are written over, kind_work_overwrite.go),
// else merge, which only adds (Q2 A). The item follows its owner, never
// matched alone (B6R table).
func planWorkItem(h Host, el ManifestElement, set workSet, row ItemRow, preview bool) (JournalItem, ItemRow, error) {
	ws, _, ok := splitOwned(el.SourceID)
	ownerRef := ElementTypeWorkspace + ":" + ws
	if !ok || (el.Owner != "" && el.Owner != ownerRef) {
		return JournalItem{}, ItemRow{}, invalidElement(el, InvalidReasonOwnerPrefix, el.SourceID)
	}
	ref := el.Ref
	if ref == "" {
		ref = el.Type + ":" + el.SourceID
	}
	run := h.Run()
	var target string
	if run.Targets != nil {
		target, ok = run.Targets.TargetOf(ownerRef)
	}
	if !ok || target == "" {
		return JournalItem{}, ItemRow{}, fmt.Errorf("omnpkg: %s: owner %s is not planned", ref, ownerRef)
	}
	if _, err := workspace.WorkRel(target); err != nil {
		return JournalItem{}, ItemRow{}, err
	}
	set = set.withExecutables(ElementExecutables(el))
	identity, err := newWorkIdentity()
	if err != nil {
		return JournalItem{}, ItemRow{}, err
	}
	action := ItemActionAdd
	if workspace.Exists(h.Home(), target) {
		action = ItemActionMerge
		if workOwnerAction(run, ownerRef) == ItemActionReplace {
			action = ItemActionReplace
		}
	}
	var over []workOverwrite
	if action == ItemActionReplace {
		if over, err = planOverwrites(h.Home(), target, set); err != nil {
			return JournalItem{}, ItemRow{}, err
		}
		if err = checkOverwritePaths(ref, set.base, over); err != nil {
			return JournalItem{}, ItemRow{}, err
		}
	}
	it := JournalItem{
		Ref: ref, Kind: el.Type, Target: target, Action: action, State: ItemStatePlanned,
		Phase: PhaseBeforeAgents, Owner: ownerRef, OwnerTarget: target, Identity: identity,
		Fingerprint: workItemFingerprint(set, action, over), Receipts: workReceiptsName(el.Type, ref) + "-" + identity,
		Executable: set.executableRels(),
	}
	if action == ItemActionReplace {
		// CA ruling 66 (never a silent overwrite of an unnamed file): the
		// plan digest binds the overwrite list through the row's target
		// revision, so a file that is taken, or changed, after the preview
		// changes the digest and the apply refuses with plan_digest_mismatch
		// before any write. Same digest as the fingerprint's overwrite part.
		it.TargetRevision = overwriteDigest(over)
	}
	if !preview {
		// W1: the receipt plan is written at Plan time, before the first
		// side effect, as the memory kind does (CA ruling 173 addendum 6).
		// The name carries the minted Identity, so a replan never reads an
		// older plan.
		entries, err := workPlanCandidates(h.Home(), target, set)
		if err != nil {
			return JournalItem{}, ItemRow{}, err
		}
		if err := run.Receipts(&it).Plan(entries); err != nil {
			return JournalItem{}, ItemRow{}, err
		}
	}
	row.Ref, row.Kind, row.SourceID, row.Owner, row.Action = ref, el.Type, el.SourceID, ownerRef, action
	row.WorkspaceID, row.Bytes = target, el.Bytes
	if action != ItemActionAdd {
		taken, err := countTaken(h.Home(), target, set.files)
		if err != nil {
			return JournalItem{}, ItemRow{}, err
		}
		name, _, _ := workspace.LoadTitle(h.Home(), target)
		row.TargetID, row.TargetName = target, name
		if row.Counts == nil {
			row.Counts = map[string]int{}
		}
		kept, added := taken-len(over), len(set.files)-taken
		row.Counts["files_added"], row.Counts["kept_yours"] = added, kept
		detail := strconv.Itoa(added) + " files added, "
		if action == ItemActionReplace {
			row.Counts["files_replaced"] = len(over)
			detail += strconv.Itoa(len(over)) + " replaced, "
			overwriteRows(&row, set.base, overwriteRels(over))
		}
		row.Details = append(row.Details, detail+strconv.Itoa(kept)+" kept yours")
	}
	return it, row, nil
}

// countTaken counts the files of an existing workspace whose path is taken
// now (preview only; Write decides again per file).
func countTaken(home, target string, files []workFile) (int, error) {
	wsRoot, err := openWorkspaceDir(home, target)
	if err != nil {
		return 0, err
	}
	defer wsRoot.Close()
	n := 0
	for _, f := range files {
		taken, err := pathTaken(wsRoot, path.Join("work", f.rel))
		if err != nil {
			return 0, err
		}
		if taken {
			n++
		}
	}
	return n, nil
}

// ---- write ----

// workBatch collects done entries and writes a chunk after at most
// MaxReceiptChunkEntries (W5).
type workBatch struct {
	log     ReceiptLog
	pending []string
	total   int
}

func (b *workBatch) add(e string) error {
	b.pending = append(b.pending, e)
	if len(b.pending) == MaxReceiptChunkEntries {
		return b.flush()
	}
	return nil
}

func (b *workBatch) flush() error {
	if len(b.pending) == 0 {
		return nil
	}
	if err := b.log.Done(b.pending); err != nil {
		return err
	}
	b.total += len(b.pending)
	b.pending = nil
	return nil
}

// writeWorkItem is the one Write of a file item (W2, W5, D6-10).
func writeWorkItem(ctx context.Context, h Host, it *JournalItem, set workSet, payload PayloadSource) (err error) {
	set = set.withExecutableRels(it.Executable)
	if !workSetMatches(set, it) {
		return fmt.Errorf("omnpkg: %s: the payload does not hold the planned files", it.Ref)
	}
	refuse := func() error {
		it.State = ItemStateRefused
		_ = h.Checkpoint(it) // best effort: a refused step owns nothing either way
		return newErr(CodeTargetChanged, "target", it.Target)
	}
	existing := it.Action == ItemActionMerge || it.Action == ItemActionReplace
	if existing && !workspace.Exists(h.Home(), it.Target) {
		return refuse() // the workspace was deleted since the plan
	}
	wsRoot, err := openWorkspaceDir(h.Home(), it.Target)
	if err != nil {
		if existing && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision)) {
			return refuse()
		}
		// add: the workspace item's phase-10 reservation made the folder;
		// without it nothing may be written.
		return fmt.Errorf("omnpkg: %s: workspace folder of %s: %w", it.Ref, it.Target, err)
	}
	defer wsRoot.Close()
	var over map[string]bool
	if it.Action == ItemActionReplace {
		// Before any write: the reviewed overwrite list, then the durable
		// saved copy of the old bytes (CA ruling 66, Q3 B).
		var same bool
		if over, same, err = prepareReplace(h, it, wsRoot, set); err != nil {
			return err
		}
		if !same {
			return refuse()
		}
	}

	log := h.Run().Receipts(it)
	it.State = ItemStateApplying
	if err = h.Checkpoint(it); err != nil {
		return err
	}
	batch := &workBatch{log: log}
	defer func() {
		// Additions that succeeded are recorded even when a later one fails
		// (a chunk is proof); a chunk that cannot be written leaves them
		// unrecorded, kept and reported on undo (W5).
		if ferr := batch.flush(); err == nil {
			err = ferr
		}
		if err == nil {
			// The typed result record, before the written checkpoint: a
			// crash before it leaves no record and Result errors (CA ruling 121).
			err = recordWorkResult(h, it, set)
		}
		if err == nil {
			it.State = ItemStateWritten
			if batch.total == 0 {
				it.State = ItemStateUnchanged
			}
			err = h.Checkpoint(it)
		}
	}()

	workDirs, err := ensureDirs(wsRoot, "work")
	if errors.Is(err, errWorkCollision) {
		return newErr(CodeTargetChanged, "target", it.Target, "reason", "work folder is not a folder")
	}
	if err != nil {
		return err
	}
	if len(workDirs) > 0 {
		if err = batch.add(workEntry(workEntryDir, "", workFolderSelf)); err != nil {
			return err
		}
	}
	work, err := openRealDir(wsRoot, "work")
	if err != nil {
		return err
	}
	defer work.Close()
	recordDirs := func(dirs []string) error {
		for _, d := range dirs {
			if err := batch.add(workEntry(workEntryDir, "", d)); err != nil {
				return err
			}
		}
		return nil
	}
	for _, d := range set.dirs {
		dirs, derr := ensureDirs(work, d)
		if rerr := recordDirs(dirs); rerr != nil {
			return rerr
		}
		if derr != nil && !errors.Is(derr, errWorkCollision) {
			return derr
		}
	}
	for _, f := range set.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if over[f.rel] {
			sum, replaced, rerr := replaceFile(work, it.Identity, f, payload)
			if replaced {
				if berr := batch.add(workEntry(workEntryOverwrite, sum, f.rel)); berr != nil {
					return berr
				}
			}
			if rerr != nil {
				return rerr
			}
			continue
		}
		dirs, sum, created, ferr := createFile(work, it.Identity, f, payload)
		if rerr := recordDirs(dirs); rerr != nil {
			return rerr
		}
		if created {
			if rerr := batch.add(workEntry(workEntryFile, sum, f.rel)); rerr != nil {
				return rerr
			}
		}
		if ferr != nil {
			return ferr
		}
	}
	return nil
}

// workPlanCandidates opens the target's folder at Plan time for
// workCandidates; a folder that is not there yet (add) or not a real folder
// (refused at Write) has no path taken.
func workPlanCandidates(home, target string, set workSet) ([]string, error) {
	wsRoot, err := openWorkspaceDir(home, target)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision) {
		return workCandidates(nil, set), nil
	}
	if err != nil {
		return nil, err
	}
	defer wsRoot.Close()
	return workCandidates(wsRoot, set), nil
}

// workCandidates is the plan of the ReceiptLog (W1, W5): the folders and
// files not present when the item is planned. Candidates, never proof. A nil
// wsRoot has no path taken.
func workCandidates(wsRoot *os.Root, set workSet) []string {
	free := func(rel string) bool {
		if wsRoot == nil {
			return true
		}
		taken, err := pathTaken(wsRoot, path.Join("work", rel))
		return err == nil && !taken
	}
	var out []string
	for _, d := range set.dirs {
		if free(d) {
			out = append(out, workEntry(workEntryDir, "", d))
		}
	}
	for _, f := range set.files {
		if free(f.rel) {
			out = append(out, workEntry(workEntryFile, "", f.rel))
		}
	}
	return out
}

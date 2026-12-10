package omnpkg

// kind_memory_import.go — the memory kind, import side (epic #1094 landing 1,
// slice B5, spec-b5-memory.md B5-13 to B5-18, B5-27, B5-28, B5-RM). Writer:
// BE5 only. The type, Info, the D5-1 path builders (memoryOwnerDir,
// memoryPackagePath, memoryRoomPath, memoryPartOf, memoryNoteID,
// memorySummaryAgent, memoryRef) and the name patterns live in
// kind_memory.go (BE2) and are read, never changed, here. The no-follow
// folder and hash helpers (openRealDir, ensureDirs, pathTaken, regularAt,
// hashAt, removeIfEmpty, newWorkIdentity) are the work-files kind's
// (kind_work_import.go, kind_work_undo.go, BE4), reused, never changed.
//
// One rule for an added and an existing owner: every file is created under an
// identity-named temporary name (O_EXCL, 0600), synced, hard-linked to its
// final name (which fails when the name exists: never a replace) and
// receipted in a done chunk of at most MaxReceiptChunkEntries AFTER the links
// succeeded; a temporary name is removed only after the chunk that covers its
// file exists. Undo removes only what a done entry names, or a final name that
// is the same file as its own identity-named temporary (only this import's
// Root.Link makes that). No name, no content and no equality ever decides a
// removal (base P4, B5-RM-03); what cannot be proven stays and is listed
// (L-O, L-W).
//
// Receipt entries (opaque to the ReceiptLog, B5-C4):
//   - plan:  "<package path>\t<bundle sha256>\t<written sha256>\t<temp rel>\t<target rel>"
//     (rels are relative to the room .omnipus/; the written hash is of the
//     bytes after the B5-15 rewrite);
//   - done:  the room path ("<target rel>", CA ruling 74) of each linked
//     file, and "refused:<temp name>"
//     for a refused exclusive create (B5-14);
//   - the item's second log "<receipts>-dirs" lists, relative to the owner
//     home, the folders this import created (".omnipus", ".omnipus/retros/<date>"),
//     so undo can remove the empty ones it made and nothing else.

import (
	"bytes"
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

	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	memoryTmpPrefix     = ".import-"
	memoryTmpSuffix     = ".tmp"
	memoryRefusedPrefix = "refused:"
	// memoryPartPrefix starts a footprint part (U2f): memory:<owner type>:<target>/<rel>.
	memoryPartPrefix = "memory:"
	memoryIndexDir   = ".index"
	memoryCounters   = "counters.jsonl"
	// memoryKeptShown caps the paths in memory_kept_yours (B5-RM-02).
	memoryKeptShown = 50
	// memoryChangedShown caps the paths in a Changed reason.
	memoryChangedShown = 10
	// WarnMemoryKeptYours lists the files a merge kept as they are here.
	WarnMemoryKeptYours = "memory_kept_yours"
	// memoryCountKept is the counts key of "kept as they are here" (the same
	// key as the work-files row; CA to confirm).
	memoryCountKept = "kept_yours"
	// memoryUnverifiedPrefix marks a Pending entry of a memory item whose
	// receipts could not be read (B5-RM-03(3)); kept unproven temporaries go
	// through h.Run().KeepUnverified instead (CA ruling 123).
	memoryUnverifiedPrefix = "unverified:"
	// memoryNotAFolder and memoryNotAFile are the part hashes of a room entry
	// that is no regular file (never equal to a SHA-256).
	memoryNotAFolder = "not-a-folder"
	memoryNotAFile   = "not-a-file"
)

// memoryCountKeys are the counts of a memory row (B5-06, B5-13), by part.
var memoryCountKeys = map[memoryPart]string{
	memoryPartNote:    "notes",
	memoryPartRetro:   "retrospectives",
	memoryPartSummary: "summaries",
}

// memoryTrees are the room folders whose regular files are memory parts
// (B5-28); .index/ and counters.jsonl are derived and never parts.
var memoryTrees = []string{memoryNotesDir, memoryRetrosDir, memoryCarryDir}

// memoryFile is one planned file of a memory item.
type memoryFile struct {
	n         int    // 1-based number in plan order
	pkg       string // bundle package path
	rel       string // target path relative to the room (after renaming)
	tmp       string // temporary name relative to the room
	part      memoryPart
	bundleSum string // sha256 of the bundle bytes
	writeSum  string // sha256 of the bytes written (after the B5-15 rewrite)
}

func (f memoryFile) entry() string {
	return strings.Join([]string{f.pkg, f.bundleSum, f.writeSum, f.tmp, f.rel}, "\t")
}

func parseMemoryEntry(e string) (memoryFile, error) {
	p := strings.Split(e, "\t")
	if len(p) != 5 || p[0] == "" || p[3] == "" || p[4] == "" {
		return memoryFile{}, errors.New("omnpkg: memory: unreadable receipt plan entry")
	}
	f := memoryFile{pkg: p[0], bundleSum: p[1], writeSum: p[2], tmp: p[3], rel: p[4]}
	n, ok := memoryTmpNumber(path.Base(f.tmp))
	if !ok {
		return memoryFile{}, errors.New("omnpkg: memory: unreadable temporary name in the receipt plan")
	}
	f.n = n
	return f, nil
}

// memoryTmpName is the temporary name of file n: .import-<Identity>-<n>.tmp in
// the folder of its final name (B5-14); it never ends in .md.
func memoryTmpName(identity string, n int, rel string) string {
	return path.Join(path.Dir(rel), memoryTmpPrefix+identity+"-"+strconv.Itoa(n)+memoryTmpSuffix)
}

// memoryTmpNumber reads n from a temporary base name.
func memoryTmpNumber(base string) (int, bool) {
	rest, ok := strings.CutPrefix(base, memoryTmpPrefix)
	if !ok {
		return 0, false
	}
	rest, ok = strings.CutSuffix(rest, memoryTmpSuffix)
	if !ok {
		return 0, false
	}
	i := strings.LastIndexByte(rest, '-')
	if i < 0 {
		return 0, false
	}
	n, err := strconv.Atoi(rest[i+1:])
	return n, err == nil && n > 0
}

func memorySHA(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// memoryPartName is the one name of a memory footprint part (U2f; lead Q4 A:
// the agent and workspace footprints call it, so both sides name a note the
// same way): memory:<owner type>:<owner target>/<room-relative path>.
func memoryPartName(ownerType, target, rel string) string {
	return memoryPartScope(ownerType, target) + rel
}

// memoryPartScope is the CheckUndoParts scope of every memory part of an owner.
func memoryPartScope(ownerType, target string) string {
	return memoryPartPrefix + ownerType + ":" + target + "/"
}

// memoryFingerprint is the SHA-256 of the sorted "<rel>\t<sha256>" lines.
func memoryFingerprint(lines map[string]string) string {
	keys := make([]string, 0, len(lines))
	for k := range lines {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	for _, k := range keys {
		fmt.Fprintf(h, "%s\t%s\n", k, lines[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// splitOwnerRef reads "<type>:<id>" of an agent or workspace owner.
func splitOwnerRef(ref string) (ElementRef, bool) {
	t, id, ok := strings.Cut(ref, ":")
	if !ok || id == "" || (t != ElementTypeAgent && t != ElementTypeWorkspace) {
		return ElementRef{}, false
	}
	return ElementRef{Type: t, ID: id}, true
}

// ---- the B5-15 rewrite ----

// memoryRewriteNote rewrites a note's front matter byte for byte (B5-15): only
// a top-level author: line (an agent source ID of this bundle becomes its new
// or target ID, any other non-empty value becomes "imported") and the born_in:
// line (always written as born_in: "", the spec form) change, each keeping
// its line ending; every other byte stays. It returns the new bytes and the note's id.
func memoryRewriteNote(raw []byte, targets TargetLookup) ([]byte, string, error) {
	lines := bytes.SplitAfter(raw, []byte("\n"))
	if len(lines) == 0 || strings.TrimRight(string(lines[0]), "\r\n") != "---" {
		return nil, "", errors.New("no front matter")
	}
	var out bytes.Buffer
	out.Write(lines[0])
	id, closed := "", false
	for i := 1; i < len(lines); i++ {
		line := string(lines[i])
		body := strings.TrimRight(line, "\r\n")
		if closed {
			out.WriteString(line)
			continue
		}
		if body == "---" {
			closed = true
			out.WriteString(line)
			continue
		}
		ending := line[len(body):]
		key, value, isKey := strings.Cut(body, ":")
		if !isKey || key != strings.TrimSpace(key) {
			out.WriteString(line) // a list item or continuation (tags block): kept
			continue
		}
		v := memoryUnquote(strings.TrimSpace(value))
		switch key {
		case "id":
			id = v
		case "author":
			if v != "" {
				mapped := "imported"
				if targets != nil {
					if t, ok := targets.TargetOf(ElementTypeAgent + ":" + v); ok && t != "" {
						mapped = t
					}
				}
				line = "author: " + mapped + ending
			}
		case "born_in":
			line = `born_in: ""` + ending
		}
		out.WriteString(line)
	}
	if !closed {
		return nil, "", errors.New("front matter not closed")
	}
	return out.Bytes(), id, nil
}

func memoryUnquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

// memoryFileBytes reads f's bundle bytes to their end (the payload reader's
// size and hash check runs there, B5-11), and returns the bytes to write:
// a note rewritten (B5-15) and checked to keep its id, anything else as is.
func memoryFileBytes(payload PayloadSource, f memoryFile, targets TargetLookup) ([]byte, error) {
	rc, err := payload.Open(f.pkg)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: memory: open %s: %w", f.pkg, err)
	}
	raw, err := io.ReadAll(io.LimitReader(rc, CapMemoryFileBytes+1))
	if cerr := rc.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("omnpkg: memory: read %s: %w", f.pkg, err)
	}
	if int64(len(raw)) > CapMemoryFileBytes {
		return nil, newErr(CodePackageTooLarge, "file", f.pkg)
	}
	if f.part != memoryPartNote {
		return raw, nil
	}
	out, id, err := memoryRewriteNote(raw, targets)
	if err != nil || id != memoryNoteID(f.rel) {
		return nil, newErr(CodeInvalidElement, "element_type", ElementTypeAgentMemory, "file", f.pkg)
	}
	return out, nil
}

// ---- owner home and room ----

// memoryOwnerHomeDir is the owner's home folder on this install: an agent's
// home (Host.AgentHomeDir, custom homes honoured; a pending or unknown agent
// has the default agents/<target>, M2) or workspaces/<target> (B5-14).
func memoryOwnerHomeDir(h Host, ownerType, target string) (string, error) {
	if ok, _ := SafeFileName(target); !ok {
		return "", fmt.Errorf("omnpkg: memory: unsafe owner target %q", target)
	}
	if ownerType == ElementTypeWorkspace {
		return filepath.Join(h.Home(), "workspaces", target), nil
	}
	dir, err := h.AgentHomeDir(target)
	if err == nil {
		return dir, nil
	}
	if CodeOf(err) == CodeAgentNotFound {
		return filepath.Join(h.Home(), "agents", target), nil
	}
	return "", err
}

// memoryOwnerMatched reports whether the owner's planned target already
// exists here: a matched owner (replace or merge) targets an existing agent
// or workspace, an added one a fresh ID that does not exist yet. An agent
// exists when its stored record does (AgentHomeDir answers for any valid ID).
func memoryOwnerMatched(h Host, ownerType, target string) (bool, error) {
	if ownerType == ElementTypeWorkspace {
		return workspace.Exists(h.Home(), target), nil
	}
	if _, err := h.AgentRecord(target); err != nil {
		if CodeOf(err) == CodeAgentNotFound {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// openMemoryOwnerHome opens the owner home as a root without following a
// link below $OMNIPUS_HOME; create makes the missing folders 0700 (an added
// owner's home). Missing → fs.ErrNotExist.
func openMemoryOwnerHome(h Host, ownerType, target string, create bool) (*os.Root, error) {
	dir, err := memoryOwnerHomeDir(h, ownerType, target)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(h.Home(), dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return os.OpenRoot(dir) // a custom agent home outside $OMNIPUS_HOME (trusted record)
	}
	home, err := os.OpenRoot(h.Home())
	if err != nil {
		return nil, fmt.Errorf("omnpkg: memory: open home: %w", err)
	}
	defer home.Close()
	rel = filepath.ToSlash(rel)
	if create {
		if _, err := ensureDirs(home, rel); err != nil {
			return nil, err
		}
	}
	return openRealDir(home, rel)
}

func memoryItemOwner(it JournalItem) (ElementRef, string, error) {
	owner, ok := splitOwnerRef(it.Owner)
	if !ok {
		return ElementRef{}, "", fmt.Errorf("omnpkg: %s: memory item without an agent or workspace owner", it.Ref)
	}
	target := it.OwnerTarget
	if target == "" {
		target = it.Target
	}
	if target == "" {
		return ElementRef{}, "", fmt.Errorf("omnpkg: %s: memory item without an owner target", it.Ref)
	}
	return owner, target, nil
}

// openMemoryRoom opens the item's target room for reading; nil when the owner
// home or the room is gone or is not a real folder.
func openMemoryRoom(h Host, ownerType, target string) (*os.Root, func(), error) {
	home, err := openMemoryOwnerHome(h, ownerType, target, false)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision) {
		return nil, func() {}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	room, err := openRealDir(home, memoryRoomDir)
	_ = home.Close()
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision) {
		return nil, func() {}, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return room, func() { _ = room.Close() }, nil
}

// memoryReceiptsName is the item's ReceiptLog base name: one safe segment,
// unique per plan (the Identity), so a second plan never meets the first's
// immutable files.
func memoryReceiptsName(ref, identity string) string {
	sum := sha256.Sum256([]byte(ref))
	return ElementTypeAgentMemory + "-" + hex.EncodeToString(sum[:8]) + "-" + identity
}

func memoryDirsLog(h Host, it *JournalItem) ReceiptLog {
	return receiptLog{store: h.Run().Private, base: it.Receipts + "-dirs"}
}

// ---- plan ----

// Plan plans each memory element (B5-13, B5-14 W1, B5-15, B5-26, B5-RM-01):
// the owner's action decides add or merge, every file is read to its end and
// its written bytes hashed, summaries are renamed to the new agent ID, and the
// receipt plan is written (apply only, never on a preview). Nothing else is
// written.
func (memoryKind) Plan(_ context.Context, h Host, els []ManifestElement, payload PayloadSource, preview bool) (KindPlan, error) {
	var kp KindPlan
	for _, el := range els {
		if el.Type != ElementTypeAgentMemory {
			continue
		}
		it, row, err := planMemoryElement(h, el, payload, preview)
		if err != nil {
			return KindPlan{}, err
		}
		kp.Items = append(kp.Items, it)
		kp.Rows = append(kp.Rows, row)
	}
	return kp, nil
}

func planMemoryElement(h Host, el ManifestElement, payload PayloadSource, preview bool) (JournalItem, ItemRow, error) {
	ownerText := el.Owner
	if ownerText == "" {
		ownerText = el.SourceID
	}
	owner, ok := splitOwnerRef(ownerText)
	if !ok {
		return JournalItem{}, ItemRow{}, newErr(CodeManifestMismatch, "reason", "owner_mismatch", "element", el.Ref)
	}
	ownerRef := refText(owner)
	ref := el.Ref
	if ref == "" {
		ref = refText(memoryRef(owner))
	}
	run := h.Run()
	var target string
	if run.Targets != nil {
		target, ok = run.Targets.TargetOf(ownerRef)
	}
	if !ok || target == "" {
		return JournalItem{}, ItemRow{}, fmt.Errorf("omnpkg: %s: owner %s is not planned", ref, ownerRef)
	}
	// B5-RM-01: memory follows its owner's resolved action (explicit decision
	// first, else the mode, CA ruling 180 item 1); a matched owner replaced
	// or merged gives merge for both modes, an added owner (fresh target)
	// gives add.
	action := ItemActionAdd
	matched, err := memoryOwnerMatched(h, owner.Type, target)
	if err != nil {
		return JournalItem{}, ItemRow{}, err
	}
	if a := ownerAction(run, ownerRef); matched && (a == ItemActionReplace || a == ItemActionMerge) {
		action = ItemActionMerge
	}
	identity, err := newWorkIdentity()
	if err != nil {
		return JournalItem{}, ItemRow{}, err
	}
	files, err := memoryPlanFiles(el, owner, ref, identity, payload, run.Targets)
	if err != nil {
		return JournalItem{}, ItemRow{}, err
	}
	var kept []string
	if action == ItemActionMerge {
		if kept, err = memoryKeptNow(h, owner.Type, target, files); err != nil {
			return JournalItem{}, ItemRow{}, err
		}
	}
	lines := map[string]string{}
	for _, f := range files {
		lines[f.rel] = f.writeSum
	}
	it := JournalItem{
		Ref: ref, Kind: ElementTypeAgentMemory, Target: target, Action: action, State: ItemStatePlanned,
		Phase: PhaseAgentsPending, Owner: ownerRef, OwnerTarget: target, Identity: identity,
		Fingerprint: memoryFingerprint(lines), Receipts: memoryReceiptsName(ref, identity),
	}
	if !preview {
		entries := make([]string, 0, len(files))
		for _, f := range files {
			entries = append(entries, f.entry())
		}
		if err := run.Receipts(&it).Plan(entries); err != nil {
			return JournalItem{}, ItemRow{}, err
		}
	}
	return it, memoryPlanRow(el, ref, ownerRef, target, action, files, kept), nil
}

// memoryPlanFiles reads and classifies every file of el (D5-1 layout, B5-11
// apply re-check), renames summaries and hashes the bytes to write, in the
// order notes, retrospectives, summaries, each by path.
func memoryPlanFiles(el ManifestElement, owner ElementRef, ref, identity string, payload PayloadSource, targets TargetLookup) ([]memoryFile, error) {
	files := make([]memoryFile, 0, len(el.Files))
	for _, pkg := range el.Files {
		fileOwner, rel, ok := memoryRoomPath(pkg)
		part, partOK := memoryPartOf(owner.Type, rel)
		if !ok || fileOwner != owner || !partOK {
			return nil, newErr(CodeUnsafePath, "file", pkg)
		}
		f := memoryFile{pkg: pkg, rel: rel, part: part}
		if part == memoryPartSummary {
			var newID string
			if targets != nil {
				newID, ok = targets.TargetOf(ElementTypeAgent + ":" + memorySummaryAgent(rel))
			}
			if !ok || newID == "" {
				return nil, newErr(CodeInvalidElement, "element_type", ElementTypeAgentMemory, "element", ref, "file", pkg)
			}
			f.rel = memoryCarryDir + "/" + newID + memoryNoteSuffix
		}
		files = append(files, f)
	}
	sort.Slice(files, func(i, j int) bool {
		if files[i].part != files[j].part {
			return files[i].part < files[j].part
		}
		return files[i].rel < files[j].rel
	})
	for i := range files {
		f := &files[i]
		rc, err := payload.Open(f.pkg)
		if err != nil {
			return nil, fmt.Errorf("omnpkg: memory: open %s: %w", f.pkg, err)
		}
		raw, err := io.ReadAll(io.LimitReader(rc, CapMemoryFileBytes+1))
		if cerr := rc.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, fmt.Errorf("omnpkg: memory: read %s: %w", f.pkg, err)
		}
		f.n, f.bundleSum = i+1, memorySHA(raw)
		f.tmp = memoryTmpName(identity, f.n, f.rel)
		out, err := memoryFileBytes(memoryOneFile{f.pkg: raw}, *f, targets)
		if err != nil {
			return nil, err
		}
		f.writeSum = memorySHA(out)
	}
	return files, nil
}

// memoryOneFile serves bytes already read through memoryFileBytes.
type memoryOneFile map[string][]byte

func (m memoryOneFile) Open(p string) (io.ReadCloser, error) {
	raw, ok := m[p]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(raw)), nil
}
func (m memoryOneFile) Size(p string) (int64, bool) { raw, ok := m[p]; return int64(len(raw)), ok }
func (m memoryOneFile) Paths() []string {
	out := make([]string, 0, len(m))
	for p := range m {
		out = append(out, p)
	}
	return out
}

// memoryKeptNow lists the file keys present in the target room now (preview
// only; Write decides again per file, B5-RM-01).
func memoryKeptNow(h Host, ownerType, target string, files []memoryFile) ([]string, error) {
	room, closeRoom, err := openMemoryRoom(h, ownerType, target)
	if err != nil || room == nil {
		return nil, err
	}
	defer closeRoom()
	var kept []string
	for _, f := range files {
		taken, err := pathTaken(room, f.rel)
		if err != nil {
			return nil, err
		}
		if taken {
			kept = append(kept, f.rel)
		}
	}
	return kept, nil
}

// memoryPlanRow is the preview row (B5-13); on a merge its details count the
// files present here. The memory_kept_yours list is a result warning only
// (B5-RM-02, ruling 67), never a preview warning.
func memoryPlanRow(el ManifestElement, ref, ownerRef, target, action string, files []memoryFile, kept []string) ItemRow {
	keptSet := map[string]bool{}
	for _, k := range kept {
		keptSet[k] = true
	}
	counts := map[string]int{"notes": 0, "retrospectives": 0, "summaries": 0}
	for _, f := range files {
		if !keptSet[f.rel] {
			counts[memoryCountKeys[f.part]]++
		}
	}
	row := ItemRow{
		Ref: ref, Kind: ElementTypeAgentMemory, KindLabel: "Memory", SourceID: el.SourceID, Name: "Memory",
		Action: action, Owner: ownerRef, Bytes: el.Bytes, FileCount: len(files), Counts: counts,
	}
	added := memoryCountsText(counts)
	if action == ItemActionMerge {
		counts[memoryCountKept] = len(kept)
		row.TargetID = target
		row.Details = []string{"Will be added: " + added + ". Kept as they are here: " + strconv.Itoa(len(kept)) + "."}
	} else {
		row.Details = []string{"Will be added: " + added + "."}
	}
	return row
}

// memoryCountsText is the {counts} of the preview and result rows (Screen
// text): singular for 1, zero parts left out, "nothing" when all are zero.
func memoryCountsText(c map[string]int) string {
	parts := []struct {
		key, one, many string
	}{
		{"notes", "saved note", "saved notes"},
		{"retrospectives", "retrospective", "retrospectives"},
		{"summaries", "end-of-chat summary", "end-of-chat summaries"},
	}
	var out []string
	for _, p := range parts {
		switch n := c[p.key]; n {
		case 0:
		case 1:
			out = append(out, "1 "+p.one)
		default:
			out = append(out, strconv.Itoa(n)+" "+p.many)
		}
	}
	if len(out) == 0 {
		return "nothing"
	}
	return strings.Join(out, ", ")
}

// memoryKeptWarning is the memory_kept_yours result warning: paths only, at
// most 50 (rulings 66 and 67), with "and N more" for the rest.
func memoryKeptWarning(ref string, kept []string) *Warning {
	if len(kept) == 0 {
		return nil
	}
	shown := kept
	msg := strconv.Itoa(len(kept)) + " memory files were already here, so they were kept as they are."
	if len(shown) > memoryKeptShown {
		shown = shown[:memoryKeptShown]
		msg += " … and " + strconv.Itoa(len(kept)-memoryKeptShown) + " more."
	}
	return &Warning{Code: WarnMemoryKeptYours, Ref: ref, Items: append([]string(nil), shown...), Message: msg}
}

// Result is the ruling-67 result row of one memory item, called once after
// the commit point. It reads only the write evidence of the item (the
// receipt plan and done chunks), never the live room: counts are the files
// this import linked, by part; every planned file without a done entry was
// kept (present here, or won by a file created during the import,
// B5-RM-02 and S-22) and is counted as kept_yours and listed in
// memory_kept_yours. Memory never overwrites (B5-RM-01), so the row never
// carries an overwrite.
func (memoryKind) Result(_ context.Context, h Host, it JournalItem) (ItemRow, []Warning, error) {
	files, err := memoryPlanned(h, &it)
	if err != nil {
		return ItemRow{}, nil, err
	}
	var done []string
	if it.State != ItemStateUnchanged {
		if done, err = h.Run().Receipts(&it).Completed(); err != nil {
			return ItemRow{}, nil, err
		}
	}
	doneSet := map[string]bool{}
	for _, d := range done {
		doneSet[d] = true
	}
	counts := map[string]int{"notes": 0, "retrospectives": 0, "summaries": 0}
	var kept []string
	written := 0
	for _, f := range files {
		if doneSet[f.rel] {
			counts[memoryCountKeys[f.part]]++
			written++
			continue
		}
		kept = append(kept, f.rel)
	}
	row := ItemRow{
		Ref: it.Ref, Kind: ElementTypeAgentMemory, KindLabel: "Memory", Name: "Memory",
		Action: it.Action, Owner: it.Owner, FileCount: written, Counts: counts,
	}
	added := "Added: " + memoryCountsText(counts) + "."
	if it.Action == ItemActionMerge || len(kept) > 0 {
		// An add item creates its room, so it keeps a file only when a
		// person made one there during the import (S-22).
		counts[memoryCountKept] = len(kept)
		added += " Kept as they were here: " + strconv.Itoa(len(kept)) + "."
	}
	if it.Action == ItemActionMerge {
		row.TargetID = it.OwnerTarget
	}
	row.Details = []string{added}
	var warns []Warning
	if w := memoryKeptWarning(it.Ref, kept); w != nil {
		warns = append(warns, *w)
	}
	return row, warns, nil
}

// ---- write ----

// memoryPlanned reads the item's receipt plan.
func memoryPlanned(h Host, it *JournalItem) ([]memoryFile, error) {
	entries, err := h.Run().Receipts(it).Planned()
	if err != nil {
		return nil, err
	}
	files := make([]memoryFile, 0, len(entries))
	for _, e := range entries {
		f, err := parseMemoryEntry(e)
		if err != nil {
			return nil, err
		}
		part, ok := memoryPartOfTarget(f.rel)
		if !ok {
			return nil, fmt.Errorf("omnpkg: %s: planned path outside the memory layout", it.Ref)
		}
		f.part = part
		files = append(files, f)
	}
	return files, nil
}

// memoryPartOfTarget classifies a target rel by its first folder.
func memoryPartOfTarget(rel string) (memoryPart, bool) {
	switch strings.SplitN(rel, "/", 2)[0] {
	case memoryNotesDir:
		return memoryPartNote, true
	case memoryRetrosDir:
		return memoryPartRetro, true
	case memoryCarryDir:
		return memoryPartSummary, true
	}
	return 0, false
}

// memoryWriteRun is one Write: the done batch, the folders log and the
// temporary names waiting for their covering chunk.
type memoryWriteRun struct {
	log, dirs   ReceiptLog
	room        *os.Root
	pending     []string // room paths linked (ruling 74), not yet in a chunk
	pendingTmps []string // their temporary names
	total       int
}

// flush writes the pending done chunk (W5), then removes the temporary names
// it covers (B5-14(4): never before).
func (w *memoryWriteRun) flush() error {
	if len(w.pending) == 0 {
		return nil
	}
	if err := w.log.Done(w.pending); err != nil {
		return err
	}
	w.total += len(w.pending)
	tmps := w.pendingTmps
	w.pending, w.pendingTmps = nil, nil
	for _, t := range tmps {
		if err := w.room.Remove(filepath.FromSlash(t)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("omnpkg: memory: remove temporary %s: %w", t, err)
		}
	}
	return nil
}

func (w *memoryWriteRun) recordDirs(prefix string, dirs []string) error {
	for len(dirs) > 0 {
		n := min(len(dirs), MaxReceiptChunkEntries)
		chunk := make([]string, n)
		for i := range chunk {
			chunk[i] = path.Join(prefix, dirs[i])
		}
		if err := w.dirs.Done(chunk); err != nil {
			return err
		}
		dirs = dirs[n:]
	}
	return nil
}

// Write is the phase-20 step of one memory item (B5-14, B5-15, B5-RM-02).
func (memoryKind) Write(ctx context.Context, h Host, it *JournalItem, payload PayloadSource) (err error) {
	owner, target, err := memoryItemOwner(*it)
	if err != nil {
		return err
	}
	files, err := memoryPlanned(h, it)
	if err != nil {
		return err
	}
	lines := map[string]string{}
	for _, f := range files {
		lines[f.rel] = f.writeSum
	}
	if files == nil || memoryFingerprint(lines) != it.Fingerprint {
		return fmt.Errorf("omnpkg: %s: the receipt plan does not hold the planned files", it.Ref)
	}
	// A merged owner must still exist (else target_changed), but its home
	// folder may not exist yet: a workspace or agent made without files has
	// only its record, so the folders are made as for an added owner (CA
	// ruling 180 item 1, the Write path).
	create := it.Action == ItemActionAdd
	if it.Action == ItemActionMerge {
		matched, merr := memoryOwnerMatched(h, owner.Type, target)
		if merr != nil {
			return fmt.Errorf("omnpkg: %s: owner: %w", it.Ref, merr)
		}
		if !matched {
			it.State = ItemStateRefused
			_ = h.Checkpoint(it) // best effort: a refused step owns nothing either way
			return newErr(CodeTargetChanged, "target", target)
		}
		create = true
	}
	home, err := openMemoryOwnerHome(h, owner.Type, target, create)
	if err != nil {
		if it.Action == ItemActionMerge && (errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision)) {
			it.State = ItemStateRefused
			_ = h.Checkpoint(it) // best effort: a refused step owns nothing either way
			return newErr(CodeTargetChanged, "target", target)
		}
		return fmt.Errorf("omnpkg: %s: owner home: %w", it.Ref, err)
	}
	defer home.Close()
	w := &memoryWriteRun{log: h.Run().Receipts(it), dirs: memoryDirsLog(h, it)}
	it.State = ItemStateApplying
	if err = h.Checkpoint(it); err != nil {
		return err
	}
	roomDirs, err := ensureDirs(home, memoryRoomDir)
	if rerr := w.recordDirs(".", roomDirs); err == nil {
		err = rerr
	}
	if err != nil {
		return fmt.Errorf("omnpkg: %s: memory room: %w", it.Ref, err)
	}
	if w.room, err = openRealDir(home, memoryRoomDir); err != nil {
		return err
	}
	defer w.room.Close()
	defer func() {
		// Links that succeeded are recorded even when a later step fails (a
		// chunk is proof); a chunk that cannot be written leaves them to the
		// same-file rule of undo.
		if ferr := w.flush(); err == nil {
			err = ferr
		}
		if err == nil {
			err = memoryFinishWrite(h, it, files, w.total)
		}
	}()
	for _, f := range files {
		if err = ctx.Err(); err != nil {
			return err
		}
		if err = memoryWriteOne(h, it, w, f, payload); err != nil {
			return err
		}
	}
	return nil
}

// errMemoryRefused is the step failure of a refused exclusive create (B5-14).
var errMemoryRefused = errors.New("omnpkg: memory: a planned temporary name is taken")

// memoryWriteOne creates one file exclusively (B5-14 steps 1 to 3).
func memoryWriteOne(h Host, it *JournalItem, w *memoryWriteRun, f memoryFile, payload PayloadSource) error {
	dirs, err := ensureDirs(w.room, path.Dir(f.rel))
	if rerr := w.recordDirs(memoryRoomDir, dirs); rerr != nil {
		return rerr
	}
	if errors.Is(err, errWorkCollision) {
		return nil // a folder of the path is something else here: kept yours
	}
	if err != nil {
		return err
	}
	if taken, terr := pathTaken(w.room, f.rel); terr != nil || taken {
		return terr // present: never written, never compared (B5-RM-02)
	}
	raw, err := memoryFileBytes(payload, f, h.Run().Targets)
	if err != nil {
		return err
	}
	if memorySHA(raw) != f.writeSum {
		return newErr(CodePayloadChanged, "file", f.pkg)
	}
	tmp := filepath.FromSlash(f.tmp)
	out, err := w.room.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return memoryRefuse(h, it, w, f)
	}
	if err != nil {
		return fmt.Errorf("omnpkg: memory: create %s: %w", f.tmp, err)
	}
	_, err = out.Write(raw)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = w.room.Remove(tmp) // made exclusively by this call a moment ago
		return fmt.Errorf("omnpkg: memory: write %s: %w", f.rel, err)
	}
	if err := w.room.Link(tmp, filepath.FromSlash(f.rel)); err != nil {
		_ = w.room.Remove(tmp)
		if errors.Is(err, fs.ErrExist) {
			return nil // created by someone else since the check: theirs, not recorded
		}
		return fmt.Errorf("omnpkg: memory: place %s: %w", f.rel, err) // no fallback (B5-14)
	}
	w.pending = append(w.pending, f.rel)
	w.pendingTmps = append(w.pendingTmps, f.tmp)
	if len(w.pending) == MaxReceiptChunkEntries {
		return w.flush()
	}
	return nil
}

// memoryRefuse makes a refused exclusive create durable (B5-14): the links so
// far in their done chunk first, then one chunk "refused:<temp name>"; the
// item is refused only when nothing was added; then the step fails. A
// refused item is never undone (undoable), so its occupied name is listed
// here, room-relative in Unverified and saved by the same checkpoint, with
// the undo path's rules (CA ruling 131, B5-14); an applying item's name is
// listed by its Undo through KeepUnverified.
func memoryRefuse(h Host, it *JournalItem, w *memoryWriteRun, f memoryFile) error {
	if err := w.flush(); err != nil {
		return err
	}
	if err := w.log.Done([]string{memoryRefusedPrefix + path.Base(f.tmp)}); err != nil {
		return err
	}
	if w.total == 0 {
		if _, err := unverifiedEntryBase(*it); err != nil {
			return fmt.Errorf("omnpkg: %s: list refused name %s: %w", it.Ref, f.tmp, err)
		}
		if !safeUnverifiedPath(f.tmp) {
			return fmt.Errorf("omnpkg: %s: %w: %q", it.Ref, ErrUnsafeUnverifiedPath, f.tmp)
		}
		it.State = ItemStateRefused
		if n := sort.SearchStrings(it.Unverified, f.tmp); n == len(it.Unverified) || it.Unverified[n] != f.tmp {
			next := make([]string, 0, len(it.Unverified)+1)
			it.Unverified = append(append(append(next, it.Unverified[:n]...), f.tmp), it.Unverified[n:]...)
		}
	}
	if err := h.Checkpoint(it); err != nil {
		return err
	}
	return fmt.Errorf("%w: %s", errMemoryRefused, f.tmp)
}

// memoryFinishWrite checkpoints written with WrittenFingerprint from the
// import's own write evidence (E1, B5-C5), or unchanged when nothing was
// added.
func memoryFinishWrite(h Host, it *JournalItem, files []memoryFile, total int) error {
	if total == 0 {
		it.State = ItemStateUnchanged
		return h.Checkpoint(it)
	}
	owner, target, err := memoryItemOwner(*it)
	if err != nil {
		return err
	}
	done, err := h.Run().Receipts(it).Completed()
	if err != nil {
		return err
	}
	ref := memoryDoneParts(owner.Type, target, files, done)
	it.WrittenFingerprint = memoryFingerprint(ref)
	it.State = ItemStateWritten
	return h.Checkpoint(it)
}

// memoryDoneParts are the parts of the files a done entry names, with the
// hash the import wrote (write evidence).
func memoryDoneParts(ownerType, target string, files []memoryFile, done []string) UndoParts {
	doneSet := map[string]bool{}
	for _, d := range done {
		doneSet[d] = true
	}
	out := UndoParts{}
	for _, f := range files {
		if doneSet[f.rel] {
			out[memoryPartName(ownerType, target, f.rel)] = f.writeSum
		}
	}
	return out
}

// Publish: memory is visible with its owner (phase 20, B5 table).
func (memoryKind) Publish(context.Context, Host, *JournalItem) error { return nil }

// ---- footprint parts (B5-28, U2f) ----

// memoryPartAt reads one room entry as a part hash: the SHA-256 of a regular
// file, memoryNotAFile for a link or special file (never followed); ok false
// when it is absent.
func memoryPartAt(room *os.Root, rel string) (string, bool, error) {
	fi, err := room.Lstat(filepath.FromSlash(rel))
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if !fi.Mode().IsRegular() {
		return memoryNotAFile, true, nil
	}
	sum, ok, err := hashAt(room, rel)
	if err != nil || !ok {
		return "", false, err
	}
	return sum, true, nil
}

// memoryWalk adds every entry below dir (rel to the room) as a part; hash
// false lists names only (value ""). A folder is never followed through a
// link; an entry that is no regular file is a part with memoryNotAFile, so a
// change of type is a change.
func memoryWalk(room *os.Root, dir, scope string, hash bool, out UndoParts) error {
	fi, err := room.Lstat(filepath.FromSlash(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
		out[scope+dir] = memoryNotAFolder
		return nil
	}
	d, err := room.Open(filepath.FromSlash(dir))
	if err != nil {
		return err
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return err
	}
	for _, e := range entries {
		if len(out) > MaxUndoPartsPerItem {
			return nil
		}
		rel := path.Join(dir, e.Name())
		switch {
		case e.Type()&fs.ModeSymlink == 0 && e.IsDir():
			if err := memoryWalk(room, rel, scope, hash, out); err != nil {
				return err
			}
		case !hash:
			out[scope+rel] = ""
		default:
			v, ok, err := memoryPartAt(room, rel)
			if err != nil {
				return err
			}
			if ok {
				out[scope+rel] = v
			}
		}
	}
	return nil
}

// memoryRoomPartsOf lists every part of an open room: the entries under
// memories/, retros/ and carry-forward/ (never .index/ or counters.jsonl).
// It stops just over MaxUndoPartsPerItem (L-V: the caller keeps the room).
func memoryRoomPartsOf(room *os.Root, ownerType, target string, hash bool) (UndoParts, error) {
	out := UndoParts{}
	scope := memoryPartScope(ownerType, target)
	for _, tree := range memoryTrees {
		if err := memoryWalk(room, tree, scope, hash, out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// memoryOwnerParts is the memory part of an owner's footprint (base U2b, I39;
// lead Q4 A): every memory file of the owner's room on this install, named
// with memoryPartName. The agent and workspace footprints call it, so a room
// that holds no memory item is still guarded by its owner. A missing room
// has no parts.
//
//nolint:unused // called by the agent and workspace footprints (BE2, BE4), not yet on this branch
func memoryOwnerParts(h Host, ownerType, target string) (UndoParts, error) {
	room, closeRoom, err := openMemoryRoom(h, ownerType, target)
	if err != nil {
		return nil, err
	}
	if room == nil {
		return UndoParts{}, nil
	}
	defer closeRoom()
	return memoryRoomPartsOf(room, ownerType, target, true)
}

// ---- undo ----

// memoryUndoSet is what undo may remove, proven by evidence (B5-RM-03).
type memoryUndoSet struct {
	owned      map[string]string // part name → room rel of finals this import made
	tmps       []string          // temporary names covered by a done entry or the same-file rule
	unverified []string          // kept and listed through KeepUnverified (L-W, the refused name; room-relative)
}

// memoryEvidence sorts the planned files by evidence (B5-RM-03): a done entry
// owns its final name and temporary; without one, a final that is the same
// file as its identity-named temporary is this import's own link; any other
// temporary is kept and listed (L-W). A refused name and every higher number
// are never touched.
func memoryEvidence(room *os.Root, ownerType, target string, files []memoryFile, done []string) (memoryUndoSet, error) {
	set := memoryUndoSet{owned: map[string]string{}}
	doneSet, refused := map[string]bool{}, 0
	for _, d := range done {
		if name, ok := strings.CutPrefix(d, memoryRefusedPrefix); ok {
			if n, ok := memoryTmpNumber(name); ok && (refused == 0 || n < refused) {
				refused = n
			}
			continue
		}
		doneSet[d] = true
	}
	for _, f := range files {
		if doneSet[f.rel] {
			set.owned[memoryPartName(ownerType, target, f.rel)] = f.rel
			set.tmps = append(set.tmps, f.tmp)
			continue
		}
		tmpReg := false
		if room != nil {
			var err error
			if tmpReg, err = regularAt(room, f.tmp); err != nil {
				return set, err
			}
		}
		if refused > 0 && f.n >= refused {
			if f.n == refused && tmpReg {
				set.unverified = append(set.unverified, f.tmp)
			}
			continue
		}
		if !tmpReg {
			continue
		}
		same, err := memorySameFile(room, f.tmp, f.rel)
		if err != nil {
			return set, err
		}
		if same {
			set.owned[memoryPartName(ownerType, target, f.rel)] = f.rel
			set.tmps = append(set.tmps, f.tmp)
		} else {
			set.unverified = append(set.unverified, f.tmp)
		}
	}
	return set, nil
}

// memorySameFile reports that the final name and the temporary are one file
// (only this import's own Root.Link makes that, B5-RM-03).
func memorySameFile(room *os.Root, tmp, final string) (bool, error) {
	a, err := room.Lstat(filepath.FromSlash(tmp))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	b, err := room.Lstat(filepath.FromSlash(final))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return a.Mode().IsRegular() && b.Mode().IsRegular() && os.SameFile(a, b), nil
}

// memoryGuardedRemove is the U2a guard over the memory store (B5-28(b)): one
// check over the whole scope, then per chunk of at most 20 files: the chunk's
// parts re-read (plus any part that appeared since, from newNames), checked,
// marked absent, then removed. The memory store has no lock omnpkg can take,
// so the check sits right before each removal (named limit L-U). Checking
// only the chunk after the first full check gives the same outcome as
// re-hashing the whole scope (lead Q6 A): no part is removed unchecked.
func memoryGuardedRemove(room *os.Root, g *UndoGuard, rels map[string]string, live UndoParts, scope []string, newNames func() ([]string, error)) error {
	if err := CheckUndoParts(g.Approved, g.Marks, live, scope); err != nil {
		return err
	}
	names := make([]string, 0, len(rels))
	for p := range rels {
		names = append(names, p)
	}
	sort.Strings(names)
	for i := 0; i < len(names); i += MaxReceiptChunkEntries {
		chunk := names[i:min(i+MaxReceiptChunkEntries, len(names))]
		now, chunkScope := UndoParts{}, append([]string(nil), chunk...)
		for _, p := range chunk {
			v, ok, err := memoryPartAt(room, rels[p])
			if err != nil {
				return err
			}
			if ok {
				now[p] = v
			}
		}
		if newNames != nil {
			extra, err := newNames()
			if err != nil {
				return err
			}
			for _, n := range extra {
				now[n], chunkScope = memoryNotAFile, append(chunkScope, n)
			}
		}
		if err := CheckUndoParts(g.Approved, g.Marks, now, chunkScope); err != nil {
			return err
		}
		ends := make(map[string]string, len(chunk))
		for _, p := range chunk {
			ends[p] = UndoEndAbsent
		}
		if err := g.Mark(ends); err != nil {
			return fmt.Errorf("omnpkg: memory: mark undo parts: %w", err)
		}
		for _, p := range chunk {
			if err := room.Remove(filepath.FromSlash(rels[p])); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("omnpkg: memory: remove %s: %w", rels[p], err)
			}
		}
	}
	return nil
}

// Undo is the one undo of a memory item, live and at start-up (B5-18(b, c),
// B5-RM-03, B5-28(b, c), W6): it removes by evidence only, under person undo
// through the guard, then the empty folders the import created, and
// checkpoints undone. Each unproven temporary is kept and reported through
// h.Run().KeepUnverified before anything is removed (CA rulings 78, 123):
// the memory ref agent_memory:<owner ref> has no "/", so its entry is
// unverified_addition:agent_memory:<owner ref>/<room path>. An added
// owner's whole room is removed by CleanOwned (J2), never by a name here.
func (memoryKind) Undo(_ context.Context, h Host, it JournalItem) error {
	if it.State == ItemStateUndone || it.State == ItemStateKept {
		return nil
	}
	owner, target, err := memoryItemOwner(it)
	if err != nil {
		return err
	}
	files, err := memoryPlanned(h, &it)
	if err != nil {
		return err
	}
	finish := func() error {
		it.State, it.Pending = ItemStateUndone, nil
		return h.Checkpoint(&it)
	}
	if len(files) == 0 {
		return finish()
	}
	done, err := h.Run().Receipts(&it).Completed()
	if err != nil {
		// A chunk that cannot be read: every path of the item stays and is
		// reported; the undo is never complete (B5-RM-03(3)).
		it.Pending = nil
		for _, f := range files {
			it.Pending = append(it.Pending, memoryUnverifiedPrefix+f.rel)
		}
		_ = h.Checkpoint(&it)
		return fmt.Errorf("omnpkg: %s: memory receipts: %w", it.Ref, err)
	}
	room, closeRoom, err := openMemoryRoom(h, owner.Type, target)
	if err != nil {
		return err
	}
	defer closeRoom()
	set, err := memoryEvidence(room, owner.Type, target, files, done)
	if err != nil {
		return err
	}
	if err := memoryKeepUnverified(h, &it, set.unverified); err != nil {
		return err
	}
	if err := memoryRemoveOwned(h, room, set); err != nil {
		return err
	}
	if err := memoryRemoveOwnDirs(h, &it, owner.Type, target); err != nil {
		return fmt.Errorf("omnpkg: %s: %w", it.Ref, err)
	}
	return finish()
}

// memoryKeepUnverified reports each unproven temporary through
// h.Run().KeepUnverified (CA rulings 78, 123), which saves it on the loop's
// item at once, and mirrors the path into the kind's own copy (sorted,
// without repeats, as the loop keeps it), so a later h.Checkpoint(it) of
// that copy writes the same list and never drops a saved path.
func memoryKeepUnverified(h Host, it *JournalItem, paths []string) error {
	for _, p := range paths {
		if err := h.Run().KeepUnverified(p); err != nil {
			return fmt.Errorf("omnpkg: %s: keep unverified %s: %w", it.Ref, p, err)
		}
		n := sort.SearchStrings(it.Unverified, p)
		if n < len(it.Unverified) && it.Unverified[n] == p {
			continue
		}
		next := make([]string, 0, len(it.Unverified)+1)
		it.Unverified = append(append(append(next, it.Unverified[:n]...), p), it.Unverified[n:]...)
	}
	return nil
}

// memoryRemoveOwned removes the proven finals (guarded under person undo)
// and then their temporary names.
func memoryRemoveOwned(h Host, room *os.Root, set memoryUndoSet) error {
	g := h.Run().Guard
	if room == nil {
		if g != nil && len(set.owned) > 0 {
			scope := make([]string, 0, len(set.owned))
			for p := range set.owned {
				scope = append(scope, p)
			}
			return CheckUndoParts(g.Approved, g.Marks, UndoParts{}, scope)
		}
		return nil
	}
	if g != nil {
		live, scope := UndoParts{}, make([]string, 0, len(set.owned))
		for p, rel := range set.owned {
			scope = append(scope, p)
			v, ok, err := memoryPartAt(room, rel)
			if err != nil {
				return err
			}
			if ok {
				live[p] = v
			}
		}
		if err := memoryGuardedRemove(room, g, set.owned, live, scope, nil); err != nil {
			return err
		}
	} else {
		for _, rel := range set.owned {
			reg, err := regularAt(room, rel)
			if err != nil {
				return err
			}
			if !reg {
				continue // no longer a file this import made: left as it is
			}
			if err := room.Remove(filepath.FromSlash(rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("omnpkg: memory: remove %s: %w", rel, err)
			}
		}
	}
	for _, t := range set.tmps {
		reg, err := regularAt(room, t)
		if err != nil {
			return err
		}
		if reg {
			if err := room.Remove(filepath.FromSlash(t)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("omnpkg: memory: remove temporary %s: %w", t, err)
			}
		}
	}
	return nil
}

// memoryRemoveOwnDirs removes, deepest first, the folders the import created
// (its "-dirs" log), each only when empty (B5-RM-03: a date folder the import
// created). A damaged log removes no folder.
func memoryRemoveOwnDirs(h Host, it *JournalItem, ownerType, target string) error {
	dirs, err := memoryDirsLog(h, it).Completed()
	if err != nil {
		return fmt.Errorf("omnpkg: %s: folders log: %w", it.Ref, err)
	}
	if len(dirs) == 0 {
		return nil
	}
	home, err := openMemoryOwnerHome(h, ownerType, target, false)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision) {
		return nil
	}
	if err != nil {
		return err
	}
	defer home.Close()
	sort.Slice(dirs, func(i, j int) bool {
		if a, b := strings.Count(dirs[i], "/"), strings.Count(dirs[j], "/"); a != b {
			return a > b
		}
		return dirs[i] > dirs[j]
	})
	for _, d := range dirs {
		if err := removeIfEmpty(home, d); err != nil {
			return err
		}
	}
	return nil
}

// ---- present ----

// Present (B5-27): written with every done path in the target room, or
// unchanged with the owner present. Applying, planned and refused are never
// Present, so an interrupted merge is never read as finished.
func (memoryKind) Present(_ context.Context, h Host, it JournalItem) (bool, error) {
	owner, target, err := memoryItemOwner(it)
	if err != nil {
		return false, err
	}
	switch it.State {
	case ItemStateWritten, ItemStatePublished:
	case ItemStateUnchanged:
		home, herr := openMemoryOwnerHome(h, owner.Type, target, false)
		if errors.Is(herr, fs.ErrNotExist) || errors.Is(herr, errWorkCollision) {
			return false, nil
		}
		if herr != nil {
			return false, herr
		}
		_ = home.Close()
		return true, nil
	default:
		return false, nil
	}
	files, err := memoryPlanned(h, &it)
	if err != nil {
		return false, err
	}
	done, err := h.Run().Receipts(&it).Completed()
	if err != nil {
		return false, err
	}
	room, closeRoom, err := openMemoryRoom(h, owner.Type, target)
	if err != nil || room == nil {
		return false, err
	}
	defer closeRoom()
	parts := memoryDoneParts(owner.Type, target, files, done)
	if len(parts) == 0 {
		return false, nil
	}
	scope := memoryPartScope(owner.Type, target)
	for p := range parts {
		reg, err := regularAt(room, strings.TrimPrefix(p, scope))
		if err != nil || !reg {
			return false, err
		}
	}
	return true, nil
}

// ---- cleaner ----

// CleanOwned removes the whole memory room .omnipus/ of an owner the import
// created, with or without a memory item (B5-18(a), base I7, J2). Under
// automatic undo it is one tree removal that never follows a link. Under
// person undo it guards the owner's memory parts first (B5-28(d), U2a, U2f):
// a note written after the decide pass refuses before anything is removed;
// then it removes in marked chunks, the derived .index/ and counters.jsonl,
// and the folders left empty. Entries that are neither parts nor derived stay
// (lead Q7 A), so the room and its owner stay.
func (memoryKind) CleanOwned(_ context.Context, h Host, owner ElementRef, ownerTarget string, guard *UndoGuard) error {
	if owner.Type != ElementTypeAgent && owner.Type != ElementTypeWorkspace {
		return nil
	}
	home, err := openMemoryOwnerHome(h, owner.Type, ownerTarget, false)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errWorkCollision) {
		return nil
	}
	if err != nil {
		return err
	}
	defer home.Close()
	fi, err := home.Lstat(memoryRoomDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
		if guard != nil {
			return nil // not a room of memory parts; the owner's own guard decides
		}
		return home.Remove(memoryRoomDir) // the link name only, never its target
	}
	if guard == nil {
		if err = home.RemoveAll(memoryRoomDir); err != nil {
			return fmt.Errorf("omnpkg: memory: remove room of %s: %w", refText(owner), err)
		}
		return nil
	}
	room, err := openRealDir(home, memoryRoomDir)
	if err != nil {
		return err
	}
	defer room.Close()
	return memoryCleanGuarded(home, room, owner.Type, ownerTarget, guard)
}

func memoryCleanGuarded(home, room *os.Root, ownerType, target string, g *UndoGuard) error {
	scope := memoryPartScope(ownerType, target)
	live, err := memoryRoomPartsOf(room, ownerType, target, true)
	if err != nil {
		return err
	}
	if len(live) > MaxUndoPartsPerItem {
		return fmt.Errorf("%w: %s holds more than %d memory files (L-V)", ErrChangedSinceApproval, scope, MaxUndoPartsPerItem)
	}
	rels := make(map[string]string, len(live))
	for p := range live {
		rels[p] = strings.TrimPrefix(p, scope)
	}
	newNames := func() ([]string, error) {
		now, err := memoryRoomPartsOf(room, ownerType, target, false)
		if err != nil {
			return nil, err
		}
		var extra []string
		for p := range now {
			if _, seen := live[p]; !seen {
				extra = append(extra, p)
			}
		}
		return extra, nil
	}
	if err := memoryGuardedRemove(room, g, rels, live, []string{scope}, newNames); err != nil {
		return err
	}
	if err := room.RemoveAll(memoryIndexDir); err != nil {
		return err
	}
	if err := room.Remove(memoryCounters); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, tree := range memoryTrees {
		if err := memoryRemoveEmptyTree(room, tree); err != nil {
			return err
		}
	}
	return removeIfEmpty(home, memoryRoomDir)
}

// memoryRemoveEmptyTree removes the real folders below and at dir that are
// empty, deepest first; anything left in them stays.
func memoryRemoveEmptyTree(room *os.Root, dir string) error {
	fi, err := room.Lstat(filepath.FromSlash(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode()&fs.ModeSymlink != 0 {
		return nil
	}
	d, err := room.Open(filepath.FromSlash(dir))
	if err != nil {
		return err
	}
	entries, err := d.ReadDir(-1)
	_ = d.Close()
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() && e.Type()&fs.ModeSymlink == 0 {
			if err := memoryRemoveEmptyTree(room, path.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return removeIfEmpty(room, dir)
}

// ---- change check ----

// Changed is the read-only decide pass of person undo (B5-28(a), U2, U2f):
// the parts of an added owner's whole memory tree, or of a merge's done
// files, compared with the reference: the owner's Baseline when the loop set
// it (U2g), else the import's own write evidence (done entries with the
// hashes it wrote). An unreadable room or receipt log, or more than
// MaxUndoPartsPerItem parts, is a change (kept), never an error. With no
// reference at all (no Baseline, no receipt log) there is nothing to compare;
// the loop's own rule keeps an owner without a baseline (U2g).
func (memoryKind) Changed(_ context.Context, h Host, it JournalItem) (bool, string, UndoParts, error) {
	owner, target, err := memoryItemOwner(it)
	if err != nil {
		return false, "", nil, err
	}
	var doneParts UndoParts
	if it.Receipts != "" {
		files, perr := memoryPlanned(h, &it)
		if perr != nil {
			return true, "the import's receipts could not be read", nil, nil
		}
		done, derr := h.Run().Receipts(&it).Completed()
		if derr != nil {
			return true, "the import's receipts could not be read", nil, nil
		}
		doneParts = memoryDoneParts(owner.Type, target, files, done)
	}
	room, closeRoom, err := openMemoryRoom(h, owner.Type, target)
	if err != nil {
		return true, "the memory folder could not be read", nil, nil
	}
	defer closeRoom()
	live := UndoParts{}
	if it.Action == ItemActionMerge {
		scope := memoryPartScope(owner.Type, target)
		for p := range doneParts {
			if room == nil {
				break
			}
			v, ok, perr := memoryPartAt(room, strings.TrimPrefix(p, scope))
			if perr != nil {
				return true, "the memory folder could not be read", nil, nil
			}
			if ok {
				live[p] = v
			}
		}
	} else if room != nil {
		if live, err = memoryRoomPartsOf(room, owner.Type, target, true); err != nil {
			return true, "the memory folder could not be read", nil, nil
		}
	}
	if len(live) > MaxUndoPartsPerItem {
		return true, "too many memory files to check", nil, nil
	}
	ref, haveRef := memoryReference(it, owner.Type, target, doneParts)
	if !haveRef {
		return false, "", live, nil
	}
	return memoryCompare(ref, live, memoryPartScope(owner.Type, target))
}

// memoryReference is what Changed compares with: the Baseline's memory parts
// (for a merge only those of its done files), else the done parts.
func memoryReference(it JournalItem, ownerType, target string, doneParts UndoParts) (UndoParts, bool) {
	if it.Baseline != nil {
		scope := memoryPartScope(ownerType, target)
		ref := UndoParts{}
		for p, v := range it.Baseline {
			if !strings.HasPrefix(p, scope) {
				continue
			}
			if _, inDone := doneParts[p]; it.Action == ItemActionMerge && !inDone {
				continue
			}
			ref[p] = v
		}
		return ref, true
	}
	if it.Receipts != "" {
		return doneParts, true
	}
	return nil, false
}

func memoryCompare(ref, live UndoParts, scope string) (bool, string, UndoParts, error) {
	var changed []string
	for p, v := range live {
		if want, ok := ref[p]; !ok || want != v {
			changed = append(changed, strings.TrimPrefix(p, scope))
		}
	}
	for p := range ref {
		if _, ok := live[p]; !ok {
			changed = append(changed, strings.TrimPrefix(p, scope))
		}
	}
	if len(changed) == 0 {
		return false, "", live, nil
	}
	sort.Strings(changed)
	more := ""
	if len(changed) > memoryChangedShown {
		more = " and " + strconv.Itoa(len(changed)-memoryChangedShown) + " more"
		changed = changed[:memoryChangedShown]
	}
	return true, "changed after the import: " + strings.Join(changed, ", ") + more, live, nil
}

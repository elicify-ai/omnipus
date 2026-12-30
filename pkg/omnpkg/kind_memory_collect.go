package omnpkg

// kind_memory_collect.go — the memory kind's export capture (epic #1094
// landing 1, slice B5, spec-b5-memory.md B5-01 to B5-07, B5-09, B5-19,
// B5-25, B5-26; CA ruling 127). Writer: BE5. Owned adds the memory ref of a
// chosen agent or workspace; Collect reads each owner's room through the
// base's no-follow helpers (ListDirIn, CaptureFileInOpts), never opens
// .index/ or counters.jsonl, and reports names, paths, counts and sizes
// only.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/memrooms"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const (
	// memoryDisclosureCopied is the disclosure code of an export that carries
	// at least one memory file (B5-09).
	memoryDisclosureCopied = "memory_copied"
	// Left-out reasons of a memory file (B5-04) besides the base's link and
	// special_file.
	memoryLeftTooLarge    = "too_large"
	memoryLeftUnreadable  = "unreadable"
	memoryLeftWrongFormat = "wrong_format"
	memoryLeftNotInBundle = "agent_not_in_bundle"
	// memoryLeftSummaryTooLarge is an end-of-chat summary over
	// CapMemorySummaryBytes: an import would not take it, so it stays here.
	memoryLeftSummaryTooLarge = "summary_too_large"

	// memoryLeftOutShown caps the items of one left-out row (B5-05).
	memoryLeftOutShown = 50
	// memoryFileMode is the bundle mode of every memory file.
	memoryFileMode = 0o644

	memoryDisclosureText = "Saved notes, retrospectives and summaries are copied exactly as they were written. " +
		"If one holds a password or key, it goes with the bundle."
)

// memoryLeftOutOrder is the order of an owner's left-out rows.
var memoryLeftOutOrder = []string{
	LeftOutReasonLink, LeftOutReasonSpecialFile, memoryLeftTooLarge,
	memoryLeftUnreadable, memoryLeftWrongFormat, memoryLeftNotInBundle, memoryLeftSummaryTooLarge,
}

// Owned adds agent_memory:<owner ref> for an agent or workspace owner when
// memory is in types (B5-01); any other owner or no memory adds nothing.
func (memoryKind) Owned(_ Host, owner ElementRef, types []string) ([]ElementRef, error) {
	if owner.Type != ElementTypeAgent && owner.Type != ElementTypeWorkspace {
		return nil, nil
	}
	for _, t := range types {
		if t == IncludeMemory {
			return []ElementRef{memoryRef(owner)}, nil
		}
	}
	return nil, nil
}

// Collect captures the memory of every memory ref (B5-02 to B5-07, B5-26):
// one review row per owner (also with zero files), one element per owner
// with at least one file, one left-out row per owner and reason, and one
// memory_copied disclosure naming the refs that carry a file (B5-09). Memory
// of a built-in agent that can't be read is left out by name instead of
// stopping the full backup it is part of.
func (memoryKind) Collect(ctx context.Context, h Host, refs []ElementRef) (KindCapture, error) {
	var capt KindCapture
	var sel *ResolvedSelection
	if r := h.Run(); r != nil {
		sel = r.Selection
	}
	travels := summaryTravels(h, sel)
	var disclosed []string
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return KindCapture{}, err
		}
		if ref.Type != ElementTypeAgentMemory {
			continue
		}
		owner, ok := splitOwnerRef(ref.ID)
		if !ok {
			return KindCapture{}, fmt.Errorf("omnpkg: memory ref %s has no agent or workspace owner", refText(ref))
		}
		mc, err := collectMemoryOwner(ctx, h, owner, travels)
		if name, builtIn := builtInMemoryName(owner); builtIn && memoryFolderUnreadable(err) {
			capt.LeftOut = append(capt.LeftOut, LeftOutItem{
				Type: ElementTypeAgentMemory, Reason: CheckUnreadable, SourceID: ref.ID, Ref: refText(ref),
				Items: []string{builtInMemoryLabel(name)}, Message: memoryAgentUnlisted,
			})
			continue
		}
		if err != nil {
			return KindCapture{}, err
		}
		capt.Rows = append(capt.Rows, mc.row())
		capt.LeftOut = append(capt.LeftOut, mc.leftOutRows()...)
		if el, ok := mc.element(); ok {
			capt.Elements = append(capt.Elements, el)
			disclosed = append(disclosed, mc.ref)
		}
	}
	if len(disclosed) > 0 {
		capt.Disclosures = append(capt.Disclosures, PlanDisclosure{
			Code: memoryDisclosureCopied, Message: memoryDisclosureText, Refs: disclosed,
		})
	}
	return capt, nil
}

// summaryTravels answers whether the end-of-chat summaries of an agent go
// into the file: the agent travels, or it is a built-in agent whose memories
// a full backup takes along. A built-in agent whose own memory the selection
// leaves out leaves its summaries out too: they are one memory to a person.
func summaryTravels(h Host, sel *ResolvedSelection) func(string) bool {
	member := memberTravels(sel)
	if sel == nil || sel.Scope != ScopeEverything {
		return member
	}
	builtIn := fullBackupSummaryAgents(h, sel.Excluded)
	return func(id string) bool { return builtIn[id] || member(id) }
}

// fullBackupSummaryAgents is the one rule for the end-of-chat summaries of
// built-in agents in a full backup: the built-in agents whose memory it takes
// along, each true unless its own memory is in excluded. The file
// (summaryTravels) and the catalog's overview row both read it.
func fullBackupSummaryAgents(h Host, excluded []ElementRef) map[string]bool {
	out := map[string]bool{}
	for _, owner := range exportableBuiltIns(h) {
		out[owner.ID] = !slices.Contains(excluded, memoryRef(owner))
	}
	return out
}

// memoryFolderUnreadable reports the refusal of a memory folder that can't be
// listed. Memory that changed during the read is not that: it still refuses.
func memoryFolderUnreadable(err error) bool {
	var pe *PackageError
	return errors.As(err, &pe) && pe.Code == CodeMemoryNotExportable && pe.Detail["reason"] == MemoryReasonFolderUnreadable
}

// memoryCollected is one owner's capture.
type memoryCollected struct {
	owner    ElementRef
	ownerRef string
	ref      string // agent_memory:<owner ref>
	name     string // the owner's name
	label    string // "Memory of <name>" of a built-in agent, else empty
	files    map[memoryPart][]BundleFile
	left     map[string][]string // left-out reason → room-relative paths or agent ids
}

// memoryCandidate is one listed entry that may be memory (B5-03).
type memoryCandidate struct {
	rel  string
	mode fs.FileMode
	size int64
}

func collectMemoryOwner(ctx context.Context, h Host, owner ElementRef, travels func(string) bool) (*memoryCollected, error) {
	mc := &memoryCollected{
		owner: owner, ownerRef: refText(owner), ref: refText(memoryRef(owner)),
		files: map[memoryPart][]BundleFile{}, left: map[string][]string{},
	}
	if name, builtIn := builtInMemoryName(owner); builtIn {
		mc.name, mc.label = name, builtInMemoryLabel(name)
	} else {
		name, err := memoryOwnerName(h, owner)
		if err != nil {
			return nil, err
		}
		mc.name = name
	}
	room, err := mc.openRoom(h)
	if errors.Is(err, errMemoryNoRoom) {
		return mc, nil
	}
	if err != nil {
		return nil, err
	}
	defer room.Close()
	cands, err := mc.candidates(room)
	if err != nil {
		return nil, err
	}
	for _, c := range cands {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := mc.take(h, room, c, travels); err != nil {
			return nil, err
		}
	}
	return mc, nil
}

// errMemoryNotReached answers surveyMemory for an owner whose only memory is
// behind a link or in the place of a folder: Collect reads none of it.
var errMemoryNotReached = errors.New("omnpkg: memory: only links or special files in the room")

// surveyMemory answers whether owner has memory and how many bytes of it
// can travel, for the catalog. It opens the same room and lists the same
// candidates as Collect but opens no file, so a file Collect rejects by its
// content still counts. Summaries of agents outside exportable never travel
// and do not count.
func surveyMemory(h Host, owner ElementRef, exportable map[string]bool) (found bool, size int64, err error) {
	mc := &memoryCollected{owner: owner, ownerRef: refText(owner), left: map[string][]string{}}
	room, err := mc.openRoom(h)
	var cands []memoryCandidate
	if err == nil {
		defer room.Close()
		cands, err = mc.candidates(room)
	}
	if err != nil && !errors.Is(err, errMemoryNoRoom) {
		return false, 0, err
	}
	for _, c := range cands {
		part, ok := memoryPartOf(owner.Type, c.rel)
		if !ok || (part == memoryPartSummary && !exportable[memorySummaryAgent(c.rel)]) {
			continue
		}
		if !c.mode.IsRegular() {
			mc.leave(LeftOutReasonLink, c.rel)
			continue
		}
		found = true
		if c.size <= CapMemoryFileBytes {
			size += c.size
		}
	}
	if !found && len(mc.left) > 0 {
		return false, 0, errMemoryNotReached
	}
	return found, size, nil
}

// memoryOwnerName is the owner's name: an agent's record name, a
// workspace's title (its id when it has none).
func memoryOwnerName(h Host, owner ElementRef) (string, error) {
	if owner.Type == ElementTypeWorkspace {
		if name, _, ok := workspace.LoadTitle(h.Home(), owner.ID); ok && name != "" {
			return name, nil
		}
		return owner.ID, nil
	}
	raw, err := h.AgentRecord(owner.ID)
	if err != nil {
		return "", fmt.Errorf("omnpkg: memory: read agent record of %s: %w", owner.ID, err)
	}
	var rec struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return "", fmt.Errorf("omnpkg: memory: agent %s: stored record is not valid JSON: %w", owner.ID, err)
	}
	if rec.Name == "" {
		return owner.ID, nil
	}
	return rec.Name, nil
}

// memoryExportHome is the trusted owner home (B5-02): an agent's
// Host.AgentHomeDir (custom homes honoured), a workspace's folder of
// memrooms.ResolveWorkspaceSharedRoom.
func memoryExportHome(h Host, owner ElementRef) (string, error) {
	if ok, _ := SafeFileName(owner.ID); !ok {
		return "", fmt.Errorf("omnpkg: memory: unsafe owner id %q", owner.ID)
	}
	if owner.Type == ElementTypeWorkspace {
		return filepath.Dir(memrooms.ResolveWorkspaceSharedRoom(h.Home(), owner.ID).Root), nil
	}
	dir, err := h.AgentHomeDir(owner.ID)
	if err != nil {
		return "", fmt.Errorf("omnpkg: memory: home of agent %s: %w", owner.ID, err)
	}
	return dir, nil
}

// errMemoryNoRoom answers openRoom for an owner with nothing to read.
var errMemoryNoRoom = errors.New("omnpkg: memory: no room to read")

// openRoom acquires the room in the B5-02 order: the home as a root, an
// Lstat of .omnipus (a link or other type is listed and nothing is read),
// the room as a root, and the identity check before anything is read. A
// missing home or room, or a room that is listed and not read, answers
// errMemoryNoRoom: the owner's memory is empty.
func (mc *memoryCollected) openRoom(h Host) (*os.Root, error) {
	dir, err := memoryExportHome(h, mc.owner)
	if err != nil {
		return nil, err
	}
	home, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errMemoryNoRoom
	}
	if err != nil {
		return nil, mc.refuse(MemoryReasonFolderUnreadable, ".")
	}
	defer home.Close()
	fi, err := home.Lstat(memoryRoomDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, errMemoryNoRoom
	case err != nil:
		return nil, mc.refuse(MemoryReasonFolderUnreadable, memoryRoomDir)
	case fi.Mode()&fs.ModeSymlink != 0:
		mc.leave(LeftOutReasonLink, memoryRoomDir)
		return nil, errMemoryNoRoom
	case !fi.IsDir():
		mc.leave(LeftOutReasonSpecialFile, memoryRoomDir)
		return nil, errMemoryNoRoom
	}
	room, err := home.OpenRoot(memoryRoomDir)
	if err != nil {
		return nil, mc.refuse(MemoryReasonFolderUnreadable, memoryRoomDir)
	}
	st, err := room.Stat(".")
	if err != nil || !os.SameFile(fi, st) {
		_ = room.Close()
		return nil, newErr(CodeMemoryNotExportable, "owner", mc.ownerRef, "reason", MemoryReasonChangedWhileReading)
	}
	return room, nil
}

// MemoryNotExportableText is the sentence for pe, a memory_not_exportable
// refusal: whose memory it is, by name, and what happened to it. The codes
// stay in the details.
func MemoryNotExportableText(h Host, pe *PackageError) string {
	whose, folder := "A memory", "A memory folder"
	if owner, ok := splitOwnerRef(pe.Detail["owner"]); ok {
		name, builtIn := builtInMemoryName(owner)
		if !builtIn {
			name = ownerDisplayName(h, owner)
		}
		if owner.Type == ElementTypeWorkspace {
			whose, folder = "The shared memory of "+name, "The shared memory folder of "+name
		} else {
			whose, folder = name+"’s memory", name+"’s memory folder"
		}
	}
	if pe.Detail["reason"] == MemoryReasonChangedWhileReading {
		return whose + " changed while it was being read. Try again."
	}
	return folder + " could not be read. Check the permissions of the folder, or leave this memory out, and try again."
}

// refuse is the B5-25 refusal of the owner naming the room-relative file.
func (mc *memoryCollected) refuse(reason, file string) error {
	return newErr(CodeMemoryNotExportable, "owner", mc.ownerRef, "file", file, "reason", reason)
}

func (mc *memoryCollected) leave(reason, item string) {
	mc.left[reason] = append(mc.left[reason], item)
}

// list lists the room folder rel without following a link (B5-02 R3-08).
// A missing folder is empty; a folder that is a link is listed link and
// not read; a folder that cannot be listed refuses the export (B5-25).
func (mc *memoryCollected) list(room *os.Root, rel string) ([]RootedEntry, error) {
	es, err := ListDirIn(room, rel, StableReadOptions{File: rel})
	if err == nil {
		return es, nil
	}
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	var pe *PackageError
	if errors.As(err, &pe) && pe.Detail["check"] == CheckLink {
		mc.leave(LeftOutReasonLink, rel)
		return nil, nil
	}
	return nil, mc.refuse(MemoryReasonFolderUnreadable, rel)
}

// candidates lists the memory candidates of the room (B5-03): *.md entries
// directly in memories/, every entry of retros/<entry>/ (agent), *.md
// entries in carry-forward/ (workspace). Sub-folders and every other entry
// of the room are never memory and never listed; .index/ and
// counters.jsonl are never listed or opened.
func (mc *memoryCollected) candidates(room *os.Root) ([]memoryCandidate, error) {
	var out []memoryCandidate
	mdIn := func(dir string) error {
		es, err := mc.list(room, dir)
		if err != nil {
			return err
		}
		for _, e := range es {
			if e.Mode.IsDir() || !strings.HasSuffix(e.Name, memoryNoteSuffix) {
				continue
			}
			out = append(out, memoryCandidate{rel: dir + "/" + e.Name, mode: e.Mode, size: e.Size})
		}
		return nil
	}
	if err := mdIn(memoryNotesDir); err != nil {
		return nil, err
	}
	switch mc.owner.Type {
	case ElementTypeAgent:
		days, err := mc.list(room, memoryRetrosDir)
		if err != nil {
			return nil, err
		}
		for _, d := range days {
			rel := memoryRetrosDir + "/" + d.Name
			if d.Mode&fs.ModeSymlink != 0 {
				mc.leave(LeftOutReasonLink, rel)
				continue
			}
			if !d.Mode.IsDir() {
				continue
			}
			es, err := mc.list(room, rel)
			if err != nil {
				return nil, err
			}
			for _, e := range es {
				if e.Mode.IsDir() {
					continue
				}
				out = append(out, memoryCandidate{rel: rel + "/" + e.Name, mode: e.Mode, size: e.Size})
			}
		}
	case ElementTypeWorkspace:
		if err := mdIn(memoryCarryDir); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// take applies the B5-04 rule order to one candidate: link or special,
// name, size, read (B5-25), parse. A rejected file is listed; a file that
// vanished after the listing is treated as never there; a second change
// during the copy refuses the export.
func (mc *memoryCollected) take(h Host, room *os.Root, c memoryCandidate, travels func(string) bool) error {
	switch {
	case c.mode&fs.ModeSymlink != 0:
		mc.leave(LeftOutReasonLink, c.rel)
		return nil
	case !c.mode.IsRegular():
		mc.leave(LeftOutReasonSpecialFile, c.rel)
		return nil
	}
	part, ok := memoryPartOf(mc.owner.Type, c.rel)
	if !ok {
		mc.leave(memoryLeftWrongFormat, c.rel)
		return nil
	}
	if part == memoryPartSummary {
		if agent := memorySummaryAgent(c.rel); !travels(agent) {
			mc.leave(memoryLeftNotInBundle, agent)
			return nil
		}
		// A summary has a limit of its own, whatever its size: it is never
		// called a saved note over the note's limit.
		if c.size > CapMemorySummaryBytes {
			mc.leave(memoryLeftSummaryTooLarge, memorySummaryOwnerShown(h, c.rel))
			return nil
		}
	}
	if c.size > CapMemoryFileBytes {
		mc.leave(memoryLeftTooLarge, c.rel)
		return nil
	}
	pkgPath := memoryPackagePath(mc.owner, c.rel)
	opts := StableReadOptions{
		File: c.rel, MaxBytes: CapMemoryFileBytes, Code: CodeMemoryNotExportable, Detail: []string{"owner", mc.ownerRef},
	}
	// The file's own time travels with it. A file that can't be looked at
	// now is sorted by the capture below; its time then stays the export's.
	var own time.Time
	if fi, serr := room.Lstat(filepath.FromSlash(c.rel)); serr == nil {
		own = fi.ModTime()
	}
	if part == memoryPartNote {
		return mc.takeNote(h, room, c.rel, pkgPath, opts, own)
	}
	if part == memoryPartSummary {
		opts.MaxBytes = CapMemorySummaryBytes
	}
	bf, err := CaptureFileInOpts(h, room, c.rel, pkgPath, memoryFileMode, opts)
	if err != nil {
		var pe *PackageError
		if part == memoryPartSummary && errors.As(err, &pe) && pe.Code == CodeMemoryNotExportable && pe.Detail["check"] == CheckTooLarge {
			// It grew past the cap since the listing.
			mc.leave(memoryLeftSummaryTooLarge, memorySummaryOwnerShown(h, c.rel))
			return nil
		}
		return mc.captureRefused(room, c.rel, err)
	}
	bf.ModTime = own
	mc.files[part] = append(mc.files[part], bf)
	return nil
}

// takeNote reads the note rel once, checks it while its bytes are at hand,
// and only then hands them to the capture. A capture may keep no bytes it
// can give back (a review past its memory budget), so the check never opens
// a captured note again.
func (mc *memoryCollected) takeNote(h Host, room *os.Root, rel, pkgPath string, opts StableReadOptions, own time.Time) error {
	var raw []byte
	present, err := ReadStableIn(room, rel, opts, func(r io.Reader) error {
		b, rerr := io.ReadAll(r)
		raw = b // a second call after a change replaces the first read
		return rerr
	})
	if err == nil && !present {
		err = stableRefusal(opts, CheckUnreadable)
	}
	if err != nil {
		return mc.captureRefused(room, rel, err)
	}
	if !memoryNoteWellFormed(raw, rel) {
		mc.leave(memoryLeftWrongFormat, rel)
		return nil
	}
	bf, err := CaptureBytes(h, pkgPath, raw, memoryFileMode)
	if err != nil {
		return err
	}
	bf.ModTime = own
	mc.files[memoryPartNote] = append(mc.files[memoryPartNote], bf)
	return nil
}

// captureRefused sorts a refusal of the rooted capture: a link, special
// file, size or read refusal is a listed rejection (B5-04); a file gone
// since the listing was never there (B5-25); a second change refuses the
// export with changed_while_reading. Any other failure is returned.
func (mc *memoryCollected) captureRefused(room *os.Root, rel string, err error) error {
	var pe *PackageError
	if !errors.As(err, &pe) || pe.Code != CodeMemoryNotExportable {
		return err
	}
	check := pe.Detail["check"]
	if check == CheckUnreadable || check == CheckChangedWhileReading {
		if _, lerr := room.Lstat(filepath.FromSlash(rel)); errors.Is(lerr, fs.ErrNotExist) {
			return nil
		}
	}
	switch check {
	case CheckLink:
		mc.leave(LeftOutReasonLink, rel)
	case CheckNotRegular:
		mc.leave(LeftOutReasonSpecialFile, rel)
	case CheckTooLarge:
		mc.leave(memoryLeftTooLarge, rel)
	case CheckUnreadable:
		mc.leave(memoryLeftUnreadable, rel)
	case CheckChangedWhileReading:
		return mc.refuse(MemoryReasonChangedWhileReading, rel)
	default:
		return err
	}
	return nil
}

// memoryNoteWellFormed checks the front matter and id of the note raw
// (B5-04 wrong_format): front matter present and closed, id equal to the
// file name without .md. The check reads no value into any message or log.
func memoryNoteWellFormed(raw []byte, rel string) bool {
	_, id, perr := memoryRewriteNote(raw, nil)
	return perr == nil && id == memoryNoteID(rel)
}

// element is the owner's bundle element (B5-07): notes by name, then
// retrospectives by path, then summaries by name; false when no file
// travels.
func (mc *memoryCollected) element() (BundleElement, bool) {
	var files []BundleFile
	for _, part := range []memoryPart{memoryPartNote, memoryPartRetro, memoryPartSummary} {
		got := append([]BundleFile(nil), mc.files[part]...)
		sort.Slice(got, func(i, j int) bool { return got[i].Path < got[j].Path })
		files = append(files, got...)
	}
	if len(files) == 0 {
		return BundleElement{}, false
	}
	el := ManifestElement{
		Type: ElementTypeAgentMemory, Schema: memorySchema, SourceID: mc.ownerRef,
		Ref: mc.ref, Owner: mc.ownerRef, Name: cmp.Or(mc.label, mc.name),
	}
	for _, f := range files {
		el.Files = append(el.Files, f.Path)
		el.Bytes += f.Size
	}
	return BundleElement{Element: el, Files: files}, true
}

// row is the owner's review row (B5-06, CA ruling 127): one shape for both
// owner types, counts always with notes, retrospectives and summaries.
func (mc *memoryCollected) row() ItemRow {
	counts := map[string]int{}
	var bytes int64
	files := 0
	for _, part := range []memoryPart{memoryPartNote, memoryPartRetro, memoryPartSummary} {
		counts[memoryCountKeys[part]] = len(mc.files[part])
		files += len(mc.files[part])
		for _, f := range mc.files[part] {
			bytes += f.Size
		}
	}
	return ItemRow{
		Ref: mc.ref, Kind: ElementTypeAgentMemory, KindLabel: "Memory", SourceID: mc.ownerRef,
		Name: cmp.Or(mc.label, "Memory"), Action: RowActionExport, Owner: mc.ownerRef, Bytes: bytes, FileCount: files,
		Counts: counts, Details: []string{memoryRowDetail(counts, bytes)},
	}
}

// memoryRowDetail is the review row's one plain line (screen text): "{n}
// saved notes, {m} retrospectives, {k} end-of-chat summaries ({size})",
// singular for 1, zero parts left out, "No saved notes" when all are zero.
func memoryRowDetail(counts map[string]int, bytes int64) string {
	var parts []string
	for _, p := range []struct {
		key, one, many string
	}{
		{"notes", "saved note", "saved notes"},
		{"retrospectives", "retrospective", "retrospectives"},
		{"summaries", "end-of-chat summary", "end-of-chat summaries"},
	} {
		switch n := counts[p.key]; {
		case n == 1:
			parts = append(parts, "1 "+p.one)
		case n > 1:
			parts = append(parts, strconv.Itoa(n)+" "+p.many)
		}
	}
	if len(parts) == 0 {
		return "No saved notes"
	}
	return strings.Join(parts, ", ") + " (" + memorySize(bytes) + ")"
}

// memorySize is a byte count for a person: B, KB or MB with one decimal.
func memorySize(n int64) string {
	switch {
	case n < 1024:
		return strconv.FormatInt(n, 10) + " B"
	case n < 1024*1024:
		return strconv.FormatFloat(float64(n)/1024, 'f', 1, 64) + " KB"
	}
	return strconv.FormatFloat(float64(n)/(1024*1024), 'f', 1, 64) + " MB"
}

// memoryLimit is a size limit as a person reads it: a whole number is
// written without ".0" ("64 KB").
func memoryLimit(n int64) string {
	return strings.Replace(memorySize(n), ".0 ", " ", 1)
}

// leftOutRows is one row per reason (B5-05): at most 50 items, the message
// gives the rest as "and N more". Items are room-relative paths or agent
// ids, never note text.
func (mc *memoryCollected) leftOutRows() []LeftOutItem {
	var rows []LeftOutItem
	for _, reason := range memoryLeftOutOrder {
		items := mc.left[reason]
		if len(items) == 0 {
			continue
		}
		shown, more := items, ""
		if len(items) > memoryLeftOutShown {
			shown = items[:memoryLeftOutShown]
			more = " and " + strconv.Itoa(len(items)-memoryLeftOutShown) + " more"
		}
		list := strings.Join(shown, ", ") + more
		rows = append(rows, LeftOutItem{
			Type: ElementTypeAgentMemory, Reason: reason, Ref: mc.ref,
			Items: append([]string(nil), shown...), Message: memoryLeftOutText(reason, mc.name, list),
		})
	}
	return rows
}

// memorySummaryOwnerShown names the agent of the summary file rel for a
// person: a built-in agent by its fixed name, any other by the name it has
// on this install.
func memorySummaryOwnerShown(h Host, rel string) string {
	agent := ElementRef{Type: ElementTypeAgent, ID: memorySummaryAgent(rel)}
	if name, ok := builtInMemoryName(agent); ok {
		return name
	}
	return shownName(ownerDisplayName(h, agent))
}

// memoryLeftOutText is the screen text of a left-out row (spec screen texts).
func memoryLeftOutText(reason, owner, items string) string {
	switch reason {
	case memoryLeftSummaryTooLarge:
		return "End-of-chat summaries over " + memoryLimit(CapMemorySummaryBytes) + " are not included: " + items + ". They stay on this install."
	case LeftOutReasonLink:
		return "Links in the memory of " + owner + " are not included: " + items + "."
	case LeftOutReasonSpecialFile:
		return "Items in the memory of " + owner + " that are not ordinary files are not included: " + items + "."
	case memoryLeftTooLarge:
		return "Saved notes over " + memoryLimit(CapMemoryFileBytes) + " are not included: " + items + ". They stay on this install."
	case memoryLeftUnreadable:
		return "These memory files of " + owner + " could not be opened and are not included: " + items + "."
	case memoryLeftWrongFormat:
		return "These files in the memory of " + owner + " are not in the format Omnipus writes, so they are not included: " +
			items + ". They stay on this install."
	}
	return "End-of-chat summaries of agents not in this bundle are not included: " + items + "."
}

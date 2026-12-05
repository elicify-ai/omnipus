package omnpkg

// kind_memory.go — the memory kind, export side (epic #1094 landing 1, slice
// B5, spec-b5-memory.md "The memory kind", D5-1, B5-01 to B5-11, B5-25,
// B5-26). One kind for the private room of an agent and the shared room of
// a workspace (CA Q-B6-2 A). Writer: BE2. The import side (Plan, Write,
// Publish, Undo, Present, CleanOwned, Changed) is kind_memory_import.go,
// written by BE5 only.
//
// Export half: the type, Info, the D5-1 path builders, the name patterns,
// Catalog, Owned, Collect and Check. The kind is registered (init).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/memrooms"
)

// memoryPrefix is the package prefix of every memory file (D5-1): one
// prefix for both owner types, so one per-file cap row and no overlap with
// omnipus/agents/ or omnipus/workspaces/.
const memoryPrefix = "omnipus/memory/"

// memorySchema is the highest memory element schema read (B5-10).
const memorySchema = 1

// Folder names inside a memory room (M1, M1b). Only these three are memory
// (B5-03); .index/ and counters.jsonl are never opened.
const (
	memoryRoomDir    = ".omnipus"      // the room under the owner's home
	memoryNotesDir   = "memories"      // notes, both owners
	memoryRetrosDir  = "retros"        // retrospectives, agent owner only
	memoryCarryDir   = "carry-forward" // end-of-chat summaries, workspace owner only
	memoryRetroDate  = "2006-01-02"    // a retrospective folder is a calendar date
	memoryNoteSuffix = ".md"
)

// Name patterns of B5-04. Every name also passes SafeFileName.
var (
	memoryNoteName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}\.md$`)
	memoryRetroName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,199}_retro\.md$`)
)

// memoryPart is one of the three memory file sorts of a room.
type memoryPart int

const (
	memoryPartNote    memoryPart = iota + 1 // memories/<id>.md
	memoryPartRetro                         // retros/<YYYY-MM-DD>/<name>_retro.md (agent)
	memoryPartSummary                       // carry-forward/<agent id>.md (workspace)
)

type memoryKind struct{}

func init() { RegisterKind(memoryKind{}) }

var (
	_ ItemKind      = memoryKind{}
	_ OwnedCleaner  = memoryKind{}
	_ ChangeChecker = memoryKind{}
)

func (memoryKind) Info() KindInfo {
	return KindInfo{
		Type:          ElementTypeAgentMemory,
		Schema:        memorySchema,
		Prefix:        memoryPrefix,
		MaxFileBytes:  CapMemoryFileBytes,
		OwnerTypes:    []string{ElementTypeAgent, ElementTypeWorkspace},
		Order:         OrderAgentMemory,
		WritePhase:    PhaseAgentsPending,
		PublishPhase:  PhaseAgentsPending,
		LabelOne:      "memory",
		LabelMany:     "Memory",
		IncludeOption: IncludeMemory,
		ClaimsLeftOut: []string{ElementTypeAgentMemory},
	}
}

// memoryOwnerDir is the bundle folder of an owner's memory (D5-1):
// omnipus/memory/<owner type>/<owner source id>/.
func memoryOwnerDir(owner ElementRef) string {
	return memoryPrefix + owner.Type + "/" + owner.ID + "/"
}

// memoryPackagePath is the package path of room-relative path rel (for
// example "memories/n1.md") of owner's memory.
func memoryPackagePath(owner ElementRef, rel string) string {
	return memoryOwnerDir(owner) + rel
}

// memoryRoomPath splits a package path into its owner and room-relative
// path. ok is false for a path outside omnipus/memory/<agent|workspace>/<id>/.
func memoryRoomPath(pkgPath string) (owner ElementRef, rel string, ok bool) {
	rest, found := strings.CutPrefix(pkgPath, memoryPrefix)
	if !found {
		return ElementRef{}, "", false
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 3 || parts[1] == "" || parts[2] == "" {
		return ElementRef{}, "", false
	}
	if parts[0] != ElementTypeAgent && parts[0] != ElementTypeWorkspace {
		return ElementRef{}, "", false
	}
	return ElementRef{Type: parts[0], ID: parts[1]}, parts[2], true
}

// memoryPartOf classifies a room-relative path of an owner of ownerType by
// the D5-1 layout and the B5-04 patterns: notes for both owners,
// retrospectives for agents, summaries for workspaces. part is 0 for a path
// outside that layout (B5-10: the folder shape or the owner type is wrong);
// ok is false for a path in the layout whose names fail B5-04 (a file or
// date folder name that is not safe, not of its pattern or not a calendar
// date: B5-11 invalid_element, B5-04 wrong_format).
func memoryPartOf(ownerType, rel string) (part memoryPart, ok bool) {
	segs := strings.Split(rel, "/")
	switch {
	case len(segs) == 2 && segs[0] == memoryNotesDir:
		part, ok = memoryPartNote, memoryNoteName.MatchString(segs[1])
	case len(segs) == 3 && segs[0] == memoryRetrosDir && ownerType == ElementTypeAgent:
		_, err := time.Parse(memoryRetroDate, segs[1])
		part, ok = memoryPartRetro, err == nil && memoryRetroName.MatchString(segs[2])
	case len(segs) == 2 && segs[0] == memoryCarryDir && ownerType == ElementTypeWorkspace:
		id, found := strings.CutSuffix(segs[1], memoryNoteSuffix)
		part, ok = memoryPartSummary, found && id != ""
	default:
		return 0, false
	}
	for _, s := range segs[1:] {
		if good, _ := SafeFileName(s); !good {
			return part, false
		}
	}
	return part, ok
}

// memoryNoteID is the id a note's front matter must carry: its file name
// without .md (B5-04).
func memoryNoteID(rel string) string {
	return strings.TrimSuffix(path.Base(rel), memoryNoteSuffix)
}

// memorySummaryAgent is the agent id a summary is about: its file name
// without .md (M1b; B5-15 renames it to the new or target agent id).
func memorySummaryAgent(rel string) string {
	return strings.TrimSuffix(path.Base(rel), memoryNoteSuffix)
}

// memoryRef is the owned ref of owner's memory, agent_memory:<owner ref>
// (B5-01).
func memoryRef(owner ElementRef) ElementRef {
	return ElementRef{Type: ElementTypeAgentMemory, ID: refText(owner)}
}

// memoryExcludeEffect is what leaving an owner's memory out means on the
// other install (CatalogItem.ExcludeEffect, r3 I12).
const memoryExcludeEffect = "Its saved notes, retrospectives and summaries stay on this install."

// Catalog lists the one named memory child of every owner: every agent of
// the running config that is not a core agent, then every workspace (CA
// rulings 83 C-4 and 85: the server names it "Agent memory" or "Shared
// memory"). An owner with no memory room still has its child: Memory
// ticked with zero notes is reviewed as "No saved notes" (B5-06).
func (memoryKind) Catalog(h Host) ([]CatalogItem, error) {
	var out []CatalogItem
	seen := map[string]bool{}
	add := func(owner ElementRef) {
		ref := refText(memoryRef(owner))
		if seen[ref] {
			return
		}
		seen[ref] = true
		out = append(out, CatalogItem{
			Ref: ref, Kind: ElementTypeAgentMemory, ID: refText(owner), Name: memoryRowName(owner.Type),
			Exportable: true, Owner: refText(owner), ExcludeEffect: memoryExcludeEffect,
		})
	}
	if cfg := h.RunningConfig(); cfg != nil {
		for _, a := range cfg.Agents.List {
			if a.ID != "" && !h.IsCoreAgent(a.ID) {
				add(ElementRef{Type: ElementTypeAgent, ID: a.ID})
			}
		}
	}
	list, err := listWorkspacesForExport(h)
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		add(ElementRef{Type: ElementTypeWorkspace, ID: s.ID})
	}
	return out, nil
}

func (memoryKind) Dependencies(Host, []ElementRef) ([]ElementRef, error) { return nil, nil }

// Owned adds the one memory child agent_memory:<owner ref> of an agent or a
// workspace owner when types has Memory (B5-01); nothing otherwise.
func (memoryKind) Owned(_ Host, owner ElementRef, types []string) ([]ElementRef, error) {
	if !hasType(types, IncludeMemory) || (owner.Type != ElementTypeAgent && owner.Type != ElementTypeWorkspace) {
		return nil, nil
	}
	return []ElementRef{memoryRef(owner)}, nil
}

// Check is the reader rule of one memory element (B5-10, B5-11), on top of
// the base's ref and owner rules: schema, owner binding (source_id is the
// owner ref, the owner an agent or workspace element of the bundle), one
// element per owner, every file in the D5-1 layout of its owner type, every
// name per the B5-04 patterns, every note parsed by the quiet parser with
// its id equal to its file name, every summary about an agent of the bundle.
func (memoryKind) Check(el ManifestElement, m *Manifest, payload PayloadSource) error {
	if el.Schema > memorySchema {
		return newErr(CodeElementSchemaTooNew, "element", el.SourceID)
	}
	owner, ok := memoryOwnerRef(el.SourceID)
	if !ok || el.Owner != el.SourceID || (m != nil && !manifestHasElement(m, owner.Type, owner.ID)) {
		return newErr(CodeManifestMismatch, "reason", ManifestReasonOwnerMismatch, "element", el.SourceID)
	}
	if m != nil && memoryElementCount(m, el.SourceID) > 1 {
		return newErr(CodeManifestMismatch, "reason", ManifestReasonDuplicateRef, "element", el.SourceID)
	}
	for _, p := range el.Files {
		if err := checkMemoryFile(el, owner, m, payload, p); err != nil {
			return err
		}
	}
	return nil
}

// memoryOutsideLayout is details.reason of the unsafe_path refusal of a
// memory file outside its owner's D5-1 layout (B5-10).
const memoryOutsideLayout = "outside the memory layout"

// checkMemoryFile checks one file p of the memory element el of owner: a
// path outside the D5-1 layout of the owner type is unsafe_path with reason
// "outside the memory layout" (B5-10); a path in the layout whose names,
// size, note or summary fail B5-11 is invalid_element (a reserved or unsafe
// file name such as CON.md included: B5-11, B5-S-11).
func checkMemoryFile(el ManifestElement, owner ElementRef, m *Manifest, payload PayloadSource, p string) error {
	outside := func() error {
		return newErr(CodeUnsafePath, "element", el.SourceID, "file", p, "reason", memoryOutsideLayout)
	}
	fileOwner, rel, ok := memoryRoomPath(p)
	if !ok || fileOwner != owner {
		return outside()
	}
	part, ok := memoryPartOf(owner.Type, rel)
	if part == 0 {
		return outside()
	}
	invalid := func() error {
		return newErr(CodeInvalidElement, "element_type", ElementTypeAgentMemory, "element", refText(memoryRef(owner)), "file", p)
	}
	// The owner folder and the part folder are fixed and safe here (the
	// owner ID passed SafeFileName in memoryOwnerRef), so a path that is
	// still unsafe has an unsafe date folder or file name.
	if safe, _ := SafePackagePath(p); !ok || !safe {
		return invalid()
	}
	if size, found := payload.Size(p); !found || size > CapMemoryFileBytes {
		return invalid()
	}
	switch part {
	case memoryPartNote:
		raw, err := readPayloadFile(payload, p, CapMemoryFileBytes)
		if err != nil {
			return err
		}
		if !memoryNoteValid(rel, raw) {
			return invalid()
		}
	case memoryPartSummary:
		if m != nil && !manifestHasElement(m, ElementTypeAgent, memorySummaryAgent(rel)) {
			return invalid()
		}
	}
	return nil
}

// manifestHasElement reports an element of type t with source id id in m.
func manifestHasElement(m *Manifest, t, id string) bool {
	for _, e := range m.Elements {
		if e.Type == t && e.SourceID == id {
			return true
		}
	}
	return false
}

// memoryElementCount counts the memory elements of m with source id ownerRef.
func memoryElementCount(m *Manifest, ownerRef string) int {
	n := 0
	for _, e := range m.Elements {
		if e.Type == ElementTypeAgentMemory && e.SourceID == ownerRef {
			n++
		}
	}
	return n
}

// Review row and left-out wording of the memory kind (spec-b5-memory.md
// B5-05, B5-06, B5-09, "Screen text"; CA rulings 83 C-4, 85(2) and 100).
// Server-written; the page shows them as sent.
const (
	memoryNameAgent      = "Agent memory"  // row name of the memory of an agent (CA 83 C-4, 85(2))
	memoryNameWorkspace  = "Shared memory" // row name of the memory of a workspace
	memoryKindLabel      = "Memory"
	memoryNoNotes        = "No saved notes"
	memoryDisclosureCode = "memory_copied"
	memoryDisclosureMsg  = "Saved notes, retrospectives and summaries are copied exactly as they were written. If one holds a password or key, it goes with the bundle."
	// memoryLeftOutMax is the most items one left-out row lists (B5-05).
	memoryLeftOutMax = 50
)

// Left-out reasons of rejected memory files (B5-04).
const (
	memoryReasonTooLarge         = "too_large"
	memoryReasonUnreadable       = "unreadable"
	memoryReasonWrongFormat      = "wrong_format"
	memoryReasonAgentNotInBundle = "agent_not_in_bundle"
)

// memoryReasonOrder is the order the left-out rows of one owner are written.
var memoryReasonOrder = []string{
	LeftOutReasonLink, LeftOutReasonSpecialFile, memoryReasonTooLarge,
	memoryReasonUnreadable, memoryReasonWrongFormat, memoryReasonAgentNotInBundle,
}

// memoryRowName is the server-written name of the memory of an owner of
// ownerType (CA rulings 83 C-4, 85(2)).
func memoryRowName(ownerType string) string {
	if ownerType == ElementTypeWorkspace {
		return memoryNameWorkspace
	}
	return memoryNameAgent
}

// memoryOwnerRef parses an owner ref "<agent|workspace>:<id>" whose id is
// one safe name.
func memoryOwnerRef(s string) (ElementRef, bool) {
	t, id, found := strings.Cut(s, ":")
	if !found || (t != ElementTypeAgent && t != ElementTypeWorkspace) {
		return ElementRef{}, false
	}
	if good, _ := SafeFileName(id); !good {
		return ElementRef{}, false
	}
	return ElementRef{Type: t, ID: id}, true
}

// Collect captures the memory room of each owner (B5-02 to B5-09, B5-25,
// B5-26): one review row per owner (also with zero files), one element per
// owner with at least one file, left-out rows per owner and reason, and one
// memory_copied disclosure naming every memory ref that carries a file.
// Refs of other types are ignored; a memory ref naming no agent or
// workspace is an error.
func (memoryKind) Collect(ctx context.Context, h Host, refs []ElementRef) (KindCapture, error) {
	var kc KindCapture
	var copied []string
	for _, ref := range refs {
		if ref.Type != ElementTypeAgentMemory {
			continue
		}
		owner, ok := memoryOwnerRef(ref.ID)
		if !ok {
			return KindCapture{}, fmt.Errorf("omnpkg: memory ref %q names no agent or workspace", refText(ref))
		}
		mc, err := collectMemoryOwner(ctx, h, owner)
		if err != nil {
			return KindCapture{}, err
		}
		row := mc.row()
		kc.Rows = append(kc.Rows, row)
		if len(mc.files) > 0 {
			kc.Elements = append(kc.Elements, mc.element())
			copied = append(copied, row.Ref)
		}
		kc.LeftOut = append(kc.LeftOut, mc.leftOut()...)
	}
	if len(copied) > 0 {
		kc.Disclosures = append(kc.Disclosures, PlanDisclosure{Code: memoryDisclosureCode, Message: memoryDisclosureMsg, Refs: copied})
	}
	return kc, nil
}

// memoryCapture is the capture of one owner's memory room.
type memoryCapture struct {
	h         Host
	owner     ElementRef
	ownerRef  string
	ownerName string
	room      *os.Root
	travels   map[string]bool // agent ids of this bundle (summaries, B5-26)
	files     []BundleFile
	counts    map[memoryPart]int
	bytes     int64
	rejected  map[string][]string // reason → room-relative paths, or agent names
}

// collectMemoryOwner reads the room of owner: the room is acquired from the
// owner's trusted home (B5-02), then notes, retrospectives (agent) and
// summaries (workspace) are captured in that order (B5-07).
func collectMemoryOwner(ctx context.Context, h Host, owner ElementRef) (*memoryCapture, error) {
	mc := &memoryCapture{
		h: h, owner: owner, ownerRef: refText(owner), ownerName: memoryOwnerName(h, owner),
		travels: map[string]bool{}, counts: map[memoryPart]int{}, rejected: map[string][]string{},
	}
	if sel := h.Run().Selection; sel != nil {
		for _, id := range sel.AgentIDs {
			mc.travels[id] = true
		}
	}
	home, err := memoryOwnerHome(h, owner)
	if err != nil {
		return nil, err
	}
	room, found, err := mc.openRoom(home)
	if err != nil {
		return nil, err
	}
	if !found {
		return mc, nil
	}
	defer room.Close()
	mc.room = room
	if err := mc.walk(ctx); err != nil {
		return nil, err
	}
	return mc, nil
}

// memoryOwnerHome is the folder that holds the owner's .omnipus room: the
// agent's home as the runtime resolves it (Host.AgentHomeDir, custom homes
// honoured, CA rulings 86 and 87), or the workspace folder of the shared room
// (memrooms.ResolveWorkspaceSharedRoom, ruling 86).
func memoryOwnerHome(h Host, owner ElementRef) (string, error) {
	if owner.Type == ElementTypeAgent {
		return h.AgentHomeDir(owner.ID)
	}
	return filepath.Dir(memrooms.ResolveWorkspaceSharedRoom(h.Home(), owner.ID).Root), nil
}

// memoryOwnerName is the owner's display name for the element and the
// left-out texts: the agent's name in the running config, or the workspace's
// recorded name read through the no-follow capture. It falls back to the ID:
// a name that cannot be read changes only the words, never what travels.
func memoryOwnerName(h Host, owner ElementRef) string {
	if owner.Type == ElementTypeAgent {
		return memoryAgentName(h, owner.ID)
	}
	if st, err := captureWorkspace(h, owner.ID); err == nil && st.Workspace.Name != "" {
		return st.Workspace.Name
	}
	return owner.ID
}

// memoryAgentName is the name of agent id in the running config, else id.
func memoryAgentName(h Host, id string) string {
	if cfg := h.RunningConfig(); cfg != nil {
		for _, a := range cfg.Agents.List {
			if a.ID == id && a.Name != "" {
				return a.Name
			}
		}
	}
	return id
}

// refuse is the memory_not_exportable refusal of this owner (B5-25, R-B5-6).
func (mc *memoryCapture) refuse(file, reason string) *PackageError {
	return newErr(CodeMemoryNotExportable, "owner", mc.ownerRef, "file", file, "reason", reason)
}

// reject lists item as left out with reason (B5-04); agent names once.
func (mc *memoryCapture) reject(reason, item string) {
	if reason == memoryReasonAgentNotInBundle && slices.Contains(mc.rejected[reason], item) {
		return
	}
	mc.rejected[reason] = append(mc.rejected[reason], item)
}

// openRoom acquires the room below home (B5-02): home opened as a root, the
// .omnipus entry Lstat'ed (a link or other non-folder is listed and nothing
// of it is read), the room opened as a root of its own, and its handle
// checked to be the entry Lstat'ed. found is false for an absent home or
// room, or a rejected .omnipus entry: the room is empty and nothing is
// created. A room that cannot be opened refuses the export (B5-25: never an
// apparently empty export of an unreadable room).
func (mc *memoryCapture) openRoom(home string) (room *os.Root, found bool, err error) {
	unreadable := func(cause error) error {
		return fmt.Errorf("%w: %w", mc.refuse(memoryRoomDir, MemoryReasonFolderUnreadable), cause)
	}
	hr, err := os.OpenRoot(home)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, unreadable(err)
	}
	defer hr.Close()
	fi, err := hr.Lstat(memoryRoomDir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, false, nil
	case err != nil:
		return nil, false, unreadable(err)
	case fi.Mode()&fs.ModeSymlink != 0:
		mc.reject(LeftOutReasonLink, memoryRoomDir)
		return nil, false, nil
	case !fi.IsDir():
		mc.reject(LeftOutReasonSpecialFile, memoryRoomDir)
		return nil, false, nil
	}
	room, err = hr.OpenRoot(memoryRoomDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil // removed after the Lstat: never there (B5-25)
	}
	if err != nil {
		return nil, false, unreadable(err)
	}
	if st, serr := room.Stat("."); serr != nil || !os.SameFile(fi, st) {
		_ = room.Close() // nothing was read through it
		return nil, false, mc.refuse(memoryRoomDir, MemoryReasonChangedWhileReading)
	}
	return room, true, nil
}

// list lists the room folder rel without following a link (ListDirIn). An
// absent folder lists nothing; a folder that turned into a link is listed as
// left out (B5-04); a folder that cannot be read refuses the export (B5-25).
func (mc *memoryCapture) list(rel string) ([]RootedEntry, error) {
	ents, err := ListDirIn(mc.room, rel, StableReadOptions{File: rel, Code: CodeMemoryNotExportable})
	var pe *PackageError
	switch {
	case err == nil:
		return ents, nil
	case errors.Is(err, fs.ErrNotExist):
		return nil, nil
	case errors.As(err, &pe) && pe.Detail["check"] == CheckLink:
		mc.reject(LeftOutReasonLink, rel)
		return nil, nil
	}
	return nil, fmt.Errorf("%w: %w", mc.refuse(rel, MemoryReasonFolderUnreadable), err)
}

// folderOK reports whether the room entry e at rel is a folder to list; a
// link or anything else is listed as left out (B5-04).
func (mc *memoryCapture) folderOK(rel string, e RootedEntry) bool {
	switch {
	case e.Mode&fs.ModeSymlink != 0:
		mc.reject(LeftOutReasonLink, rel)
		return false
	case !e.Mode.IsDir():
		mc.reject(LeftOutReasonSpecialFile, rel)
		return false
	}
	return true
}

// walk captures the room's parts in bundle order: notes, then
// retrospectives (agent owner) or summaries (workspace owner) (B5-03,
// B5-07). Every other entry of the room (.index/, counters.jsonl, other
// names) is never memory: not opened, not listed.
func (mc *memoryCapture) walk(ctx context.Context) error {
	top, err := mc.list(".")
	if err != nil {
		return err
	}
	byName := make(map[string]RootedEntry, len(top))
	for _, e := range top {
		byName[e.Name] = e
	}
	second, secondPart := memoryRetrosDir, memoryPartRetro
	if mc.owner.Type == ElementTypeWorkspace {
		second, secondPart = memoryCarryDir, memoryPartSummary
	}
	for _, p := range []struct {
		dir  string
		part memoryPart
	}{{memoryNotesDir, memoryPartNote}, {second, secondPart}} {
		e, found := byName[p.dir]
		if !found || !mc.folderOK(p.dir, e) {
			continue
		}
		ents, err := mc.list(p.dir)
		if err != nil {
			return err
		}
		if p.part == memoryPartRetro {
			err = mc.retros(ctx, ents)
		} else {
			err = mc.leaves(ctx, p.dir, p.part, ents)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// leaves captures the *.md entries of the folder dir (notes or summaries);
// sub-folders and other names are never memory (B5-03).
func (mc *memoryCapture) leaves(ctx context.Context, dir string, part memoryPart, ents []RootedEntry) error {
	for _, e := range ents {
		if e.Mode.IsDir() || !strings.HasSuffix(e.Name, memoryNoteSuffix) {
			continue
		}
		if err := mc.leaf(ctx, dir+"/"+e.Name, e, part); err != nil {
			return err
		}
	}
	return nil
}

// retros captures the entries of every folder in retros/ (agent owner,
// B5-03); a folder that is not a calendar date rejects its files as
// wrong_format (B5-04). Plain files directly in retros/ are never memory.
func (mc *memoryCapture) retros(ctx context.Context, days []RootedEntry) error {
	for _, d := range days {
		rel := memoryRetrosDir + "/" + d.Name
		if d.Mode&fs.ModeSymlink != 0 {
			mc.reject(LeftOutReasonLink, rel)
			continue
		}
		if !d.Mode.IsDir() {
			continue
		}
		ents, err := mc.list(rel)
		if err != nil {
			return err
		}
		for _, e := range ents {
			if e.Mode.IsDir() {
				continue
			}
			if err := mc.leaf(ctx, rel+"/"+e.Name, e, memoryPartRetro); err != nil {
				return err
			}
		}
	}
	return nil
}

// leaf applies the rule order of B5-04 to one candidate: link or special
// file, then name, then (summary) its agent travels, then size, then read
// (B5-25), then (note) parse. A file that travels is captured from the bytes
// read, so the bundle carries exactly what was checked.
func (mc *memoryCapture) leaf(ctx context.Context, rel string, e RootedEntry, want memoryPart) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch {
	case e.Mode&fs.ModeSymlink != 0:
		mc.reject(LeftOutReasonLink, rel)
		return nil
	case !e.Mode.IsRegular():
		mc.reject(LeftOutReasonSpecialFile, rel)
		return nil
	}
	if part, ok := memoryPartOf(mc.owner.Type, rel); !ok || part != want {
		mc.reject(memoryReasonWrongFormat, rel)
		return nil
	}
	if want == memoryPartSummary {
		if agent := memorySummaryAgent(rel); !mc.travels[agent] {
			mc.reject(memoryReasonAgentNotInBundle, memoryAgentName(mc.h, agent))
			return nil
		}
	}
	if e.Size > CapMemoryFileBytes {
		mc.reject(memoryReasonTooLarge, rel)
		return nil
	}
	raw, reason, err := mc.read(rel)
	switch {
	case err != nil:
		return err
	case reason == memoryReadAbsent:
		return nil
	case reason != "":
		mc.reject(reason, rel)
		return nil
	case want == memoryPartNote && !memoryNoteValid(rel, raw):
		mc.reject(memoryReasonWrongFormat, rel)
		return nil
	}
	bf, err := CaptureBytes(mc.h, memoryPackagePath(mc.owner, rel), raw, 0o644)
	if err != nil {
		return err
	}
	mc.files = append(mc.files, bf)
	mc.counts[want]++
	mc.bytes += bf.Size
	return nil
}

// memoryReadAbsent is read's answer for a file that vanished after it was
// listed: never there, not listed (B5-25).
const memoryReadAbsent = "absent"

// read copies rel through the base's rooted no-follow stable read
// (ReadStableIn, base S6; no opener of its own). It answers the bytes, or a
// left-out reason (link, special_file, too_large, unreadable) or
// memoryReadAbsent; a file that keeps changing refuses the export with
// memory_not_exportable changed_while_reading (B5-25).
func (mc *memoryCapture) read(rel string) ([]byte, string, error) {
	var buf bytes.Buffer
	o := StableReadOptions{File: rel, MaxBytes: CapMemoryFileBytes, Code: CodeMemoryNotExportable, Detail: []string{"owner", mc.ownerRef}}
	present, err := ReadStableIn(mc.room, rel, o, func(r io.Reader) error {
		buf.Reset()
		_, cerr := io.Copy(&buf, r)
		return cerr
	})
	if err == nil {
		if !present {
			return nil, memoryReadAbsent, nil
		}
		return buf.Bytes(), "", nil
	}
	var pe *PackageError
	if !errors.As(err, &pe) || pe.Code != CodeMemoryNotExportable {
		return nil, "", err
	}
	switch pe.Detail["check"] {
	case CheckLink:
		return nil, LeftOutReasonLink, nil
	case CheckNotRegular:
		return nil, LeftOutReasonSpecialFile, nil
	case CheckTooLarge:
		return nil, memoryReasonTooLarge, nil
	case CheckUnreadable:
		return nil, memoryReasonUnreadable, nil
	case CheckChangedWhileReading:
		// The stable read also answers this for a file removed between its
		// listing and its open; that file was never there (B5-25).
		if _, lerr := mc.room.Lstat(filepath.FromSlash(rel)); errors.Is(lerr, fs.ErrNotExist) {
			return nil, memoryReadAbsent, nil
		}
		return nil, "", mc.refuse(rel, MemoryReasonChangedWhileReading)
	}
	return nil, "", err
}

// memoryNoteValid applies the note format rule of B5-04 to raw: front
// matter the memory parser reads, and an id equal to the file name without
// .md. The parser is the quiet one (B5-19): nothing is logged.
func memoryNoteValid(rel string, raw []byte) bool {
	mf, _, err := memrooms.ParseMemoryFileQuiet(raw)
	return err == nil && mf.Frontmatter.ID == memoryNoteID(rel)
}

// row is the review row of the owner (B5-06): counts with every part, the
// size and one plain detail line, and no file list.
func (mc *memoryCapture) row() ItemRow {
	n, m, k := mc.counts[memoryPartNote], mc.counts[memoryPartRetro], mc.counts[memoryPartSummary]
	return ItemRow{
		Ref: refText(memoryRef(mc.owner)), Kind: ElementTypeAgentMemory, KindLabel: memoryKindLabel,
		SourceID: mc.ownerRef, Name: memoryRowName(mc.owner.Type), Action: RowActionExport, Owner: mc.ownerRef,
		Bytes: mc.bytes, FileCount: len(mc.files),
		Counts:  map[string]int{"notes": n, "retrospectives": m, "summaries": k},
		Details: []string{memoryDetail(n, m, k, mc.bytes)},
	}
}

// element is the bundle element of the owner (B5-07, D5-1).
func (mc *memoryCapture) element() BundleElement {
	el := ManifestElement{
		Type: ElementTypeAgentMemory, Schema: memorySchema, SourceID: mc.ownerRef, Name: mc.ownerName,
		Ref: refText(memoryRef(mc.owner)), Owner: mc.ownerRef, Bytes: mc.bytes,
	}
	for _, f := range mc.files {
		el.Files = append(el.Files, f.Path)
	}
	return BundleElement{Element: el, Files: mc.files}
}

// leftOut is one row per reason (B5-05): at most memoryLeftOutMax items,
// the message giving the rest as a number. Paths and names only.
func (mc *memoryCapture) leftOut() []LeftOutItem {
	var out []LeftOutItem
	for _, reason := range memoryReasonOrder {
		items := mc.rejected[reason]
		if len(items) == 0 {
			continue
		}
		shown := items[:min(len(items), memoryLeftOutMax)]
		list := strings.Join(shown, ", ")
		if more := len(items) - len(shown); more > 0 {
			list += fmt.Sprintf(" … and %d more", more)
		}
		out = append(out, LeftOutItem{
			Type: ElementTypeAgentMemory, Reason: reason, Ref: refText(memoryRef(mc.owner)),
			Items: append([]string(nil), shown...), Message: memoryLeftOutMessage(reason, mc.ownerName, list),
		})
	}
	return out
}

// memoryLeftOutMessage is the Screen text of a left-out row.
func memoryLeftOutMessage(reason, owner, items string) string {
	switch reason {
	case LeftOutReasonLink:
		return "Links in the memory of " + owner + " are not included: " + items + "."
	case LeftOutReasonSpecialFile:
		return "Items in the memory of " + owner + " that are not ordinary files are not included: " + items + "."
	case memoryReasonTooLarge:
		return "Saved notes over " + memorySize(CapMemoryFileBytes) + " are not included: " + items + ". They stay on this install."
	case memoryReasonUnreadable:
		return "These memory files of " + owner + " could not be opened and are not included: " + items + "."
	case memoryReasonAgentNotInBundle:
		return "End-of-chat summaries of agents not in this bundle are not included: " + items + "."
	}
	return "These files in the memory of " + owner + " are not in the format Omnipus writes, so they are not included: " + items + ". They stay on this install."
}

// memoryDetail is the review row detail (Screen text, CA ruling 100):
// "{n} saved notes, {m} retrospectives, {k} end-of-chat summaries ({size})",
// singular for 1, zero parts left out, "No saved notes" when all are zero.
func memoryDetail(notes, retros, summaries int, size int64) string {
	var parts []string
	for _, p := range []struct {
		n           int
		one, plural string
	}{
		{notes, "saved note", "saved notes"},
		{retros, "retrospective", "retrospectives"},
		{summaries, "end-of-chat summary", "end-of-chat summaries"},
	} {
		switch {
		case p.n == 1:
			parts = append(parts, "1 "+p.one)
		case p.n > 1:
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.plural))
		}
	}
	if len(parts) == 0 {
		return memoryNoNotes
	}
	return strings.Join(parts, ", ") + " (" + memorySize(size) + ")"
}

// memorySize is a byte size in the existing review format (B1 review
// contents, the page's formatBytes): "500 B", "2.0 KB", "1.5 MB".
func memorySize(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d B", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

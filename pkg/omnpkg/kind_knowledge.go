package omnpkg

// kind_knowledge.go — the knowledge kind (epic #1094 landing 1, B6: D6-1,
// D6-3, B6W-05, B6W-08 with the marker rule). One element per knowledge base
// inside a workspace's work tree, id OwnedSourceID(ws, folder) (CA point 13,
// B7 M4). Owned by the workspace-kinds lane (BE4).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
)

// knowledgeKindLabel is the one group heading of knowledge-base rows: the
// export review and the import preview read it, so one element has one name
// on both screens (CA ruling 134).
const knowledgeKindLabel = "Knowledge"

// knowledgeRootFolder is the folder value of a knowledge base that is the
// work tree itself (its id is "<ws>/.").
const knowledgeRootFolder = "."

// kbDescriptor is kb.json (D6-3): the folder relative to work/ and its
// marker folders, so an empty marker folder still arrives (F07).
type kbDescriptor struct {
	Folder  string   `json:"folder"`
	Markers []string `json:"markers"`
}

type knowledgeKind struct{}

func init() { RegisterKind(knowledgeKind{}) }

func (knowledgeKind) Info() KindInfo {
	return KindInfo{
		Type:          ElementTypeKnowledge,
		Schema:        1,
		Prefix:        workspacesPrefix,
		MaxFileBytes:  workPayloadMaxBytes,
		OwnerTypes:    []string{ElementTypeWorkspace},
		Order:         OrderKnowledge,
		WritePhase:    PhaseBeforeAgents,
		PublishPhase:  PhaseBeforeAgents,
		LabelOne:      "knowledge base",
		LabelMany:     knowledgeKindLabel,
		IncludeOption: IncludeKnowledge,
		FreeTextNoun:  "knowledge notes",
	}
}

// listBases lists the knowledge bases of workspace ws through the no-follow
// listing.
func listBases(h Host, ws string) ([]knowledge.WorkspaceKnowledgeBase, error) {
	return knowledge.ListWorkspaceKnowledgeBases(ws, func(rel string) ([]fs.DirEntry, error) { return workspaceListDir(h, rel) })
}

func baseFolder(kb knowledge.WorkspaceKnowledgeBase) string {
	if kb.Path == "" {
		return knowledgeRootFolder
	}
	return kb.Path
}

func baseMarkers(kb knowledge.WorkspaceKnowledgeBase) []string {
	var m []string
	if kb.Obsidian {
		m = append(m, knowledge.ObsidianMarkerDirName)
	}
	if kb.Omnipus {
		m = append(m, knowledge.MarkerDirName)
	}
	return m
}

// knowledgeUnlistedReason is the plain reason of a workspace whose
// knowledge bases could not be listed (CA ruling 56).
const knowledgeUnlistedReason = "The knowledge bases of this workspace could not be read, so they can't be exported now."

// Catalog lists one item per knowledge base, owned by its workspace. The
// base at the work-folder root is labelled so it cannot be mistaken for the
// work files item (CA ruling 56).
func (knowledgeKind) Catalog(h Host) ([]CatalogItem, error) {
	listing, err := listWorkspacesForExport(h)
	if err != nil {
		return nil, err
	}
	var out []CatalogItem
	for _, s := range listing {
		bases, err := listBases(h, s.ID)
		if err != nil {
			// CA ruling 56: only this workspace's row is marked; its bases are
			// unknown, so one row with an empty local ID stands for them (a
			// real base always has one, "." for the work-folder root).
			id := OwnedSourceID(s.ID, "")
			out = append(out, CatalogItem{
				Ref: ElementTypeKnowledge + ":" + id, Kind: ElementTypeKnowledge, ID: id,
				Name: "Knowledge bases of " + s.Name, Reason: knowledgeUnlistedReason,
				Owner: ElementTypeWorkspace + ":" + s.ID,
			})
			continue
		}
		for _, kb := range bases {
			id := OwnedSourceID(s.ID, baseFolder(kb))
			name := kb.Path
			if name == "" {
				name = "Knowledge base of " + s.Name + " (whole work folder)"
			}
			out = append(out, CatalogItem{
				Ref: ElementTypeKnowledge + ":" + id, Kind: ElementTypeKnowledge, ID: id, Name: name,
				Exportable: true, Owner: ElementTypeWorkspace + ":" + s.ID,
			})
		}
	}
	return out, nil
}

func (knowledgeKind) Dependencies(Host, []ElementRef) ([]ElementRef, error) { return nil, nil }

// Owned returns every knowledge base of the workspace when knowledge is
// included. Bases that cannot be listed are the one stand-in item the catalog
// shows for them, so a request can leave them out by name; Collect refuses it.
func (knowledgeKind) Owned(h Host, owner ElementRef, types []string) ([]ElementRef, error) {
	if owner.Type != ElementTypeWorkspace || !hasType(types, IncludeKnowledge) {
		return nil, nil
	}
	bases, err := listBases(h, owner.ID)
	if err != nil {
		//nolint:nilerr // not swallowed: the stand-in is refused by Collect or left out by name
		return []ElementRef{{Type: ElementTypeKnowledge, ID: OwnedSourceID(owner.ID, "")}}, nil
	}
	out := make([]ElementRef, 0, len(bases))
	for _, kb := range bases {
		out = append(out, ElementRef{Type: ElementTypeKnowledge, ID: OwnedSourceID(owner.ID, baseFolder(kb))})
	}
	return out, nil
}

// workFilesSelected reports whether work_files:<ws>/work is in the run's
// selection (then the notes travel with the work files, D6-3).
func workFilesSelected(h Host, ws string) bool {
	sel := h.Run().Selection
	if sel == nil {
		return false
	}
	want := ElementRef{Type: ElementTypeWorkFiles, ID: OwnedSourceID(ws, workFilesLocalID)}
	for _, it := range sel.Items {
		if it.Ref == want {
			return true
		}
	}
	return false
}

// Collect writes one kb.json per base (kb/<n>.json, n counting the bases of
// the workspace in path order from 1) and, only when the workspace's work
// files are not in the selection, the base's files (B6W-05).
func (knowledgeKind) Collect(ctx context.Context, h Host, refs []ElementRef) (KindCapture, error) {
	var capt KindCapture
	bases := map[string][]knowledge.WorkspaceKnowledgeBase{}
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return KindCapture{}, err
		}
		if ref.Type != ElementTypeKnowledge {
			continue
		}
		ws, folder, ok := splitOwned(ref.ID)
		if _, done := bases[ws]; !done {
			list, err := listBases(h, ws)
			if err != nil {
				return KindCapture{}, err
			}
			bases[ws] = list
		}
		if !ok {
			// The stand-in of bases that could not be listed (Owned), and now
			// they can: refused, never dropped without a word.
			return KindCapture{}, newErr(CodeWorkspaceNotExportable, "reason", WorkspaceReasonFileChanged, "workspace_id", ws)
		}
		n, markers := 0, []string(nil)
		for i, kb := range bases[ws] {
			if baseFolder(kb) == folder {
				n, markers = i+1, baseMarkers(kb)
				break
			}
		}
		if n == 0 {
			// The base was chosen from the catalog and is gone now: the
			// export fails naming it rather than shipping less than chosen.
			return KindCapture{}, newErr(CodeWorkspaceNotExportable, "reason", WorkspaceReasonFileChanged, "file", folder)
		}
		desc, err := json.Marshal(kbDescriptor{Folder: folder, Markers: markers})
		if err != nil {
			return KindCapture{}, err
		}
		el := ManifestElement{
			Type: ElementTypeKnowledge, Schema: 1, SourceID: ref.ID, Name: folder,
			Ref: ElementTypeKnowledge + ":" + ref.ID, Owner: ElementTypeWorkspace + ":" + ws,
		}
		descFile, err := workspaceCaptureBytes(h, workspacesPrefix+ws+"/kb/"+strconv.Itoa(n)+".json", desc, 0o644)
		if err != nil {
			return KindCapture{}, err
		}
		files := []BundleFile{descFile}
		notes := 0
		if !workFilesSelected(h, ws) {
			sub := folder
			if sub == knowledgeRootFolder {
				sub = ""
			}
			tree, err := listWork(h, ws, sub)
			if err != nil {
				return KindCapture{}, err
			}
			captured, err := captureWorkTree(ctx, h, ws, tree.Files)
			if err != nil {
				return KindCapture{}, err
			}
			notes = len(captured)
			files = append(files, captured...)
			capt.LeftOut = append(capt.LeftOut, workLeftOutRows(el.Ref, tree.LeftOut)...)
		}
		for _, f := range files {
			el.Files = append(el.Files, f.Path)
			el.Bytes += f.Size
		}
		capt.Elements = append(capt.Elements, BundleElement{Element: el, Files: files})
		capt.Rows = append(capt.Rows, ItemRow{
			Ref: el.Ref, Kind: ElementTypeKnowledge, KindLabel: knowledgeKindLabel, SourceID: ref.ID,
			Name: el.Name, Action: RowActionExport, Owner: el.Owner, Bytes: el.Bytes,
			FileCount: len(files), Counts: map[string]int{"notes": notes},
		})
	}
	return capt, nil
}

// Check: owner and id prefix, one kb/<n>.json that is strict with folder =
// the id suffix and markers a non-empty subset of the two names (marker),
// notes only under work/<folder>/ (B6W-08), and no notes at all while the
// bundle holds work_files of the same workspace: those notes are listed by
// work_files, and a path is listed by exactly one element (D6-3, CA ruling
// 179 item 1). Such a bundle is refused here, before any write.
func (knowledgeKind) Check(el ManifestElement, m *Manifest, payload PayloadSource) error {
	if el.Schema > 1 {
		return newErr(CodeElementSchemaTooNew, "type", el.Type, "schema", strconv.Itoa(el.Schema))
	}
	ws, err := checkOwnedPrefix(el, m)
	if err != nil {
		return err
	}
	_, folder, _ := splitOwned(el.SourceID)
	kbPrefix := workspacesPrefix + ws + "/kb/"
	notesPrefix := workspacesPrefix + ws + "/work/"
	if folder != knowledgeRootFolder {
		notesPrefix += folder + "/"
	}
	var descPath string
	for _, f := range el.Files {
		switch {
		case strings.HasPrefix(f, kbPrefix) && strings.HasSuffix(f, ".json") && !strings.Contains(strings.TrimPrefix(f, kbPrefix), "/"):
			if descPath != "" {
				return invalidElement(el, "path", f)
			}
			descPath = f
		case strings.HasPrefix(f, notesPrefix) && workCarriable(strings.TrimPrefix(f, workspacesPrefix+ws+"/work/")):
			if bundleHasWorkFiles(m, ws) {
				return invalidElement(el, "path", f)
			}
		default:
			return invalidElement(el, "path", f)
		}
		if ok, reason := SafePackagePath(f); !ok {
			return invalidElement(el, "path", reason)
		}
	}
	if descPath == "" {
		return invalidElement(el, InvalidReasonMarker, "kb.json missing")
	}
	raw, err := readCapped(payload, descPath, workspaceMetaMaxBytes, true)
	if err != nil {
		return err
	}
	desc, err := decodeKB(raw)
	if err != nil || desc.Folder != folder || !validMarkers(desc.Markers) {
		return invalidElement(el, InvalidReasonMarker, descPath)
	}
	return nil
}

// bundleHasWorkFiles reports whether m holds the work_files element of
// workspace ws.
func bundleHasWorkFiles(m *Manifest, ws string) bool {
	if m == nil {
		return false
	}
	for _, e := range m.Elements {
		if e.Type == ElementTypeWorkFiles && e.SourceID == OwnedSourceID(ws, workFilesLocalID) {
			return true
		}
	}
	return false
}

func decodeKB(raw []byte) (kbDescriptor, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var d kbDescriptor
	if err := dec.Decode(&d); err != nil {
		return kbDescriptor{}, err
	}
	if dec.More() {
		return kbDescriptor{}, errors.New("trailing data")
	}
	return d, nil
}

func validMarkers(markers []string) bool {
	if len(markers) == 0 || len(markers) > 2 {
		return false
	}
	seen := map[string]bool{}
	for _, m := range markers {
		if (m != knowledge.MarkerDirName && m != knowledge.ObsidianMarkerDirName) || seen[m] {
			return false
		}
		seen[m] = true
	}
	return true
}

// kbDirs are the folders a knowledge base item creates: its folder (not for
// the work-folder root) and each marker folder in it (D6-3, F07).
func kbDirs(folder string, markers []string) []string {
	var dirs []string
	base := ""
	if folder != knowledgeRootFolder {
		dirs, base = append(dirs, folder), folder
	}
	for _, m := range markers {
		dirs = append(dirs, path.Join(base, m))
	}
	return dirs
}

// kbNotesPrefix is the bundle prefix of a base's notes and the rel base of
// those notes under work/.
func kbNotesPrefix(ws, folder string) (prefix, relBase string) {
	prefix = workspacesPrefix + ws + "/work/"
	if folder != knowledgeRootFolder {
		return prefix + folder + "/", folder
	}
	return prefix, ""
}

// Plan plans one phase-10 item per knowledge base: folder, markers and the
// notes the element carries; it follows its owner like work_files.
func (knowledgeKind) Plan(_ context.Context, h Host, els []ManifestElement, payload PayloadSource, preview bool) (KindPlan, error) {
	var kp KindPlan
	for _, el := range els {
		ws, folder, ok := splitOwned(el.SourceID)
		if !ok {
			return KindPlan{}, invalidElement(el, InvalidReasonOwnerPrefix, el.SourceID)
		}
		desc, err := kbDescriptorOf(payload, ws, folder)
		if err != nil {
			return KindPlan{}, err
		}
		prefix, relBase := kbNotesPrefix(ws, folder)
		set := workSet{dirs: kbDirs(folder, desc.Markers), files: elementWorkFiles(el.Files, prefix, relBase), base: relBase}
		it, row, err := planWorkItem(h, el, set, ItemRow{
			KindLabel: knowledgeKindLabel, Name: el.Name, FileCount: len(set.files),
			Counts: map[string]int{"notes": len(set.files)},
		}, preview)
		if err != nil {
			return KindPlan{}, err
		}
		kp.Items = append(kp.Items, it)
		kp.Rows = append(kp.Rows, row)
	}
	return kp, nil
}

// kbDescriptorOf finds the kb/<n>.json of base folder in workspace ws.
func kbDescriptorOf(payload PayloadSource, ws, folder string) (kbDescriptor, error) {
	prefix := workspacesPrefix + ws + "/kb/"
	for _, p := range payload.Paths() {
		rest, ok := strings.CutPrefix(p, prefix)
		if !ok || strings.Contains(rest, "/") || !strings.HasSuffix(rest, ".json") {
			continue
		}
		raw, err := readCapped(payload, p, workspaceMetaMaxBytes, true)
		if err != nil {
			return kbDescriptor{}, err
		}
		d, err := decodeKB(raw)
		if err == nil && d.Folder == folder && validMarkers(d.Markers) {
			return d, nil
		}
	}
	return kbDescriptor{}, newErr(CodeInvalidElement, "type", ElementTypeKnowledge, "element", ws+"/"+folder, "reason", InvalidReasonMarker)
}

// Write creates the folder, the markers and, when the element carries them,
// the notes (D6-10, W5). Which set was planned is told by the item's
// Fingerprint: the notes travel with the knowledge element only when
// work_files of the same workspace is not in the bundle (D6-3), and then
// they are the payload's files under the base's folder.
func (knowledgeKind) Write(ctx context.Context, h Host, it *JournalItem, payload PayloadSource) error {
	ws, folder, ok := splitOwned(strings.TrimPrefix(it.Ref, ElementTypeKnowledge+":"))
	if !ok {
		return fmt.Errorf("omnpkg: %s: not a knowledge ref", it.Ref)
	}
	desc, err := kbDescriptorOf(payload, ws, folder)
	if err != nil {
		return err
	}
	prefix, relBase := kbNotesPrefix(ws, folder)
	set := workSet{dirs: kbDirs(folder, desc.Markers), files: workFilesUnder(payload, prefix, relBase), base: relBase}.withExecutableRels(it.Executable)
	if !workSetMatches(set, it) {
		set.files = nil // the notes are work_files' (or the payload is not the planned one: refused in writeWorkItem)
	}
	return writeWorkItem(ctx, h, it, set, payload)
}

func (knowledgeKind) Publish(context.Context, Host, *JournalItem) error { return nil }

// Undo puts back the saved old bytes of the notes a Replace wrote over (Q3
// B, kind_work_overwrite.go), then removes only what the item's done
// receipts name; marker folders only when empty (D6-12, B6R table). The
// descriptor kb/<n>.json is never a target file (CA ruling 118).
//
// The shared file undo names an unproven note relative to work/; the
// unverified-addition entry wants it relative to the item's own folder
// (CA ruling 123: owner, the item's local folder, the relative note, so
// knowledge:ws/kb gives unverified_addition:workspace:ws/kb/u1.md). The
// collector of this call is wrapped to drop the "<folder>/" prefix; a note
// outside the folder is an error, never a silently wrong entry. A base
// that is the work tree itself has nothing to drop.
func (knowledgeKind) Undo(_ context.Context, h Host, it JournalItem) error {
	run := h.Run()
	_, folder, ok := splitOwned(strings.TrimPrefix(it.Ref, ElementTypeKnowledge+":"))
	if !ok || folder == knowledgeRootFolder || run == nil || run.unverified == nil {
		return undoFileItem(h, it)
	}
	outer := run.unverified
	run.unverified = func(p string) error {
		rel, inside := strings.CutPrefix(p, folder+"/")
		if !inside || rel == "" {
			return fmt.Errorf("omnpkg: %s: unverified note %q is outside the folder %q", it.Ref, p, folder)
		}
		return outer(rel)
	}
	defer func() { run.unverified = outer }()
	return undoFileItem(h, it)
}

// Present is the item state after the last done chunk (D6-13).
func (knowledgeKind) Present(_ context.Context, _ Host, it JournalItem) (bool, error) {
	return presentWorkItem(it), nil
}

// Changed is the person-undo footprint of the item: its done notes (I30).
func (knowledgeKind) Changed(_ context.Context, h Host, it JournalItem) (bool, string, UndoParts, error) {
	return changedWorkItem(h, it)
}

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
	"io/fs"
	"strconv"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
)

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
		LabelMany:     "Knowledge",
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

// Catalog lists one item per knowledge base, owned by its workspace.
func (knowledgeKind) Catalog(h Host) ([]CatalogItem, error) {
	listing, err := listWorkspacesForExport(h)
	if err != nil {
		return nil, err
	}
	var out []CatalogItem
	for _, s := range listing {
		bases, err := listBases(h, s.ID)
		if err != nil {
			return nil, err
		}
		for _, kb := range bases {
			id := OwnedSourceID(s.ID, baseFolder(kb))
			name := kb.Path
			if name == "" {
				name = "Work folder of " + s.Name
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
// included.
func (knowledgeKind) Owned(h Host, owner ElementRef, types []string) ([]ElementRef, error) {
	if owner.Type != ElementTypeWorkspace || !hasType(types, IncludeKnowledge) {
		return nil, nil
	}
	bases, err := listBases(h, owner.ID)
	if err != nil {
		return nil, err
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
		ws, folder, ok := splitOwned(ref.ID)
		if ref.Type != ElementTypeKnowledge || !ok {
			continue
		}
		if _, done := bases[ws]; !done {
			list, err := listBases(h, ws)
			if err != nil {
				return KindCapture{}, err
			}
			bases[ws] = list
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
		files := []BundleFile{workspaceCaptureBytes(h, workspacesPrefix+ws+"/kb/"+strconv.Itoa(n)+".json", desc, 0o644)}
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
			Ref: el.Ref, Kind: ElementTypeKnowledge, KindLabel: "knowledge base", SourceID: ref.ID,
			Name: el.Name, Action: RowActionExport, Owner: el.Owner, Bytes: el.Bytes,
			FileCount: notes, Counts: map[string]int{"notes": notes},
		})
	}
	return capt, nil
}

// Check: owner and id prefix, one kb/<n>.json that is strict with folder =
// the id suffix and markers a non-empty subset of the two names (marker),
// notes only under work/<folder>/ (B6W-08).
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
		case strings.HasPrefix(f, notesPrefix):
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

// The import side (D6-10 to D6-13) is the next step of the lane.
func (knowledgeKind) Plan(context.Context, Host, []ManifestElement, PayloadSource, bool) (KindPlan, error) {
	return KindPlan{}, newErr(CodeNotBuilt)
}
func (knowledgeKind) Write(context.Context, Host, *JournalItem, PayloadSource) error {
	return newErr(CodeNotBuilt)
}
func (knowledgeKind) Publish(context.Context, Host, *JournalItem) error { return nil }
func (knowledgeKind) Undo(context.Context, Host, JournalItem) error     { return newErr(CodeNotBuilt) }
func (knowledgeKind) Present(context.Context, Host, JournalItem) (bool, error) {
	return false, newErr(CodeNotBuilt)
}

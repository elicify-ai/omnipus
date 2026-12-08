package omnpkg

// kind_work_files.go — the work_files kind (epic #1094 landing 1, B6: D6-1,
// D6-3, D6-4 b, D6-15, B6W-04, B6W-08) and the tree helper the workspace
// kinds share. Owned by the workspace-kinds lane (BE4).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// The base S6 no-follow capture the workspace kinds read through (BE2's
// stable_read.go): a component-by-component open from the install home that
// never follows a link and never opens a link's target (D6-4). They are
// package variables only so tests can supply a reader.
var (
	// workspaceReadMeta returns the bytes of the bounded metadata file at
	// rel (home-relative, slash-separated).
	workspaceReadMeta = readWorkspaceMeta
	// workspaceListDir lists the folder at rel without following links.
	workspaceListDir = listWorkspaceDir
	// workspaceCaptureFile captures the file at rel (home-relative) as the
	// bundle file pkgPath (CaptureFileIn(h, home, rel, pkgPath, mode)).
	workspaceCaptureFile = captureWorkspaceFile
	// workspaceCaptureBytes is CaptureBytes (base S6).
	workspaceCaptureBytes = CaptureBytes
)

// withHomeRoot runs fn on a handle of the install home. The handle only
// anchors the no-follow walk of the base reader; it is not the protection.
func withHomeRoot(h Host, fn func(root *os.Root) error) error {
	root, err := os.OpenRoot(h.Home())
	if err != nil {
		return fmt.Errorf("omnpkg: open install home: %w", err)
	}
	defer root.Close()
	return fn(root)
}

// workFileRefusal is the refusal of a work or knowledge file that turned
// into a link, a special file or a changing file after it was listed:
// workspace_not_exportable reason file_changed naming the file (D6-4 b,
// B6W-04).
func workFileRefusal(rel string) StableReadOptions {
	return StableReadOptions{
		Code:     CodeWorkspaceNotExportable,
		File:     workFileName(rel),
		MaxBytes: workPayloadMaxBytes,
		Detail:   []string{"reason", WorkspaceReasonFileChanged},
	}
}

// workFileName is rel inside work/ (workspaces/<id>/work/<name>), or rel
// itself when it is not inside a work tree.
func workFileName(rel string) string {
	parts := strings.SplitN(rel, "/", 4)
	if len(parts) >= 3 && parts[0] == "workspaces" && parts[2] == "work" {
		if len(parts) == 3 {
			return "."
		}
		return parts[3]
	}
	return rel
}

// readWorkspaceMeta reads a record, delegation store or AGENT.md through
// ReadStableIn with the metadata cap (D6-15). An absent file is
// fs.ErrNotExist. An AGENT.md over its cap is ErrInstructionsTooLarge, so
// the export answers instructions_too_large rather than unreadable.
func readWorkspaceMeta(h Host, rel string) ([]byte, error) {
	limit := int64(workspaceMetaMaxBytes)
	instructions := path.Base(rel) == workspaceInstrName
	if instructions {
		limit = workspaceInstrMaxBytes
	}
	var data []byte
	present := false
	err := withHomeRoot(h, func(root *os.Root) error {
		var rerr error
		present, rerr = ReadStableIn(root, rel, StableReadOptions{File: rel, MaxBytes: limit}, func(r io.Reader) error {
			b, err := io.ReadAll(r)
			data = b
			return err
		})
		return rerr
	})
	if err != nil {
		var pe *PackageError
		if instructions && errors.As(err, &pe) && pe.Detail["check"] == CheckTooLarge {
			return nil, fmt.Errorf("%w: %w", workspace.ErrInstructionsTooLarge, err)
		}
		return nil, err
	}
	if !present {
		return nil, fmt.Errorf("omnpkg: %s: %w", rel, fs.ErrNotExist)
	}
	return data, nil
}

// listWorkspaceDir lists rel through ListDirIn. A missing folder is
// fs.ErrNotExist; a folder of rel that is a link is refused file_changed.
func listWorkspaceDir(h Host, rel string) ([]fs.DirEntry, error) {
	var entries []RootedEntry
	err := withHomeRoot(h, func(root *os.Root) error {
		var lerr error
		entries, lerr = ListDirIn(root, rel, workFileRefusal(rel))
		return lerr
	})
	if err != nil {
		return nil, err
	}
	out := make([]fs.DirEntry, len(entries))
	for i, e := range entries {
		out[i] = rootedDirEntry{e}
	}
	return out, nil
}

// captureWorkspaceFile captures the work or knowledge file rel through
// CaptureFileInOpts with the common 2 GiB payload cap (LJ3-07).
func captureWorkspaceFile(h Host, rel, pkgPath string, mode int64) (BundleFile, error) {
	var bf BundleFile
	err := withHomeRoot(h, func(root *os.Root) error {
		var cerr error
		bf, cerr = CaptureFileInOpts(h, root, rel, pkgPath, mode, workFileRefusal(rel))
		return cerr
	})
	return bf, err
}

// rootedDirEntry is a RootedEntry as an fs.DirEntry. Its type is the
// entry's own, never its target's.
type rootedDirEntry struct{ e RootedEntry }

func (d rootedDirEntry) Name() string               { return d.e.Name }
func (d rootedDirEntry) IsDir() bool                { return d.e.Mode.IsDir() }
func (d rootedDirEntry) Type() fs.FileMode          { return d.e.Mode.Type() }
func (d rootedDirEntry) Info() (fs.FileInfo, error) { return rootedFileInfo(d), nil }

// rootedFileInfo is the fs.FileInfo of a listed entry: name, size and mode
// as listed; no modification time is known.
type rootedFileInfo rootedDirEntry

func (i rootedFileInfo) Name() string       { return i.e.Name }
func (i rootedFileInfo) Size() int64        { return i.e.Size }
func (i rootedFileInfo) Mode() fs.FileMode  { return i.e.Mode }
func (i rootedFileInfo) ModTime() time.Time { return time.Time{} }
func (i rootedFileInfo) IsDir() bool        { return i.e.Mode.IsDir() }
func (i rootedFileInfo) Sys() any           { return nil }

// workPayloadMaxBytes is the one per-file cap of work and knowledge files
// (D6-15, LJ3-07: 2 GiB).
const workPayloadMaxBytes int64 = 2 << 30

// workFilesLocalID is the local part of the work_files source id
// (OwnedSourceID(ws, "work"), D6-3).
const workFilesLocalID = "work"

// workFilesKindLabel is the one group heading of work-files rows: the export
// review and the import preview read it, so one element has one name on both
// screens (CA ruling 134).
const workFilesKindLabel = "Work files"

type workFilesKind struct{}

func init() { RegisterKind(workFilesKind{}) }

func (workFilesKind) Info() KindInfo {
	return KindInfo{
		Type:          ElementTypeWorkFiles,
		Schema:        1,
		Prefix:        workspacesPrefix,
		MaxFileBytes:  workPayloadMaxBytes,
		OwnerTypes:    []string{ElementTypeWorkspace},
		Order:         OrderWorkFiles,
		WritePhase:    PhaseBeforeAgents,
		PublishPhase:  PhaseBeforeAgents,
		LabelOne:      "work files",
		LabelMany:     workFilesKindLabel,
		IncludeOption: IncludeFiles,
		FreeTextNoun:  "work files",
	}
}

// listWork lists the work tree of workspace id (or its sub-folder) through
// the no-follow listing.
func listWork(h Host, id, sub string) (workspace.WorkTree, error) {
	return workspace.ListWorkFiles(id, sub, func(rel string) ([]fs.DirEntry, error) { return workspaceListDir(h, rel) })
}

// workFilesUnlistedReason is the plain reason of a workspace whose work
// files could not be listed (CA ruling 56).
const workFilesUnlistedReason = "The files of this workspace could not be read, so they can't be exported now."

// Catalog lists one work_files item per workspace with a work tree, owned by
// the workspace (never a root). A workspace whose files cannot be listed
// keeps a row marked not exportable; the other workspaces are unaffected.
func (workFilesKind) Catalog(h Host) ([]CatalogItem, error) {
	listing, err := listWorkspacesForExport(h)
	if err != nil {
		return nil, err
	}
	var out []CatalogItem
	for _, s := range listing {
		id := OwnedSourceID(s.ID, workFilesLocalID)
		tree, err := listWork(h, s.ID, "")
		if err != nil {
			// CA ruling 56: only this workspace's row is marked.
			out = append(out, CatalogItem{
				Ref: ElementTypeWorkFiles + ":" + id, Kind: ElementTypeWorkFiles, ID: id,
				Name: "Work files of " + s.Name, Reason: workFilesUnlistedReason,
				Owner: ElementTypeWorkspace + ":" + s.ID,
			})
			continue
		}
		if len(tree.Files) == 0 {
			continue
		}
		var size int64
		for _, f := range tree.Files {
			size += f.Size
		}
		out = append(out, CatalogItem{
			Ref: ElementTypeWorkFiles + ":" + id, Kind: ElementTypeWorkFiles, ID: id,
			Name: "Work files of " + s.Name, Exportable: true, Bytes: size,
			Owner: ElementTypeWorkspace + ":" + s.ID,
		})
	}
	return out, nil
}

func (workFilesKind) Dependencies(Host, []ElementRef) ([]ElementRef, error) { return nil, nil }

// Owned returns work_files:<ws>/work when files are included.
func (workFilesKind) Owned(h Host, owner ElementRef, types []string) ([]ElementRef, error) {
	if owner.Type != ElementTypeWorkspace || !hasType(types, IncludeFiles) {
		return nil, nil
	}
	return []ElementRef{{Type: ElementTypeWorkFiles, ID: OwnedSourceID(owner.ID, workFilesLocalID)}}, nil
}

func hasType(types []string, t string) bool {
	for _, x := range types {
		if x == t {
			return true
		}
	}
	return false
}

// splitOwned splits "<ws>/<local>" into its two parts.
func splitOwned(id string) (ws, local string, ok bool) {
	ws, local, ok = strings.Cut(id, "/")
	return ws, local, ok && ws != "" && local != ""
}

// Collect captures every regular file under work/ through the no-follow
// capture and reports links, special files and .git by name (B6W-04).
func (workFilesKind) Collect(ctx context.Context, h Host, refs []ElementRef) (KindCapture, error) {
	var capt KindCapture
	for _, ref := range refs {
		ws, local, ok := splitOwned(ref.ID)
		if ref.Type != ElementTypeWorkFiles || !ok || local != workFilesLocalID {
			continue
		}
		tree, err := listWork(h, ws, "")
		if err != nil {
			return KindCapture{}, err
		}
		el := ManifestElement{
			Type: ElementTypeWorkFiles, Schema: 1, SourceID: ref.ID, Name: "Work files",
			Ref: ElementTypeWorkFiles + ":" + ref.ID, Owner: ElementTypeWorkspace + ":" + ws,
		}
		files, err := captureWorkTree(ctx, h, ws, tree.Files)
		if err != nil {
			return KindCapture{}, err
		}
		for _, f := range files {
			el.Files = append(el.Files, f.Path)
			el.Bytes += f.Size
		}
		capt.Elements = append(capt.Elements, BundleElement{Element: el, Files: files})
		capt.LeftOut = append(capt.LeftOut, workLeftOutRows(el.Ref, tree.LeftOut)...)
		capt.Rows = append(capt.Rows, ItemRow{
			Ref: el.Ref, Kind: ElementTypeWorkFiles, KindLabel: workFilesKindLabel, SourceID: ref.ID,
			Name: el.Name, Action: RowActionExport, Owner: el.Owner, Bytes: el.Bytes,
			FileCount: len(files), Counts: map[string]int{"files": len(files)},
		})
	}
	return capt, nil
}

// captureWorkTree captures files (paths relative to work/) of workspace ws.
// A name the bundle cannot carry refuses the export (file_name); a refusal of
// the capture keeps its own code (file_changed, link).
func captureWorkTree(ctx context.Context, h Host, ws string, files []workspace.WorkFile) ([]BundleFile, error) {
	workRel, err := workspace.WorkRel(ws)
	if err != nil {
		return nil, err
	}
	out := make([]BundleFile, 0, len(files))
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pkgPath := workspacesPrefix + ws + "/work/" + f.Path
		if ok, reason := SafePackagePath(pkgPath); !ok {
			return nil, newErr(CodeWorkspaceNotExportable, "reason", WorkspaceReasonFileName, "file", f.Path, "check", reason)
		}
		mode := int64(0o644)
		if f.Mode&0o111 != 0 {
			mode = 0o755
		}
		bf, err := workspaceCaptureFile(h, path.Join(workRel, f.Path), pkgPath, mode)
		if err != nil {
			return nil, err
		}
		out = append(out, bf)
	}
	return out, nil
}

// workLeftOutRows turns the tree's left-out entries into one row per reason,
// names only (D6-1).
func workLeftOutRows(ref string, left []workspace.WorkLeftOut) []LeftOutItem {
	byReason := map[string][]string{}
	for _, l := range left {
		byReason[l.Reason] = append(byReason[l.Reason], l.Path)
	}
	var rows []LeftOutItem
	// Installed runtimes: one row per runtime, named, reason not_carried
	// (CA ruling 3 Dec 2026, 17:30Z).
	for _, p := range byReason[workspace.WorkLeftOutRuntime] {
		name := path.Base(p)
		rows = append(rows, LeftOutItem{
			Type: ElementTypeWorkFiles, Reason: LeftOutReasonNotCarried, Ref: ref, Items: []string{name},
			Message: "Installed runtime " + name + " is not included; it is reinstalled on the other computer.",
		})
	}
	for _, r := range []struct{ reason, msg string }{
		{workspace.WorkLeftOutVersionHistory, "File history folders (.git) are not included."},
		{workspace.WorkLeftOutLink, "Links are not included: "},
		{workspace.WorkLeftOutSpecialFile, "Special files are not included: "},
	} {
		items := byReason[r.reason]
		if len(items) == 0 {
			continue
		}
		msg := r.msg
		if strings.HasSuffix(msg, ": ") {
			msg += strings.Join(items, ", ") + "."
		}
		rows = append(rows, LeftOutItem{Type: ElementTypeWorkFiles, Reason: r.reason, Ref: ref, Message: msg, Items: items})
	}
	return rows
}

// Check: the id is <ws>/work with an included workspace owner whose source
// id is the prefix (owner_prefix), and every path is under the element's
// prefix and safe (B6W-08). Listing each path once is the reader's check.
func (workFilesKind) Check(el ManifestElement, m *Manifest, _ PayloadSource) error {
	if el.Schema > 1 {
		return newErr(CodeElementSchemaTooNew, "type", el.Type, "schema", strconv.Itoa(el.Schema))
	}
	ws, err := checkOwnedPrefix(el, m)
	if err != nil {
		return err
	}
	_, local, _ := splitOwned(el.SourceID)
	if local != workFilesLocalID {
		return invalidElement(el, InvalidReasonOwnerPrefix, el.SourceID)
	}
	prefix := workspacesPrefix + ws + "/work/"
	for _, f := range el.Files {
		if !strings.HasPrefix(f, prefix) || !workCarriable(strings.TrimPrefix(f, prefix)) {
			return invalidElement(el, "path", f)
		}
		if ok, reason := SafePackagePath(f); !ok {
			return invalidElement(el, "path", reason)
		}
	}
	return nil
}

// checkOwnedPrefix checks that an owned workspace part names an included
// workspace owner and that its id starts with the owner's source id.
func checkOwnedPrefix(el ManifestElement, m *Manifest) (string, error) {
	ws, _, ok := splitOwned(el.SourceID)
	if !ok || el.Owner != ElementTypeWorkspace+":"+ws {
		return "", invalidElement(el, InvalidReasonOwnerPrefix, el.SourceID)
	}
	if m != nil {
		for _, e := range m.Elements {
			if e.Type == ElementTypeWorkspace && e.SourceID == ws {
				return ws, nil
			}
		}
	}
	return "", invalidElement(el, InvalidReasonOwnerPrefix, "owner not in bundle")
}

// Plan plans one phase-10 item per element: it follows its owner workspace
// (add into a new one, merge into an existing one), never matched alone
// (B6R table, D6-10).
func (workFilesKind) Plan(_ context.Context, h Host, els []ManifestElement, _ PayloadSource, preview bool) (KindPlan, error) {
	var kp KindPlan
	for _, el := range els {
		ws, _, _ := splitOwned(el.SourceID)
		set := workSet{files: elementWorkFiles(el.Files, workspacesPrefix+ws+"/work/", "")}
		it, row, err := planWorkItem(h, el, set, ItemRow{
			KindLabel: workFilesKindLabel, Name: el.Name, FileCount: len(set.files),
			Counts: map[string]int{"files": len(set.files)},
		}, preview)
		if err != nil {
			return KindPlan{}, err
		}
		kp.Items = append(kp.Items, it)
		kp.Rows = append(kp.Rows, row)
	}
	return kp, nil
}

// elementWorkFiles lists the files of an element under prefix, rel to work/
// (relBase joined in front), sorted.
func elementWorkFiles(files []string, prefix, relBase string) []workFile {
	var out []workFile
	for _, p := range files {
		if rest, ok := strings.CutPrefix(p, prefix); ok && rest != "" {
			out = append(out, workFile{rel: path.Join(relBase, rest), pkg: p})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].rel < out[j].rel })
	return out
}

// Write creates the element's files under the target's work/ (D6-10, W5).
func (workFilesKind) Write(ctx context.Context, h Host, it *JournalItem, payload PayloadSource) error {
	ws, _, _ := splitOwned(strings.TrimPrefix(it.Ref, ElementTypeWorkFiles+":"))
	set := workSet{files: workFilesUnder(payload, workspacesPrefix+ws+"/work/", "")}
	return writeWorkItem(ctx, h, it, set, payload)
}

func (workFilesKind) Publish(context.Context, Host, *JournalItem) error { return nil }

// Undo removes only what the item's done receipts name (D6-12, B6R-05).
func (workFilesKind) Undo(_ context.Context, h Host, it JournalItem) error {
	return undoFileItem(h, it)
}

// Present is the item state after the last done chunk (D6-13).
func (workFilesKind) Present(_ context.Context, _ Host, it JournalItem) (bool, error) {
	return presentWorkItem(it), nil
}

// Changed is the person-undo footprint of the item: its done files (I30).
func (workFilesKind) Changed(_ context.Context, h Host, it JournalItem) (bool, string, UndoParts, error) {
	return changedWorkItem(h, it)
}

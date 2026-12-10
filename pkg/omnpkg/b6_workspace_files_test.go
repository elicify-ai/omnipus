package omnpkg

// B6T-04. Oracle: /workspace/logs/1094/spec-b6-workspace.md,
// B6W-04/B6W-05, D6-1/D6-3/D6-4, DB6-3, B6-S-03b/04/13.
// These tests deliberately use the unchanged workspace export read hooks.
// They do not install B6Capture or a replacement for the base reader.
// GREEN and mutation proof are deferred to an independent CHECK instance.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

const b6t04Oracle = "/workspace/logs/1094/spec-b6-workspace.md :: B6T-04"

// Only the install home and the export run are supplied by this Host. The
// filesystem, listing, stable reader, captures and private store are real.
// An unexpected use of another Host service fails loudly through the nil
// embedded interface instead of supplying a fabricated answer.
type b6t04Host struct {
	Host
	home string
	run  *RunContext
}

func (h *b6t04Host) Home() string     { return h.home }
func (h *b6t04Host) Run() *RunContext { return h.run }

func b6t04Install(t *testing.T, ids ...string) *b6t04Host {
	t.Helper()
	h := &b6t04Host{home: t.TempDir(), run: &RunContext{Op: RunOpExport}}
	t.Setenv("OMNIPUS_HOME", h.home)
	store, err := OpenDirStore(filepath.Join(t.TempDir(), "capture"))
	if err != nil {
		t.Fatalf("fixture private store: %v", err)
	}
	h.run.Private = store
	t.Cleanup(func() {
		EndRunCaptures(h.run)
		if err := store.Close(); err != nil {
			t.Errorf("close fixture private store: %v", err)
		}
	})
	for _, id := range ids {
		if err := workspace.SaveRecord(h.home, workspace.Workspace{ID: id, Name: id, Status: "active"}); err != nil {
			t.Fatalf("fixture workspace %s: %v", id, err)
		}
		b6t04Mkdir(t, filepath.Join(h.home, "workspaces", id, "work"))
	}
	return h
}

func b6t04Mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("fixture directory %s: %v", dir, err)
	}
}

func b6t04Write(t *testing.T, file, body string) {
	t.Helper()
	b6t04Mkdir(t, filepath.Dir(file))
	if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
		t.Fatalf("fixture file %s: %v", file, err)
	}
}

func b6t04Work(h *b6t04Host, ws, rel string) string {
	return filepath.Join(h.home, "workspaces", ws, "work", filepath.FromSlash(rel))
}

func b6t04Symlink(t *testing.T, target, link string) {
	t.Helper()
	b6t04Mkdir(t, filepath.Dir(link))
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("fixture link %s: %v (not skipped)", link, err)
	}
}

func b6t04RequireBuilt(t *testing.T, err error, oracle string) {
	t.Helper()
	if CodeOf(err) == "not_built" {
		t.Fatalf("BLOCKED: workspace export read hooks not implemented — required by %s; got code=%q, want the specified capture/refusal, not a stub", oracle, CodeOf(err))
	}
}

func b6t04Ready(t *testing.T, err error, oracle string) {
	t.Helper()
	b6t04RequireBuilt(t, err, oracle)
	if err != nil {
		t.Fatalf("%s: capture failed: code=%q err=%v; want success", oracle, CodeOf(err), err)
	}
}

func b6t04Refusal(t *testing.T, err error, reason, file, oracle string) {
	t.Helper()
	b6t04RequireBuilt(t, err, oracle)
	var pe *PackageError
	if !errors.As(err, &pe) {
		t.Fatalf("%s: got %T %v, want PackageError workspace_not_exportable/%s", oracle, err, err, reason)
	}
	if pe.Code != "workspace_not_exportable" || pe.Detail["reason"] != reason {
		t.Fatalf("%s: got code=%q details=%v, want workspace_not_exportable reason=%q", oracle, pe.Code, pe.Detail, reason)
	}
	// The oracle requires details.file to name the file, but does not state
	// whether its prefix is work-relative, install-relative or package-relative.
	if pe.Detail["file"] == "" || path.Base(pe.Detail["file"]) != path.Base(file) {
		t.Fatalf("%s: details.file=%q, want the offending file %q named", oracle, pe.Detail["file"], file)
	}
}

func b6t04CollectWork(t *testing.T, h *b6t04Host, oracle string, ids ...string) KindCapture {
	t.Helper()
	refs := make([]ElementRef, 0, len(ids))
	for _, id := range ids {
		refs = append(refs, ElementRef{Type: "work_files", ID: id + "/work"})
	}
	capt, err := (workFilesKind{}).Collect(context.Background(), h, refs)
	b6t04Ready(t, err, oracle)
	return capt
}

func b6t04Sorted(xs []string) []string {
	out := append([]string{}, xs...)
	sort.Strings(out)
	return out
}

func b6t04Paths(t *testing.T, got, want []string, label string) {
	t.Helper()
	if !reflect.DeepEqual(b6t04Sorted(got), b6t04Sorted(want)) {
		t.Fatalf("%s: paths=%v, want exactly %v (order unspecified)", label, got, want)
	}
}

func b6t04Read(t *testing.T, f BundleFile) string {
	t.Helper()
	if f.Open == nil {
		t.Fatalf("capture %s has no payload reader", f.Path)
	}
	r, err := f.Open()
	if err != nil {
		t.Fatalf("open capture %s: %v", f.Path, err)
	}
	raw, readErr := io.ReadAll(r)
	closeErr := r.Close()
	if err := errors.Join(readErr, closeErr); err != nil {
		t.Fatalf("read capture %s: %v", f.Path, err)
	}
	if f.Size != int64(len(raw)) {
		t.Fatalf("capture %s size=%d, actual bytes=%d", f.Path, f.Size, len(raw))
	}
	return string(raw)
}

// Every file is listed by exactly one element, including when both include
// options are on (D6-3). Compare actual captured bytes, not a mock's output.
func b6t04Payload(t *testing.T, capt KindCapture) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, el := range capt.Elements {
		var paths []string
		for _, f := range el.Files {
			if _, duplicate := got[f.Path]; duplicate {
				t.Fatalf("D6-3: payload path %s belongs to more than one element", f.Path)
			}
			got[f.Path] = b6t04Read(t, f)
			paths = append(paths, f.Path)
		}
		b6t04Paths(t, el.Element.Files, paths, el.Element.Ref+" manifest/capture agreement")
	}
	return got
}

func b6t04WantPayload(t *testing.T, capt KindCapture, want map[string]string) {
	t.Helper()
	if got := b6t04Payload(t, capt); !reflect.DeepEqual(got, want) {
		t.Fatalf("captured payload=%v, want exactly %v", got, want)
	}
}

func b6t04LeftOut(t *testing.T, capt KindCapture, want map[string][]string, canaries ...string) {
	t.Helper()
	got := map[string][]string{}
	for _, row := range capt.LeftOut {
		if row.Type != "work_files" || row.Ref != "work_files:ws1/work" {
			t.Fatalf("left-out row type=%q ref=%q, want work_files owned by ws1/work", row.Type, row.Ref)
		}
		got[row.Reason] = append(got[row.Reason], row.Items...)
	}
	for reason, names := range got {
		got[reason] = b6t04Sorted(names)
	}
	for reason, names := range want {
		want[reason] = b6t04Sorted(names)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("left-out reason/name sets=%v, want exactly %v", got, want)
	}
	raw, err := json.Marshal(map[string]any{
		"rows":     capt.Rows,
		"left_out": capt.LeftOut,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, canary := range canaries {
		if strings.Contains(string(raw), canary) {
			t.Fatalf("names-only rows disclosed excluded content %q", canary)
		}
	}
}

// Oracle: B6T-04 / B6W-04 / D6-3: one work_files element per workspace,
// source id OwnedSourceID(ws, "work"), owned by workspace:<ws>.
func TestB6T04OneWorkFilesElementPerWorkspace(t *testing.T) {
	oracle := b6t04Oracle + " / B6W-04 / D6-3"
	t.Log("Oracle:", oracle)
	h := b6t04Install(t, "ws1", "ws2")
	for _, ws := range []string{"ws1", "ws2"} {
		b6t04Write(t, b6t04Work(h, ws, "notes/a.md"), ws+" note")
	}
	capt := b6t04CollectWork(t, h, oracle, "ws1", "ws2")
	if len(capt.Elements) != 2 {
		t.Fatalf("B6W-04: elements=%d, want one for each of the two workspaces", len(capt.Elements))
	}
	gotOwners := map[string]string{}
	for _, el := range capt.Elements {
		id := el.Element.SourceID
		if _, duplicate := gotOwners[id]; duplicate {
			t.Fatalf("B6W-04: duplicate work_files source id %q", id)
		}
		if el.Element.Type != "work_files" || el.Element.Schema != 1 || el.Element.Ref != "work_files:"+id {
			t.Fatalf("D6-3: unexpected element identity: %+v", el.Element)
		}
		gotOwners[id] = el.Element.Owner
	}
	wantOwners := map[string]string{"ws1/work": "workspace:ws1", "ws2/work": "workspace:ws2"}
	if !reflect.DeepEqual(gotOwners, wantOwners) {
		t.Fatalf("D6-3: source id/owner=%v, want %v", gotOwners, wantOwners)
	}
	b6t04WantPayload(t, capt, map[string]string{
		"omnipus/workspaces/ws1/work/notes/a.md": "ws1 note",
		"omnipus/workspaces/ws2/work/notes/a.md": "ws2 note",
	})
}

// Oracle: B6W-04 / D6-1 / DB6-3 / B6-S-04: .git at any depth is left out.
func TestB6T04VersionHistoryLeftOutByName(t *testing.T) {
	oracle := b6t04Oracle + " / B6W-04 / D6-1 / DB6-3 / B6-S-04"
	t.Log("Oracle:", oracle)
	h := b6t04Install(t, "ws1")
	b6t04Write(t, b6t04Work(h, "ws1", "notes/a.md"), "ordinary work")
	b6t04Write(t, b6t04Work(h, "ws1", ".git/config"), "CANARY_GIT_REMOTE")
	b6t04Write(t, b6t04Work(h, "ws1", "sub/.git/config"), "CANARY_NESTED_HISTORY")
	capt := b6t04CollectWork(t, h, oracle, "ws1")
	b6t04WantPayload(t, capt, map[string]string{"omnipus/workspaces/ws1/work/notes/a.md": "ordinary work"})
	b6t04LeftOut(t, capt, map[string][]string{"version_history": {".git", "sub/.git"}}, "CANARY_GIT_REMOTE", "CANARY_NESTED_HISTORY")
}

// Oracle: B6W-04 / D6-1 / B6-S-04: a file link and a mount-like directory
// link have the same reason link. Their target bytes never travel. System-
// call-level no-open watching is B6T-02/B6T-13, not claimed by this test.
func TestB6T04LinksIncludingMountLinkLeftOutByName(t *testing.T) {
	for _, tc := range []struct {
		name, entry, canary string
		directory           bool
	}{
		{name: "file_link", entry: "link", canary: "CANARY_LINKED"},
		{name: "mount_link", entry: "repo", canary: "CANARY_MOUNT", directory: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oracle := b6t04Oracle + " / B6W-04 / D6-1 / B6-S-04"
			t.Log("Oracle:", oracle)
			h := b6t04Install(t, "ws1")
			b6t04Write(t, b6t04Work(h, "ws1", "notes/a.md"), "ordinary work")
			target := filepath.Join(t.TempDir(), "sentinel")
			readPath := target
			if tc.directory {
				readPath = filepath.Join(target, "private.txt")
			}
			b6t04Write(t, readPath, tc.canary)
			link := b6t04Work(h, "ws1", tc.entry)
			b6t04Symlink(t, target, link)
			control := link
			if tc.directory {
				control = filepath.Join(link, "private.txt")
			}
			if raw, err := os.ReadFile(control); err != nil || string(raw) != tc.canary {
				t.Fatalf("fixture positive-control read through link: %q, %v", raw, err)
			}
			capt := b6t04CollectWork(t, h, oracle, "ws1")
			b6t04WantPayload(t, capt, map[string]string{"omnipus/workspaces/ws1/work/notes/a.md": "ordinary work"})
			b6t04LeftOut(t, capt, map[string][]string{"link": {tc.entry}}, tc.canary)
		})
	}
}

// Oracle: B6W-04 / DB6-3: special files (a real FIFO) are excluded by name.
func TestB6T04SpecialFileLeftOutByName(t *testing.T) {
	oracle := b6t04Oracle + " / B6W-04 / DB6-3"
	t.Log("Oracle:", oracle)
	h := b6t04Install(t, "ws1")
	b6t04Write(t, b6t04Work(h, "ws1", "notes/a.md"), "ordinary work")
	pipe := b6t04Work(h, "ws1", "pipe")
	if output, err := exec.Command("mkfifo", pipe).CombinedOutput(); err != nil {
		t.Fatalf("fixture real FIFO: %v: %s (not skipped)", err, output)
	}
	fi, err := os.Lstat(pipe)
	if err != nil || fi.Mode()&os.ModeNamedPipe == 0 {
		t.Fatalf("fixture %s is not a named pipe: info=%v err=%v", pipe, fi, err)
	}
	capt := b6t04CollectWork(t, h, oracle, "ws1")
	b6t04WantPayload(t, capt, map[string]string{"omnipus/workspaces/ws1/work/notes/a.md": "ordinary work"})
	b6t04LeftOut(t, capt, map[string][]string{"special_file": {"pipe"}})
}

// Oracle: B6W-04 / DB6-3 / ErrorResponse table: these two named dataset
// files are refused with workspace_not_exportable/file_name and details.file.
func TestB6T04RefusedWorkFileName(t *testing.T) {
	for _, name := range []string{"CON.txt", "a:b.txt"} {
		t.Run(name, func(t *testing.T) {
			oracle := b6t04Oracle + " / B6W-04 / DB6-3 / ErrorResponse(file_name)"
			t.Log("Oracle:", oracle)
			h := b6t04Install(t, "ws1")
			b6t04Write(t, b6t04Work(h, "ws1", name), "refused file")
			_, err := (workFilesKind{}).Collect(context.Background(), h, []ElementRef{{Type: "work_files", ID: "ws1/work"}})
			b6t04Refusal(t, err, "file_name", name, oracle)
		})
	}
}

// The only intervention is at the real private-store output edge: after
// its first write in each copy, append to the real source. No source-reader
// method is replaced, and no fabricated capture/error is returned.
type b6t04ChangingStore struct {
	PrivateStore
	source string
	edits  int
}

type b6t04ChangingWriter struct {
	io.WriteCloser
	store  *b6t04ChangingStore
	edited bool
}

func (s *b6t04ChangingStore) Create(name string) (io.WriteCloser, error) {
	w, err := s.PrivateStore.Create(name)
	if err != nil {
		return nil, err
	}
	return &b6t04ChangingWriter{WriteCloser: w, store: s}, nil
}

func (w *b6t04ChangingWriter) Write(p []byte) (int, error) {
	n, err := w.WriteCloser.Write(p)
	if err != nil || n == 0 || w.edited {
		return n, err
	}
	w.edited = true
	f, err := os.OpenFile(w.store.source, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return n, err
	}
	_, writeErr := f.WriteString("!") // size changes even on a coarse mtime filesystem
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return n, err
	}
	w.store.edits++
	return n, nil
}

// Oracle: B6W-04 / D6-4 / DB6-3 / ErrorResponse(file_changed): a second
// change refuses the file; the real streaming reader must perform one retry.
func TestB6T04WorkFileChangingTwiceRefused(t *testing.T) {
	oracle := b6t04Oracle + " / B6W-04 / D6-4 / DB6-3 / ErrorResponse(file_changed)"
	t.Log("Oracle:", oracle)
	h := b6t04Install(t, "ws1")
	source := b6t04Work(h, "ws1", "notes/changing.txt")
	// /workspace/logs/1094/spec-large-files-jobs.md :: DLJ-3: over 1 MiB
	// spills to the real private store, giving a deterministic I/O boundary.
	b6t04Write(t, source, strings.Repeat("a", (1<<20)+1))
	changing := &b6t04ChangingStore{PrivateStore: h.run.Private, source: source}
	h.run.Private = changing
	_, err := (workFilesKind{}).Collect(context.Background(), h, []ElementRef{{Type: "work_files", ID: "ws1/work"}})
	b6t04Refusal(t, err, "file_changed", "notes/changing.txt", oracle)
	if changing.edits != 2 {
		t.Fatalf("D6-4: source changed during %d copies, want exactly two (one re-read)", changing.edits)
	}
}

// OPEN, needs CA ruling: capture-refusal reasons for a leaf/ancestor link,
// with a target inside/outside home. CA ruling 23 did not add
// workspace_not_exportable reason link. The lead explicitly parked the four
// never-run draft leaves before RED; their draft is retained in the evidence
// pack. No test pins an invented substitute. Left-out link rows remain above.

// DB6-3's bases: kb has its vault metadata plus three notes; obs has an
// empty .obsidian, two notes and a nested empty marker; zero is an empty base.
func b6t04KnowledgeTree(t *testing.T, h *b6t04Host) map[string]string {
	t.Helper()
	files := map[string]string{
		"notes/a.md":                   "CANARY_PASTED",
		"kb/.omnipus-vault/vault.json": "{}",
		"kb/n1.md":                     "first vault note",
		"kb/n2.md":                     "second vault note",
		"kb/n3.md":                     "third vault note",
		"obs/o1.md":                    "first obsidian note",
		"obs/o2.md":                    "second obsidian note",
	}
	for rel, body := range files {
		b6t04Write(t, b6t04Work(h, "ws1", rel), body)
	}
	for _, rel := range []string{"obs/.obsidian", "obs/inner/.obsidian", "zero/.omnipus-vault", "empty"} {
		b6t04Mkdir(t, b6t04Work(h, "ws1", rel))
	}
	b6t04Write(t, b6t04Work(h, "ws1", ".git/config"), "CANARY_GIT_REMOTE")
	b6t04Write(t, b6t04Work(h, "ws1", "sub/.git/config"), "CANARY_NESTED_HISTORY")
	// Use the runtime's real index location, outside work/, not a guessed
	// filename in a base. The oracle D6-1 excludes this derived index.
	index, err := knowledge.PropertiesIndexPath(h.home, b6t04Work(h, "ws1", "kb"))
	if err != nil {
		t.Fatalf("fixture knowledge index path: %v", err)
	}
	b6t04Write(t, index, "CANARY_KNOWLEDGE_INDEX")
	return files
}

func b6t04CollectIncluded(t *testing.T, h *b6t04Host, types []string, oracle string) KindCapture {
	t.Helper()
	owner := ElementRef{Type: "workspace", ID: "ws1"}
	h.run.Selection = &ResolvedSelection{Items: []ResolvedItem{{Ref: owner, Root: true}}}
	type part struct {
		kind ItemKind
		refs []ElementRef
	}
	parts := make([]part, 0, 2) // Work files and Knowledge are the two include kinds.
	for _, kind := range []ItemKind{workFilesKind{}, knowledgeKind{}} {
		refs, err := kind.Owned(h, owner, types)
		b6t04Ready(t, err, oracle)
		parts = append(parts, part{kind, refs})
		for _, ref := range refs {
			h.run.Selection.Items = append(h.run.Selection.Items, ResolvedItem{Ref: ref, Owner: "workspace:ws1"})
		}
	}
	var out KindCapture
	for _, p := range parts {
		if len(p.refs) == 0 {
			continue // a disabled include has no refs; exact element assertions follow
		}
		capt, err := p.kind.Collect(context.Background(), h, p.refs)
		b6t04Ready(t, err, oracle)
		out.Elements = append(out.Elements, capt.Elements...)
		out.LeftOut = append(out.LeftOut, capt.LeftOut...)
		out.Rows = append(out.Rows, capt.Rows...)
	}
	return out
}

// Validate the full specified descriptor shape, without inventing the n
// assignment or the order of its markers (neither is fixed by D6-3).
func b6t04Descriptor(t *testing.T, el BundleElement, ws, folder string, markers []string, payload map[string]string) string {
	t.Helper()
	prefix := "omnipus/workspaces/" + ws + "/kb/"
	var descriptors []string
	for _, f := range el.Files {
		if strings.HasPrefix(f.Path, prefix) {
			descriptors = append(descriptors, f.Path)
		}
	}
	if len(descriptors) != 1 {
		t.Fatalf("D6-3: %s descriptors=%v, want exactly one kb/<n>.json", el.Element.Ref, descriptors)
	}
	p := descriptors[0]
	leaf := strings.TrimPrefix(p, prefix)
	_, err := strconv.Atoi(strings.TrimSuffix(leaf, ".json"))
	if err != nil || strings.Contains(leaf, "/") || !strings.HasSuffix(leaf, ".json") {
		t.Fatalf("D6-3: descriptor path=%q, want kb/<integer n>.json (numbering unspecified)", p)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(payload[p]), &fields); err != nil {
		t.Fatalf("D6-3: descriptor %s JSON: %v", p, err)
	}
	var gotFolder string
	var gotMarkers []string
	if len(fields) != 2 || json.Unmarshal(fields["folder"], &gotFolder) != nil || json.Unmarshal(fields["markers"], &gotMarkers) != nil {
		t.Fatalf("D6-3: descriptor %s must have exactly folder and markers: %s", p, payload[p])
	}
	if gotFolder != folder {
		t.Fatalf("D6-3: descriptor folder=%q, want %q", gotFolder, folder)
	}
	b6t04Paths(t, gotMarkers, markers, "descriptor markers for "+folder)
	return p
}

// Oracle: B6W-04/B6W-05 / D6-1/D6-3 / DB6-3 / B6-S-13: three include
// combinations, no duplicated files, nested markers are not a second base,
// and empty marker/base descriptors survive when Knowledge is selected.
func TestB6T04KnowledgeAndWorkFilesIncludeCombinations(t *testing.T) {
	for _, tc := range []struct {
		name             string
		types            []string
		files, knowledge bool
	}{
		{name: "knowledge_only", types: []string{"knowledge"}, knowledge: true},
		{name: "work_files_only", types: []string{"files"}, files: true},
		{name: "both", types: []string{"knowledge", "files"}, files: true, knowledge: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oracle := b6t04Oracle + " / B6W-04 / B6W-05 / D6-1 / D6-3 / DB6-3 / B6-S-13"
			t.Log("Oracle:", oracle)
			h := b6t04Install(t, "ws1")
			files := b6t04KnowledgeTree(t, h)
			capt := b6t04CollectIncluded(t, h, tc.types, oracle)
			payload := b6t04Payload(t, capt)
			want := map[string]string{}
			wantRefs := []string{}
			if tc.files {
				wantRefs = append(wantRefs, "work_files:ws1/work")
			}
			if tc.knowledge {
				wantRefs = append(wantRefs, "knowledge:ws1/kb", "knowledge:ws1/obs", "knowledge:ws1/zero")
			}
			var gotRefs []string
			for _, el := range capt.Elements {
				m := el.Element
				gotRefs = append(gotRefs, m.Ref)
				if m.Owner != "workspace:ws1" || m.Schema != 1 || m.Ref != m.Type+":"+m.SourceID {
					t.Fatalf("D6-3: incorrect owned identity: %+v", m)
				}
				var wantFiles []string
				if m.Type == "knowledge" {
					folder := strings.TrimPrefix(m.SourceID, "ws1/")
					marker := ".omnipus-vault"
					if folder == "obs" {
						marker = ".obsidian"
					}
					desc := b6t04Descriptor(t, el, "ws1", folder, []string{marker}, payload)
					// JSON whitespace/key order is unspecified; compare normalized
					// actual JSON to an independently constructed oracle value.
					var decoded map[string]any
					if err := json.Unmarshal([]byte(payload[desc]), &decoded); err != nil {
						t.Fatal(err)
					}
					normalized, err := json.Marshal(decoded)
					if err != nil {
						t.Fatal(err)
					}
					wantDescriptor, err := json.Marshal(map[string]any{"folder": folder, "markers": []string{marker}})
					if err != nil {
						t.Fatal(err)
					}
					payload[desc] = string(normalized)
					want[desc] = string(wantDescriptor)
					wantFiles = append(wantFiles, desc)
				}
				for rel, body := range files {
					carried := m.Type == "work_files" && tc.files
					if m.Type == "knowledge" && !tc.files {
						folder := strings.TrimPrefix(m.SourceID, "ws1/")
						carried = strings.HasPrefix(rel, folder+"/")
					}
					if carried {
						p := "omnipus/workspaces/ws1/work/" + rel
						wantFiles = append(wantFiles, p)
						want[p] = body
					}
				}
				b6t04Paths(t, m.Files, wantFiles, "D6-3 payload ownership for "+m.Ref)
			}
			b6t04Paths(t, gotRefs, wantRefs, "B6W-04/B6W-05 exact element refs")
			if !reflect.DeepEqual(payload, want) {
				t.Fatalf("include %s payload=%v, want exactly %v", tc.name, payload, want)
			}
		})
	}
}

// Oracle: B6T-04 / B6W-05 / DB6-3 / B6-S-13: a base consisting only of an
// empty marker still has an element whose descriptor preserves that marker.
func TestB6T04EmptyKnowledgeMarkerHasDescriptor(t *testing.T) {
	for _, marker := range []string{".obsidian", ".omnipus-vault"} {
		t.Run(marker, func(t *testing.T) {
			oracle := b6t04Oracle + " / B6W-05 / DB6-3 / B6-S-13"
			t.Log("Oracle:", oracle)
			h := b6t04Install(t, "ws1")
			b6t04Mkdir(t, b6t04Work(h, "ws1", "zero/"+marker))
			capt := b6t04CollectIncluded(t, h, []string{"knowledge"}, oracle)
			if len(capt.Elements) != 1 {
				t.Fatalf("B6W-05: empty base elements=%d, want exactly one", len(capt.Elements))
			}
			el := capt.Elements[0]
			if el.Element.Type != "knowledge" || el.Element.SourceID != "ws1/zero" || el.Element.Ref != "knowledge:ws1/zero" || el.Element.Owner != "workspace:ws1" {
				t.Fatalf("B6W-05: empty base identity=%+v", el.Element)
			}
			payload := b6t04Payload(t, capt)
			desc := b6t04Descriptor(t, el, "ws1", "zero", []string{marker}, payload)
			b6t04Paths(t, el.Element.Files, []string{desc}, "empty base has only its descriptor")
			if len(payload) != 1 {
				t.Fatalf("DB6-3: empty marker produced %d payload files, want the descriptor only", len(payload))
			}
		})
	}
}

// Oracle: B6T-04 / B6W-04 / D6-1 / D6-4 / B6-S-03b (amended 5 Dec) /
// B6-S-04; CA ruling 23 addendum (09:58Z). Work-path links are left out,
// never workspace_not_exportable/link, whether their targets are inside or
// outside the install home. These are static fixtures, not a no-open watcher
// or a claim about an unspecified maximum ancestor depth.
func TestB6T04WorkPathLinksInsideAndOutsideHomeLeftOut(t *testing.T) {
	for _, tc := range []struct {
		name             string
		inside, ancestor bool
	}{
		{name: "leaf_outside_home"},
		{name: "ancestor_outside_home", ancestor: true},
		{name: "leaf_inside_home", inside: true},
		{name: "ancestor_inside_home", inside: true, ancestor: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oracle := b6t04Oracle + " / B6W-04 / D6-1 / D6-4 / B6-S-03b (amended 5 Dec 2026) / B6-S-04; " +
				"/workspace/omnipus-coordination/decisions/2026-12-03-ca-1094-b3-b5-rulings.md :: addendum 23 (09:58Z)"
			t.Log("Oracle:", oracle)
			h := b6t04Install(t, "ws1")
			b6t04Write(t, b6t04Work(h, "ws1", "notes/a.md"), "ordinary work")
			var targetRoot string
			if tc.inside {
				targetRoot = filepath.Join(h.home, "sentinels")
			} else {
				targetRoot = t.TempDir()
			}
			target := filepath.Join(targetRoot, "sentinel")
			readPath := target
			entry := "link"
			if tc.ancestor {
				readPath = filepath.Join(target, "private.txt")
				entry = "repo"
			}
			canary := "CANARY_B6T04_WORK_PATH_" + tc.name
			b6t04Write(t, readPath, canary)
			link := b6t04Work(h, "ws1", entry)
			b6t04Symlink(t, target, link)
			control := link
			if tc.ancestor {
				control = filepath.Join(link, "private.txt")
			}
			if raw, err := os.ReadFile(control); err != nil || string(raw) != canary {
				t.Fatalf("fixture positive-control read through %s: bytes=%q err=%v, want %q", tc.name, raw, err, canary)
			}
			capt := b6t04CollectWork(t, h, oracle, "ws1")
			b6t04WantPayload(t, capt, map[string]string{"omnipus/workspaces/ws1/work/notes/a.md": "ordinary work"})
			b6t04LeftOut(t, capt, map[string][]string{"link": {entry}}, canary)
		})
	}
}

package omnpkg

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

// be2OwnedKind is a registered test kind owned by agents; be2RootKind a
// registered root kind (no owner types). Only Info is used: the embedded nil
// ItemKind makes any other call panic.
type be2OwnedKind struct{ ItemKind }

func (be2OwnedKind) Info() KindInfo {
	return KindInfo{Type: "be2_owned", Prefix: "omnipus/be2_owned/", OwnerTypes: []string{ElementTypeAgent}}
}

type be2RootKind struct{ ItemKind }

func (be2RootKind) Info() KindInfo { return KindInfo{Type: "be2_root", Prefix: "omnipus/be2_root/"} }

func be2RegisterKinds(t *testing.T) {
	t.Helper()
	RegisterKind(be2OwnedKind{})
	RegisterKind(be2RootKind{})
	t.Cleanup(func() {
		kindRegistry.mu.Lock()
		delete(kindRegistry.byType, "be2_owned")
		delete(kindRegistry.byType, "be2_root")
		kindRegistry.mu.Unlock()
	})
}

// be2Manifest renders a manifest document with the given version and
// elements (manifest rules only; parseManifest reads no payload).
func be2Manifest(t *testing.T, version int, elements ...map[string]any) []byte {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"format": FormatName, "format_version": version, "scope": ScopeAgents,
		"elements": elements, "counts": map[string]int{}, "files": map[string]any{},
		"source_build": "be2", "created_at": "2026-12-03T00:00:00Z",
		"includes_sessions": false, "needs_secrets": []any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func be2El(typ, id string, extra map[string]any) map[string]any {
	el := map[string]any{"type": typ, "schema": 1, "source_id": id, "name": id, "files": []any{},
		"ref": typ + ":" + id, "requires": []any{}}
	for k, v := range extra {
		el[k] = v
	}
	return el
}

// be2WantMismatch asserts a manifest_mismatch with reason, element and,
// when set, the named ref.
func be2WantMismatch(t *testing.T, err error, reason, element, ref string) {
	t.Helper()
	var pe *PackageError
	if !errors.As(err, &pe) {
		t.Fatalf("got %v, want manifest_mismatch %s", err, reason)
	}
	if pe.Code != CodeManifestMismatch || pe.Detail["reason"] != reason || pe.Detail["element"] != element {
		t.Fatalf("got %s %v, want manifest_mismatch reason %s element %s", pe.Code, pe.Detail, reason, element)
	}
	if ref != "" && pe.Detail["ref"] != ref {
		t.Fatalf("details.ref = %q, want %q", pe.Detail["ref"], ref)
	}
}

// TestBE2RefRules: base BASE-02 / S-04. Every ref defect on format 3 is
// manifest_mismatch naming the element; formats 1 and 2 are not checked;
// format 5 is package_too_new because the reader supports formats 1 to 4.
func TestBE2RefRules(t *testing.T) {
	be2RegisterKinds(t)
	a, b := be2El("agent", "a1", nil), be2El("agent", "b1", nil)
	rows := []struct {
		name                 string
		version              int
		elements             []map[string]any
		reason, element, ref string // reason "" = accepted
	}{
		{"clean two agents", 3, []map[string]any{a, b}, "", "", ""},
		{"ref of another id", 3, []map[string]any{be2El("agent", "a1", map[string]any{"ref": "agent:x"}), b},
			ManifestReasonRefMismatch, "agent:a1", ""},
		{"ref of another type", 3, []map[string]any{be2El("agent", "a1", map[string]any{"ref": "skill:a1"})},
			ManifestReasonRefMismatch, "agent:a1", ""},
		{"missing ref", 3, []map[string]any{be2El("agent", "a1", map[string]any{"ref": ""})},
			ManifestReasonRefMismatch, "agent:a1", ""},
		{"same ref twice", 3, []map[string]any{a, be2El("agent", "b1", map[string]any{"ref": "agent:a1"})},
			ManifestReasonDuplicateRef, "agent:b1", ""},
		{"owner not in bundle", 3, []map[string]any{a, be2El("be2_owned", "a1/m", map[string]any{"owner": "agent:zz"})},
			ManifestReasonDanglingOwner, "be2_owned:a1/m", "agent:zz"},
		{"owned kind without owner", 3, []map[string]any{a, be2El("be2_owned", "a1/m", nil)},
			ManifestReasonDanglingOwner, "be2_owned:a1/m", ""},
		{"owner type not allowed", 3, []map[string]any{a, be2El("be2_root", "r", nil),
			be2El("be2_owned", "r/m", map[string]any{"owner": "be2_root:r"})},
			ManifestReasonOwnerNotAllowed, "be2_owned:r/m", "be2_root:r"},
		{"root kind with an owner", 3, []map[string]any{a, be2El("be2_root", "r", map[string]any{"owner": "agent:a1"})},
			ManifestReasonOwnerNotAllowed, "be2_root:r", "agent:a1"},
		{"allowed owner", 3, []map[string]any{a, be2El("be2_owned", "a1/m", map[string]any{"owner": "agent:a1"})},
			"", "", ""},
		{"requires not in bundle", 3, []map[string]any{be2El("agent", "a1", map[string]any{"requires": []any{"skill:zz"}})},
			ManifestReasonDanglingRequires, "agent:a1", "skill:zz"},
		{"requires in bundle", 3, []map[string]any{be2El("agent", "a1", map[string]any{"requires": []any{"be2_root:r"}}),
			be2El("be2_root", "r", nil)}, "", "", ""},
		{"unregistered type: dangling owner still checked", 3,
			[]map[string]any{a, be2El("later_kind", "x", map[string]any{"owner": "agent:zz"})},
			ManifestReasonDanglingOwner, "later_kind:x", "agent:zz"},
		{"unregistered type: owner type not judged", 3,
			[]map[string]any{a, be2El("later_kind", "x", map[string]any{"owner": "agent:a1"})}, "", "", ""},
		{"source id with a colon splits at the first colon", 3, []map[string]any{a, be2El("be2_root", "aa:bb", nil)},
			"", "", ""},
		{"format 2 stray refs not checked", 2, []map[string]any{be2El("agent", "a1", map[string]any{"ref": "wrong", "owner": "x:y", "requires": []any{"z:z"}}),
			be2El("agent", "b1", map[string]any{"ref": "wrong"})}, "", "", ""},
		{"format 1 stray refs not checked", 1, []map[string]any{be2El("agent", "a1", map[string]any{"ref": "wrong"})},
			"", "", ""},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			_, err := parseManifest(be2Manifest(t, r.version, r.elements...))
			if r.reason == "" {
				if err != nil {
					t.Fatalf("want accepted, got %v", err)
				}
				return
			}
			be2WantMismatch(t, err, r.reason, r.element, r.ref)
		})
	}
	t.Run("format 5 is package_too_new", func(t *testing.T) {
		_, err := parseManifest(be2Manifest(t, 5, a))
		var pe *PackageError
		if !errors.As(err, &pe) || pe.Code != CodePackageTooNew || pe.Detail["format_version"] != "5" {
			t.Fatalf("got %v, want package_too_new format_version 5", err)
		}
	})
}

// be2File is a BundleFile over body whose Open returns served (normally body).
func be2File(path string, mode int64, body, served []byte) BundleFile {
	sum := sha256.Sum256(body)
	return BundleFile{Path: path, Mode: mode, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:]),
		Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(served)), nil }}
}

func be2Header() bundleHeader {
	return bundleHeader{scope: ScopeAgents, selection: &ManifestSelection{Scope: ScopeAgents}, leftOut: []LeftOutItem{},
		createdAt: time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)}
}

// be2Untar decodes a written bundle: entries in order, bodies and modes.
func be2Untar(t *testing.T, raw []byte) (order []string, body map[string][]byte, mode map[string]int64) {
	t.Helper()
	zr, err := zstd.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	body, mode = map[string][]byte{}, map[string]int64{}
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return order, body, mode
		}
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		order = append(order, hdr.Name)
		body[hdr.Name], mode[hdr.Name] = b, hdr.Mode
	}
}

// TestBE2WriterFormat3: base BASE-01 / S2 and S6. The writer writes format
// 3 over BundleElements: ref "<type>:<source_id>", requires present (empty
// when nil), executable paths from 0755 files (tar mode 0755), counts per
// type, byte totals and the captured hashes; manifest first, then files in
// element order.
func TestBE2WriterFormat3(t *testing.T) {
	be2RegisterKinds(t)
	run := []byte("#!/bin/sh\necho hi\n")
	note := []byte("a note")
	elements := []BundleElement{
		{Element: ManifestElement{Type: "be2_root", Schema: 1, SourceID: "r", Name: "Root"},
			Files: []BundleFile{be2File("omnipus/be2_root/r/run.sh", 0o755, run, run),
				be2File("omnipus/be2_root/r/note.md", 0o644, note, note)}},
		{Element: ManifestElement{Type: "be2_root", Schema: 1, SourceID: "s", Name: "Second", Requires: []string{"be2_root:r"}}},
	}
	var out bytes.Buffer
	if err := writeBundle(&out, be2Header(), elements); err != nil {
		t.Fatalf("writeBundle: %v", err)
	}
	order, body, mode := be2Untar(t, out.Bytes())
	want := []string{ManifestEntry, "omnipus/be2_root/r/run.sh", "omnipus/be2_root/r/note.md"}
	if len(order) != len(want) {
		t.Fatalf("entries %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("entries %v, want %v", order, want)
		}
	}
	if mode["omnipus/be2_root/r/run.sh"] != 0o755 || mode["omnipus/be2_root/r/note.md"] != 0o644 {
		t.Fatalf("modes %v", mode)
	}
	var doc map[string]any
	if err := json.Unmarshal(body[ManifestEntry], &doc); err != nil {
		t.Fatal(err)
	}
	if doc["format_version"] != float64(3) {
		t.Fatalf("format_version %v, want 3", doc["format_version"])
	}
	els := be2Arr(t, doc["elements"])
	if len(els) != 2 {
		t.Fatalf("elements %v", els)
	}
	r, s := be2Obj(t, els[0]), be2Obj(t, els[1])
	if r["ref"] != "be2_root:r" || s["ref"] != "be2_root:s" {
		t.Fatalf("refs %v %v", r["ref"], s["ref"])
	}
	if req, ok := r["requires"].([]any); !ok || len(req) != 0 {
		t.Fatalf("requires of r = %#v, want present and empty", r["requires"])
	}
	if req, ok := s["requires"].([]any); !ok || len(req) != 1 || req[0] != "be2_root:r" {
		t.Fatalf("requires of s = %#v", s["requires"])
	}
	if ex, ok := r["executable"].([]any); !ok || len(ex) != 1 || ex[0] != "omnipus/be2_root/r/run.sh" {
		t.Fatalf("executable = %#v", r["executable"])
	}
	if r["bytes"] != float64(len(run)+len(note)) {
		t.Fatalf("bytes = %v", r["bytes"])
	}
	if c := be2Obj(t, doc["counts"]); c["be2_root"] != float64(2) || len(c) != 1 {
		t.Fatalf("counts = %v", c)
	}
	files := be2Obj(t, doc["files"])
	sum := sha256.Sum256(run)
	if f := be2Obj(t, files["omnipus/be2_root/r/run.sh"]); f["sha256"] != hex.EncodeToString(sum[:]) || f["size"] != float64(len(run)) {
		t.Fatalf("files row = %v", f)
	}
	if !bytes.Equal(body["omnipus/be2_root/r/run.sh"], run) {
		t.Fatal("run.sh body differs")
	}
	if _, err := parseManifest(body[ManifestEntry]); err != nil {
		t.Fatalf("the written manifest does not pass the reader's manifest rules: %v", err)
	}
}

// be2Obj and be2Arr are checked JSON shape assertions.
func be2Obj(t *testing.T, v any) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%#v is not a JSON object", v)
	}
	return m
}

func be2Arr(t *testing.T, v any) []any {
	t.Helper()
	a, ok := v.([]any)
	if !ok {
		t.Fatalf("%#v is not a JSON array", v)
	}
	return a
}

// TestBE2WriterRefusals: the writer never writes a bundle the reader would
// refuse, and never lists bytes it did not write.
func TestBE2WriterRefusals(t *testing.T) {
	be2RegisterKinds(t)
	body := []byte("captured bytes")
	el := func(files ...BundleFile) BundleElement {
		return BundleElement{Element: ManifestElement{Type: "be2_root", Schema: 1, SourceID: "r", Name: "R"}, Files: files}
	}
	write := func(elements ...BundleElement) error {
		return writeBundle(io.Discard, be2Header(), elements)
	}
	wantWriteFailed := func(t *testing.T, err error) {
		t.Helper()
		var pe *PackageError
		if !errors.As(err, &pe) || pe.Code != codeExportWriteFailed {
			t.Fatalf("got %v, want export_write_failed", err)
		}
	}
	t.Run("file shorter than captured", func(t *testing.T) {
		wantWriteFailed(t, write(el(be2File("omnipus/be2_root/r/a", 0o644, body, body[:3]))))
	})
	t.Run("file longer than captured", func(t *testing.T) {
		wantWriteFailed(t, write(el(be2File("omnipus/be2_root/r/a", 0o644, body, append(append([]byte(nil), body...), 'x')))))
	})
	t.Run("same size, different bytes", func(t *testing.T) {
		other := bytes.ToUpper(body)
		wantWriteFailed(t, write(el(be2File("omnipus/be2_root/r/a", 0o644, body, other))))
	})
	t.Run("open fails", func(t *testing.T) {
		f := be2File("omnipus/be2_root/r/a", 0o644, body, body)
		f.Open = func() (io.ReadCloser, error) { return nil, errors.New("gone") }
		wantWriteFailed(t, write(el(f)))
	})
	t.Run("preset ref that does not match", func(t *testing.T) {
		e := el()
		e.Element.Ref = "be2_root:other"
		if err := write(e); err == nil {
			t.Fatal("a wrong preset ref was written")
		}
	})
	t.Run("one path written twice", func(t *testing.T) {
		f := be2File("omnipus/be2_root/r/a", 0o644, body, body)
		second := BundleElement{Element: ManifestElement{Type: "be2_root", Schema: 1, SourceID: "s", Name: "S"}, Files: []BundleFile{f}}
		if err := write(el(f), second); err == nil {
			t.Fatal("a path written twice was accepted")
		}
	})
	t.Run("requires an element not in the bundle", func(t *testing.T) {
		e := el()
		e.Element.Requires = []string{"be2_root:missing"}
		err := write(e)
		be2WantMismatch(t, err, ManifestReasonDanglingRequires, "be2_root:r", "be2_root:missing")
	})
	t.Run("owned element without its owner", func(t *testing.T) {
		e := BundleElement{Element: ManifestElement{Type: "be2_owned", Schema: 1, SourceID: "a1/m", Name: "M", Owner: "agent:a1"}}
		be2WantMismatch(t, write(e), ManifestReasonDanglingOwner, "be2_owned:a1/m", "agent:a1")
	})
}

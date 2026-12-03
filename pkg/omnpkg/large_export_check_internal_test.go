package omnpkg

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// ljChkKind is a registered test kind whose Check reads every file of its
// element through the PayloadSource and refuses the content "bad" (the
// kind's own code). Per-file cap 64 bytes. Only Info and Check are used.
type ljChkKind struct{ ItemKind }

func (ljChkKind) Info() KindInfo {
	return KindInfo{Type: "lj_chk", Prefix: "omnipus/lj_chk/", MaxFileBytes: 64}
}

func (ljChkKind) Check(el ManifestElement, _ *Manifest, src PayloadSource) error {
	for _, p := range el.Files {
		r, err := src.Open(p)
		if err != nil {
			return err
		}
		b, err := io.ReadAll(r)
		if cerr := r.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
		if string(b) == "bad" {
			return newErr(CodeInvalidElement, "element", el.SourceID, "file", p)
		}
	}
	return nil
}

func ljRegisterChk(t *testing.T) {
	t.Helper()
	RegisterKind(ljChkKind{})
	t.Cleanup(func() {
		kindRegistry.mu.Lock()
		delete(kindRegistry.byType, "lj_chk")
		kindRegistry.mu.Unlock()
	})
}

// ljAgentElement is one valid agent element with its three layout files.
func ljAgentElement(id, name, recordID string) BundleElement {
	rec := []byte(`{"id":"` + recordID + `","name":"` + name + `"}`)
	soul, agent := []byte("soul\n"), []byte("agent\n")
	return BundleElement{
		Element: ManifestElement{Type: ElementTypeAgent, Schema: AgentSchemaVersion, SourceID: id, Name: name},
		Files: []BundleFile{be2File(agentRecordPath(id), 0o644, rec, rec), be2File(agentSoulPath(id), 0o644, soul, soul),
			be2File(agentInstructionsPath(id), 0o644, agent, agent)},
	}
}

func ljChkElement(id string, files map[string]string) BundleElement {
	el := BundleElement{Element: ManifestElement{Type: "lj_chk", Schema: 1, SourceID: id, Name: id}}
	for name, body := range files {
		b := []byte(body)
		el.Files = append(el.Files, be2File("omnipus/lj_chk/"+id+"/"+name, 0o644, b, b))
	}
	return el
}

// ljPacked writes elements as a bundle file and returns its path.
func ljPacked(t *testing.T, elements []BundleElement) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bundle.omnpkg")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = writeBundle(f, be2Header(), elements); err != nil {
		t.Fatalf("writeBundle: %v", err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func ljWantCode(t *testing.T, err error, code string, detail map[string]string) {
	t.Helper()
	var pe *PackageError
	if !errors.As(err, &pe) || pe.Code != code {
		t.Fatalf("got %v, want %s", err, code)
	}
	for k, v := range detail {
		if pe.Detail[k] != v {
			t.Fatalf("details %v, want %s=%s", pe.Detail, k, v)
		}
	}
}

// TestLJExportCheck: DLJ-19 / LJ-S-11b. The packed bundle is read with the
// importer's rules and each kind's Check reads the captures themselves.
func TestLJExportCheck(t *testing.T) {
	ljRegisterChk(t)
	ctx := t.Context()
	t.Run("clean bundle passes", func(t *testing.T) {
		els := []BundleElement{ljAgentElement("a1", "Writer", "a1"), ljChkElement("k1", map[string]string{"x.md": "good"})}
		if err := checkExport(ctx, ljPacked(t, els), els); err != nil {
			t.Fatalf("checkExport: %v", err)
		}
	})
	t.Run("kind Check reads the captures and refuses with its own code", func(t *testing.T) {
		els := []BundleElement{ljAgentElement("a1", "Writer", "a1"), ljChkElement("k1", map[string]string{"x.md": "bad"})}
		ljWantCode(t, checkExport(ctx, ljPacked(t, els), els), CodeInvalidElement,
			map[string]string{"element": "k1", "file": "omnipus/lj_chk/k1/x.md"})
	})
	t.Run("per-file cap of the listing kind is export_too_large", func(t *testing.T) {
		big := string(make([]byte, 65))
		els := []BundleElement{ljAgentElement("a1", "Writer", "a1"), ljChkElement("k1", map[string]string{"x.md": big})}
		ljWantCode(t, checkExport(ctx, ljPacked(t, els), els), CodeExportTooLarge,
			map[string]string{"limit": "file", "type": "lj_chk"})
	})
	t.Run("file at the per-file cap passes", func(t *testing.T) {
		exact := string(make([]byte, 64))
		els := []BundleElement{ljAgentElement("a1", "Writer", "a1"), ljChkElement("k1", map[string]string{"x.md": exact})}
		if err := checkExport(ctx, ljPacked(t, els), els); err != nil {
			t.Fatalf("checkExport at the cap: %v", err)
		}
	})
	t.Run("case clash across the archive", func(t *testing.T) {
		els := []BundleElement{ljAgentElement("a1", "Writer", "a1"),
			ljChkElement("k1", map[string]string{"Notes.md": "a", "notes.md": "b"})}
		ljWantCode(t, checkExport(ctx, ljPacked(t, els), els), CodeUnsafePath,
			map[string]string{"reason": ReasonCaseOrUnicodeClash})
	})
	t.Run("agent record identity", func(t *testing.T) {
		els := []BundleElement{ljAgentElement("a1", "Writer", "other")}
		ljWantCode(t, checkExport(ctx, ljPacked(t, els), els), CodeManifestMismatch,
			map[string]string{"element": "a1"})
	})
	t.Run("a packed file without its capture is a write failure", func(t *testing.T) {
		els := []BundleElement{ljAgentElement("a1", "Writer", "a1"), ljChkElement("k1", map[string]string{"x.md": "good"})}
		path := ljPacked(t, els)
		ljWantCode(t, checkExport(ctx, path, els[:1]), codeExportWriteFailed, nil)
	})
	t.Run("missing bundle file is a write failure", func(t *testing.T) {
		ljWantCode(t, checkExport(ctx, filepath.Join(t.TempDir(), "none"), nil), codeExportWriteFailed, nil)
	})
}

// TestLJExportRefusalMapping: only package_too_large becomes
// export_too_large, with every detail kept.
func TestLJExportRefusalMapping(t *testing.T) {
	got := asExportRefusal(newErr(CodePackageTooLarge, "limit", "entries", "type", "x"))
	ljWantCode(t, got, CodeExportTooLarge, map[string]string{"limit": "entries", "type": "x"})
	other := newErr(CodeUnsafePath, "file", "f")
	if got := asExportRefusal(other); !errors.Is(got, other) {
		t.Fatal("a non-size refusal changed")
	}
}

// TestLJWipeExports: LJ-11 / DLJ-2. Every run folder under .exports/ goes;
// .staging/ and .imports/ stay; a missing .exports/ is not an error; run
// folders are fresh 0700 folders.
func TestLJWipeExports(t *testing.T) {
	home := t.TempDir()
	if err := WipeExports(home); err != nil {
		t.Fatalf("missing exports folder: %v", err)
	}
	run1, err := NewExportRun(home)
	if err != nil {
		t.Fatal(err)
	}
	run2, err := NewExportRun(home)
	if err != nil {
		t.Fatal(err)
	}
	if run1 == run2 || filepath.Dir(run1) != ExportsDir(home) {
		t.Fatalf("run folders %s %s", run1, run2)
	}
	if st, serr := os.Stat(run1); serr != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("run folder mode: %v %v", st, serr)
	}
	if err = os.MkdirAll(filepath.Join(run1, "private"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(run1, "private", "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	keep := []string{filepath.Join(home, "backups", ".staging", "s1"), filepath.Join(home, "backups", ".imports", "i1")}
	for _, d := range keep {
		if err = os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err = WipeExports(home); err != nil {
		t.Fatalf("WipeExports: %v", err)
	}
	left, err := os.ReadDir(ExportsDir(home))
	if err != nil || len(left) != 0 {
		t.Fatalf("exports left %v (%v)", left, err)
	}
	for _, d := range keep {
		if _, serr := os.Stat(d); serr != nil {
			t.Fatalf("%s removed: %v", d, serr)
		}
	}
}

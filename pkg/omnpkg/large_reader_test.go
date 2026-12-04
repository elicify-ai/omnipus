package omnpkg_test

// LJT reader part, spec-large-files-jobs.md DLJ-7, DLJ-8, LJ-14, LJ-19,
// LJ-21 and base S6 "Caps" / "Listed twice": the per-file cap is the cap of
// the element that lists the file (never a path prefix); a path listed by
// two elements is refused before the first entry; the landed refusal order
// (type, sparse, name) holds; the bundle-wide caps come from caps.go;
// VerifyFile extracts into a work folder, runs the deferred checks and
// removes the folder on every outcome.

import (
	"archive/tar"
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func TestLJCapForElement(t *testing.T) {
	agent := omnpkg.CapForElement("agent")
	if agent.MaxBytes != 1048576 || agent.Limit != "agent_file" {
		t.Fatalf("agent cap = %+v, want 1 MiB agent_file", agent)
	}
	none := omnpkg.CapForElement("lj_unregistered")
	if none.MaxBytes != omnpkg.CapDecodedBytes || none.Limit != "decoded" {
		t.Fatalf("unregistered type cap = %+v, want the decoded cap", none)
	}
	restore := omnpkg.SetKindCapForTest("lj_blob", "omnipus/lj_blob/", 512<<20)
	got := omnpkg.CapForElement("lj_blob")
	if got.MaxBytes != 512<<20 || got.Limit != "file" || got.Type != "lj_blob" {
		t.Fatalf("test kind cap = %+v, want 512 MiB, limit file, type lj_blob", got)
	}
	restore()
	if after := omnpkg.CapForElement("lj_blob"); after.Limit != "decoded" {
		t.Fatalf("restore left the test row in place: %+v", after)
	}
}

// TestLJExtractCapByListingElement: an entry under the agents prefix that no
// element lists has no agent cap (only the decoded cap) and is refused at
// the end as unlisted; the listed SOUL.md of the same size is refused at
// once with the agent cap.
func TestLJExtractCapByListingElement(t *testing.T) {
	big := bytes.Repeat([]byte("y"), (1<<20)+1)
	stray := omnpkg.AgentsPrefix + testSourceID + "/notes/stray.md"
	pkg, _, _ := ljPackage(t, nil, nil, []tarEntry{{Name: stray, Body: big, Typeflag: tar.TypeReg}})
	_, err := ljExtract(t, pkg, "", nil)
	pe := ljPackageError(t, err, "manifest_mismatch")
	if pe.Detail["file"] != stray {
		t.Fatalf("details %v, want the unlisted stray file", pe.Detail)
	}
	pkg, _, _ = ljPackage(t, func(files map[string][]byte) { files[soulPath(testSourceID)] = big }, nil, nil)
	_, err = ljExtract(t, pkg, "", nil)
	// The manifest lists the original SOUL.md; the bigger body declares a
	// different size, so the cap refusal must come before the size check.
	pe = ljPackageError(t, err, "package_too_large")
	if pe.Detail["limit"] != "agent_file" {
		t.Fatalf("details %v, want limit agent_file", pe.Detail)
	}
}

// TestLJExtractCapFromTestKind: the cap follows the type of the listing
// element through the kind cap.
func TestLJExtractCapFromTestKind(t *testing.T) {
	restore := omnpkg.SetKindCapForTest("agent", "", 4)
	defer restore()
	pkg, _, _ := ljPackage(t, nil, nil, nil)
	dir := filepath.Join(t.TempDir(), "payload")
	_, err := ljExtract(t, pkg, dir, nil)
	pe := ljPackageError(t, err, "package_too_large")
	if pe.Detail["limit"] != "file" || pe.Detail["type"] != "agent" {
		t.Fatalf("details %v, want limit file, type agent", pe.Detail)
	}
}

// TestLJExtractListedTwice: two elements listing one path are refused
// before the first entry is read or written.
func TestLJExtractListedTwice(t *testing.T) {
	m, files := validManifest(testSourceID, true)
	second := m.Elements[0]
	second.SourceID = "other"
	second.Name = "Other"
	second.Files = []string{soulPath(testSourceID)}
	m.Elements = append(m.Elements, second)
	pkg := buildPackage(t, m, files)
	dir := filepath.Join(t.TempDir(), "payload")
	_, err := ljExtract(t, pkg, dir, nil)
	pe := ljPackageError(t, err, "manifest_mismatch")
	if pe.Detail["reason"] != "listed twice" || pe.Detail["file"] != soulPath(testSourceID) {
		t.Fatalf("details %v, want listed twice naming SOUL.md", pe.Detail)
	}
	if _, statErr := os.Stat(dir); !errors.Is(statErr, fs.ErrNotExist) {
		t.Fatalf("payload folder created before the refusal (stat err %v)", statErr)
	}
	// The in-memory reader applies the same rule.
	_, _, err = omnpkg.ReadPackage(bytes.NewReader(pkg))
	pe = ljPackageError(t, err, "manifest_mismatch")
	if pe.Detail["reason"] != "listed twice" {
		t.Fatalf("ReadPackage details %v, want listed twice", pe.Detail)
	}
}

// TestLJExtractRefusalOrder: the landed order is entry type, sparse, then
// name (LJ-14, LJ2-N3): a link entry with an unsafe name is refused as an
// entry type.
func TestLJExtractRefusalOrder(t *testing.T) {
	pkg, _, _ := ljPackage(t, nil, []tarEntry{{Name: "../escape", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}}, nil)
	_, err := ljExtract(t, pkg, "", nil)
	ljPackageError(t, err, "unsafe_entry_type")
	// Control: a regular entry with the same name is refused by name.
	pkg, _, _ = ljPackage(t, nil, []tarEntry{{Name: "../escape", Body: []byte("x"), Typeflag: tar.TypeReg}}, nil)
	_, err = ljExtract(t, pkg, "", nil)
	ljPackageError(t, err, "unsafe_path")
}

func ljWritePackage(t *testing.T, pkg []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "bundle.omnpkg")
	if err := os.WriteFile(p, pkg, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func ljAssertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read work folder: %v", err)
	}
	if len(ents) != 0 {
		t.Fatalf("work folder still holds %d entries", len(ents))
	}
}

func TestLJVerifyFile(t *testing.T) {
	pkg, m, _ := ljPackage(t, nil, nil, nil)
	work := t.TempDir()
	rep, err := omnpkg.VerifyFile(testCtx(t), ljWritePackage(t, pkg), work)
	if err != nil {
		t.Fatalf("VerifyFile: %v", err)
	}
	if !equalStrings(rep.FilesVerified, sortedKeysOfFiles(m)) {
		t.Fatalf("verified %v, want every listed file", rep.FilesVerified)
	}
	ljAssertEmptyDir(t, work)

	// A changed byte: checksum_mismatch naming the file; folder removed.
	bad, _, _ := ljPackage(t, func(files map[string][]byte) {
		b := append([]byte(nil), files[soulPath(testSourceID)]...)
		b[0] ^= 1
		files[soulPath(testSourceID)] = b
	}, nil, nil)
	_, err = omnpkg.VerifyFile(testCtx(t), ljWritePackage(t, bad), work)
	pe := ljPackageError(t, err, "checksum_mismatch")
	if pe.Detail["file"] != soulPath(testSourceID) {
		t.Fatalf("details %v, want SOUL.md named", pe.Detail)
	}
	ljAssertEmptyDir(t, work)
}

// TestLJVerifyFileDeferredChecks: the record identity rule runs over the
// extracted payload, with the code ReadPackage gives (same oracle).
func TestLJVerifyFileDeferredChecks(t *testing.T) {
	m, files := validManifest(testSourceID, true)
	m.Elements[0].Name = "Not the record name"
	pkg := buildPackage(t, m, files)
	_, _, oracle := omnpkg.ReadPackage(bytes.NewReader(pkg))
	if omnpkg.CodeOf(oracle) != "manifest_mismatch" {
		t.Fatalf("fixture: ReadPackage gave %v, want manifest_mismatch", oracle)
	}
	work := t.TempDir()
	_, err := omnpkg.VerifyFile(testCtx(t), ljWritePackage(t, pkg), work)
	var pe, po *omnpkg.PackageError
	if !errors.As(err, &pe) || !errors.As(oracle, &po) || pe.Code != po.Code || pe.Detail["reason"] != po.Detail["reason"] {
		t.Fatalf("VerifyFile err=%v, want the same refusal as ReadPackage (%v)", err, oracle)
	}
	ljAssertEmptyDir(t, work)
}

func TestLJVerifyFileRefusesBusyWorkFolder(t *testing.T) {
	pkg, _, _ := ljPackage(t, nil, nil, nil)
	work := t.TempDir()
	keep := filepath.Join(work, "payload", "someone-else.txt")
	if err := os.MkdirAll(filepath.Dir(keep), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := omnpkg.VerifyFile(testCtx(t), ljWritePackage(t, pkg), work); err == nil {
		t.Fatal("VerifyFile used a work folder that already holds a payload folder")
	}
	if b, err := os.ReadFile(keep); err != nil || string(b) != "keep" {
		t.Fatalf("a file it did not create was touched: %q, %v", b, err)
	}
}

func sortedKeysOfFiles(m *omnpkg.Manifest) []string {
	files := map[string][]byte{}
	for k := range m.Files {
		files[k] = nil
	}
	return sortedKeys(files)
}

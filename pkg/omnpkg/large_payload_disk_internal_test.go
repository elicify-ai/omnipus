package omnpkg

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// ljCheckKind is a test kind: only Info and Check are used; the embedded
// nil ItemKind makes any other call panic.
type ljCheckKind struct {
	ItemKind
	typ   string
	check func(el ManifestElement, m *Manifest, payload PayloadSource) error
}

func (k ljCheckKind) Info() KindInfo { return KindInfo{Type: k.typ} }

func (k ljCheckKind) Check(el ManifestElement, m *Manifest, payload PayloadSource) error {
	return k.check(el, m, payload)
}

// ljRegisterCheckKind registers k for the test and removes it afterwards.
func ljRegisterCheckKind(t *testing.T, k ljCheckKind) {
	t.Helper()
	RegisterKind(k)
	t.Cleanup(func() {
		kindRegistry.mu.Lock()
		delete(kindRegistry.byType, k.typ)
		kindRegistry.mu.Unlock()
	})
}

// ljTwoFilePayload writes a payload folder with two listed files and returns
// the folder and its manifest (one element of type typ lists both).
func ljTwoFilePayload(t *testing.T, typ string) (string, *Manifest) {
	t.Helper()
	dir := t.TempDir()
	m := &Manifest{Files: map[string]FileInfo{}}
	el := ManifestElement{Type: typ, SourceID: "x1"}
	for name, body := range map[string]string{"omnipus/ljk/x1/a.txt": "alpha", "omnipus/ljk/x1/b.txt": "bravo"} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		m.Files[name] = FileInfo{SHA256: ljHex(body), Size: int64(len(body))}
		el.Files = append(el.Files, name)
	}
	m.Elements = []ManifestElement{el}
	return dir, m
}

// TestLJVerifyChecksKindsOnDisk: DLJ-7. Verify runs each registered kind's
// Check over a DiskPayloadSource of the unpacked files; a kind error fails
// it, and so does an integrity error a Check swallowed (DLJ-18 (4)).
func TestLJVerifyChecksKindsOnDisk(t *testing.T) {
	const typ = "lj_check_kind"
	var seen []string
	refuse := errors.New("kind refuses")
	mode := "ok"
	ljRegisterCheckKind(t, ljCheckKind{typ: typ, check: func(el ManifestElement, _ *Manifest, payload PayloadSource) error {
		for _, f := range el.Files {
			r, err := payload.Open(f)
			if err != nil {
				return err
			}
			if mode == "prefix" {
				_, _ = r.Read(make([]byte, 1))
				_ = r.Close() // ignores the Close error on purpose
				continue
			}
			if _, err = io.ReadAll(r); err != nil {
				return err
			}
			_ = r.Close()
			seen = append(seen, f)
		}
		if mode == "refuse" {
			return refuse
		}
		return nil
	}})

	dir, m := ljTwoFilePayload(t, typ)
	if err := checkKindsOnDisk(m, dir); err != nil {
		t.Fatalf("clean payload: %v", err)
	}
	if len(seen) != 2 {
		t.Fatalf("Check read %v, want both listed files", seen)
	}

	mode = "refuse"
	if err := checkKindsOnDisk(m, dir); !errors.Is(err, refuse) {
		t.Fatalf("kind refusal: %v, want the kind's error", err)
	}

	mode = "prefix"
	if err := os.WriteFile(filepath.Join(dir, "omnipus", "ljk", "x1", "b.txt"), []byte("bravX"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := checkKindsOnDisk(m, dir)
	var pe *PackageError
	if !errors.As(err, &pe) || pe.Code != CodePayloadChanged || pe.Detail["file"] != "omnipus/ljk/x1/b.txt" {
		t.Fatalf("prefix reader over a changed file: %v, want payload_changed naming b.txt", err)
	}
}

func ljHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

package omnpkg_test

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// ljDiskPayload extracts a valid package into a fresh folder and opens the
// disk payload source over it.
func ljDiskPayload(t *testing.T) (*omnpkg.DiskPayloadSource, *omnpkg.Manifest, string, map[string][]byte) {
	t.Helper()
	pkg, m, files := ljPackage(t, nil, nil, nil)
	dir := filepath.Join(t.TempDir(), "payload")
	if _, err := ljExtract(t, pkg, dir, nil); err != nil {
		t.Fatalf("extract: %v", err)
	}
	src, err := omnpkg.OpenDiskPayload(dir, m)
	if err != nil {
		t.Fatalf("OpenDiskPayload: %v", err)
	}
	t.Cleanup(func() { _ = src.Close() })
	return src, m, dir, files
}

func ljOnDisk(dir, name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }

// ljChanged asserts err is payload_changed naming file.
func ljChanged(t *testing.T, err error, file string) {
	t.Helper()
	pe := ljPackageError(t, err, "payload_changed")
	if pe.Detail["file"] != file {
		t.Fatalf("details %v, want file %s", pe.Detail, file)
	}
}

// TestLJDiskPayloadReadsListedFiles: DLJ-5. Paths, Size and Open answer the
// manifest; an unchanged payload verifies and reads to the listed bytes.
func TestLJDiskPayloadReadsListedFiles(t *testing.T) {
	src, m, _, files := ljDiskPayload(t)
	if got, want := len(src.Paths()), len(m.Files); got != want {
		t.Fatalf("Paths has %d names, want %d", got, want)
	}
	if err := src.VerifyAll(testCtx(t)); err != nil {
		t.Fatalf("VerifyAll on an unchanged payload: %v", err)
	}
	for _, p := range src.Paths() {
		if sz, ok := src.Size(p); !ok || sz != m.Files[p].Size {
			t.Fatalf("Size(%s) = %d, %v, want %d", p, sz, ok, m.Files[p].Size)
		}
		r, err := src.Open(p)
		if err != nil {
			t.Fatalf("Open(%s): %v", p, err)
		}
		got, err := io.ReadAll(r)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		if cerr := r.Close(); cerr != nil {
			t.Fatalf("close %s: %v", p, cerr)
		}
		if string(got) != string(files[p]) {
			t.Fatalf("%s read back different bytes", p)
		}
	}
	if _, ok := src.Size("omnipus/not-listed"); ok {
		t.Fatal("Size answered for an unlisted name")
	}
	if _, err := src.Open("omnipus/not-listed"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Open of an unlisted name: %v, want fs.ErrNotExist", err)
	}
	if err := src.IntegrityErr(); err != nil {
		t.Fatalf("IntegrityErr after clean reads: %v", err)
	}
}

// TestLJDiskPayloadVerifyAllCatchesChange: DLJ-18 (1), LJ-S row "edits the
// last file before apply": VerifyAll fails payload_changed naming the file.
func TestLJDiskPayloadVerifyAllCatchesChange(t *testing.T) {
	src, _, dir, _ := ljDiskPayload(t)
	paths := src.Paths()
	if len(paths) == 0 {
		t.Fatal("the payload source lists no files")
	}
	last := paths[len(paths)-1]
	if err := os.WriteFile(ljOnDisk(dir, last), []byte("changed after upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	ljChanged(t, src.VerifyAll(testCtx(t)), last)
	ljChanged(t, src.IntegrityErr(), last)
}

// TestLJDiskPayloadSameSizeChange: equal size, different bytes is caught by
// the hash at end of file.
func TestLJDiskPayloadSameSizeChange(t *testing.T) {
	src, _, dir, files := ljDiskPayload(t)
	p := soulPath(testSourceID)
	flipped := append([]byte(nil), files[p]...)
	flipped[0] ^= 0xff
	if err := os.WriteFile(ljOnDisk(dir, p), flipped, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := src.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(r)
	ljChanged(t, err, p)
	ljChanged(t, r.Close(), p)
}

// TestLJDiskPayloadGrownFileFailsEarly: a file longer than listed fails as
// soon as the listed size is passed, not after reading the whole file.
func TestLJDiskPayloadGrownFileFailsEarly(t *testing.T) {
	src, _, dir, files := ljDiskPayload(t)
	p := soulPath(testSourceID)
	grown := append(append([]byte(nil), files[p]...), make([]byte, 1<<20)...)
	if err := os.WriteFile(ljOnDisk(dir, p), grown, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := src.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var read int64
	buf := make([]byte, 4096)
	for {
		n, rerr := r.Read(buf)
		read += int64(n)
		if rerr != nil {
			ljChanged(t, rerr, p)
			break
		}
	}
	if limit := int64(len(files[p])) + int64(len(buf)); read > limit {
		t.Fatalf("read %d bytes before failing, want at most %d", read, limit)
	}
}

// TestLJDiskPayloadPrefixReaderCannotPass: DLJ-18 (3) and (4), LJ-S row "a
// consumer reads only a prefix ... closes, ignores the Close error": Close
// verifies the rest and IntegrityErr reports it to the loop.
func TestLJDiskPayloadPrefixReaderCannotPass(t *testing.T) {
	src, _, dir, files := ljDiskPayload(t)
	if err := src.VerifyAll(testCtx(t)); err != nil {
		t.Fatal(err)
	}
	p := soulPath(testSourceID)
	if len(files[p]) < 2 {
		t.Fatalf("fixture %s too short for a prefix read", p)
	}
	changed := append([]byte(nil), files[p]...)
	changed[len(changed)-1] ^= 0xff
	if err := os.WriteFile(ljOnDisk(dir, p), changed, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := src.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Read(make([]byte, 1)); err != nil {
		t.Fatalf("prefix read: %v", err)
	}
	ljChanged(t, r.Close(), p)
	ljChanged(t, src.IntegrityErr(), p)
}

// TestLJDiskPayloadMissingOrReplaced: a listed file removed or replaced by a
// folder is payload_changed, not a crash or a silent empty read.
func TestLJDiskPayloadMissingOrReplaced(t *testing.T) {
	src, _, dir, _ := ljDiskPayload(t)
	p := soulPath(testSourceID)
	if err := os.Remove(ljOnDisk(dir, p)); err != nil {
		t.Fatal(err)
	}
	_, err := src.Open(p)
	ljChanged(t, err, p)
	if err = os.Mkdir(ljOnDisk(dir, p), 0o700); err != nil {
		t.Fatal(err)
	}
	_, err = src.Open(p)
	ljChanged(t, err, p)
}

// TestLJDiskPayloadVerifyAllCancelled: a cancelled ctx stops VerifyAll.
func TestLJDiskPayloadVerifyAllCancelled(t *testing.T) {
	src, m, _, _ := ljDiskPayload(t)
	if len(m.Files) == 0 {
		t.Fatal("fixture has no files")
	}
	ctx, cancel := context.WithCancel(testCtx(t))
	cancel()
	if err := src.VerifyAll(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("VerifyAll on a cancelled ctx: %v, want context.Canceled", err)
	}
}

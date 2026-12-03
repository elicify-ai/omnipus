package omnpkg_test

// LJT-05 (capture part), base spec S6 and BASE-07, spec-large-files-jobs.md
// DLJ-3, LJ-22 and LJ2-04: every exported file becomes an immutable, hashed
// capture. A capture of at most 1 MiB stays in memory only while the run's
// in-memory captures total at most 8 MiB; every other capture is written
// into the run's private store. A refusing private store fails the capture
// with export_write_failed (DBASE-8 example "a CaptureBytes call that fails
// because the private store refuses").
//
// Expected sizes and hashes come from the spec numbers and from
// crypto/sha256 over the bytes the test itself wrote, never from the code.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const ljMiB = 1 << 20

// ljCaptureHost returns a fake Host whose run is bound to a fresh private
// store, and that store.
func ljCaptureHost(t *testing.T) (*fakeHost, *omnpkg.DirStore) {
	t.Helper()
	h := newFakeHost(t)
	store, err := omnpkg.OpenDirStore(filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatalf("OpenDirStore: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	h.RunCtx.Private = store
	t.Cleanup(func() { omnpkg.EndRunCaptures(h.RunCtx) })
	return h, store
}

func ljSHA(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// ljBody returns n bytes of a repeating pattern that starts with tag.
func ljBody(tag string, n int) []byte {
	b := bytes.Repeat([]byte(tag+"-"), n/(len(tag)+1)+1)
	return b[:n]
}

func ljReadAll(t *testing.T, f omnpkg.BundleFile) []byte {
	t.Helper()
	rc, err := f.Open()
	if err != nil {
		t.Fatalf("Open %s: %v", f.Path, err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read %s: %v", f.Path, err)
	}
	return got
}

func ljStoreNames(t *testing.T, s *omnpkg.DirStore) []string {
	t.Helper()
	names, err := s.List("")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return names
}

func ljCheckCapture(t *testing.T, f omnpkg.BundleFile, pkgPath string, mode int64, want []byte) {
	t.Helper()
	if f.Path != pkgPath || f.Mode != mode {
		t.Fatalf("capture path=%q mode=%o, want %q %o", f.Path, f.Mode, pkgPath, mode)
	}
	if f.Size != int64(len(want)) || f.SHA256 != ljSHA(want) {
		t.Fatalf("capture size=%d sha=%s, want %d %s", f.Size, f.SHA256, len(want), ljSHA(want))
	}
	if got := ljReadAll(t, f); !bytes.Equal(got, want) {
		t.Fatalf("capture content differs (%d bytes, want %d)", len(got), len(want))
	}
	// Open twice: the writer reads the capture again after the export check.
	if got := ljReadAll(t, f); !bytes.Equal(got, want) {
		t.Fatalf("second Open differs")
	}
}

func TestLJCaptureFileSmallStaysInMemory(t *testing.T) {
	h, store := ljCaptureHost(t)
	src := filepath.Join(t.TempDir(), "notes.md")
	body := []byte("a small note")
	if err := os.WriteFile(src, body, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := omnpkg.CaptureFile(h, "omnipus/lj_blob/x/notes.md", src, 0o644)
	if err != nil {
		t.Fatalf("CaptureFile: %v", err)
	}
	// Immutable: the live file changes and then disappears.
	if err := os.WriteFile(src, []byte("changed later"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(src); err != nil {
		t.Fatal(err)
	}
	ljCheckCapture(t, f, "omnipus/lj_blob/x/notes.md", 0o644, body)
	if names := ljStoreNames(t, store); len(names) != 0 {
		t.Fatalf("a small capture was written to the private store: %v", names)
	}
}

func TestLJCaptureFileOverOneMiBSpills(t *testing.T) {
	h, store := ljCaptureHost(t)
	dir := t.TempDir()
	exact := ljBody("exact", ljMiB)
	over := ljBody("over", ljMiB+1)
	for name, b := range map[string][]byte{"exact.bin": exact, "over.bin": over} {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fExact, err := omnpkg.CaptureFile(h, "omnipus/lj_blob/x/exact.bin", filepath.Join(dir, "exact.bin"), 0o644)
	if err != nil {
		t.Fatalf("CaptureFile exact: %v", err)
	}
	if names := ljStoreNames(t, store); len(names) != 0 {
		t.Fatalf("a capture of exactly 1 MiB spilled: %v", names)
	}
	fOver, err := omnpkg.CaptureFile(h, "omnipus/lj_blob/x/over.bin", filepath.Join(dir, "over.bin"), 0o755)
	if err != nil {
		t.Fatalf("CaptureFile over: %v", err)
	}
	names := ljStoreNames(t, store)
	if len(names) != 1 {
		t.Fatalf("store holds %v, want exactly the one spilled capture", names)
	}
	if rerr := os.Remove(filepath.Join(dir, "over.bin")); rerr != nil {
		t.Fatal(rerr)
	}
	ljCheckCapture(t, fExact, "omnipus/lj_blob/x/exact.bin", 0o644, exact)
	ljCheckCapture(t, fOver, "omnipus/lj_blob/x/over.bin", 0o755, over)
	// The spilled bytes are the private file itself (no second copy).
	rc, err := store.Open(names[0])
	if err != nil {
		t.Fatal(err)
	}
	onDisk, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(onDisk, over) {
		t.Fatalf("private file differs from the capture")
	}
}

// TestLJCaptureMemoryBudget: 8 captures of exactly 1 MiB use the whole 8 MiB
// budget; the 9th 1 MiB capture and a 10-byte capture after it both go to
// the private store (LJ2-04: per-file thresholds alone keep 64 MiB).
func TestLJCaptureMemoryBudget(t *testing.T) {
	h, store := ljCaptureHost(t)
	var files []omnpkg.BundleFile
	var bodies [][]byte
	for i := 0; i < 9; i++ {
		b := ljBody(strings.Repeat("m", i+1), ljMiB)
		f, err := omnpkg.CaptureBytes(h, "omnipus/lj_blob/x/m"+string(rune('a'+i)), b, 0o644)
		if err != nil {
			t.Fatalf("CaptureBytes %d: %v", i, err)
		}
		files, bodies = append(files, f), append(bodies, b)
		want := 0
		if i == 8 {
			want = 1
		}
		if n := len(ljStoreNames(t, store)); n != want {
			t.Fatalf("after capture %d the store holds %d files, want %d", i+1, n, want)
		}
	}
	small := []byte("ten bytes!")
	fs, err := omnpkg.CaptureBytes(h, "omnipus/lj_blob/x/small", small, 0o644)
	if err != nil {
		t.Fatalf("CaptureBytes small: %v", err)
	}
	if n := len(ljStoreNames(t, store)); n != 2 {
		t.Fatalf("a small capture after the budget is spent stayed in memory (store has %d)", n)
	}
	for i, f := range files {
		ljCheckCapture(t, f, f.Path, 0o644, bodies[i])
	}
	ljCheckCapture(t, fs, "omnipus/lj_blob/x/small", 0o644, small)
}

// TestLJCaptureBudgetPerRun: a second run has its own budget.
func TestLJCaptureBudgetPerRun(t *testing.T) {
	h1, _ := ljCaptureHost(t)
	for i := 0; i < 8; i++ {
		if _, err := omnpkg.CaptureBytes(h1, "omnipus/lj_blob/x/f", ljBody("a", ljMiB), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h2, store2 := ljCaptureHost(t)
	if _, err := omnpkg.CaptureBytes(h2, "omnipus/lj_blob/x/f", ljBody("b", ljMiB), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := len(ljStoreNames(t, store2)); n != 0 {
		t.Fatalf("the second run's first capture spilled: budgets are shared between runs")
	}
}

// TestLJCaptureRunPrivateAndEnd: the store is the run's RunContext.Private
// (base I23); a run without one refuses export_write_failed, and
// EndRunCaptures ends the run's memory budget.
func TestLJCaptureRunPrivateAndEnd(t *testing.T) {
	bare := newFakeHost(t)
	bare.RunCtx.Private = nil
	if _, err := omnpkg.CaptureBytes(bare, "omnipus/lj_blob/x/f", []byte("x"), 0o644); omnpkg.CodeOf(err) != "export_write_failed" {
		t.Fatalf("run without a private store: err=%v, want export_write_failed", err)
	}

	h, store := ljCaptureHost(t)
	for i := 0; i < 8; i++ {
		if _, err := omnpkg.CaptureBytes(h, "omnipus/lj_blob/x/f", ljBody("a", ljMiB), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := omnpkg.CaptureBytes(h, "omnipus/lj_blob/x/g", []byte("small"), 0o644); err != nil {
		t.Fatal(err)
	}
	spilled := len(ljStoreNames(t, store))
	if spilled != 1 {
		t.Fatalf("after the budget is used a small capture must spill; store has %d files", spilled)
	}
	omnpkg.EndRunCaptures(h.RunCtx)
	if _, err := omnpkg.CaptureBytes(h, "omnipus/lj_blob/x/h", []byte("small"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := len(ljStoreNames(t, store)); n != spilled {
		t.Fatalf("after EndRunCaptures a small capture spilled (store %d files, want %d): the budget did not restart", n, spilled)
	}
}

func TestLJCaptureBytesImmutable(t *testing.T) {
	h, _ := ljCaptureHost(t)
	data := []byte(`{"name":"before"}`)
	want := append([]byte(nil), data...)
	f, err := omnpkg.CaptureBytes(h, "omnipus/lj_blob/x/rec.json", data, 0o644)
	if err != nil {
		t.Fatalf("CaptureBytes: %v", err)
	}
	copy(data, `{"name":"AFTER!"}`)
	ljCheckCapture(t, f, "omnipus/lj_blob/x/rec.json", 0o644, want)
}

// TestLJCaptureStoreRefuses is the DBASE-8 example: the private store
// refuses, and the error reaches the caller with export_write_failed and
// the store's own cause, never a silent in-memory fallback.
func TestLJCaptureStoreRefuses(t *testing.T) {
	h := newFakeHost(t)
	dir := filepath.Join(t.TempDir(), "private")
	store, err := omnpkg.OpenDirStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	refusing := &ljRefusingStore{DirStore: store, err: errors.New("disk full")}
	h.RunCtx.Private = refusing
	t.Cleanup(func() { omnpkg.EndRunCaptures(h.RunCtx) })

	_, err = omnpkg.CaptureBytes(h, "omnipus/lj_blob/x/big", ljBody("big", ljMiB+1), 0o644)
	if omnpkg.CodeOf(err) != "export_write_failed" || !errors.Is(err, refusing.err) {
		t.Fatalf("CaptureBytes over a refusing store: err=%v code=%q, want export_write_failed wrapping the cause", err, omnpkg.CodeOf(err))
	}
	src := filepath.Join(t.TempDir(), "big.bin")
	if werr := os.WriteFile(src, ljBody("big", ljMiB+1), 0o600); werr != nil {
		t.Fatal(werr)
	}
	_, err = omnpkg.CaptureFile(h, "omnipus/lj_blob/x/big.bin", src, 0o644)
	if omnpkg.CodeOf(err) != "export_write_failed" || !errors.Is(err, refusing.err) {
		t.Fatalf("CaptureFile over a refusing store: err=%v, want export_write_failed wrapping the cause", err)
	}
	if strings.Contains(err.Error(), src) {
		t.Fatalf("the error names the host path: %v", err)
	}
	// Positive control: the same run captures a small file in memory.
	if _, err := omnpkg.CaptureBytes(h, "omnipus/lj_blob/x/small", []byte("ok"), 0o644); err != nil {
		t.Fatalf("small capture with a refusing store: %v", err)
	}
}

// ljRefusingStore refuses Create; a write that fails later is covered by
// ljFailingWriteStore.
type ljRefusingStore struct {
	*omnpkg.DirStore
	err error
}

func (s *ljRefusingStore) Create(string) (io.WriteCloser, error) { return nil, s.err }

type ljFailingWriteStore struct {
	*omnpkg.DirStore
	err error
}

type ljFailingWriter struct{ err error }

func (w ljFailingWriter) Write([]byte) (int, error) { return 0, w.err }
func (w ljFailingWriter) Close() error              { return nil }

func (s *ljFailingWriteStore) Create(string) (io.WriteCloser, error) {
	return ljFailingWriter{err: s.err}, nil
}

func TestLJCaptureStoreWriteFails(t *testing.T) {
	h := newFakeHost(t)
	store, err := omnpkg.OpenDirStore(filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	failing := &ljFailingWriteStore{DirStore: store, err: errors.New("no space left")}
	h.RunCtx.Private = failing
	t.Cleanup(func() { omnpkg.EndRunCaptures(h.RunCtx) })
	_, err = omnpkg.CaptureBytes(h, "omnipus/lj_blob/x/big", ljBody("w", ljMiB+1), 0o644)
	if omnpkg.CodeOf(err) != "export_write_failed" || !errors.Is(err, failing.err) {
		t.Fatalf("write failure: err=%v, want export_write_failed wrapping the cause", err)
	}
}

func TestLJCaptureRefusals(t *testing.T) {
	h, _ := ljCaptureHost(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "ok.txt")
	if err := os.WriteFile(src, []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Modes other than 0644 and 0755 are refused.
	for _, mode := range []int64{0o600, 0o777, 0} {
		if _, err := omnpkg.CaptureFile(h, "omnipus/lj_blob/x/ok.txt", src, mode); err == nil {
			t.Errorf("mode %o accepted", mode)
		}
		if _, err := omnpkg.CaptureBytes(h, "omnipus/lj_blob/x/ok.txt", []byte("x"), mode); err == nil {
			t.Errorf("CaptureBytes mode %o accepted", mode)
		}
	}
	// An unsafe package path is refused unsafe_path with its reason.
	_, err := omnpkg.CaptureBytes(h, "omnipus/../x", []byte("x"), 0o644)
	if omnpkg.CodeOf(err) != omnpkg.CodeUnsafePath {
		t.Fatalf("dot segment: err=%v, want unsafe_path", err)
	}
	if _, aerr := omnpkg.CaptureFile(h, "/abs/x", src, 0o644); omnpkg.CodeOf(aerr) != omnpkg.CodeUnsafePath {
		t.Fatalf("absolute: err=%v, want unsafe_path", aerr)
	}
	// A missing source is refused as unreadable, naming the package file.
	_, err = omnpkg.CaptureFile(h, "omnipus/lj_blob/x/gone.txt", filepath.Join(dir, "gone.txt"), 0o644)
	if !ljRefusedWith(err, omnpkg.CodeAgentFileUnreadable, "omnipus/lj_blob/x/gone.txt", omnpkg.CheckUnreadable) {
		t.Fatalf("missing source: err=%v", err)
	}
	// A run without a private store (RunContext.Private nil) fails loudly.
	bare := newFakeHost(t)
	bare.RunCtx.Private = nil
	if _, err := omnpkg.CaptureBytes(bare, "omnipus/lj_blob/x/a", []byte("a"), 0o644); err == nil {
		t.Fatal("capture without a private store succeeded")
	}
	if _, err := omnpkg.CaptureFile(bare, "omnipus/lj_blob/x/a", src, 0o644); err == nil {
		t.Fatal("CaptureFile without a private store succeeded")
	}
	// Positive control: the same host captures a good file.
	if _, err := omnpkg.CaptureFile(h, "omnipus/lj_blob/x/ok.txt", src, 0o644); err != nil {
		t.Fatalf("control capture: %v", err)
	}
}

func ljRefusedWith(err error, code, file, check string) bool {
	var pe *omnpkg.PackageError
	if !errors.As(err, &pe) {
		return false
	}
	return pe.Code == code && pe.Detail["file"] == file && pe.Detail["check"] == check
}

// TestLJCaptureFileKindCodeAndCap: CaptureFileOpts reports the kind's own
// code and details; the per-file cap is the cap of the package path's kind.
func TestLJCaptureFileKindCodeAndCap(t *testing.T) {
	h, store := ljCaptureHost(t)
	defer omnpkg.SetEntryCapForTest("omnipus/lj_capcap/", 10, "lj_capcap")()
	dir := t.TempDir()
	big := filepath.Join(dir, "eleven.txt")
	if err := os.WriteFile(big, []byte("eleven byte"), 0o600); err != nil {
		t.Fatal(err)
	}
	ten := filepath.Join(dir, "ten.txt")
	if err := os.WriteFile(ten, []byte("ten bytes!"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := omnpkg.CaptureFile(h, "omnipus/lj_capcap/a/eleven.txt", big, 0o644)
	if !ljRefusedWith(err, omnpkg.CodeAgentFileUnreadable, "omnipus/lj_capcap/a/eleven.txt", omnpkg.CheckTooLarge) {
		t.Fatalf("over the kind cap: err=%v, want too_large", err)
	}
	if _, terr := omnpkg.CaptureFile(h, "omnipus/lj_capcap/a/ten.txt", ten, 0o644); terr != nil {
		t.Fatalf("at the kind cap: %v", terr)
	}
	o := omnpkg.StableReadOptions{File: "notes/eleven.txt", Code: omnpkg.CodeSkillNotExportable, Detail: []string{"skill", "s1"}}
	_, err = omnpkg.CaptureFileOpts(h, "omnipus/lj_capcap/a/eleven.txt", big, 0o644, o)
	var pe *omnpkg.PackageError
	if !errors.As(err, &pe) || pe.Code != omnpkg.CodeSkillNotExportable || pe.Detail["file"] != "notes/eleven.txt" ||
		pe.Detail["check"] != omnpkg.CheckTooLarge || pe.Detail["skill"] != "s1" {
		t.Fatalf("kind options: err=%v", err)
	}
	if runtime.GOOS != "windows" {
		link := filepath.Join(dir, "link.txt")
		if lerr := os.Symlink(ten, link); lerr != nil {
			t.Fatal(lerr)
		}
		_, err = omnpkg.CaptureFileOpts(h, "omnipus/lj_capcap/a/link.txt", link, 0o644, o)
		if !errors.As(err, &pe) || pe.Code != omnpkg.CodeSkillNotExportable || pe.Detail["check"] != omnpkg.CheckLink {
			t.Fatalf("link: err=%v, want the kind's code with check link", err)
		}
	}
	if n := len(ljStoreNames(t, store)); n != 0 {
		t.Fatalf("refused captures left %d private files", n)
	}
}

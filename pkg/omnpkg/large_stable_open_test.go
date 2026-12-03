package omnpkg_test

// LJT-05 (rooted part), base S6 "Rooted capture", spec-large-files-jobs.md
// DLJ-3 and LJ3-06, B3 request 3, B5 request 2: ReadStableIn and
// CaptureFileIn open every component without following a link. A link at a
// folder or at the leaf is refused "link" before any open; a leaf swapped to
// a link after the last check and before the open is refused and its target
// is never read; a special file is refused without blocking. Each refusal
// carries the kind's own code. Positive controls show that each link really
// leads to a readable sentinel inside the root.

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

const ljSentinel = "SENTINEL-must-never-be-read"

// ljRootTree makes root/notes/day/file.md ("real text") and
// root/control/counters.jsonl (the sentinel), and returns root opened.
func ljRootTree(t *testing.T) (string, *os.Root) {
	t.Helper()
	dir := t.TempDir()
	for _, d := range []string{"notes/day", "control"} {
		if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(d)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "notes", "day", "file.md"), []byte("real text"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "control", "counters.jsonl"), []byte(ljSentinel), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return dir, root
}

// ljSymlink makes a link or skips on a Windows runner without the right.
// ljSymlink makes link point at target through a relative path, so the link
// stays inside the root: os.Root refuses an absolute link target, and the
// positive controls need a link that os.Root really follows.
func ljSymlink(t *testing.T, target, link string) {
	t.Helper()
	rel, err := filepath.Rel(filepath.Dir(link), target)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(rel, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symbolic links not permitted on this Windows runner: %v", err)
		}
		t.Fatal(err)
	}
}

func ljRootOpts() omnpkg.StableReadOptions {
	return omnpkg.StableReadOptions{File: "notes/day/file.md", MaxBytes: 1 << 20, Code: omnpkg.CodeMemoryNotExportable, Detail: []string{"owner", "a1"}}
}

// ljReadIn runs ReadStableIn and returns what the consumer received.
func ljReadIn(root *os.Root, rel string) (string, bool, error) {
	var got bytes.Buffer
	present, err := omnpkg.ReadStableIn(root, rel, ljRootOpts(), func(r io.Reader) error {
		got.Reset()
		_, err := io.Copy(&got, r)
		return err
	})
	return got.String(), present, err
}

func ljCheckRefused(t *testing.T, err error, check string) {
	t.Helper()
	var pe *omnpkg.PackageError
	if !errors.As(err, &pe) || pe.Code != omnpkg.CodeMemoryNotExportable || pe.Detail["check"] != check ||
		pe.Detail["file"] != "notes/day/file.md" || pe.Detail["owner"] != "a1" {
		t.Fatalf("err = %v, want memory_not_exportable check %s naming the file and owner", err, check)
	}
}

func TestLJRootedReadsNestedFile(t *testing.T) {
	_, root := ljRootTree(t)
	got, present, err := ljReadIn(root, "notes/day/file.md")
	if err != nil || !present || got != "real text" {
		t.Fatalf("ReadStableIn = %q present=%v err=%v", got, present, err)
	}
	if _, present, err := ljReadIn(root, "notes/day/absent.md"); err != nil || present {
		t.Fatalf("absent leaf: present=%v err=%v, want absent and no error", present, err)
	}
}

func TestLJRootedBadNames(t *testing.T) {
	_, root := ljRootTree(t)
	for _, rel := range []string{"", "/notes/day/file.md", "../x", "notes/../control/counters.jsonl", "notes//day/file.md", "./notes/day/file.md", "notes/day/"} {
		got, _, err := ljReadIn(root, rel)
		if err == nil || got != "" {
			t.Errorf("rel %q: got %q err=%v, want a refusal and no bytes", rel, got, err)
		}
	}
}

func TestLJRootedLeafLinkRefused(t *testing.T) {
	dir, root := ljRootTree(t)
	leaf := filepath.Join(dir, "notes", "day", "file.md")
	if err := os.Remove(leaf); err != nil {
		t.Fatal(err)
	}
	ljSymlink(t, filepath.Join(dir, "control", "counters.jsonl"), leaf)
	// Positive control: the link leads to the sentinel.
	if b, err := os.ReadFile(leaf); err != nil || string(b) != ljSentinel {
		t.Fatalf("control read through the link = %q, %v", b, err)
	}
	got, _, err := ljReadIn(root, "notes/day/file.md")
	ljCheckRefused(t, err, omnpkg.CheckLink)
	if got != "" {
		t.Fatalf("the consumer received %q", got)
	}
}

func TestLJRootedFolderLinkRefused(t *testing.T) {
	dir, root := ljRootTree(t)
	// notes/day becomes a link to the control folder, which holds a file of
	// the same name as the target.
	if err := os.WriteFile(filepath.Join(dir, "control", "file.md"), []byte(ljSentinel), 0o600); err != nil {
		t.Fatal(err)
	}
	day := filepath.Join(dir, "notes", "day")
	if err := os.RemoveAll(day); err != nil {
		t.Fatal(err)
	}
	ljSymlink(t, filepath.Join(dir, "control"), day)
	// Positive control: the in-root path resolves to the sentinel, also
	// through os.Root, which follows links that stay inside the root.
	f, err := root.Open("notes/day/file.md")
	if err != nil {
		t.Fatalf("control open through os.Root: %v", err)
	}
	b, _ := io.ReadAll(f)
	_ = f.Close()
	if string(b) != ljSentinel {
		t.Fatalf("control read = %q", b)
	}
	got, _, err := ljReadIn(root, "notes/day/file.md")
	ljCheckRefused(t, err, omnpkg.CheckLink)
	if got != "" {
		t.Fatalf("the consumer received %q", got)
	}
}

// TestLJRootedSwapBeforeOpen swaps the leaf for a link to the in-root
// sentinel after the last check and before the open (base S6 swap test).
func TestLJRootedSwapBeforeOpen(t *testing.T) {
	dir, root := ljRootTree(t)
	leaf := filepath.Join(dir, "notes", "day", "file.md")
	sentinel := filepath.Join(dir, "control", "counters.jsonl")
	swaps := 0
	restore := omnpkg.SetBeforeLeafOpenForTest(func(rel string) {
		if rel != "notes/day/file.md" || swaps > 0 {
			return
		}
		swaps++
		if err := os.Remove(leaf); err != nil {
			t.Error(err)
			return
		}
		ljSymlink(t, sentinel, leaf)
	})
	defer restore()
	got, _, err := ljReadIn(root, "notes/day/file.md")
	restore()
	if swaps != 1 {
		t.Fatalf("the swap ran %d times, want once", swaps)
	}
	// Positive control: after the swap a following open reads the sentinel.
	f, cerr := root.Open("notes/day/file.md")
	if cerr != nil {
		t.Fatalf("control open: %v", cerr)
	}
	b, _ := io.ReadAll(f)
	_ = f.Close()
	if string(b) != ljSentinel {
		t.Fatalf("control read = %q, the swap did not point at the sentinel", b)
	}
	if got != "" {
		t.Fatalf("the consumer received %q after the swap", got)
	}
	if err == nil {
		t.Fatal("the swapped leaf was read without a refusal")
	}
	var pe *omnpkg.PackageError
	if !errors.As(err, &pe) || pe.Code != omnpkg.CodeMemoryNotExportable {
		t.Fatalf("err = %v, want the kind's code", err)
	}
}

func TestLJCaptureFileIn(t *testing.T) {
	h, store := ljCaptureHost(t)
	dir, root := ljRootTree(t)
	f, err := omnpkg.CaptureFileIn(h, root, "notes/day/file.md", "omnipus/lj_blob/a1/notes/day/file.md", 0o644)
	if err != nil {
		t.Fatalf("CaptureFileIn: %v", err)
	}
	if werr := os.WriteFile(filepath.Join(dir, "notes", "day", "file.md"), []byte("edited"), 0o600); werr != nil {
		t.Fatal(werr)
	}
	ljCheckCapture(t, f, "omnipus/lj_blob/a1/notes/day/file.md", 0o644, []byte("real text"))
	if n := len(ljStoreNames(t, store)); n != 0 {
		t.Fatalf("small capture spilled (%d)", n)
	}
	// The kind's code through the options form.
	leaf := filepath.Join(dir, "notes", "day", "file.md")
	if rerr := os.Remove(leaf); rerr != nil {
		t.Fatal(rerr)
	}
	ljSymlink(t, filepath.Join(dir, "control", "counters.jsonl"), leaf)
	_, err = omnpkg.CaptureFileInOpts(h, root, "notes/day/file.md", "omnipus/lj_blob/a1/notes/day/file.md", 0o644, ljRootOpts())
	ljCheckRefused(t, err, omnpkg.CheckLink)
	_, err = omnpkg.CaptureFileIn(h, root, "notes/day/file.md", "omnipus/lj_blob/a1/notes/day/file.md", 0o644)
	if !ljRefusedWith(err, omnpkg.CodeAgentFileUnreadable, "omnipus/lj_blob/a1/notes/day/file.md", omnpkg.CheckLink) {
		t.Fatalf("default code: err=%v", err)
	}
}

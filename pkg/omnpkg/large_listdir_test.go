package omnpkg_test

// Base S6 "Rooted capture", B6 request (workspace capture walks): ListDirIn
// lists a folder inside a root without following a link at any component. A
// folder reached through a link is refused check link and nothing of it is
// listed; a link or special entry inside the folder is described as itself
// (never its target). Positive controls show each link leads somewhere
// readable.

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func ljListOpts() omnpkg.StableReadOptions {
	return omnpkg.StableReadOptions{File: "notes/day", Code: omnpkg.CodeWorkspaceNotExportable, Detail: []string{"workspace", "w1"}}
}

func ljNames(ents []omnpkg.RootedEntry) map[string]omnpkg.RootedEntry {
	out := map[string]omnpkg.RootedEntry{}
	for _, e := range ents {
		out[e.Name] = e
	}
	return out
}

func TestLJListDirInPlain(t *testing.T) {
	_, root := ljRootTree(t)
	top, err := omnpkg.ListDirIn(root, ".", ljListOpts())
	if err != nil {
		t.Fatalf("ListDirIn(.): %v", err)
	}
	if len(top) != 2 || top[0].Name != "control" || top[1].Name != "notes" || !top[0].Mode.IsDir() || !top[1].Mode.IsDir() {
		t.Fatalf("root listing = %+v, want the folders control and notes, sorted", top)
	}
	day, err := omnpkg.ListDirIn(root, "notes/day", ljListOpts())
	if err != nil {
		t.Fatalf("ListDirIn(notes/day): %v", err)
	}
	if len(day) != 1 || day[0].Name != "file.md" || !day[0].Mode.IsRegular() || day[0].Size != int64(len("real text")) {
		t.Fatalf("day listing = %+v, want file.md, regular, 9 bytes", day)
	}
	if _, err := omnpkg.ListDirIn(root, "notes/absent", ljListOpts()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing folder: err=%v, want fs.ErrNotExist", err)
	}
	if _, err := omnpkg.ListDirIn(root, "../x", ljListOpts()); err == nil {
		t.Fatal("a name leaving the root was listed")
	}
}

func TestLJListDirInLinkEntryDescribedAsItself(t *testing.T) {
	dir, root := ljRootTree(t)
	ljSymlink(t, filepath.Join(dir, "control"), filepath.Join(dir, "notes", "day", "to-control"))
	ljSymlink(t, filepath.Join(dir, "control", "counters.jsonl"), filepath.Join(dir, "notes", "day", "to-file"))
	ents, err := omnpkg.ListDirIn(root, "notes/day", ljListOpts())
	if err != nil {
		t.Fatalf("ListDirIn: %v", err)
	}
	got := ljNames(ents)
	for _, name := range []string{"to-control", "to-file"} {
		e, ok := got[name]
		if !ok {
			t.Fatalf("%s not listed: %+v", name, ents)
		}
		if e.Mode.IsDir() || e.Mode.IsRegular() {
			t.Fatalf("%s described as its target (%v), want the link itself", name, e.Mode)
		}
	}
	if !got["file.md"].Mode.IsRegular() {
		t.Fatalf("control entry file.md = %+v", got["file.md"])
	}
}

func TestLJListDirInFolderLinkRefused(t *testing.T) {
	dir, root := ljRootTree(t)
	day := filepath.Join(dir, "notes", "day")
	if err := os.RemoveAll(day); err != nil {
		t.Fatal(err)
	}
	ljSymlink(t, filepath.Join(dir, "control"), day)
	// Positive control: os.Root lists the sentinel through the in-root link.
	f, err := root.Open("notes/day")
	if err != nil {
		t.Fatalf("control open: %v", err)
	}
	names, _ := f.Readdirnames(-1)
	_ = f.Close()
	if len(names) != 1 || names[0] != "counters.jsonl" {
		t.Fatalf("control listing through the link = %v", names)
	}
	ents, err := omnpkg.ListDirIn(root, "notes/day", ljListOpts())
	if len(ents) != 0 {
		t.Fatalf("listed through a folder link: %+v", ents)
	}
	var pe *omnpkg.PackageError
	if !errors.As(err, &pe) || pe.Code != omnpkg.CodeWorkspaceNotExportable || pe.Detail["check"] != omnpkg.CheckLink ||
		pe.Detail["file"] != "notes/day" || pe.Detail["workspace"] != "w1" {
		t.Fatalf("err = %v, want the kind's code with check link", err)
	}
	// A folder below the link is refused the same way.
	if _, err := omnpkg.ListDirIn(root, "notes/day/deeper", ljListOpts()); !errors.As(err, &pe) || pe.Detail["check"] != omnpkg.CheckLink {
		t.Fatalf("below the link: err=%v, want check link", err)
	}
}

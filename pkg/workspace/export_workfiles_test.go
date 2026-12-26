// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func b6Write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// DB6-3: the files tree.
func b6WorkTree(t *testing.T, home, id string) (work, outside string) {
	t.Helper()
	work = WorkDir(home, id)
	outside = t.TempDir()
	b6Write(t, filepath.Join(work, "notes", "a.md"), "CANARY_PASTED")
	b6Write(t, filepath.Join(work, ".git", "config"), "url = CANARY_GIT_REMOTE")
	b6Write(t, filepath.Join(work, "sub", ".git", "HEAD"), "ref")
	b6Write(t, filepath.Join(work, "sub", "code.go"), "package x")
	b6Write(t, filepath.Join(work, "kb", ".omnipus-vault", "vault.json"), "{}")
	b6Write(t, filepath.Join(work, "kb", "n1.md"), "n1")
	b6Write(t, filepath.Join(outside, "m.txt"), "CANARY_MOUNT")
	if err := os.MkdirAll(filepath.Join(work, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc/hosts", filepath.Join(work, "link")); err != nil {
		t.Fatalf("NOT RUN: symlinks are unavailable on this host: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(work, "repo")); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := b6Mkfifo(filepath.Join(work, "pipe")); err != nil {
			t.Fatal(err)
		}
	}
	return work, outside
}

func TestB6ListWorkFiles_RegularFilesOnlyNoHistoryNoLinks(t *testing.T) {
	home := t.TempDir()
	b6WorkTree(t, home, "ws1")

	tree, err := ListWorkFiles("ws1", "", (&b6Reader{home: home}).list)
	if err != nil {
		t.Fatalf("ListWorkFiles: %v", err)
	}
	files := make([]string, 0, len(tree.Files))
	for _, f := range tree.Files {
		files = append(files, f.Path)
	}
	want := "kb/.omnipus-vault/vault.json,kb/n1.md,notes/a.md,sub/code.go"
	if strings.Join(files, ",") != want {
		t.Fatalf("files = %v\nwant    %s", files, want)
	}
	if tree.Files[2].Size != int64(len("CANARY_PASTED")) || !tree.Files[2].Mode.IsRegular() || tree.Files[2].ModTime.IsZero() {
		t.Fatalf("notes/a.md metadata wrong: %+v", tree.Files[2])
	}
	left := map[string]string{}
	for _, l := range tree.LeftOut {
		left[l.Path] = l.Reason
	}
	wantLeft := map[string]string{
		".git": WorkLeftOutVersionHistory, "sub/.git": WorkLeftOutVersionHistory,
		"link": WorkLeftOutLink, "repo": WorkLeftOutLink,
	}
	if runtime.GOOS != "windows" {
		wantLeft["pipe"] = WorkLeftOutSpecialFile
	}
	if len(left) != len(wantLeft) {
		t.Fatalf("left out = %v, want %v", left, wantLeft)
	}
	for p, r := range wantLeft {
		if left[p] != r {
			t.Errorf("left out %s = %q, want %q", p, left[p], r)
		}
	}
}

func TestB6ListWorkFiles_SubtreeAndMissing(t *testing.T) {
	home := t.TempDir()
	b6WorkTree(t, home, "ws1")

	tree, err := ListWorkFiles("ws1", "kb", (&b6Reader{home: home}).list)
	if err != nil {
		t.Fatalf("ListWorkFiles(kb): %v", err)
	}
	if len(tree.Files) != 2 || tree.Files[0].Path != "kb/.omnipus-vault/vault.json" || tree.Files[1].Path != "kb/n1.md" {
		t.Fatalf("subtree files = %+v (paths stay relative to work/)", tree.Files)
	}

	// A workspace whose work tree was never made has no files, not an error.
	empty, err := ListWorkFiles("never-made", "", (&b6Reader{home: home}).list)
	if err != nil || len(empty.Files) != 0 {
		t.Fatalf("no work dir: %+v, %v", empty, err)
	}
	for _, bad := range []string{"../x", "/etc", "kb/../../x"} {
		if _, err := ListWorkFiles("ws1", bad, (&b6Reader{home: home}).list); err == nil {
			t.Errorf("sub %q accepted", bad)
		}
	}
	if _, err := ListWorkFiles("../x", "", (&b6Reader{home: home}).list); !errors.Is(err, ErrInvalidWorkspaceID) {
		t.Errorf("unsafe id: %v", err)
	}
	// A sub that is a link is never walked into.
	if _, err := ListWorkFiles("ws1", "repo", (&b6Reader{home: home}).list); err == nil {
		t.Error("walked into a link sub-folder")
	}
}

func TestB6ListWorkFiles_UnreadableFolderFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the permission injection below is unix-shaped; windows is out of this row's scope")
	}
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: this row needs an ordinary user, root ignores file permissions")
	}
	home := t.TempDir()
	b6WorkTree(t, home, "ws1")
	locked := filepath.Join(WorkDir(home, "ws1"), "sub")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if _, err := ListWorkFiles("ws1", "", (&b6Reader{home: home}).list); !errors.Is(err, ErrWorkTreeUnreadable) {
		t.Fatalf("err = %v, want ErrWorkTreeUnreadable", err)
	}
}

// The listing has no opener of its own: an error from the lister for any
// folder fails the whole listing (never a quietly shorter export).
func TestB6ListWorkFiles_ListerErrorFails(t *testing.T) {
	home := t.TempDir()
	b6WorkTree(t, home, "ws1")
	r := &b6Reader{home: home}
	boom := errors.New("boom")
	list := func(rel string) ([]fs.DirEntry, error) {
		if rel == "workspaces/ws1/work/sub" {
			return nil, boom
		}
		return r.list(rel)
	}
	if _, err := ListWorkFiles("ws1", "", list); !errors.Is(err, ErrWorkTreeUnreadable) || !errors.Is(err, boom) {
		t.Fatalf("err = %v, want ErrWorkTreeUnreadable wrapping the lister error", err)
	}
	if _, err := ListWorkFiles("ws1", "", nil); err == nil {
		t.Fatal("nil lister accepted")
	}
}

// A link inside a sub-folder path stops the walk before it starts.
func TestB6ListWorkFiles_SubBehindLinkRefused(t *testing.T) {
	home := t.TempDir()
	_, outside := b6WorkTree(t, home, "ws1")
	b6Write(t, filepath.Join(outside, "deep", "x.txt"), "CANARY_MOUNT")
	tree, err := ListWorkFiles("ws1", "repo/deep", (&b6Reader{home: home}).list)
	if err == nil {
		t.Fatalf("walked behind a link: %+v", tree)
	}
}

// A sub-folder path whose component is a file is refused, never listed.
func TestB6ListWorkFiles_SubThatIsAFileRefused(t *testing.T) {
	home := t.TempDir()
	b6Write(t, filepath.Join(WorkDir(home, "ws1"), "notes.txt"), "x")
	tree, err := ListWorkFiles("ws1", "notes.txt", (&b6Reader{home: home}).list)
	if !errors.Is(err, ErrWorkTreeUnreadable) {
		t.Fatalf("err = %v, tree = %+v; want ErrWorkTreeUnreadable", err, tree)
	}
}

// Installed programs live outside the working folder, and each runtime
// folder under the keyed env is one left-out runtime entry named at its new
// home-relative path; nothing under them is walked. A stale in-work .omnipus
// left behind from before the move stays out of the work files and gets no
// runtime row at all — its programs are not used any more.
func TestB6ListWorkFiles_RuntimesNotWalked(t *testing.T) {
	home := t.TempDir()
	id := "ws1"
	work := WorkDir(home, id)
	b6Write(t, filepath.Join(work, "a.txt"), "a")
	b6Write(t, filepath.Join(work, "sub", "b.txt"), "b")
	// A nested ordinary file under a .omnipus folder name at depth: only the
	// work folder's own top-level metadata folder is runtime; a filter that
	// leaves out that name at every depth would lose this user file.
	b6Write(t, filepath.Join(work, "sub", ".omnipus", "keep.txt"), "keep")
	// The install at the moved place: two runtime folders under the keyed env.
	envRoot := filepath.Join(home, "toolchains", "environment", "local", "workspaces", id, "work", "env")
	b6Write(t, filepath.Join(envRoot, "libreoffice", "program", "soffice"), "x")
	b6Write(t, filepath.Join(envRoot, "nodeenv", "bin", "node"), "x")
	// A stale in-work .omnipus from before the move: never walked, no row.
	b6Write(t, filepath.Join(work, ".omnipus", "env", "oldtool"), "x")
	tree, err := ListWorkFiles(id, "", (&b6Reader{home: home}).list)
	if err != nil {
		t.Fatal(err)
	}
	files := make([]string, 0, len(tree.Files))
	for _, f := range tree.Files {
		files = append(files, f.Path)
	}
	if strings.Join(files, ",") != "a.txt,sub/.omnipus/keep.txt,sub/b.txt" {
		t.Fatalf("files = %v", files)
	}
	wantRows := []WorkLeftOut{
		{Path: "toolchains/environment/local/workspaces/ws1/work/env/libreoffice", Reason: WorkLeftOutRuntime},
		{Path: "toolchains/environment/local/workspaces/ws1/work/env/nodeenv", Reason: WorkLeftOutRuntime},
	}
	if len(tree.LeftOut) != len(wantRows) {
		t.Fatalf("left out = %+v, want %v", tree.LeftOut, wantRows)
	}
	for _, want := range wantRows {
		found := false
		for _, got := range tree.LeftOut {
			if got == want {
				found = true
			}
		}
		if !found {
			t.Fatalf("left out = %+v, missing %v", tree.LeftOut, want)
		}
	}
	for _, got := range tree.LeftOut {
		if strings.HasPrefix(got.Path, ".omnipus") {
			t.Fatalf("the stale in-work metadata must get no runtime row, got %v in %+v", got, tree.LeftOut)
		}
	}
	if _, err := ListWorkFiles(id, ".omnipus/env", (&b6Reader{home: home}).list); !errors.Is(err, ErrWorkTreeUnreadable) {
		t.Fatalf("walk into a runtime place: %v", err)
	}
}

// A stale in-work .omnipus without even an env tree is left out of the export
// entirely and produces no row.
func TestB6ListWorkFiles_StaleInWorkMetadataGetsNoRow(t *testing.T) {
	home := t.TempDir()
	b6Write(t, filepath.Join(WorkDir(home, "ws1"), ".omnipus", "lock"), "x")
	tree, err := ListWorkFiles("ws1", "", (&b6Reader{home: home}).list)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Files) != 0 || len(tree.LeftOut) != 0 {
		t.Fatalf("tree = %+v, want an empty tree", tree)
	}
}

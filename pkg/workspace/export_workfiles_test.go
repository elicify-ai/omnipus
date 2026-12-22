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
		t.Skipf("symlinks unavailable: %v", err)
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
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a non-root unix user for permission bits to bite")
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

// CA ruling 17:30Z: work/.omnipus is never walked; each runtime folder under
// .omnipus/env is one runtime entry; a sub-folder walk into it is refused.
func TestB6ListWorkFiles_RuntimesNotWalked(t *testing.T) {
	home := t.TempDir()
	work := WorkDir(home, "ws1")
	b6Write(t, filepath.Join(work, "a.txt"), "a")
	b6Write(t, filepath.Join(work, ".omnipus", "env", "libreoffice", "program", "soffice"), "x")
	b6Write(t, filepath.Join(work, ".omnipus", "env.lock"), "x")
	b6Write(t, filepath.Join(work, "sub", ".omnipus", "keep.txt"), "nested is ordinary")
	tree, err := ListWorkFiles("ws1", "", (&b6Reader{home: home}).list)
	if err != nil {
		t.Fatal(err)
	}
	files := make([]string, 0, len(tree.Files))
	for _, f := range tree.Files {
		files = append(files, f.Path)
	}
	if strings.Join(files, ",") != "a.txt,sub/.omnipus/keep.txt" {
		t.Fatalf("files = %v", files)
	}
	if len(tree.LeftOut) != 1 || tree.LeftOut[0] != (WorkLeftOut{Path: ".omnipus/env/libreoffice", Reason: WorkLeftOutRuntime}) {
		t.Fatalf("left out = %+v", tree.LeftOut)
	}
	if _, err := ListWorkFiles("ws1", ".omnipus/env", (&b6Reader{home: home}).list); !errors.Is(err, ErrWorkTreeUnreadable) {
		t.Fatalf("walk into runtimes: %v", err)
	}
}

func TestB6ListWorkFiles_RuntimesFolderWithoutEnvIsOneRow(t *testing.T) {
	home := t.TempDir()
	b6Write(t, filepath.Join(WorkDir(home, "ws1"), ".omnipus", "lock"), "x")
	tree, err := ListWorkFiles("ws1", "", (&b6Reader{home: home}).list)
	if err != nil {
		t.Fatal(err)
	}
	if len(tree.Files) != 0 || len(tree.LeftOut) != 1 || tree.LeftOut[0].Path != ".omnipus" {
		t.Fatalf("tree = %+v", tree)
	}
}

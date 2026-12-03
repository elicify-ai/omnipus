// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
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

	tree, err := ListWorkFiles(home, "ws1", "")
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

	tree, err := ListWorkFiles(home, "ws1", "kb")
	if err != nil {
		t.Fatalf("ListWorkFiles(kb): %v", err)
	}
	if len(tree.Files) != 2 || tree.Files[0].Path != "kb/.omnipus-vault/vault.json" || tree.Files[1].Path != "kb/n1.md" {
		t.Fatalf("subtree files = %+v (paths stay relative to work/)", tree.Files)
	}

	// A workspace whose work tree was never made has no files, not an error.
	empty, err := ListWorkFiles(home, "never-made", "")
	if err != nil || len(empty.Files) != 0 {
		t.Fatalf("no work dir: %+v, %v", empty, err)
	}
	for _, bad := range []string{"../x", "/etc", "kb/../../x"} {
		if _, err := ListWorkFiles(home, "ws1", bad); err == nil {
			t.Errorf("sub %q accepted", bad)
		}
	}
	if _, err := ListWorkFiles(home, "../x", ""); !errors.Is(err, ErrInvalidWorkspaceID) {
		t.Errorf("unsafe id: %v", err)
	}
	// A sub that is a link is never walked into.
	if _, err := ListWorkFiles(home, "ws1", "repo"); err == nil {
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
	if _, err := ListWorkFiles(home, "ws1", ""); !errors.Is(err, ErrWorkTreeUnreadable) {
		t.Fatalf("err = %v, want ErrWorkTreeUnreadable", err)
	}
}

func b6Find(t *testing.T, tree WorkTree, p string) WorkFile {
	t.Helper()
	for _, f := range tree.Files {
		if f.Path == p {
			return f
		}
	}
	t.Fatalf("%s not listed", p)
	return WorkFile{}
}

func TestB6OpenWorkFile_ReadsListedFile(t *testing.T) {
	home := t.TempDir()
	b6WorkTree(t, home, "ws1")
	tree, err := ListWorkFiles(home, "ws1", "")
	if err != nil {
		t.Fatal(err)
	}
	rc, err := OpenWorkFile(home, "ws1", b6Find(t, tree, "notes/a.md"))
	if err != nil {
		t.Fatalf("OpenWorkFile: %v", err)
	}
	body, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || string(body) != "CANARY_PASTED" {
		t.Fatalf("read %q, %v", body, err)
	}
}

func TestB6OpenWorkFile_ChangedSinceListingIsRefused(t *testing.T) {
	home := t.TempDir()
	work, _ := b6WorkTree(t, home, "ws1")
	tree, err := ListWorkFiles(home, "ws1", "")
	if err != nil {
		t.Fatal(err)
	}
	f := b6Find(t, tree, "notes/a.md")
	b6Write(t, filepath.Join(work, "notes", "a.md"), "longer body now")
	if _, err := OpenWorkFile(home, "ws1", f); !errors.Is(err, ErrWorkFileChanged) {
		t.Fatalf("err = %v, want ErrWorkFileChanged", err)
	}
}

func TestB6OpenWorkFile_SameSizeNewTimeIsRefused(t *testing.T) {
	home := t.TempDir()
	work, _ := b6WorkTree(t, home, "ws1")
	tree, err := ListWorkFiles(home, "ws1", "")
	if err != nil {
		t.Fatal(err)
	}
	f := b6Find(t, tree, "notes/a.md")
	later := f.ModTime.Add(2 * time.Second)
	if err := os.Chtimes(filepath.Join(work, "notes", "a.md"), later, later); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenWorkFile(home, "ws1", f); !errors.Is(err, ErrWorkFileChanged) {
		t.Fatalf("err = %v, want ErrWorkFileChanged", err)
	}
}

func TestB6OpenWorkFile_ChangeDuringReadIsRefusedAtEnd(t *testing.T) {
	home := t.TempDir()
	work, _ := b6WorkTree(t, home, "ws1")
	tree, err := ListWorkFiles(home, "ws1", "")
	if err != nil {
		t.Fatal(err)
	}
	f := b6Find(t, tree, "notes/a.md")
	rc, err := OpenWorkFile(home, "ws1", f)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	// Appending through another handle while the export reads.
	app, err := os.OpenFile(filepath.Join(work, "notes", "a.md"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = app.WriteString(" more")
	_ = app.Close()
	if _, err := io.ReadAll(rc); !errors.Is(err, ErrWorkFileChanged) {
		t.Fatalf("err = %v, want ErrWorkFileChanged at the end of the read", err)
	}
}

func TestB6OpenWorkFile_SwappedForLinkIsRefused(t *testing.T) {
	home := t.TempDir()
	work, outside := b6WorkTree(t, home, "ws1")
	tree, err := ListWorkFiles(home, "ws1", "")
	if err != nil {
		t.Fatal(err)
	}
	f := b6Find(t, tree, "notes/a.md")
	p := filepath.Join(work, "notes", "a.md")
	if err = os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(outside, "m.txt"), p); err != nil {
		t.Fatal(err)
	}
	rc, err := OpenWorkFile(home, "ws1", f)
	if err == nil {
		body, _ := io.ReadAll(rc)
		_ = rc.Close()
		t.Fatalf("opened a link; read %q", body)
	}
	if !errors.Is(err, ErrWorkFileNotRegular) {
		t.Fatalf("err = %v, want ErrWorkFileNotRegular", err)
	}
	// A path that escapes is refused before anything is opened.
	if _, err := OpenWorkFile(home, "ws1", WorkFile{Path: "../../../etc/hosts"}); err == nil {
		t.Fatal("escaping path accepted")
	}
}

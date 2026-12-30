// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package gitevidence

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func restoreOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func restoreRepo(t *testing.T, dir string) *git.Repository {
	t.Helper()
	repo, err := git.PlainOpen(dir)
	restoreOK(t, err)
	return repo
}

func putRecord(t *testing.T, dir string, kind plumbing.ObjectType, data []byte) plumbing.Hash {
	t.Helper()
	repo := restoreRepo(t, dir)
	obj := repo.Storer.NewEncodedObject()
	obj.SetType(kind)
	obj.SetSize(int64(len(data)))
	w, err := obj.Writer()
	restoreOK(t, err)
	_, err = w.Write(data)
	restoreOK(t, err)
	restoreOK(t, w.Close())
	hash, err := repo.Storer.SetEncodedObject(obj)
	restoreOK(t, err)
	return hash
}

func putBlob(t *testing.T, dir, content string) plumbing.Hash {
	t.Helper()
	return putRecord(t, dir, plumbing.BlobObject, []byte(content))
}

func putTree(t *testing.T, dir string, entries []object.TreeEntry) plumbing.Hash {
	t.Helper()
	sort.Stable(object.TreeEntrySorter(entries))
	var raw bytes.Buffer
	for _, entry := range entries {
		fmt.Fprintf(&raw, "%o %s\x00", entry.Mode, entry.Name)
		raw.Write(entry.Hash[:])
	}
	return putRecord(t, dir, plumbing.TreeObject, raw.Bytes())
}

func putCommit(t *testing.T, dir string, tree plumbing.Hash, message string) string {
	t.Helper()
	repo := restoreRepo(t, dir)
	sig := object.Signature{Name: "Writer", Email: "writer@example.com", When: fixedClock()()}
	commit := object.Commit{TreeHash: tree, Message: message, Author: sig, Committer: sig}
	obj := repo.Storer.NewEncodedObject()
	restoreOK(t, commit.Encode(obj))
	hash, err := repo.Storer.SetEncodedObject(obj)
	restoreOK(t, err)
	head, err := repo.Reference(plumbing.HEAD, false)
	restoreOK(t, err)
	restoreOK(t, repo.Storer.SetReference(plumbing.NewHashReference(head.Target(), hash)))
	return hash.String()
}

func restoreCommit(t *testing.T, dir string, entries ...object.TreeEntry) string {
	t.Helper()
	return putCommit(t, dir, putTree(t, dir, entries), "recorded files")
}

func restoreFile(t *testing.T, dir, name, content string) object.TreeEntry {
	t.Helper()
	return object.TreeEntry{Name: name, Mode: filemode.Regular, Hash: putBlob(t, dir, content)}
}

func looseRecord(t *testing.T, dir string, hash plumbing.Hash) string {
	t.Helper()
	id := hash.String()
	name := filepath.Join(dir, ".git", "objects", id[:2], id[2:])
	info, err := os.Lstat(name)
	restoreOK(t, err)
	if !info.Mode().IsRegular() {
		t.Fatalf("%s is not a regular file", name)
	}
	return name
}

func dropRecord(t *testing.T, dir string, hash plumbing.Hash) {
	t.Helper()
	restoreOK(t, os.Remove(looseRecord(t, dir, hash)))
}

type restoredEntry struct {
	kind       string
	content    string
	executable bool
	link       string
}

func treeSnapshot(t *testing.T, root string) map[string]restoredEntry {
	t.Helper()
	out := make(map[string]restoredEntry)
	err := filepath.WalkDir(root, func(name string, _ os.DirEntry, err error) error {
		if err != nil || name == root {
			return err
		}
		rel, err := filepath.Rel(root, name)
		if err != nil {
			return err
		}
		info, err := os.Lstat(name)
		if err != nil {
			return err
		}
		var entry restoredEntry
		switch {
		case info.IsDir():
			entry.kind = "folder"
		case info.Mode()&os.ModeSymlink != 0:
			entry.kind = "link"
			entry.link, err = os.Readlink(name)
		case info.Mode().IsRegular():
			entry.kind = "file"
			entry.executable = info.Mode()&0o100 != 0
			data, readErr := os.ReadFile(name)
			entry.content, err = string(data), readErr
		default:
			return fmt.Errorf("unexpected mode for %s: %v", name, info.Mode())
		}
		out[filepath.ToSlash(rel)] = entry
		return err
	})
	if err != nil {
		t.Errorf("snapshot %s: %v", root, err)
	}
	return out
}

func assertSnapshot(t *testing.T, target string, want map[string]restoredEntry) {
	t.Helper()
	if got := treeSnapshot(t, target); !maps.Equal(got, want) {
		t.Errorf("tree = %v, want %v", got, want)
	}
}

func assertFirstCommit(t *testing.T, target string) {
	t.Helper()
	assertSnapshot(t, target, map[string]restoredEntry{
		"a.txt":     {kind: "file", content: "v1"},
		"sub":       {kind: "folder"},
		"sub/b.txt": {kind: "file", content: "bee"},
	})
}

func restoreTarget(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "p", "restored")
}

func assertRestoreAbsent(t *testing.T, name string) {
	t.Helper()
	if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected %s to be absent, Lstat: %v", name, err)
	}
}

func assertNothingLeft(t *testing.T, target string) {
	t.Helper()
	assertRestoreAbsent(t, target)
	entries, err := os.ReadDir(filepath.Dir(target))
	if !errors.Is(err, os.ErrNotExist) && (err != nil || len(entries) != 0) {
		t.Errorf("parent entries = %v, error = %v", entries, err)
	}
}

func expectRestoreError(t *testing.T, dir, target, hash string) error {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	if err == nil {
		t.Error("expected a restore error")
	}
	assertNothingLeft(t, target)
	return err
}

func standInGit(t *testing.T) (string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("NOT RUN: requires a directly executable /bin/sh script")
	}
	binDir := t.TempDir()
	marker, err := filepath.Abs(filepath.Join(t.TempDir(), "marker"))
	restoreOK(t, err)
	script := filepath.Join(binDir, "git")
	quoted := "'" + strings.ReplaceAll(marker, "'", "'\\''") + "'"
	restoreOK(t, os.WriteFile(script, []byte("#!/bin/sh\necho \"$*\" >> "+quoted+"\nexit 1\n"), 0o700))
	if runErr := exec.Command(script, "control").Run(); runErr == nil {
		t.Fatal("expected a nonzero exit")
	}
	data, err := os.ReadFile(marker)
	restoreOK(t, err)
	if got := string(data); got != "control\n" {
		t.Fatalf("marker = %q", got)
	}
	restoreOK(t, os.Remove(marker))
	return binDir, marker
}

func assertNotCalled(t *testing.T, marker, step string) {
	t.Helper()
	calls, err := os.ReadFile(marker)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	t.Errorf("%s: stand-in git was called:\n%s", step, calls)
	restoreOK(t, err)
	restoreOK(t, os.Remove(marker))
}

func TestRestoreCommit_FirstCommit(t *testing.T) {
	dir, hash, _ := seedTwoCommits(t)
	target := restoreTarget(t)
	bin, marker := standInGit(t)
	t.Setenv("PATH", bin)
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	assertNotCalled(t, marker, "restore")
	if err != nil {
		t.Errorf("restore: %v", err)
	}
	assertFirstCommit(t, target)
}

func TestRestoreCommit_RestoreRemoveRestore(t *testing.T) {
	dir, hash, _ := seedTwoCommits(t)
	target := restoreTarget(t)
	bin, marker := standInGit(t)
	t.Setenv("PATH", bin)
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	assertNotCalled(t, marker, "first restore")
	if err != nil {
		t.Errorf("first restore: %v", err)
	}
	assertFirstCommit(t, target)
	restoreOK(t, os.WriteFile(filepath.Join(target, "stale.txt"), []byte("stale"), 0o600))
	assertNotCalled(t, marker, "write stale.txt")
	if removeErr := RemoveIsolatedCheckout(dir, target); removeErr != nil {
		t.Errorf("remove: %v", removeErr)
	}
	assertNotCalled(t, marker, "first removal")
	assertRestoreAbsent(t, target)
	_, err = OpenIsolatedCheckoutAtCommit(dir, target, hash)
	assertNotCalled(t, marker, "second restore")
	if err != nil {
		t.Errorf("second restore: %v", err)
	}
	assertFirstCommit(t, target)
	if err := RemoveIsolatedCheckout(dir, target); err != nil {
		t.Errorf("second removal: %v", err)
	}
	assertNotCalled(t, marker, "second removal")
	assertRestoreAbsent(t, target)
}

func TestRestoreCommit_RemoveOnly(t *testing.T) {
	dir, hash, _ := seedTwoCommits(t)
	target := restoreTarget(t)
	bin, marker := standInGit(t)
	t.Setenv("PATH", t.TempDir())
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	restoreOK(t, err)
	t.Setenv("PATH", bin)
	if err := RemoveIsolatedCheckout(dir, target); err != nil {
		t.Errorf("remove: %v", err)
	}
	assertNotCalled(t, marker, "remove")
	assertRestoreAbsent(t, target)
}

func restoreFileFixture(t *testing.T) (string, string, map[string]restoredEntry) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("NOT RUN: requires links and owner-execute bits")
	}
	_, dir := newTestRepo(t)
	names := []string{"normal", "with space", "über", "-dash", "#name", "%name", "a'quote", "a\\backslash"}
	want := map[string]restoredEntry{
		"empty":       {kind: "file"},
		"run":         {kind: "file", content: "run", executable: true},
		"link":        {kind: "link", link: "normal"},
		"dangling":    {kind: "link", link: "missing"},
		"nested":      {kind: "folder"},
		"nested/item": {kind: "file", content: "item"},
	}
	entries := make([]object.TreeEntry, 0, 5+len(names))
	entries = append(entries,
		restoreFile(t, dir, "empty", ""),
		object.TreeEntry{Name: "run", Mode: filemode.Executable, Hash: putBlob(t, dir, "run")},
		object.TreeEntry{Name: "link", Mode: filemode.Symlink, Hash: putBlob(t, dir, "normal")},
		object.TreeEntry{Name: "dangling", Mode: filemode.Symlink, Hash: putBlob(t, dir, "missing")},
		object.TreeEntry{Name: "nested", Mode: filemode.Dir, Hash: putTree(t, dir, []object.TreeEntry{restoreFile(t, dir, "item", "item")})},
	)
	for _, name := range names {
		entries = append(entries, restoreFile(t, dir, name, name))
		want[name] = restoredEntry{kind: "file", content: name}
	}
	return dir, restoreCommit(t, dir, entries...), want
}

func TestRestoreCommit_FilesAndLinks(t *testing.T) {
	dir, hash, want := restoreFileFixture(t)
	target := restoreTarget(t)
	t.Setenv("PATH", t.TempDir())
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	restoreOK(t, err)
	assertSnapshot(t, target, want)
}

func restoreRealPath(t *testing.T) {
	t.Helper()
	t.Setenv("PATH", os.Getenv("PATH"))
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatalf("NOT RUN: needs git")
	}
}

func TestRestoreCommit_SameFilesWithAndWithoutGit(t *testing.T) {
	dir, hash, _ := restoreFileFixture(t)
	withGit, withoutGit := restoreTarget(t), restoreTarget(t)
	restoreRealPath(t)
	_, err := OpenIsolatedCheckoutAtCommit(dir, withGit, hash)
	restoreOK(t, err)
	t.Setenv("PATH", t.TempDir())
	_, err = OpenIsolatedCheckoutAtCommit(dir, withoutGit, hash)
	restoreOK(t, err)
	first, second := treeSnapshot(t, withGit), treeSnapshot(t, withoutGit)
	for _, snapshot := range []map[string]restoredEntry{first, second} {
		maps.DeleteFunc(snapshot, func(name string, _ restoredEntry) bool {
			return name == ".git" || strings.HasPrefix(name, ".git/")
		})
	}
	if !maps.Equal(first, second) {
		t.Errorf("with git = %v, without git = %v", first, second)
	}
}

func TestRestoreCommit_NoGitEntry(t *testing.T) {
	dir, hash, _ := seedTwoCommits(t)
	target := restoreTarget(t)
	restoreRealPath(t)
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	restoreOK(t, err)
	assertRestoreAbsent(t, filepath.Join(target, ".git"))
}

func TestRestoreCommit_ANameListedTwice(t *testing.T) {
	_, dir := newTestRepo(t)
	hash := restoreCommit(t, dir, restoreFile(t, dir, "a.txt", "a"),
		restoreFile(t, dir, "b.txt", "one"), restoreFile(t, dir, "b.txt", "two"))
	root := t.TempDir()
	target := filepath.Join(root, "p", "restored")
	other := filepath.Join(root, "other")
	restoreOK(t, os.Mkdir(other, 0o700))
	restoreOK(t, os.WriteFile(filepath.Join(other, "keep.txt"), []byte("keep"), 0o600))

	err := expectRestoreError(t, dir, target, hash)
	if err != nil && !strings.Contains(err.Error(), "b.txt") {
		t.Errorf("error %q does not name b.txt", err)
	}
	want := map[string]restoredEntry{
		"other":          {kind: "folder"},
		"other/keep.txt": {kind: "file", content: "keep"},
	}
	got := treeSnapshot(t, root)
	if got["p"].kind == "folder" {
		delete(got, "p")
	}
	if !maps.Equal(got, want) {
		t.Errorf("tree = %v, want %v", got, want)
	}
}

func TestRestoreCommit_ProjectLinks(t *testing.T) {
	_, dir := newTestRepo(t)
	missing := plumbing.Hash{1}
	sub := putTree(t, dir, []object.TreeEntry{
		restoreFile(t, dir, "b.txt", "bee"),
		{Name: "p", Mode: filemode.Submodule, Hash: missing},
		restoreFile(t, dir, "y.txt", "why"),
	})
	hash := restoreCommit(t, dir, restoreFile(t, dir, "a.txt", "a"),
		object.TreeEntry{Name: "m", Mode: filemode.Submodule, Hash: missing},
		object.TreeEntry{Name: "sub", Mode: filemode.Dir, Hash: sub},
		restoreFile(t, dir, "z.txt", "zed"))
	target := restoreTarget(t)
	t.Setenv("PATH", t.TempDir())
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	restoreOK(t, err)
	want := map[string]restoredEntry{
		"a.txt":     {kind: "file", content: "a"},
		"z.txt":     {kind: "file", content: "zed"},
		"sub":       {kind: "folder"},
		"sub/b.txt": {kind: "file", content: "bee"},
		"sub/y.txt": {kind: "file", content: "why"},
	}
	got := treeSnapshot(t, target)
	for _, name := range []string{"m", "sub/p"} {
		if got[name].kind == "folder" {
			delete(got, name)
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("tree = %v, want %v", got, want)
	}
}

func recordedSnapshot(t *testing.T, repo *git.Repository, tree *object.Tree, prefix string, want map[string]restoredEntry) {
	t.Helper()
	for _, entry := range tree.Entries {
		name := path.Join(prefix, entry.Name)
		switch entry.Mode {
		case filemode.Dir:
			want[name] = restoredEntry{kind: "folder"}
			sub, err := repo.TreeObject(entry.Hash)
			restoreOK(t, err)
			recordedSnapshot(t, repo, sub, name, want)
		case filemode.Submodule:
			want[name] = restoredEntry{kind: "project"}
		case filemode.Regular, filemode.Executable, filemode.Symlink:
			blob, err := repo.BlobObject(entry.Hash)
			restoreOK(t, err)
			reader, err := blob.Reader()
			restoreOK(t, err)
			data, err := io.ReadAll(reader)
			restoreOK(t, reader.Close())
			restoreOK(t, err)
			if entry.Mode == filemode.Symlink {
				want[name] = restoredEntry{kind: "link", link: string(data)}
			} else {
				want[name] = restoredEntry{kind: "file", content: string(data), executable: entry.Mode == filemode.Executable}
			}
		default:
			t.Fatalf("unexpected mode for %s: %v", name, entry.Mode)
		}
	}
}

func TestRestoreCommit_RecordedProject(t *testing.T) {
	r, dir := newTestRepo(t)
	project := filepath.Join(dir, "proj")
	_, err := git.PlainInit(project, false)
	restoreOK(t, err)
	writeFile(t, project, "inside.txt", "inside")
	restoreCommit(t, project, restoreFile(t, project, "inside.txt", "inside"))
	writeFile(t, dir, "a.txt", "a")
	writeFile(t, dir, "z.txt", "z")
	res, err := r.Commit(BoundaryTask, CommitMeta{TaskID: "m-1"}, []string{"a.txt", "proj", "z.txt"})
	restoreOK(t, err)
	if res.Skipped {
		t.Fatal("commit skipped")
	}
	repo := restoreRepo(t, dir)
	commit, err := repo.CommitObject(hashOf(t, res.Hash))
	restoreOK(t, err)
	tree, err := commit.Tree()
	restoreOK(t, err)
	want := make(map[string]restoredEntry)
	recordedSnapshot(t, repo, tree, "", want)
	target := restoreTarget(t)
	t.Setenv("PATH", t.TempDir())
	_, err = OpenIsolatedCheckoutAtCommit(dir, target, res.Hash)
	restoreOK(t, err)
	got := treeSnapshot(t, target)
	for name, entry := range want {
		if entry.kind == "project" {
			delete(want, name)
			if got[name].kind == "folder" {
				delete(got, name)
			}
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("tree = %v, want %v", got, want)
	}
}

func TestRestoreCommit_MissingFolder(t *testing.T) {
	for _, folder := range []string{"sub", "outer/inner"} {
		t.Run(folder, func(t *testing.T) {
			_, dir := newTestRepo(t)
			missing := putTree(t, dir, []object.TreeEntry{restoreFile(t, dir, "item", "item")})
			entry := object.TreeEntry{Name: path.Base(folder), Mode: filemode.Dir, Hash: missing}
			if parent := path.Dir(folder); parent != "." {
				entry = object.TreeEntry{Name: parent, Mode: filemode.Dir, Hash: putTree(t, dir, []object.TreeEntry{entry})}
			}
			hash := restoreCommit(t, dir, restoreFile(t, dir, "a.txt", "a"), entry, restoreFile(t, dir, "z.txt", "z"))
			dropRecord(t, dir, missing)
			err := expectRestoreError(t, dir, restoreTarget(t), hash)
			if err != nil && !strings.Contains(filepath.ToSlash(err.Error()), folder) {
				t.Errorf("error %q does not name %s", err, folder)
			}
		})
	}
}

func TestRestoreCommit_MissingFile(t *testing.T) {
	_, dir := newTestRepo(t)
	file := restoreFile(t, dir, "b.txt", "bee")
	hash := restoreCommit(t, dir, restoreFile(t, dir, "a.txt", "a"), file)
	dropRecord(t, dir, file.Hash)
	expectRestoreError(t, dir, restoreTarget(t), hash)
}

func TestRestoreCommit_TruncatedFile(t *testing.T) {
	_, dir := newTestRepo(t)
	content := make([]byte, 256<<10)
	_, err := rand.NewChaCha8([32]byte{1}).Read(content)
	restoreOK(t, err)
	file := restoreFile(t, dir, "b.txt", string(content))
	hash := restoreCommit(t, dir, restoreFile(t, dir, "a.txt", "a"), file)
	name := looseRecord(t, dir, file.Hash)
	info, err := os.Stat(name)
	restoreOK(t, err)
	restoreOK(t, os.Chmod(name, 0o600))
	t.Cleanup(func() {
		if chmodErr := os.Chmod(name, info.Mode().Perm()); chmodErr != nil {
			t.Error(chmodErr)
		}
	})
	restoreOK(t, os.Truncate(name, info.Size()/2))

	record, err := os.Open(name)
	restoreOK(t, err)
	defer record.Close()
	decoded, err := zlib.NewReader(record)
	restoreOK(t, err)
	defer decoded.Close()
	reader := bufio.NewReader(decoded)
	header, err := reader.ReadString(0)
	restoreOK(t, err)
	if want := fmt.Sprintf("blob %d\x00", len(content)); header != want {
		t.Fatalf("truncated record header = %q, want %q", header, want)
	}
	if _, err := io.Copy(io.Discard, reader); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("reading truncated blob: got %v, want %v", err, io.ErrUnexpectedEOF)
	}

	expectRestoreError(t, dir, restoreTarget(t), hash)
}

func restoreSourceCalls(t *testing.T, name string) (programs, others []token.Position) {
	t.Helper()
	set := token.NewFileSet()
	file, err := parser.ParseFile(set, name, nil, 0)
	restoreOK(t, err)
	imports := make(map[string]string)
	for _, imp := range file.Imports {
		p, err := strconv.Unquote(imp.Path.Value)
		restoreOK(t, err)
		local := path.Base(p)
		if p == "github.com/go-git/go-git/v5" {
			local = "git"
		}
		if imp.Name != nil {
			local = imp.Name.Name
		}
		imports[local] = p
	}
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		var pkg, fn string
		switch f := ast.Unparen(call.Fun).(type) {
		case *ast.SelectorExpr:
			fn = f.Sel.Name
			if id, ok := f.X.(*ast.Ident); ok && id.Obj == nil {
				pkg = imports[id.Name]
			}
		case *ast.Ident:
			fn, pkg = f.Name, imports["."]
		default:
			return true
		}
		pos := set.Position(call.Pos())
		switch {
		case pkg == "os/exec" && (fn == "Command" || fn == "CommandContext"):
			programs = append(programs, pos)
		case pkg == "github.com/go-git/go-git/v5" && (strings.HasPrefix(fn, "PlainClone") || strings.HasPrefix(fn, "Clone")):
			others = append(others, pos)
		case pkg == "" && (fn == "Fetch" || fn == "Pull" || fn == "Push" || fn == "Clone"):
			others = append(others, pos)
		}
		return true
	})
	return programs, others
}

func TestRestoreCommit_PackageCalls(t *testing.T) {
	files, err := filepath.Glob("*.go")
	restoreOK(t, err)
	t.Setenv("PATH", t.TempDir())
	control := false
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		programs, others := restoreSourceCalls(t, name)
		if name == "childcopy.go" {
			control = len(programs) > 0
			continue
		}
		for _, pos := range append(programs, others...) {
			t.Errorf("unexpected call at %s", pos)
		}
	}
	if !control {
		t.Error("expected a program call in childcopy.go")
	}
}

func TestRestoreCommit_EntryNames(t *testing.T) {
	for _, tc := range []struct {
		label       string
		name        string
		windowsOnly bool
	}{
		{"Slash", "a/b", false},
		{"Git", ".git", false},
		{"UppercaseGit", ".GIT", false},
		{"ShortGit", "git~1", false},
		{"UppercaseShortGit", "GIT~1", false},
		{"TrailingSpace", ".git ", false},
		{"TrailingDot", ".git.", false},
		{"IndexAllocation", ".git::$INDEX_ALLOCATION", false},
		{"ZeroWidthNonJoiner", ".g\u200cit", false},
		{"Parent", "..", false},
		{"Current", ".", false},
		{"ControlOne", "a\x01", false},
		{"ControlUnitSeparator", "a\x1f", false},
		{"Delete", "a\x7f", false},
		{"Empty", "", false},
		{"Backslash", "a\\b", true},
		{"Stream", "name:stream", true},
		{"Drive", "C:", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			if tc.windowsOnly && runtime.GOOS != "windows" {
				t.Skip("NOT RUN: Windows only")
			}
			_, dir := newTestRepo(t)
			hash := restoreCommit(t, dir, restoreFile(t, dir, "!first.txt", "a"),
				restoreFile(t, dir, tc.name, "middle"), restoreFile(t, dir, "z.txt", "z"))
			expectRestoreError(t, dir, restoreTarget(t), hash)
		})
	}
}

func TestRestoreCommit_GitEntryKinds(t *testing.T) {
	for _, kind := range []string{"Folder", "Link", "ProjectLink", "NestedFile"} {
		t.Run(kind, func(t *testing.T) {
			_, dir := newTestRepo(t)
			entry := object.TreeEntry{Name: ".git"}
			switch kind {
			case "Folder":
				entry.Mode = filemode.Dir
				entry.Hash = putTree(t, dir, []object.TreeEntry{restoreFile(t, dir, "item", "item")})
			case "Link":
				entry.Mode = filemode.Symlink
				entry.Hash = putBlob(t, dir, "a.txt")
			case "ProjectLink":
				entry.Mode = filemode.Submodule
				entry.Hash = plumbing.Hash{1}
			case "NestedFile":
				entry.Name, entry.Mode = "sub", filemode.Dir
				entry.Hash = putTree(t, dir, []object.TreeEntry{restoreFile(t, dir, ".git", "file")})
			}
			hash := restoreCommit(t, dir, restoreFile(t, dir, "!first.txt", "a"), entry, restoreFile(t, dir, "z.txt", "z"))
			expectRestoreError(t, dir, restoreTarget(t), hash)
		})
	}
}

func TestRestoreCommit_OrdinaryNames(t *testing.T) {
	_, dir := newTestRepo(t)
	names := []string{".gitignore", ".gitattributes", "git~2", ".gitx"}
	if runtime.GOOS != "windows" {
		names = append(names, "12:30.txt", "C:")
	}
	entries := make([]object.TreeEntry, 0, 1+len(names))
	entries = append(entries, object.TreeEntry{
		Name: ".github", Mode: filemode.Dir,
		Hash: putTree(t, dir, []object.TreeEntry{restoreFile(t, dir, "x.yml", "x")}),
	})
	want := map[string]restoredEntry{
		".github":       {kind: "folder"},
		".github/x.yml": {kind: "file", content: "x"},
	}
	for _, name := range names {
		entries = append(entries, restoreFile(t, dir, name, name))
		want[name] = restoredEntry{kind: "file", content: name}
	}
	hash := restoreCommit(t, dir, entries...)
	target := restoreTarget(t)
	t.Setenv("PATH", t.TempDir())
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	restoreOK(t, err)
	assertSnapshot(t, target, want)
}

const otherFileContent = "distinctive contents of the other folder"

func restoreHistories(t *testing.T) (work, other, hash string) {
	t.Helper()
	_, work = newTestRepo(t)
	_, other = newTestRepo(t)
	hash = restoreCommit(t, other, restoreFile(t, other, "other.txt", otherFileContent))
	return work, other, hash
}

func assertOwnHistory(t *testing.T, work, hash string) {
	t.Helper()
	target := restoreTarget(t)
	expectRestoreError(t, work, target, hash)
	parent := filepath.Dir(target)
	if _, err := os.Lstat(parent); errors.Is(err, os.ErrNotExist) {
		return
	}
	for name, entry := range treeSnapshot(t, parent) {
		if strings.Contains(entry.content, otherFileContent) {
			t.Errorf("other.txt content found in %s", name)
		}
	}
}

func TestRestoreCommit_HistoryFile(t *testing.T) {
	work, other, hash := restoreHistories(t)
	restoreOK(t, os.RemoveAll(filepath.Join(work, ".git")))
	writeFile(t, work, ".git", "gitdir: "+filepath.Join(other, ".git")+"\n")
	assertOwnHistory(t, work, hash)
}

func TestRestoreCommit_HistoryLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NOT RUN: requires links")
	}
	work, other, hash := restoreHistories(t)
	history := filepath.Join(work, ".git")
	restoreOK(t, os.RemoveAll(history))
	restoreOK(t, os.Symlink(filepath.Join(other, ".git"), history))
	assertOwnHistory(t, work, hash)
}

func TestRestoreCommit_RelativeHistoryLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NOT RUN: requires links")
	}
	work, _, _ := restoreHistories(t)
	hash := restoreCommit(t, work, restoreFile(t, work, "a.txt", "a"))
	history := filepath.Join(work, ".git")
	restoreOK(t, os.Rename(history, filepath.Join(work, "history")))
	restoreOK(t, os.Symlink("history", history))
	assertOwnHistory(t, work, hash)
}

func TestRestoreCommit_HistoryWithoutMarker(t *testing.T) {
	work, _, _ := restoreHistories(t)
	hash := restoreCommit(t, work, restoreFile(t, work, "a.txt", "a"))
	restoreOK(t, os.Remove(filepath.Join(work, ".git", "omnipus-gitevidence.marker")))
	assertOwnHistory(t, work, hash)
}

func TestRestoreCommit_AlternateObjects(t *testing.T) {
	for _, form := range []string{"Absolute", "Relative"} {
		t.Run(form, func(t *testing.T) {
			work, other, _ := restoreHistories(t)
			file := restoreFile(t, work, "a.txt", "a")
			hash := restoreCommit(t, work, file)
			objects := filepath.Join(work, ".git", "objects")
			alternate := filepath.Join(other, ".git", "objects")
			src := looseRecord(t, work, file.Hash)
			dst := filepath.Join(alternate, file.Hash.String()[:2], filepath.Base(src))
			restoreOK(t, os.MkdirAll(filepath.Dir(dst), 0o700))
			restoreOK(t, os.Rename(src, dst))
			if form == "Relative" {
				rel, err := filepath.Rel(objects, alternate)
				restoreOK(t, err)
				alternate = rel
			}
			writeFile(t, objects, "info/alternates", alternate+"\n")
			assertOwnHistory(t, work, hash)
		})
	}
}

func TestRestoreCommit_TargetLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NOT RUN: requires links")
	}
	dir, hash, _ := seedTwoCommits(t)
	target, other := restoreTarget(t), t.TempDir()
	restoreOK(t, os.MkdirAll(filepath.Dir(target), 0o700))
	restoreOK(t, os.Symlink(other, target))
	t.Setenv("PATH", t.TempDir())
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	assertSnapshot(t, other, nil)
	if err == nil {
		info, statErr := os.Lstat(target)
		if statErr != nil || !info.IsDir() {
			t.Errorf("expected a folder at %s, got %v, %v", target, info, statErr)
		}
	}
}

func TestRestoreCommit_PreviousWorktree(t *testing.T) {
	dir, hash, _ := seedTwoCommits(t)
	target := restoreTarget(t)
	admin := filepath.Join(dir, ".git", "worktrees", "m-1")
	writeFile(t, target, ".git", "gitdir: "+admin+"\n")
	writeFile(t, target, "old.txt", "old")
	writeFile(t, admin, "HEAD", hash+"\n")
	writeFile(t, admin, "commondir", "../..\n")
	writeFile(t, admin, "gitdir", filepath.Join(target, ".git")+"\n")
	t.Setenv("PATH", t.TempDir())
	restoreOK(t, RemoveIsolatedCheckout(dir, target))
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	restoreOK(t, err)
	assertFirstCommit(t, target)
	assertRestoreAbsent(t, filepath.Join(target, "old.txt"))
	assertRestoreAbsent(t, filepath.Join(target, ".git"))
}

func TestRestoreCommit_UnreadableTarget(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("NOT RUN: requires folder permissions")
	}
	if os.Geteuid() == 0 {
		t.Fatalf("NOT RUN: requires an ordinary user")
	}
	dir, hash, _ := seedTwoCommits(t)
	target := restoreTarget(t)
	writeFile(t, target, "stale.txt", "stale")
	restoreOK(t, os.Chmod(target, 0o300))
	t.Cleanup(func() {
		if err := os.Chmod(target, 0o700); err != nil {
			t.Error(err)
		}
	})
	t.Setenv("PATH", t.TempDir())
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	if err == nil {
		t.Error("expected a restore error")
	}
	restoreOK(t, os.Chmod(target, 0o700))
	assertSnapshot(t, target, map[string]restoredEntry{"stale.txt": {kind: "file", content: "stale"}})
}

func TestRestoreCommit_TargetFile(t *testing.T) {
	dir, hash, _ := seedTwoCommits(t)
	target := restoreTarget(t)
	writeFile(t, filepath.Dir(target), filepath.Base(target), "original")
	t.Setenv("PATH", t.TempDir())
	_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
	if err == nil {
		t.Error("expected a restore error")
	}
	assertSnapshot(t, filepath.Dir(target), map[string]restoredEntry{"restored": {kind: "file", content: "original"}})
}

func TestRestoreCommit_RemoveHistoryDirectory(t *testing.T) {
	for _, name := range []string{"Work", "Parent"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "a", "work")
			restoreOK(t, os.MkdirAll(dir, 0o700))
			r, err := Open(dir, WithRedactor(noOpRedactor))
			restoreOK(t, err)
			writeFile(t, dir, "a.txt", "a")
			res, err := r.Commit(BoundaryTask, CommitMeta{TaskID: "m-1"}, []string{"a.txt"})
			restoreOK(t, err)
			if res.Skipped {
				t.Fatal("commit skipped")
			}
			target := dir
			if name == "Parent" {
				target = filepath.Dir(dir)
			}
			before := treeSnapshot(t, target)
			t.Setenv("PATH", t.TempDir())
			if err := RemoveIsolatedCheckout(dir, target); err == nil {
				t.Error("expected a removal error")
			}
			assertSnapshot(t, target, before)
		})
	}
}

func TestRestoreCommit_TargetParent(t *testing.T) {
	for _, name := range []string{"Empty", "PartialFolder"} {
		t.Run(name, func(t *testing.T) {
			dir, hash, _ := seedTwoCommits(t)
			parent := filepath.Join(t.TempDir(), "p")
			target := filepath.Join(parent, "m-1")
			if name == "PartialFolder" {
				writeFile(t, parent, ".m-1.partial/junk", "junk")
			}
			t.Setenv("PATH", t.TempDir())
			_, err := OpenIsolatedCheckoutAtCommit(dir, target, hash)
			restoreOK(t, err)
			assertFirstCommit(t, target)
			entries, err := os.ReadDir(parent)
			restoreOK(t, err)
			if len(entries) != 1 || entries[0].Name() != "m-1" {
				t.Errorf("parent entries = %v, want only m-1", entries)
			}
		})
	}
}

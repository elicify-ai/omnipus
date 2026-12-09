// License: MIT
// Copyright (c) 2026 Omnipus contributors

package knowledge

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func b6Mk(t *testing.T, parts ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(parts...), 0o700); err != nil {
		t.Fatal(err)
	}
}

// DB6-3 knowledge half.
func TestB6ListWorkspaceKnowledgeBases(t *testing.T) {
	home := t.TempDir()
	work := workspace.WorkDir(home, "ws1")
	b6Mk(t, work, "kb", MarkerDirName)
	b6Mk(t, work, "kb", "inner", ObsidianMarkerDirName) // nested: not a second base
	b6Mk(t, work, "obs", ObsidianMarkerDirName)
	b6Mk(t, work, "deep", "a", "b", "both", MarkerDirName)
	b6Mk(t, work, "deep", "a", "b", "both", ObsidianMarkerDirName)
	b6Mk(t, work, ".git", "vault", MarkerDirName) // history folder never searched
	b6Mk(t, work, "plain", "notes")
	// A marker that is a file is not a marker.
	if err := os.WriteFile(filepath.Join(work, "plain", ObsidianMarkerDirName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// A mounted knowledge base (a link in work/) is never listed.
	mounted := t.TempDir()
	b6Mk(t, mounted, MarkerDirName)
	if err := os.Symlink(mounted, filepath.Join(work, "repo")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// A marker that is a link is not a marker.
	b6Mk(t, work, "fake")
	if err := os.Symlink(filepath.Join(mounted, MarkerDirName), filepath.Join(work, "fake", MarkerDirName)); err != nil {
		t.Fatal(err)
	}

	got, err := ListWorkspaceKnowledgeBases("ws1", b6List(home))
	if err != nil {
		t.Fatalf("ListWorkspaceKnowledgeBases: %v", err)
	}
	paths := make([]string, 0, len(got))
	for _, kb := range got {
		paths = append(paths, kb.Path)
	}
	if strings.Join(paths, ",") != "deep/a/b/both,kb,obs" {
		t.Fatalf("knowledge bases = %v, want deep/a/b/both,kb,obs", paths)
	}
	if !got[0].Omnipus || !got[0].Obsidian || !got[1].Omnipus || got[1].Obsidian || got[2].Omnipus || !got[2].Obsidian {
		t.Fatalf("marker flags wrong: %+v", got)
	}
}

func TestB6ListWorkspaceKnowledgeBases_EdgeCases(t *testing.T) {
	home := t.TempDir()
	if got, err := ListWorkspaceKnowledgeBases("none", b6List(home)); err != nil || len(got) != 0 {
		t.Fatalf("no work dir: %v, %v", got, err)
	}
	if _, err := ListWorkspaceKnowledgeBases("../x", b6List(home)); err == nil {
		t.Fatal("unsafe id accepted")
	}
	// The work tree itself as a knowledge base is one base with path "".
	b6Mk(t, workspace.WorkDir(home, "root"), MarkerDirName)
	b6Mk(t, workspace.WorkDir(home, "root"), "sub", ObsidianMarkerDirName)
	got, err := ListWorkspaceKnowledgeBases("root", b6List(home))
	if err != nil || len(got) != 1 || got[0].Path != "" {
		t.Fatalf("root base: %+v, %v", got, err)
	}
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	locked := filepath.Join(workspace.WorkDir(home, "lk"), "x")
	b6Mk(t, locked)
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if _, err := ListWorkspaceKnowledgeBases("lk", b6List(home)); err == nil {
		t.Fatal("unreadable folder silently skipped")
	}
}

// b6List stands in for the no-follow listing: os.ReadDir reports a link as
// a link and never resolves it.
func b6List(home string) workspace.ListFunc {
	return func(rel string) ([]fs.DirEntry, error) {
		return os.ReadDir(filepath.Join(home, filepath.FromSlash(rel)))
	}
}

func TestB6ListWorkspaceKnowledgeBases_ListerErrorFailsAndNilRefused(t *testing.T) {
	home := t.TempDir()
	b6Mk(t, workspace.WorkDir(home, "ws1"), "a", "b")
	boom := errors.New("boom")
	inner := b6List(home)
	list := func(rel string) ([]fs.DirEntry, error) {
		if rel == "workspaces/ws1/work/a" {
			return nil, boom
		}
		return inner(rel)
	}
	if _, err := ListWorkspaceKnowledgeBases("ws1", list); !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the lister error", err)
	}
	if _, err := ListWorkspaceKnowledgeBases("ws1", nil); err == nil {
		t.Fatal("nil lister accepted")
	}
}

// CA ruling 17:30Z: the installed runtimes folder is never searched.
func TestB6ListWorkspaceKnowledgeBases_RuntimesNotSearched(t *testing.T) {
	home := t.TempDir()
	work := workspace.WorkDir(home, "ws1")
	b6Mk(t, work, ".omnipus", "env", "tool", ObsidianMarkerDirName)
	b6Mk(t, work, "kb", MarkerDirName)
	var asked []string
	inner := b6List(home)
	got, err := ListWorkspaceKnowledgeBases("ws1", func(rel string) ([]fs.DirEntry, error) {
		asked = append(asked, rel)
		return inner(rel)
	})
	if err != nil || len(got) != 1 || got[0].Path != "kb" {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, rel := range asked {
		if strings.Contains(rel, ".omnipus/") || strings.HasSuffix(rel, "/.omnipus") {
			t.Fatalf("runtimes folder searched: %s", rel)
		}
	}
}

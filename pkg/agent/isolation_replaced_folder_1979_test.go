//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-024, FR-013: when the helper puts a file or a link where a folder
// git tracks was, the files that were in that folder are deleted from the
// copy, and deleted files count as changed. The end of the run records a
// changed copy with no failure reason, hands the branch over, finds the work
// that is only in the folder (never "not checked"), and opens nothing outside
// the copy through the link.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
)

const replacedFolderCanary1979 = "canary-replaced-folder-1979\n"

type replacedFolderShape1979 struct {
	name    string
	tracked []string // the files git tracks in the replaced folder
	// replace puts a file or a link where the folder was; outside is a folder
	// outside the copy.
	replace func(t *testing.T, folder, outside string)
	// readErr is what reading the last tracked path in the copy then gives.
	readErr error
}

func replacedFolderShapes1979() []replacedFolderShape1979 {
	write := func(t *testing.T, path string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(path, []byte(replacedFolderCanary1979), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
	}
	link := func(t *testing.T, target, path string) {
		t.Helper()
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	return []replacedFolderShape1979{
		{
			name:    "a_file",
			tracked: []string{"utils/index.js"},
			replace: func(t *testing.T, folder, _ string) { write(t, folder, 0o644) },
			readErr: syscall.ENOTDIR,
		},
		{
			name:    "a_link_to_a_folder_outside",
			tracked: []string{"src/a.txt", "src/b.txt"},
			replace: func(t *testing.T, folder, outside string) {
				write(t, filepath.Join(outside, "a.txt"), 0o644)
				write(t, filepath.Join(outside, "b.txt"), 0)
				link(t, outside, folder)
			},
			readErr: os.ErrPermission,
		},
		{
			name:    "a_link_to_a_file",
			tracked: []string{"docs/guide.md"},
			replace: func(t *testing.T, folder, outside string) {
				write(t, filepath.Join(outside, "target.txt"), 0o644)
				link(t, filepath.Join(outside, "target.txt"), folder)
			},
			readErr: syscall.ENOTDIR,
		},
	}
}

func TestIsolationReplacedFolder1979_CountsAsAChange(t *testing.T) {
	for _, shape := range replacedFolderShapes1979() {
		t.Run(shape.name, func(t *testing.T) {
			t.Run("uncommitted", func(t *testing.T) { runReplacedFolder1979(t, shape, false) })
			t.Run("after_a_commit", func(t *testing.T) { runReplacedFolder1979(t, shape, true) })
		})
	}
}

// runReplacedFolder1979 replaces the shape's folder in a fresh copy, after a
// commit on the copy's branch when committed is set, and checks the end of the
// run.
func runReplacedFolder1979(t *testing.T, shape replacedFolderShape1979, committed bool) {
	t.Helper()
	home, wsDir := iso1979Home(t)
	proj := filepath.Join(wsDir, "work", "proj")
	base := iso1979Repo(t, proj)
	for _, f := range shape.tracked {
		if err := os.MkdirAll(filepath.Join(proj, filepath.Dir(f)), 0o755); err != nil {
			t.Fatal(err)
		}
		base = iso1979Commit(t, proj, f, "tracked\n")
	}
	copyDir := isolationCopyDir(home, "ws-1", "session-replaced-folder")
	branch := gitevidence.ChildCopyBranch("session-replaced-folder")
	if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
		t.Fatalf("setup: the copy: %v", err)
	}
	if committed {
		iso1979Commit(t, copyDir, "readme.txt", "two\n")
		if tip := iso1979Git(t, copyDir, "rev-parse", "refs/heads/"+branch); tip == base {
			t.Fatalf("instrument: the commit is not on the copy's branch")
		}
	}
	folder := filepath.Join(copyDir, filepath.Dir(shape.tracked[0]))
	if err := os.Rename(folder, filepath.Join(t.TempDir(), "moved-away")); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(t.TempDir(), "outside-replaced-folder-1979")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	shape.replace(t, folder, outside)

	deleted := iso1979Git(t, copyDir, "diff", "--name-only", "--diff-filter=D")
	if want := strings.Join(shape.tracked, "\n"); deleted != want {
		t.Fatalf("instrument: git must see the tracked files as deleted: got %q, want %q", deleted, want)
	}
	last := filepath.Join(copyDir, shape.tracked[len(shape.tracked)-1])
	if _, err := os.ReadFile(last); !errors.Is(err, shape.readErr) {
		t.Fatalf("instrument: reading %s gives %v, want %v (uid %d)", last, err, shape.readErr, os.Geteuid())
	}
	if err := gitevidence.VerifyCopyGitDir(copyDir, proj); err != nil {
		t.Fatalf("instrument: the git data must stay readable: %v", err)
	}
	opened := replacedFolderOpens1979(t, outside)

	bound := time.Now().UTC()
	c := session.IsolationCopy{
		Repo: "work/proj", SourceRepo: proj, Path: copyDir, Branch: branch, BaseCommit: base,
		BoundAt: &bound, EndMark: &session.IsolationEndMark{RunID: "run-replaced-folder", At: bound},
	}
	changed, err := gitevidence.CheckChildCopy(context.Background(), proj, copyDir, branch, base)
	if err != nil || !changed {
		t.Errorf("end-of-copy check = changed %v, err %v; want changed and no error", changed, err)
	}
	res := settleIsolationCopy(context.Background(), c, wsDir)
	settled := settledIsolationCopy(c, res, "helper")
	line := isolationEndLine("helper", *settled, res)
	if want := replacedFolderNote1979("work/proj", copyDir, branch, base); line != want {
		t.Errorf("note = %q\nwant %q", line, want)
	}
	if settled.Changed == nil {
		t.Errorf("no changed result is recorded, want changed")
	} else if !*settled.Changed {
		t.Errorf("recorded changed = false, want true")
	}
	if settled.CheckFailure != "" || settled.NotRemoved != "" || settled.FetchFailure != "" {
		t.Errorf("a failure reason is recorded: check %q, not removed %q, hand-over %q",
			settled.CheckFailure, settled.NotRemoved, settled.FetchFailure)
	}
	if !settled.BranchFetched || !settled.WorkOutsideBranch || settled.WorkOutsideUnchecked {
		t.Errorf("handed over %v, work only in the folder %v, not checked %v; want true, true, false",
			settled.BranchFetched, settled.WorkOutsideBranch, settled.WorkOutsideUnchecked)
	}
	if res.fetched {
		onlyInFolder, err := gitevidence.WorkOutsideBranchSince(context.Background(), proj, copyDir, branch, base)
		if err != nil || !onlyInFolder {
			t.Errorf("work outside the branch = %v, err %v; want true and no error", onlyInFolder, err)
		}
	}
	if got := opened(); len(got) != 0 {
		t.Errorf("opened outside the copy through the link: %v", got)
	}
	if info, err := os.Lstat(folder); err != nil || info.IsDir() {
		t.Errorf("the copy was touched: %v", err)
	}
}

// replacedFolderNote1979 is the hand-back of a kept copy that has work only in
// its folder (spec, "Hand-back and stop-notice texts").
func replacedFolderNote1979(repo, path, branch, base string) string {
	return fmt.Sprintf("helper finished in its own copy of %s. Its changes are kept, not merged: folder %s, branch %s in %s, "+
		"based on %s at commit %s. Your own uncommitted edits in %s were not part of the copy. "+
		"Some of its work is only in that folder, not on the branch: uncommitted files or commits on another branch. "+
		"Please merge the branch in the project; don't run git in the helper's folder.",
		repo, path, branch, repo, repo, base, repo)
}

// replacedFolderOpens1979 watches dir and returns a function that lists what
// was opened in it since, "." for dir itself. It first checks that the watch
// sees an open.
func replacedFolderOpens1979(t *testing.T, dir string) func() []string {
	t.Helper()
	check := filepath.Join(dir, "watch-check-1979")
	if err := os.WriteFile(check, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.InotifyInit1(unix.IN_NONBLOCK | unix.IN_CLOEXEC)
	if err != nil {
		t.Fatalf("instrument: watch: %v", err)
	}
	t.Cleanup(func() { _ = unix.Close(fd) })
	if _, err = unix.InotifyAddWatch(fd, dir, unix.IN_OPEN); err != nil {
		t.Fatalf("instrument: watch %s: %v", dir, err)
	}
	read := func() []string {
		var names []string
		buf := make([]byte, 4096)
		for {
			n, rerr := unix.Read(fd, buf)
			if errors.Is(rerr, unix.EAGAIN) {
				return names
			}
			if rerr != nil {
				t.Fatalf("instrument: read the watch: %v", rerr)
			}
			for off := 0; off+unix.SizeofInotifyEvent <= n; {
				size := int(binary.NativeEndian.Uint32(buf[off+12:]))
				start := off + unix.SizeofInotifyEvent
				name := strings.TrimRight(string(buf[start:start+size]), "\x00")
				if name == "" {
					name = "."
				}
				names = append(names, name)
				off = start + size
			}
		}
	}
	f, err := os.Open(check)
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if got := read(); len(got) != 1 || got[0] != "watch-check-1979" {
		t.Fatalf("instrument: the watch must see an open, got %v", got)
	}
	return read
}

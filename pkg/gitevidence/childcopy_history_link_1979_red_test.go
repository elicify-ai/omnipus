//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gitevidence

// #1979 child copies use the project's history instead of holding their own:
// the copy's .git/objects/info/alternates holds exactly one line, the real
// path of the project's git folder followed by /objects, and nothing else of
// the history is copied. The line is compared byte for byte with that path,
// computed again at every check, so any change to the link (another line, an
// extra line, the line written another way, a link in its place or in it, no
// file, or the project path now leading elsewhere) makes the copy unsafe, with
// the reason "its link to the project's history was changed". A project whose
// objects folder became a link makes the copy unsafe too. Oracles: spec
// "delegation-isolated-workspace-spec.md" FR-008 and FR-029 as amended for
// #1979.

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const historyLink1979Changed = "its link to the project's history was changed"

// historyLink1979Project is a project with two commits, the second one adding
// 1 MiB of random bytes, so a copy of the history cannot be small.
func historyLink1979Project(t *testing.T) (proj, base string, big []byte) {
	t.Helper()
	proj, _ = ccRepo(t)
	big = make([]byte, 1<<20)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	base = ccCommit(t, proj, "big.bin", string(big))
	return proj, base, big
}

func historyLink1979File(copyDir string) string {
	return filepath.Join(copyDir, ".git", "objects", "info", "alternates")
}

// historyLink1979ProjectObjects is the line a copy of proj holds: the real
// path of the project's git folder, followed by /objects.
func historyLink1979ProjectObjects(t *testing.T, proj string) string {
	t.Helper()
	gitDir, err := filepath.EvalSymlinks(filepath.Join(proj, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(gitDir, "objects")
}

// historyLink1979Line is the line the copy's link holds, or the project's
// objects folder when the copy has no link.
func historyLink1979Line(t *testing.T, copyDir, proj string) string {
	t.Helper()
	data, err := os.ReadFile(historyLink1979File(copyDir))
	if errors.Is(err, os.ErrNotExist) {
		return historyLink1979ProjectObjects(t, proj)
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(data), "\n")
}

// historyLink1979Other is another folder holding the same history, so a
// refusal cannot come from git failing to read it.
func historyLink1979Other(t *testing.T, proj string) string {
	t.Helper()
	other := filepath.Join(t.TempDir(), "other-history-1979.git")
	ccGit(t, proj, "clone", "-q", "--bare", "--no-hardlinks", ".", other)
	return filepath.Join(other, "objects")
}

func historyLink1979Set(t *testing.T, copyDir, content string) {
	t.Helper()
	writeFile(t, copyDir, filepath.Join(".git", "objects", "info", "alternates"), content)
}

// historyLink1979Away moves the copy's link file, when there is one, out of
// the objects folder.
func historyLink1979Away(t *testing.T, copyDir string) {
	t.Helper()
	kept := filepath.Join(copyDir, ".git", "history-link-1979-was")
	if err := os.Rename(historyLink1979File(copyDir), kept); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

type historyLink1979Shape struct {
	name string
	// spoil changes the copy's link; line is what it held, other holds the
	// same history elsewhere.
	spoil func(t *testing.T, copyDir, line, other string)
	// reads: plain git in the changed copy still reads the history.
	reads bool
}

var historyLink1979Shapes = []historyLink1979Shape{
	{"another_folder_with_the_same_history", func(t *testing.T, copyDir, _, other string) {
		historyLink1979Set(t, copyDir, other+"\n")
	}, true},
	{"the_line_twice", func(t *testing.T, copyDir, line, _ string) {
		historyLink1979Set(t, copyDir, line+"\n"+line+"\n")
	}, true},
	{"a_second_line", func(t *testing.T, copyDir, line, other string) {
		historyLink1979Set(t, copyDir, line+"\n"+other+"\n")
	}, true},
	{"the_line_written_as_a_relative_path", func(t *testing.T, copyDir, line, _ string) {
		rel, err := filepath.Rel(filepath.Join(copyDir, ".git", "objects"), line)
		if err != nil {
			t.Fatal(err)
		}
		historyLink1979Set(t, copyDir, rel+"\n")
	}, true},
	{"a_link_to_a_file_holding_the_line", func(t *testing.T, copyDir, line, _ string) {
		kept := filepath.Join(copyDir, ".git", "history-link-1979-target")
		writeFile(t, copyDir, filepath.Join(".git", "history-link-1979-target"), line+"\n")
		historyLink1979Away(t, copyDir)
		if err := os.MkdirAll(filepath.Dir(historyLink1979File(copyDir)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(kept, historyLink1979File(copyDir)); err != nil {
			t.Fatal(err)
		}
	}, true},
	{"no_link_file", func(t *testing.T, copyDir, _, _ string) {
		historyLink1979Away(t, copyDir)
	}, false},
	{"the_line_through_a_link", func(t *testing.T, copyDir, line, _ string) {
		via := filepath.Join(t.TempDir(), "history-link-1979-via")
		if err := os.Symlink(line, via); err != nil {
			t.Fatal(err)
		}
		historyLink1979Set(t, copyDir, via+"\n")
	}, true},
}

// historyLink1979Files is every entry of the copy with its content.
func historyLink1979Files(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil || d.IsDir() {
			return walkErr
		}
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			files[p] = "link to " + target
			return err
		}
		data, err := os.ReadFile(p)
		files[p] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func historyLink1979Refused(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		t.Errorf("%s: no error; want an unsafe copy, %q", what, historyLink1979Changed)
		return
	}
	if !errors.Is(err, ErrCopyUnsafe) || PlainCopyProblem(err) != historyLink1979Changed {
		t.Errorf("%s: error %v, plain reason %q; want an unsafe copy, %q", what, err, PlainCopyProblem(err), historyLink1979Changed)
	}
}

// A new copy holds one line, the real path of the project's objects folder,
// and no history of its own; git in it reads the history through that line,
// and the project gains no reference. A project reached through a link gets
// the same real path.
func TestChildCopyHistoryLink1979_CreationWritesOneLineAndCopiesNoHistory(t *testing.T) {
	for _, row := range []struct {
		name string
		link bool
	}{{"direct", false}, {"project_through_a_link", true}} {
		t.Run(row.name, func(t *testing.T) {
			proj, base, big := historyLink1979Project(t)
			want := historyLink1979ProjectObjects(t, proj) + "\n"
			source := proj
			if row.link {
				source = filepath.Join(filepath.Dir(proj), "history-link-1979-shortcut")
				if err := os.Symlink(proj, source); err != nil {
					t.Fatal(err)
				}
			}
			refs := ccGit(t, proj, "for-each-ref", "--format=%(refname) %(objectname)")

			copyDir, _ := ccCopy(t, source, base, "history-link-1979-new")

			if data, err := os.ReadFile(historyLink1979File(copyDir)); err != nil {
				t.Errorf("the copy's link to the project's history: %v", err)
			} else if string(data) != want {
				t.Errorf("the copy's link = %q, want exactly %q", data, want)
			}
			if own := historyLink1979OwnBytes(t, copyDir); own > 64<<10 {
				t.Errorf("the copy holds %d bytes of objects of its own; the history must not be copied", own)
			}
			// git in the copy reads the history.
			if got, err := ccGitErr(t, copyDir, "cat-file", "blob", "HEAD:big.bin"); err != nil || got != string(big) {
				t.Errorf("git in the copy cannot read the project's history: %v (%d bytes)", err, len(got))
			}
			if got := ccGit(t, copyDir, "rev-list", "--count", "HEAD"); got != "2" {
				t.Errorf("history in the copy = %s commits, want 2", got)
			}
			if got := ccGit(t, proj, "for-each-ref", "--format=%(refname) %(objectname)"); got != refs {
				t.Errorf("project references = %q, want them unchanged: %q", got, refs)
			}
		})
	}
}

// historyLink1979OwnBytes is the size of the objects the copy stores itself,
// its link not counted.
func historyLink1979OwnBytes(t *testing.T, copyDir string) int64 {
	t.Helper()
	var own int64
	objects := filepath.Join(copyDir, ".git", "objects")
	err := filepath.WalkDir(objects, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if p == filepath.Join(objects, "info") {
				return fs.SkipDir
			}
			return nil
		}
		info, statErr := d.Info()
		if statErr != nil {
			return statErr
		}
		own += info.Size()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return own
}

// historyLink1979Steps runs every engine step on an unsafe copy, checks each
// refusal with check, and checks that nothing was handed over, removed or
// changed.
func historyLink1979Steps(t *testing.T, proj, copyDir, branch, base string, check func(*testing.T, string, error)) {
	t.Helper()
	before := historyLink1979Files(t, copyDir)
	ctx := context.Background()

	_, err := CheckChildCopy(ctx, proj, copyDir, branch, base)
	check(t, "end-of-copy check", err)
	check(t, "hand-over", FetchChildCopy(ctx, proj, copyDir, branch))
	_, err = WorkOutsideBranchSince(ctx, proj, copyDir, branch, base)
	check(t, "work-outside-branch check", err)
	res, err := RemoveChildCopy(ctx, proj, copyDir, branch, base)
	check(t, "removal", err)
	if res.PartlyRemoved {
		t.Error("the unsafe copy was partly removed")
	}
	if exists, err := BranchExists(proj, branch); err != nil || exists {
		t.Errorf("the branch reached the project from an unsafe copy (%v, %v)", exists, err)
	}
	if after := historyLink1979Files(t, copyDir); len(after) != len(before) {
		t.Errorf("the unsafe copy changed: %d entries, were %d", len(after), len(before))
	} else {
		for p, was := range before {
			if after[p] != was {
				t.Errorf("the unsafe copy changed at %s", p)
			}
		}
	}
}

// A changed link makes the copy unsafe at every engine step: the end-of-copy
// check, the hand-over, the work-outside-branch check and removal. Nothing is
// handed over, removed or changed.
func TestChildCopyHistoryLink1979_ChangedLinkIsRefused(t *testing.T) {
	for _, shape := range historyLink1979Shapes {
		t.Run(shape.name, func(t *testing.T) {
			proj, base, _ := historyLink1979Project(t)
			copyDir, branch := ccCopy(t, proj, base, "history-link-1979-changed")
			ccCommit(t, copyDir, "child.txt", "child\n")
			shape.spoil(t, copyDir, historyLink1979Line(t, copyDir, proj), historyLink1979Other(t, proj))
			if shape.reads {
				ccGit(t, copyDir, "cat-file", "-e", base+"^{tree}")
			}

			historyLink1979Steps(t, proj, copyDir, branch, base, historyLink1979Refused)
		})
	}
}

// A change on the project's side makes the copy unsafe too. git in the copy
// still reads the same history through it, so only the check can refuse.
func TestChildCopyHistoryLink1979_ProjectSideChangeIsRefused(t *testing.T) {
	t.Run("the_project_path_leads_elsewhere", func(t *testing.T) {
		proj, base, _ := historyLink1979Project(t)
		copyDir, branch := ccCopy(t, proj, base, "history-link-1979-elsewhere")
		ccCommit(t, copyDir, "child.txt", "child\n")
		elsewhere := proj + "-other"
		ccGit(t, proj, "clone", "-q", "--no-hardlinks", ".", elsewhere)
		if err := os.Rename(proj, proj+"-was"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, proj); err != nil {
			t.Fatal(err)
		}
		ccGit(t, copyDir, "cat-file", "-e", base+"^{tree}")

		historyLink1979Steps(t, proj, copyDir, branch, base, historyLink1979Refused)
	})
	t.Run("the_objects_folder_is_a_link", func(t *testing.T) {
		proj, base, _ := historyLink1979Project(t)
		copyDir, branch := ccCopy(t, proj, base, "history-link-1979-objects-link")
		ccCommit(t, copyDir, "child.txt", "child\n")
		historyLink1979LinkObjects(t, proj)
		ccGit(t, copyDir, "cat-file", "-e", base+"^{tree}")

		historyLink1979Steps(t, proj, copyDir, branch, base, func(t *testing.T, what string, err error) {
			t.Helper()
			if !errors.Is(err, ErrCopyUnsafe) {
				t.Errorf("%s: error %v; want an unsafe copy", what, err)
			}
		})
	})
}

// historyLink1979LinkObjects moves the project's objects folder next to the
// project and puts a link to it in its place.
func historyLink1979LinkObjects(t *testing.T, proj string) {
	t.Helper()
	objects := filepath.Join(proj, ".git", "objects")
	moved := proj + "-objects-store"
	if err := os.Rename(objects, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, objects); err != nil {
		t.Fatal(err)
	}
}

// historyLink1979Count is how many objects the project stores, loose and
// packed (a second copy of an object counts again).
func historyLink1979Count(t *testing.T, proj string) int {
	t.Helper()
	total := 0
	for _, line := range strings.Split(ccGit(t, proj, "count-objects", "-v"), "\n") {
		name, value, ok := strings.Cut(line, ": ")
		if !ok || (name != "count" && name != "in-pack") {
			continue
		}
		n, err := strconv.Atoi(value)
		if err != nil {
			t.Fatal(err)
		}
		total += n
	}
	return total
}

// The hand-over carries only the helper's new objects into the project, and
// writes no link of its own there.
func TestChildCopyHistoryLink1979_HandOverMovesOnlyNewObjects(t *testing.T) {
	proj, base, _ := historyLink1979Project(t)
	copyDir, branch := ccCopy(t, proj, base, "history-link-1979-handover")
	tip := ccCommit(t, copyDir, "child.txt", "child\n")
	added := strings.Split(ccGit(t, copyDir, "rev-list", "--objects", base+".."+tip), "\n")
	if len(added) != 3 {
		t.Fatalf("instrument: the helper's commit adds %q, want its commit, tree and file", added)
	}
	before := historyLink1979Count(t, proj)

	if err := FetchChildCopy(context.Background(), proj, copyDir, branch); err != nil {
		t.Fatalf("hand-over: %v", err)
	}

	if got := ccGit(t, proj, "rev-parse", "refs/heads/"+branch); got != tip {
		t.Errorf("project branch = %s, want the helper's commit %s", got, tip)
	}
	if got := historyLink1979Count(t, proj) - before; got != len(added) {
		t.Errorf("the project stored %d more objects, want only the %d new ones", got, len(added))
	}
	if _, err := os.Lstat(filepath.Join(proj, ".git", "objects", "info", "alternates")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the hand-over wrote a link into the project (%v)", err)
	}
}

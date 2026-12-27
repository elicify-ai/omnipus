// codex_writable_dirs_1979_test.go — FR-011/FR-029 (#1979): a Codex run with
// an isolated copy opens exactly the copy's own .git for writing, on a first
// run and on a resume; a run without a copy gets no extra folder; a copy that
// is not a plain copy of its own is refused before anything starts, on a first
// run and on a resume, and the copy is left exactly as it was.

package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
)

// newCopy1979 makes a plain copy folder (its own .git with objects/ and
// refs/, and the one link to the project next to it) and returns the copy's
// real path.
func newCopy1979(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	copyDir := filepath.Join(dir, "copy")
	for _, sub := range []string{filepath.Join(".git", "objects", "info"), filepath.Join(".git", "refs", "heads")} {
		if err := os.MkdirAll(filepath.Join(copyDir, sub), 0o750); err != nil {
			t.Fatalf("make copy: %v", err)
		}
	}
	if err := os.WriteFile(filepath.Join(copyDir, ".git", "HEAD"), []byte("ref: refs/heads/worktree-c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(copyDir, "work.txt"), []byte("work\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkSource1979(t, copyDir, source1979(copyDir))
	return copyDir
}

// source1979 is the project a hand-made copy stands for: the folder next to
// it.
func source1979(copyDir string) string { return filepath.Join(filepath.Dir(copyDir), "source") }

// linkSource1979 makes the project repository at src and writes the copy's
// alternates file: one line naming the project's objects folder (#1979).
func linkSource1979(t *testing.T, copyDir, src string) {
	t.Helper()
	if out, err := exec.Command("git", "init", "-q", src).CombinedOutput(); err != nil {
		t.Fatalf("make project: %v: %s", err, out)
	}
	projectGit, err := filepath.EvalSymlinks(filepath.Join(src, ".git"))
	if err != nil {
		t.Fatalf("resolve project: %v", err)
	}
	alternates := filepath.Join(copyDir, ".git", "objects", "info", "alternates")
	if err := os.WriteFile(alternates, []byte(filepath.Join(projectGit, "objects")+"\n"), 0o600); err != nil {
		t.Fatalf("link the copy: %v", err)
	}
}

func addDirValues1979(args []string) []string {
	var out []string
	for i, a := range args {
		if a == "--add-dir" && i+1 < len(args) {
			out = append(out, args[i+1])
		}
	}
	return out
}

// snapshot1979 records every entry under root (name, kind, link target,
// content hash) so a test can prove a refused run left the copy untouched.
func snapshot1979(t *testing.T, root string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, _ := filepath.Rel(root, p)
		b.WriteString(rel + " " + d.Type().String())
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			b.WriteString(" -> " + target)
		case d.Type().IsRegular():
			raw, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(raw)
			b.WriteString(" " + hex.EncodeToString(sum[:]))
		}
		b.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return b.String()
}

func TestCodexWritableDirs_1979_FirstRunAddsCopyGitAfterExec(t *testing.T) {
	copyDir := newCopy1979(t)
	args := NewCodexDriver(nil).buildArgs(RunOptions{
		Input: "task", WorkDir: copyDir, IsolatedCopyDir: copyDir, IsolatedCopySourceRepo: source1979(copyDir),
	})

	want := filepath.Join(copyDir, ".git")
	if got := addDirValues1979(args); !slices.Equal(got, []string{want}) {
		t.Fatalf("--add-dir values = %v, want exactly [%s]; args=%v", got, want, args)
	}
	execAt, addAt := slices.Index(args, "exec"), slices.Index(args, "--add-dir")
	if execAt < 0 || addAt < execAt {
		t.Fatalf("--add-dir must follow the exec subcommand; args=%v", args)
	}
	if args[len(args)-1] != "-" {
		t.Fatalf("the stdin sentinel must stay last; args=%v", args)
	}
}

func TestCodexWritableDirs_1979_ResumeAddsCopyGitBetweenExecAndResume(t *testing.T) {
	copyDir := newCopy1979(t)
	args := NewCodexDriver(nil).buildArgs(RunOptions{
		Input: "task", WorkDir: copyDir, IsolatedCopyDir: copyDir, resumeNativeID: "thread-1",
		IsolatedCopySourceRepo: source1979(copyDir),
	})

	want := filepath.Join(copyDir, ".git")
	if got := addDirValues1979(args); !slices.Equal(got, []string{want}) {
		t.Fatalf("--add-dir values = %v, want exactly [%s]; args=%v", got, want, args)
	}
	execAt, addAt, resumeAt := slices.Index(args, "exec"), slices.Index(args, "--add-dir"), slices.Index(args, "resume")
	if execAt < 0 || addAt < execAt || resumeAt < addAt {
		t.Fatalf("on resume --add-dir must sit between exec and resume; args=%v", args)
	}
	if resumeAt+1 >= len(args) || args[resumeAt+1] != "thread-1" {
		t.Fatalf("resume must be followed by the native id; args=%v", args)
	}
	for _, rejected := range []string{"--sandbox", "-C", "--color"} {
		if slices.Contains(args, rejected) {
			t.Fatalf("resume must not carry %s; args=%v", rejected, args)
		}
	}
	if args[len(args)-1] != "-" {
		t.Fatalf("the stdin sentinel must stay last; args=%v", args)
	}
}

func TestCodexWritableDirs_1979_NoCopyNoExtraFolder(t *testing.T) {
	work := t.TempDir()
	d := NewCodexDriver(nil)
	for name, opts := range map[string]RunOptions{
		"first run": {Input: "task", WorkDir: work},
		"resume":    {Input: "task", WorkDir: work, resumeNativeID: "thread-1"},
	} {
		if got := addDirValues1979(d.buildArgs(opts)); len(got) != 0 {
			t.Errorf("%s without a copy: --add-dir values = %v, want none", name, got)
		}
		if err := codexRefuseUnsafeCopy(opts); err != nil {
			t.Errorf("%s without a copy must not be refused: %v", name, err)
		}
	}
}

// unsafeCopyCases1979 builds copies that fail the plain-copy check, or runs
// that do not work in their copy. Each returns the options and the folder
// whose contents must stay unchanged, plus the reason the refusal must give
// ("" means the plain-copy check's own reason for that folder).
func unsafeCopyCases1979() map[string]func(t *testing.T) (RunOptions, string, string) {
	return map[string]func(t *testing.T) (RunOptions, string, string){
		"copy missing": func(t *testing.T) (RunOptions, string, string) {
			missing := filepath.Join(t.TempDir(), "gone")
			return RunOptions{WorkDir: missing, IsolatedCopyDir: missing}, "", ""
		},
		".git missing": func(t *testing.T) (RunOptions, string, string) {
			dir := t.TempDir()
			return RunOptions{WorkDir: dir, IsolatedCopyDir: dir}, dir, ""
		},
		".git is a gitdir file": func(t *testing.T) (RunOptions, string, string) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: /elsewhere\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return RunOptions{WorkDir: dir, IsolatedCopyDir: dir}, dir, ""
		},
		".git points to another repository": func(t *testing.T) (RunOptions, string, string) {
			copyDir := newCopy1979(t)
			if err := os.WriteFile(filepath.Join(copyDir, ".git", "commondir"), []byte("/elsewhere/.git\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return RunOptions{WorkDir: copyDir, IsolatedCopyDir: copyDir, IsolatedCopySourceRepo: source1979(copyDir)}, copyDir, ""
		},
		".git borrows objects": func(t *testing.T) (RunOptions, string, string) {
			copyDir := newCopy1979(t)
			if err := os.WriteFile(filepath.Join(copyDir, ".git", "objects", "info", "alternates"), []byte("/elsewhere/objects\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			return RunOptions{WorkDir: copyDir, IsolatedCopyDir: copyDir, IsolatedCopySourceRepo: source1979(copyDir)}, copyDir, ""
		},
		".git is a link to a folder": func(t *testing.T) (RunOptions, string, string) {
			if runtime.GOOS == "windows" {
				t.Skip("symlink creation needs extra rights on Windows")
			}
			dir := t.TempDir()
			target := filepath.Join(t.TempDir(), "other.git")
			if err := os.MkdirAll(filepath.Join(target, "objects"), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(dir, ".git")); err != nil {
				t.Fatal(err)
			}
			return RunOptions{WorkDir: dir, IsolatedCopyDir: dir}, dir, ""
		},
		"copy folder is a link": func(t *testing.T) (RunOptions, string, string) {
			if runtime.GOOS == "windows" {
				t.Skip("symlink creation needs extra rights on Windows")
			}
			copyDir := newCopy1979(t)
			link := filepath.Join(t.TempDir(), "copy-link")
			if err := os.Symlink(copyDir, link); err != nil {
				t.Fatal(err)
			}
			return RunOptions{WorkDir: link, IsolatedCopyDir: link, IsolatedCopySourceRepo: source1979(copyDir)}, copyDir, ""
		},
		"run works elsewhere": func(t *testing.T) (RunOptions, string, string) {
			copyDir := newCopy1979(t)
			elsewhere := t.TempDir()
			opts := RunOptions{WorkDir: elsewhere, IsolatedCopyDir: copyDir, IsolatedCopySourceRepo: source1979(copyDir)}
			return opts, copyDir, fmt.Sprintf("its working folder is %q", elsewhere)
		},
	}
}

func TestCodexWritableDirs_1979_UnsafeCopyOpensNothing(t *testing.T) {
	d := NewCodexDriver(nil)
	for name, build := range unsafeCopyCases1979() {
		t.Run(name, func(t *testing.T) {
			opts, _, _ := build(t)
			opts.Input = "task"
			if got := addDirValues1979(d.buildArgs(opts)); len(got) != 0 {
				t.Errorf("first run: --add-dir values = %v, want none", got)
			}
			opts.resumeNativeID = "thread-1"
			if got := addDirValues1979(d.buildArgs(opts)); len(got) != 0 {
				t.Errorf("resume: --add-dir values = %v, want none", got)
			}
		})
	}
}

func TestCodexWritableDirs_1979_UnsafeCopyRefusesFirstRunAndResume(t *testing.T) {
	// A program that does not exist: should Run ever get past the refusal,
	// the error would be about the program, not the copy.
	old := codexBinName
	codexBinName = filepath.Join(t.TempDir(), "codex-must-not-start")
	t.Cleanup(func() { codexBinName = old })

	for name, build := range unsafeCopyCases1979() {
		t.Run(name, func(t *testing.T) {
			opts, keep, reason := build(t)
			if reason == "" {
				reason = gitevidence.PlainCopyProblem(gitevidence.VerifyCopyGitDir(opts.IsolatedCopyDir, opts.IsolatedCopySourceRepo))
			}
			// The spec's unsafe-copy turn text (#1979), word for word.
			want := fmt.Sprintf("The helper's turn was refused: its isolated copy at %s could not be checked safely (%s). The copy stays at %s. Delegate new work instead.",
				opts.IsolatedCopyDir, reason, opts.IsolatedCopyDir)
			opts.Input, opts.MaxTurns, opts.RunID = "task", 3, "run-1979"
			before := ""
			if keep != "" {
				before = snapshot1979(t, keep)
			}
			check := func(phase string, err error) {
				t.Helper()
				if err == nil {
					t.Fatalf("%s: an unsafe copy must refuse the run", phase)
				}
				if msg := err.Error(); msg != want {
					t.Fatalf("%s: refusal\n got: %q\nwant: %q", phase, msg, want)
				}
				if keep != "" {
					if after := snapshot1979(t, keep); after != before {
						t.Fatalf("%s: the copy changed:\nbefore:\n%s\nafter:\n%s", phase, before, after)
					}
				}
			}

			d := NewCodexDriver(nil)
			ch, err := d.Run(context.Background(), opts)
			if ch != nil {
				t.Fatal("first run: a refused run must return no event channel")
			}
			check("first run", err)

			d.mu.Lock()
			d.nativeID = "thread-1"
			d.mu.Unlock()
			ch, err = d.ResumeWith(context.Background(), opts)
			if ch != nil {
				t.Fatal("resume: a refused run must return no event channel")
			}
			check("resume", err)
		})
	}
}

func TestCodexWritableDirs_1979_PlainCopyIsNotRefused(t *testing.T) {
	copyDir := newCopy1979(t)
	opts := RunOptions{WorkDir: copyDir, IsolatedCopyDir: copyDir, IsolatedCopySourceRepo: source1979(copyDir), MaxTurns: 3}
	if err := codexRefuseUnsafeCopy(opts); err != nil {
		t.Fatalf("a plain copy must not be refused: %v", err)
	}
	opts.resumeNativeID = "thread-1"
	if err := codexRefuseUnsafeCopy(opts); err != nil {
		t.Fatalf("a plain copy must not be refused on resume: %v", err)
	}
}

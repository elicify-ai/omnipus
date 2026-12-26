//go:build linux

// codex_copy_unreadable_1979_test.go — FR-029 (#1979): when the Codex runner
// cannot read the isolated copy, the refused run gives the plain reason, never
// the system's error text, and the log keeps the system error. Two ways of not
// being able to read it: the copy check cannot read the git data, and, after the
// check has passed, the copy's real folder cannot be worked out (it is reached
// through links and its real path is longer than the system accepts).

package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

// longLinkedCopy1979 makes a plain copy whose real path is longer than the
// system accepts, reached by a short path through two links, and returns it
// with its project.
func longLinkedCopy1979(t *testing.T) (copyDir, src string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve temp dir: %v", err)
	}
	step := filepath.Join(slices.Repeat([]string{strings.Repeat("d", 250)}, 9)...)
	mkdir := func(p string) {
		t.Helper()
		if err := os.MkdirAll(p, 0o750); err != nil {
			t.Fatalf("make copy: %v", err)
		}
	}
	link := func(at string) {
		t.Helper()
		if err := os.Symlink(step, at); err != nil {
			t.Fatalf("make link: %v", err)
		}
	}
	mkdir(filepath.Join(base, step))
	link(filepath.Join(base, "one"))
	mkdir(filepath.Join(base, "one", step))
	link(filepath.Join(base, "one", "two"))
	copyDir = filepath.Join(base, "one", "two", "copy")
	for _, sub := range []string{filepath.Join(".git", "objects", "info"), filepath.Join(".git", "refs", "heads")} {
		mkdir(filepath.Join(copyDir, sub))
	}
	if err := os.WriteFile(filepath.Join(copyDir, ".git", "HEAD"), []byte("ref: refs/heads/worktree-c\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	src = filepath.Join(base, "source")
	linkSource1979(t, copyDir, src)
	return copyDir, src
}

// gatewayLog1979 records the log as a default install writes it (level "warn",
// slog routed into it as the gateway does) and returns a reader of it. A marker
// line shows that the capture works.
func gatewayLog1979(t *testing.T) func() string {
	t.Helper()
	const marker = "log capture marker 1979"
	path := filepath.Join(t.TempDir(), "log.jsonl")
	level := logger.GetLevel()
	prevSlog, prevOut, prevFlags := slog.Default(), log.Writer(), log.Flags()
	if err := logger.EnableFileLogging(path); err != nil {
		t.Fatalf("instrument: log file: %v", err)
	}
	t.Cleanup(func() {
		slog.SetDefault(prevSlog)
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
		logger.DisableFileLogging()
		logger.SetLevel(level)
	})
	logger.SetLevel(logger.WARN)
	slog.SetDefault(slog.New(logger.NewSlogHandler()))
	slog.Warn(marker)
	return func() string {
		data, err := os.ReadFile(path)
		if err != nil || !strings.Contains(string(data), marker) {
			t.Fatalf("instrument: the log capture recorded nothing: %v", err)
		}
		return string(data)
	}
}

func TestCodexCopyUnreadable1979_RefusalIsThePlainReason(t *testing.T) {
	// A program that does not exist: should Run ever get past the refusal,
	// the error would be about the program, not the copy.
	old := codexBinName
	codexBinName = filepath.Join(t.TempDir(), "codex-must-not-start")
	t.Cleanup(func() { codexBinName = old })

	cases := []struct {
		name string
		// build makes the copy and returns it and its project, with the system
		// error met when it is read.
		build func(t *testing.T) (string, string, error)
	}{
		{"the_copy_check_cannot_read_the_git_data", func(t *testing.T) (string, string, error) {
			copyDir := newCopy1979(t)
			info := filepath.Join(copyDir, ".git", "objects", "info")
			if err := os.Rename(info, info+"-kept"); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(info, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			verr := gitevidence.VerifyCopyGitDir(copyDir, source1979(copyDir))
			if verr == nil || errors.Is(verr, gitevidence.ErrCopyUnsafe) || errors.Is(verr, gitevidence.ErrCopyMissing) {
				t.Fatalf("instrument: want the copy check to stop on a read error, got %v", verr)
			}
			_, sysErr := os.Lstat(filepath.Join(info, "alternates"))
			return copyDir, source1979(copyDir), sysErr
		}},
		{"its_real_folder_cannot_be_read", func(t *testing.T) (string, string, error) {
			copyDir, src := longLinkedCopy1979(t)
			if err := gitevidence.VerifyCopyGitDir(copyDir, src); err != nil {
				t.Fatalf("instrument: the copy check must pass: %v", err)
			}
			_, sysErr := filepath.EvalSymlinks(copyDir)
			return copyDir, src, sysErr
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			copyDir, src, sysErr := tc.build(t)
			var pathErr *fs.PathError
			if !errors.As(sysErr, &pathErr) {
				t.Fatalf("instrument: the copy can still be read: %v", sysErr)
			}
			want := fmt.Sprintf("The helper's turn was refused: its isolated copy at %s could not be checked safely "+
				"(Omnipus could not read all of its git data). The copy stays at %s. Delegate new work instead.",
				copyDir, copyDir)
			before := snapshot1979(t, copyDir)
			read := gatewayLog1979(t)
			opts := RunOptions{
				Input: "task", WorkDir: copyDir, IsolatedCopyDir: copyDir, IsolatedCopySourceRepo: src,
				MaxTurns: 3, RunID: "run-1979",
			}
			check := func(phase string, started bool, err error) {
				t.Helper()
				if started || err == nil {
					t.Fatalf("%s: an unreadable copy must refuse the run (error %v)", phase, err)
				}
				if msg := err.Error(); msg != want {
					t.Errorf("%s: refusal\n got: %q\nwant: %q", phase, msg, want)
				}
			}

			d := NewCodexDriver(nil)
			ch, err := d.Run(context.Background(), opts)
			check("first run", ch != nil, err)
			d.mu.Lock()
			d.nativeID = "thread-1"
			d.mu.Unlock()
			ch, err = d.ResumeWith(context.Background(), opts)
			check("resume", ch != nil, err)

			logged, kept := read(), false
			for _, line := range strings.Split(logged, "\n") {
				if strings.Contains(line, pathErr.Err.Error()) &&
					(strings.Contains(line, copyDir) || strings.Contains(line, pathErr.Path)) {
					kept = true
				}
			}
			if !kept {
				t.Errorf("no log line keeps the system error %q for the copy %q; the log:\n%s",
					pathErr.Err.Error(), copyDir, logged)
			}
			if after := snapshot1979(t, copyDir); after != before {
				t.Errorf("the copy changed:\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

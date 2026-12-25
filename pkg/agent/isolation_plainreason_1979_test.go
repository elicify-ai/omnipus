//go:build !windows

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// #1979 FR-029: when the copy check cannot finish because something in the copy
// cannot be read, the sentence a person reads names one plain cause and carries
// no system error text: no call name, no "path: error" text and no system error
// words. The spec gives no exact sentence for that cause, so these rows check
// that the system text is absent and that something is left to say after the
// general "it could not be checked" words.
//
// The reason reaches a person in three places: the refused turn, the end-of-copy
// note, and the recorded check result that the status line shows.

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/gitevidence"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// plainReason1979PathError matches the "path: error" form of a system error.
var plainReason1979PathError = regexp.MustCompile(`/[^\s:]*:`)

// plainReason1979Words are system call names and system error words.
var plainReason1979Words = []string{
	"lstat", "readdirent", "fdopendir", "openat", "gitevidence",
	"permission denied", "not a directory", "no such file or directory",
	"too many levels of symbolic links", "operation not permitted", "input/output error",
}

// plainReason1979Check fails when reason carries system text or names no cause.
func plainReason1979Check(t *testing.T, where, reason string) {
	t.Helper()
	lower := strings.ToLower(reason)
	for _, word := range plainReason1979Words {
		if strings.Contains(lower, word) {
			t.Errorf("%s: the reason carries the system text %q: %q", where, word, reason)
		}
	}
	if raw := plainReason1979PathError.FindString(reason); raw != "" {
		t.Errorf("%s: the reason has a \"path: error\" form (%q): %q", where, raw, reason)
	}
	cause := strings.TrimPrefix(lower, "it could not be checked")
	if strings.Trim(cause, " :;,.-") == "" {
		t.Errorf("%s: the reason names no cause: %q", where, reason)
	}
}

// plainReason1979Between returns what sentence holds between head and tail.
func plainReason1979Between(t *testing.T, sentence, head, tail string) string {
	t.Helper()
	rest, ok := strings.CutPrefix(sentence, head)
	if ok {
		rest, ok = strings.CutSuffix(rest, tail)
	}
	if !ok {
		t.Fatalf("sentence = %q\nwant it to start with %q and end with %q", sentence, head, tail)
	}
	return rest
}

func TestIsolationPlainReason1979_UnreadableCopyNamesAPlainCause(t *testing.T) {
	// replaceInfo moves the object store's info folder away and lets put make
	// something else in its place: looking for the alternates file inside it
	// then fails with a system error other than "does not exist".
	replaceInfo := func(t *testing.T, copyDir string, put func(info string) error) {
		t.Helper()
		info := filepath.Join(copyDir, ".git", "objects", "info")
		if err := os.Rename(info, info+"-kept"); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := put(info); err != nil {
			t.Fatal(err)
		}
	}
	// noRead takes every permission from the folder dir.
	noRead := func(t *testing.T, dir string) {
		t.Helper()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	}
	for _, shape := range []struct {
		name  string
		spoil func(t *testing.T, copyDir string)
	}{
		{"a_file_where_a_folder_belongs", func(t *testing.T, copyDir string) {
			replaceInfo(t, copyDir, func(info string) error { return os.WriteFile(info, nil, 0o600) })
		}},
		{"a_link_that_loops", func(t *testing.T, copyDir string) {
			replaceInfo(t, copyDir, func(info string) error { return os.Symlink("info", info) })
		}},
		// The two permission rows need a user that permissions stop; the
		// instrument check below fails loudly for one they do not stop.
		{"a_folder_without_permission", func(t *testing.T, copyDir string) {
			noRead(t, filepath.Join(copyDir, ".git", "objects", "info"))
		}},
		{"an_object_folder_without_permission", func(t *testing.T, copyDir string) {
			noRead(t, filepath.Join(copyDir, ".git", "objects", "zz"))
		}},
	} {
		t.Run(shape.name, func(t *testing.T) {
			home, wsDir := iso1979Home(t)
			proj := filepath.Join(wsDir, "work", "proj")
			base := iso1979Repo(t, proj)
			copyDir := isolationCopyDir(home, "ws-1", "session-plain")
			branch := gitevidence.ChildCopyBranch("session-plain")
			if err := gitevidence.CreateChildCopy(context.Background(), proj, copyDir, branch, base); err != nil {
				t.Fatalf("setup: the copy: %v", err)
			}
			if err := gitevidence.VerifyCopyGitDir(copyDir); err != nil {
				t.Fatalf("setup: the new copy is refused: %v", err)
			}
			shape.spoil(t, copyDir)

			verr := gitevidence.VerifyCopyGitDir(copyDir)
			var pathErr *fs.PathError
			if !errors.As(verr, &pathErr) || errors.Is(verr, gitevidence.ErrCopyUnsafe) {
				t.Fatalf("instrument: the check did not stop on a read error (uid %d): %v", os.Geteuid(), verr)
			}

			at := time.Now().UTC()
			t.Run("turn_refusal", func(t *testing.T) {
				al, _ := newSteerAL(t)
				rec := &session.LifecycleRecord{
					SessionID: "session-plain", Generation: 1, State: session.LifecycleRunning,
					OwnerScopeKind: session.OwnerScopeHuman, WorkspaceID: "ws-1", AgentID: "worker",
					Isolation: &session.IsolationCopy{
						Repo: "work/proj", BaseCommit: base, SourceRepo: proj,
						Path: copyDir, Branch: branch, BoundAt: &at,
					},
				}
				if err := al.GetSessionLifecycleStore().Persist(rec); err != nil {
					t.Fatalf("setup: record: %v", err)
				}
				_, err := al.withIsolationTurnRoot(context.Background(), rec)
				if !errors.Is(err, errIsolationCopyUnusable) {
					t.Fatalf("turn root = %v, want a refused turn", err)
				}
				reason := plainReason1979Between(t, err.Error(),
					"The helper's turn was refused: its isolated copy at "+copyDir+" could not be checked safely (",
					"). The copy stays at "+copyDir+". Delegate new work instead.")
				plainReason1979Check(t, "turn refusal", reason)
			})

			t.Run("end_of_copy_note", func(t *testing.T) {
				c := session.IsolationCopy{
					Repo: "work/proj", SourceRepo: proj, Path: copyDir, Branch: branch, BaseCommit: base,
					BoundAt: &at, EndMark: &session.IsolationEndMark{RunID: "run-plain", At: at},
				}
				res := settleIsolationCopy(context.Background(), c, wsDir)
				settled := settledIsolationCopy(c, res, "helper")
				line := isolationEndLine("helper", *settled, res)
				reason := plainReason1979Between(t, line,
					"Its isolated copy was not removed (the end-of-copy check could not decide: ",
					"). It stays at folder "+copyDir+".")
				plainReason1979Check(t, "end-of-copy note", reason)
				plainReason1979Check(t, "recorded check result", settled.CheckFailure)
				if _, err := os.Lstat(filepath.Join(copyDir, ".git")); err != nil {
					t.Errorf("the copy was touched: %v", err)
				}
			})
		})
	}
}

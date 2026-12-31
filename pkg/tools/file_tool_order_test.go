//go:build !windows

package tools

// B4 (#2486): two helpers changing one file keep both changes, and path
// identity rules (symlink, case/Unicode, stripe collision, overwrite off) are
// respected. Expected values come from docs/internal/specs/2486-tool-calls-
// together.md, "Files and notes" and BDD row B4.

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

type fileOrderWorld struct {
	home   string
	work   string
	ctx    context.Context
	write  *WriteFileTool
	edit   *EditFileTool
	append *AppendFileTool
}

func newFileOrderWorld(t *testing.T) *fileOrderWorld {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	work := filepath.Join(home, "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	now := time.Now().UTC().Format(time.RFC3339)
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "fo-ws", Name: "fo", Status: "active", CreatedAt: now, UpdatedAt: now,
		CoreTeam: []string{"fo-agent"},
	}))
	ctx := WithWorkspaceID(WithAgentID(WithToolContext(context.Background(), "cli", ""), "fo-agent"), "fo-ws")
	ctx = WithTurnWorkspaceDir(ctx, work)
	return &fileOrderWorld{
		home: home, work: work, ctx: ctx,
		write:  NewWriteFileTool(work, true),
		edit:   NewEditFileTool(work, true),
		append: NewAppendFileTool(work, true),
	}
}

func fileOrderRealPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	require.NoError(t, err)
	return filepath.Clean(r)
}

// fileOrderJoinLimit bounds the test harness join. It is not a product timing
// contract: a correct implementation may take as long as it needs, but a
// stalled worker fails the test loudly with its name and phase instead of
// holding the package until the go test timeout.
const fileOrderJoinLimit = 30 * time.Second

// fileOrderRunTwo releases two real helpers together and joins them under a
// bound. Their context is cancelled on the join limit and the failure names
// the worker and phase that did not finish.
func fileOrderRunTwo(t *testing.T, phase string, ctx context.Context, first, second func(context.Context)) {
	t.Helper()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	start := make(chan struct{})
	done := make(chan string, 2)
	for _, w := range []struct {
		name string
		fn   func(context.Context)
	}{{"first", first}, {"second", second}} {
		go func(name string, fn func(context.Context)) {
			<-start
			fn(runCtx)
			done <- name
		}(w.name, w.fn)
	}
	close(start)
	finished := map[string]bool{}
	timer := time.NewTimer(fileOrderJoinLimit)
	defer timer.Stop()
	for len(finished) < 2 {
		select {
		case name := <-done:
			finished[name] = true
		case <-timer.C:
			cancel()
			stalled := "first"
			if finished["first"] {
				stalled = "second"
			}
			select {
			case name := <-done:
				finished[name] = true
			case <-time.After(2 * time.Second):
			}
			t.Fatalf("%s: worker %q did not finish within %s after cancellation (finished: %v); the test harness join limit was reached",
				phase, stalled, fileOrderJoinLimit, finished)
		}
	}
}

// fileOrderAppendBase is a payload large enough that a read-modify-write
// without a same-file lock loses updates reliably. The lock keeps every
// append, so the size costs nothing on the correct implementation.
func fileOrderAppendBase() string {
	return strings.Repeat("base-line-2486\n", 12000)
}

func fileOrderAssertTwoAppends(t *testing.T, target, first, second string, res1, res2 *ToolResult) {
	t.Helper()
	require.Falsef(t, res1.IsError, "helper 1 append failed: %s", res1.ForLLM)
	require.Falsef(t, res2.IsError, "helper 2 append failed: %s", res2.ForLLM)
	got, err := os.ReadFile(target)
	require.NoError(t, err)
	text := string(got)
	base := fileOrderAppendBase()
	require.True(t, strings.HasPrefix(text, base), "the original content must stay at the start")
	rest := strings.TrimPrefix(text, base)
	wantA := first + second
	wantB := second + first
	if rest != wantA && rest != wantB {
		t.Fatalf("two helpers changing one file must both survive in some serial order; expected base+%q or base+%q, got base+%q",
			wantA, wantB, rest)
	}
}

// TestFileToolOrder_ConcurrentHelpersAndPathIdentity covers B4.
func TestFileToolOrder_ConcurrentHelpersAndPathIdentity(t *testing.T) {
	t.Run("two helpers appending one file keep both changes", func(t *testing.T) {
		w := newFileOrderWorld(t)
		const rounds = 6
		for round := 0; round < rounds; round++ {
			target := filepath.Join(w.work, fmt.Sprintf("shared-append-%d-2486.txt", round))
			require.NoError(t, os.WriteFile(target, []byte(fileOrderAppendBase()), 0o600))
			var res1, res2 *ToolResult
			fileOrderRunTwo(t, "two helpers appending one file", w.ctx,
				func(ctx context.Context) {
					res1 = w.append.Execute(ctx, map[string]any{"path": target, "content": "helper-A-2486\n"})
				},
				func(ctx context.Context) {
					res2 = w.append.Execute(ctx, map[string]any{"path": target, "content": "helper-B-2486\n"})
				},
			)
			fileOrderAssertTwoAppends(t, target, "helper-A-2486\n", "helper-B-2486\n", res1, res2)
		}
	})

	// The deterministic overwrite-off case lives in the s1seams test file
	// (TestFileToolOrder_OverwriteOffSingleWinner): it stages both helpers at
	// the production stripe and asserts the exact file_exists refusal.

	t.Run("overwrite true on an existing file keeps one complete write", func(t *testing.T) {
		w := newFileOrderWorld(t)
		const rounds = 4
		for round := 0; round < rounds; round++ {
			target := filepath.Join(w.work, fmt.Sprintf("overwrite-true-%d-2486.txt", round))
			require.NoError(t, os.WriteFile(target, []byte("old-2486\n"), 0o600))
			const contentA, contentB = "overwrite-A-2486\n", "overwrite-B-2486\n"
			var res1, res2 *ToolResult
			fileOrderRunTwo(t, "overwrite true", w.ctx,
				func(ctx context.Context) {
					res1 = w.write.Execute(ctx, map[string]any{"path": target, "content": contentA, "overwrite": true})
				},
				func(ctx context.Context) {
					res2 = w.write.Execute(ctx, map[string]any{"path": target, "content": contentB, "overwrite": true})
				},
			)
			require.Falsef(t, res1.IsError, "overwrite helper 1 failed: %s", res1.ForLLM)
			require.Falsef(t, res2.IsError, "overwrite helper 2 failed: %s", res2.ForLLM)
			got, err := os.ReadFile(target)
			require.NoError(t, err)
			assert.Contains(t, []string{contentA, contentB}, string(got),
				"with overwrite true both helpers succeed and the file holds one complete write, never a mix")
		}
	})

	t.Run("symlink alias and real path keep both changes", func(t *testing.T) {
		w := newFileOrderWorld(t)
		const rounds = 4
		for round := 0; round < rounds; round++ {
			realTarget := filepath.Join(w.work, fmt.Sprintf("symlink-real-%d-2486.txt", round))
			require.NoError(t, os.WriteFile(realTarget, []byte(fileOrderAppendBase()), 0o600))
			link := filepath.Join(w.work, fmt.Sprintf("symlink-alias-%d-2486.txt", round))
			// A relative in-workspace target: the confined root refuses an
			// absolute symlink target as escaping, while a relative alias to
			// the sibling file is the ordinary alias a person makes.
			require.NoError(t, os.Symlink(filepath.Base(realTarget), link))
			var res1, res2 *ToolResult
			fileOrderRunTwo(t, "symlink alias and real path", w.ctx,
				func(ctx context.Context) {
					res1 = w.append.Execute(ctx, map[string]any{"path": realTarget, "content": "via-real-2486\n"})
				},
				func(ctx context.Context) {
					res2 = w.append.Execute(ctx, map[string]any{"path": link, "content": "via-link-2486\n"})
				},
			)
			fileOrderAssertTwoAppends(t, realTarget, "via-real-2486\n", "via-link-2486\n", res1, res2)
			info, lerr := os.Lstat(link)
			require.NoError(t, lerr, "the alias path must still exist")
			assert.NotZero(t, info.Mode()&os.ModeSymlink, "writing through a relative leaf link keeps the link (CA ruling 5); mode=%v", info.Mode())
			dest, rerr := os.Readlink(link)
			require.NoError(t, rerr, "the link must remain readable as a link")
			assert.Equal(t, filepath.Base(realTarget), dest, "the link target must stay unchanged")
		}
	})

	t.Run("mac case and unicode key forms keep both changes", func(t *testing.T) {
		w := newFileOrderWorld(t)
		// Case forms: on a case-insensitive file system both names are one
		// file; on a case-sensitive one they are two files sharing a lowered
		// lock key, which may only delay the other change.
		caseFile := filepath.Join(w.work, "CaseAlias-2486.txt")
		require.NoError(t, os.WriteFile(caseFile, []byte(fileOrderAppendBase()), 0o600))
		caseAlias := filepath.Join(w.work, "casealias-2486.txt")
		caseSameFile := false
		if info1, err1 := os.Stat(caseFile); err1 == nil {
			if info2, err2 := os.Stat(caseAlias); err2 == nil {
				caseSameFile = os.SameFile(info1, info2)
			}
		}
		if caseSameFile {
			var res1, res2 *ToolResult
			fileOrderRunTwo(t, "case alias same file", w.ctx,
				func(ctx context.Context) {
					res1 = w.append.Execute(ctx, map[string]any{"path": caseFile, "content": "case-upper-2486\n"})
				},
				func(ctx context.Context) {
					res2 = w.append.Execute(ctx, map[string]any{"path": caseAlias, "content": "case-lower-2486\n"})
				},
			)
			fileOrderAssertTwoAppends(t, caseFile, "case-upper-2486\n", "case-lower-2486\n", res1, res2)
		} else {
			require.NoError(t, os.WriteFile(caseAlias, []byte("lower-base-2486\n"), 0o600))
			var res1, res2 *ToolResult
			fileOrderRunTwo(t, "case distinct files", w.ctx,
				func(ctx context.Context) {
					res1 = w.append.Execute(ctx, map[string]any{"path": caseFile, "content": "upper-own-2486\n"})
				},
				func(ctx context.Context) {
					res2 = w.append.Execute(ctx, map[string]any{"path": caseAlias, "content": "lower-own-2486\n"})
				},
			)
			require.Falsef(t, res1.IsError, "upper helper failed: %s", res1.ForLLM)
			require.Falsef(t, res2.IsError, "lower helper failed: %s", res2.ForLLM)
			upper, err := os.ReadFile(caseFile)
			require.NoError(t, err)
			lower, err := os.ReadFile(caseAlias)
			require.NoError(t, err)
			assert.True(t, strings.HasSuffix(string(upper), "upper-own-2486\n"), "upper file must keep its own change: %q", string(upper))
			assert.True(t, strings.HasSuffix(string(lower), "lower-own-2486\n"), "lower file must keep its own change: %q", string(lower))
			assert.NotContains(t, string(upper), "lower-own-2486", "a different file must not receive the other helper's line")
			assert.NotContains(t, string(lower), "upper-own-2486", "a different file must not receive the other helper's line")
		}

		// Unicode forms: NFC and NFD spellings of the same name. On a
		// normalising file system they are one file; elsewhere they are two.
		nfc := filepath.Join(w.work, "Caf\u00e9-2486.txt")
		nfd := filepath.Join(w.work, "Cafe\u0301-2486.txt")
		require.NoError(t, os.WriteFile(nfc, []byte(fileOrderAppendBase()), 0o600))
		uniSameFile := false
		if info1, err1 := os.Stat(nfc); err1 == nil {
			if info2, err2 := os.Stat(nfd); err2 == nil {
				uniSameFile = os.SameFile(info1, info2)
			}
		}
		if uniSameFile {
			var res1, res2 *ToolResult
			fileOrderRunTwo(t, "unicode alias same file", w.ctx,
				func(ctx context.Context) {
					res1 = w.append.Execute(ctx, map[string]any{"path": nfc, "content": "unicode-nfc-2486\n"})
				},
				func(ctx context.Context) {
					res2 = w.append.Execute(ctx, map[string]any{"path": nfd, "content": "unicode-nfd-2486\n"})
				},
			)
			fileOrderAssertTwoAppends(t, nfc, "unicode-nfc-2486\n", "unicode-nfd-2486\n", res1, res2)
		} else {
			require.NoError(t, os.WriteFile(nfd, []byte("nfd-base-2486\n"), 0o600))
			var res1, res2 *ToolResult
			fileOrderRunTwo(t, "unicode distinct files", w.ctx,
				func(ctx context.Context) {
					res1 = w.append.Execute(ctx, map[string]any{"path": nfc, "content": "nfc-own-2486\n"})
				},
				func(ctx context.Context) {
					res2 = w.append.Execute(ctx, map[string]any{"path": nfd, "content": "nfd-own-2486\n"})
				},
			)
			require.Falsef(t, res1.IsError, "NFC helper failed: %s", res1.ForLLM)
			require.Falsef(t, res2.IsError, "NFD helper failed: %s", res2.ForLLM)
			nfcData, err := os.ReadFile(nfc)
			require.NoError(t, err)
			nfdData, err := os.ReadFile(nfd)
			require.NoError(t, err)
			assert.True(t, strings.HasSuffix(string(nfcData), "nfc-own-2486\n"), "NFC file keeps its own change")
			assert.True(t, strings.HasSuffix(string(nfdData), "nfd-own-2486\n"), "NFD file keeps its own change")
		}
		_ = runtime.GOOS // the probe above decides case/Unicode equality by the real file system
	})

	// The production-lock collision proof (same stripe via FilePathKey, observed
	// waiter, both files) lives in TestFileToolOrder_CollisionBindsProductionLock
	// in the s1seams test file.

}

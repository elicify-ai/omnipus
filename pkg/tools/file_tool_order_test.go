//go:build !windows

package tools

// B4 (#2486): two helpers changing one file keep both changes, and path
// identity rules (symlink, case/Unicode, stripe collision, overwrite off) are
// respected. Expected values come from docs/internal/specs/2486-tool-calls-
// together.md, "Files and notes" and BDD row B4.

import (
	"context"
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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

// fileOrderRunTwo releases two real helpers together and waits for both.
func fileOrderRunTwo(first, second func()) {
	start := make(chan struct{})
	var ready, done sync.WaitGroup
	ready.Add(2)
	done.Add(2)
	for _, fn := range []func(){first, second} {
		go func(fn func()) {
			defer done.Done()
			ready.Done()
			<-start
			fn()
		}(fn)
	}
	ready.Wait()
	close(start)
	done.Wait()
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
			fileOrderRunTwo(
				func() {
					res1 = w.append.Execute(w.ctx, map[string]any{"path": target, "content": "helper-A-2486\n"})
				},
				func() {
					res2 = w.append.Execute(w.ctx, map[string]any{"path": target, "content": "helper-B-2486\n"})
				},
			)
			fileOrderAssertTwoAppends(t, target, "helper-A-2486\n", "helper-B-2486\n", res1, res2)
		}
	})

	t.Run("missing leaf overwrite off allows exactly one helper", func(t *testing.T) {
		w := newFileOrderWorld(t)
		const rounds = 32
		bad := 0
		for round := 0; round < rounds; round++ {
			target := filepath.Join(w.work, fmt.Sprintf("new-leaf-%d-2486.txt", round))
			const contentA, contentB = "writer-A-2486\n", "writer-B-2486\n"
			var res1, res2 *ToolResult
			fileOrderRunTwo(
				func() {
					res1 = w.write.Execute(w.ctx, map[string]any{"path": target, "content": contentA, "overwrite": false})
				},
				func() {
					res2 = w.write.Execute(w.ctx, map[string]any{"path": target, "content": contentB, "overwrite": false})
				},
			)
			succeeded := 0
			if res1 != nil && !res1.IsError {
				succeeded++
			}
			if res2 != nil && !res2.IsError {
				succeeded++
			}
			if succeeded != 1 {
				bad++
				continue
			}
			got, err := os.ReadFile(target)
			require.NoError(t, err)
			if string(got) != contentA && string(got) != contentB {
				t.Fatalf("overwrite off new file must hold the single winner's content; got %q", string(got))
			}
		}
		assert.Zero(t, bad, "write_file with overwrite off: on a new path exactly one of two helpers must succeed (spec B4 and Files and notes: the overwrite check is under the same path key); %d of %d rounds had a different count", bad, rounds)
	})

	t.Run("overwrite true on an existing file keeps one complete write", func(t *testing.T) {
		w := newFileOrderWorld(t)
		const rounds = 4
		for round := 0; round < rounds; round++ {
			target := filepath.Join(w.work, fmt.Sprintf("overwrite-true-%d-2486.txt", round))
			require.NoError(t, os.WriteFile(target, []byte("old-2486\n"), 0o600))
			const contentA, contentB = "overwrite-A-2486\n", "overwrite-B-2486\n"
			var res1, res2 *ToolResult
			fileOrderRunTwo(
				func() {
					res1 = w.write.Execute(w.ctx, map[string]any{"path": target, "content": contentA, "overwrite": true})
				},
				func() {
					res2 = w.write.Execute(w.ctx, map[string]any{"path": target, "content": contentB, "overwrite": true})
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
			fileOrderRunTwo(
				func() {
					res1 = w.append.Execute(w.ctx, map[string]any{"path": realTarget, "content": "via-real-2486\n"})
				},
				func() {
					res2 = w.append.Execute(w.ctx, map[string]any{"path": link, "content": "via-link-2486\n"})
				},
			)
			fileOrderAssertTwoAppends(t, realTarget, "via-real-2486\n", "via-link-2486\n", res1, res2)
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
			fileOrderRunTwo(
				func() {
					res1 = w.append.Execute(w.ctx, map[string]any{"path": caseFile, "content": "case-upper-2486\n"})
				},
				func() {
					res2 = w.append.Execute(w.ctx, map[string]any{"path": caseAlias, "content": "case-lower-2486\n"})
				},
			)
			fileOrderAssertTwoAppends(t, caseFile, "case-upper-2486\n", "case-lower-2486\n", res1, res2)
		} else {
			require.NoError(t, os.WriteFile(caseAlias, []byte("lower-base-2486\n"), 0o600))
			var res1, res2 *ToolResult
			fileOrderRunTwo(
				func() {
					res1 = w.append.Execute(w.ctx, map[string]any{"path": caseFile, "content": "upper-own-2486\n"})
				},
				func() {
					res2 = w.append.Execute(w.ctx, map[string]any{"path": caseAlias, "content": "lower-own-2486\n"})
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
			fileOrderRunTwo(
				func() {
					res1 = w.append.Execute(w.ctx, map[string]any{"path": nfc, "content": "unicode-nfc-2486\n"})
				},
				func() {
					res2 = w.append.Execute(w.ctx, map[string]any{"path": nfd, "content": "unicode-nfd-2486\n"})
				},
			)
			fileOrderAssertTwoAppends(t, nfc, "unicode-nfc-2486\n", "unicode-nfd-2486\n", res1, res2)
		} else {
			require.NoError(t, os.WriteFile(nfd, []byte("nfd-base-2486\n"), 0o600))
			var res1, res2 *ToolResult
			fileOrderRunTwo(
				func() {
					res1 = w.append.Execute(w.ctx, map[string]any{"path": nfc, "content": "nfc-own-2486\n"})
				},
				func() {
					res2 = w.append.Execute(w.ctx, map[string]any{"path": nfd, "content": "nfd-own-2486\n"})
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

	t.Run("stripe collision only delays the other change", func(t *testing.T) {
		w := newFileOrderWorld(t)
		realWork := fileOrderRealPath(t, w.work)
		shard := func(name string) uint32 {
			h := fnv.New32a()
			_, _ = h.Write([]byte(strings.ToLower(filepath.Join(realWork, name))))
			return h.Sum32() % 64
		}
		first := "collide-first-2486.txt"
		want := shard(first)
		second := ""
		for i := 0; i < 10000; i++ {
			name := fmt.Sprintf("collide-candidate-%d-2486.txt", i)
			if shard(name) == want {
				second = name
				break
			}
		}
		require.NotEmpty(t, second, "SETUP: two distinct paths must share one of the 64 stripes")
		firstPath := filepath.Join(w.work, first)
		secondPath := filepath.Join(w.work, second)
		require.NoError(t, os.WriteFile(firstPath, []byte("first-base-2486\n"), 0o600))
		require.NoError(t, os.WriteFile(secondPath, []byte("second-base-2486\n"), 0o600))
		var res1, res2 *ToolResult
		fileOrderRunTwo(
			func() {
				res1 = w.append.Execute(w.ctx, map[string]any{"path": firstPath, "content": "first-own-2486\n"})
			},
			func() {
				res2 = w.append.Execute(w.ctx, map[string]any{"path": secondPath, "content": "second-own-2486\n"})
			},
		)
		require.Falsef(t, res1.IsError, "first file append failed: %s", res1.ForLLM)
		require.Falsef(t, res2.IsError, "second file append failed: %s", res2.ForLLM)
		got1, err := os.ReadFile(firstPath)
		require.NoError(t, err)
		got2, err := os.ReadFile(secondPath)
		require.NoError(t, err)
		assert.Equal(t, "first-base-2486\nfirst-own-2486\n", string(got1))
		assert.Equal(t, "second-base-2486\nsecond-own-2486\n", string(got2))
	})
}

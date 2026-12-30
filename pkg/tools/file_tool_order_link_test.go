//go:build !windows

package tools

// CA ruling 30 Dec 2026, changing a file through a link (point 5, plus the
// point-2 card/question case). Expected values come from that ruling and the
// #2486 spec's "Files and notes" rule: a change through a relative leaf link
// goes into the real file and keeps the link; the real path is authorized for
// writing again with every check; a harmless link name never skips a question
// the real file would cause, and the card names the real file.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/media"
)

// TestFileToolOrder_LinkWriteKeepsLinkAndBothChanges makes one change through
// a relative leaf link and one direct change to the real file while both run
// together. Both changes survive and the link is still a link to the same
// target.
func TestFileToolOrder_LinkWriteKeepsLinkAndBothChanges(t *testing.T) {
	w := newFileOrderWorld(t)
	const base = fileOrderAppendBase()
	realTarget := filepath.Join(w.work, "link-kept-real-2486.txt")
	require.NoError(t, os.WriteFile(realTarget, []byte(base), 0o600))
	link := filepath.Join(w.work, "link-kept-alias-2486.txt")
	require.NoError(t, os.Symlink(filepath.Base(realTarget), link))

	var viaLink, direct *ToolResult
	fileOrderRunTwo(t, "link and direct change", w.ctx,
		func(ctx context.Context) {
			viaLink = w.append.Execute(ctx, map[string]any{"path": link, "content": "through-link-2486\n"})
		},
		func(ctx context.Context) {
			direct = w.append.Execute(ctx, map[string]any{"path": realTarget, "content": "direct-real-2486\n"})
		},
	)
	fileOrderAssertTwoAppends(t, realTarget, "through-link-2486\n", "direct-real-2486\n", viaLink, direct)

	info, err := os.Lstat(link)
	require.NoError(t, err, "the link path must still exist after the change")
	assert.NotZero(t, info.Mode()&os.ModeSymlink,
		"changing a file through a relative leaf link keeps the link (CA ruling 5); mode=%v", info.Mode())
	dest, err := os.Readlink(link)
	require.NoError(t, err, "the link remains readable as a link")
	assert.Equal(t, filepath.Base(realTarget), dest, "the link points to the same real file it named before")
	targetInfo, err := os.Lstat(realTarget)
	require.NoError(t, err, "the real file still exists")
	assert.Zero(t, targetInfo.Mode()&os.ModeSymlink, "the real target is the regular file that received both changes")
}

// TestFileToolOrder_LinkToProtectedReadOnlyOutsideRefused links a harmless
// workspace name to a protected file, to a read-only folder, and to a file
// outside the workspace. Every write, edit and append through those links is
// refused and changes neither the target nor the link.
func TestFileToolOrder_LinkToProtectedReadOnlyOutsideRefused(t *testing.T) {
	type linkCase struct {
		name string
		// setup creates the target outside the work dir, returns its absolute
		// path, its initial content and the context additions for the call.
		setup func(t *testing.T, w *fileOrderWorld) (target string, original string, runCtx context.Context)
	}
	cases := []linkCase{
		{
			name: "protected agent metadata file",
			setup: func(t *testing.T, w *fileOrderWorld) (string, string, context.Context) {
				target := filepath.Join(w.home, "agents", "fo-agent", "SOUL.md")
				require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o700))
				const original = "original soul-2486\n"
				require.NoError(t, os.WriteFile(target, []byte(original), 0o600))
				return target, original, w.ctx
			},
		},
		{
			name: "read-only folder (session uploads)",
			setup: func(t *testing.T, w *fileOrderWorld) (string, string, context.Context) {
				const sessionID = "sess-ro-link-2486"
				dir, ok := media.SessionUploadsDir(sessionID)
				require.True(t, ok, "SETUP: session uploads dir must resolve")
				require.NoError(t, os.MkdirAll(dir, 0o700))
				target := filepath.Join(dir, "upload-2486.txt")
				const original = "original upload-2486\n"
				require.NoError(t, os.WriteFile(target, []byte(original), 0o600))
				return target, original, WithTranscriptSessionID(w.ctx, sessionID)
			},
		},
		{
			name: "outside the workspace",
			setup: func(t *testing.T, w *fileOrderWorld) (string, string, context.Context) {
				target := filepath.Join(t.TempDir(), "outside-2486.txt")
				const original = "original outside-2486\n"
				require.NoError(t, os.WriteFile(target, []byte(original), 0o600))
				return target, original, w.ctx
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newFileOrderWorld(t)
			target, original, runCtx := tc.setup(t, w)
			link := filepath.Join(w.work, "harmless-link-2486.txt")
			rel, err := filepath.Rel(w.work, target)
			require.NoError(t, err, "SETUP: relative path from the work dir to the link target")
			require.NoError(t, os.Symlink(rel, link))

			ops := []struct {
				name string
				run  func() *ToolResult
			}{
				{"write_file", func() *ToolResult {
					return w.write.Execute(runCtx, map[string]any{
						"path": link, "content": "changed-2486\n", "overwrite": true,
					})
				}},
				{"edit_file", func() *ToolResult {
					return w.edit.Execute(runCtx, map[string]any{
						"path": link, "old_text": "original", "new_text": "changed",
					})
				}},
				{"append_file", func() *ToolResult {
					return w.append.Execute(runCtx, map[string]any{
						"path": link, "content": "appended-2486\n",
					})
				}},
			}
			for _, op := range ops {
				res := op.run()
				require.NotNil(t, res)
				require.Truef(t, res.IsError, "%s through a link to %s must be refused; got: %s", op.name, tc.name, res.ForLLM)
				got, readErr := os.ReadFile(target)
				require.NoErrorf(t, readErr, "%s: the link target must still exist", op.name)
				assert.Equal(t, original, string(got), "%s must not change the target", op.name)
				info, lerr := os.Lstat(link)
				require.NoError(t, lerr, "%s: the link must still exist", op.name)
				assert.NotZero(t, info.Mode()&os.ModeSymlink, "%s: the link must remain a link", op.name)
				dest, rerr := os.Readlink(link)
				require.NoError(t, rerr)
				assert.Equal(t, rel, dest, "%s: the link target must not change", op.name)
			}
		})
	}
}

// TestFileToolOrder_HarmlessLinkNameAsksSameAndCardNamesRealFile checks CA
// ruling point 2. A real file inside the installed skill folder causes an Auto
// question; a harmless link name in the workspace to that same file must cause
// the same question (same class and real path in the reason), and the card's
// prepared display arguments must name the real file.
func TestFileToolOrder_HarmlessLinkNameAsksSameAndCardNamesRealFile(t *testing.T) {
	w := newFileOrderWorld(t)
	realTarget := filepath.Join(w.home, "skills", "demo-2486", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(realTarget), 0o700))
	require.NoError(t, os.WriteFile(realTarget, []byte("original skill instructions 2486\n"), 0o600))
	link := filepath.Join(w.work, "innocent-name-2486.md")
	rel, err := filepath.Rel(w.work, realTarget)
	require.NoError(t, err, "SETUP: relative path from the work dir to the real file")
	require.NoError(t, os.Symlink(rel, link))

	// Control: an ordinary workspace file runs under Auto, so a constant
	// "asks" implementation cannot pass this test.
	inside := filepath.Join(w.work, "ordinary-2486.txt")
	insideVerdict := w.write.AutoApproveVerdict(w.ctx, map[string]any{"path": inside, "content": "x"})
	require.Truef(t, insideVerdict.Run, "control: an ordinary workspace file runs under Auto; got %+v", insideVerdict)

	direct := w.write.AutoApproveVerdict(w.ctx, map[string]any{"path": realTarget, "content": "x"})
	linked := w.write.AutoApproveVerdict(w.ctx, map[string]any{"path": link, "content": "x"})
	assert.Falsef(t, direct.Run, "the real skill file must cause an Auto question; got %+v", direct)
	assert.Falsef(t, linked.Run, "a harmless link name to the real skill file must not skip the question the real file causes; got %+v", linked)
	assert.Equal(t, AutoVerdictClassAsks, linked.Class, "the link verdict is an asks question")
	assert.Equal(t, direct.Class, linked.Class, "the link causes the same class of question as the real path")
	assert.Equal(t, direct.Reason, linked.Reason,
		"the question names the same real path and reason for the link and for the real path")
	assert.Contains(t, linked.Reason, fileOrderRealPath(t, realTarget),
		"the question reason names the real file, not only the harmless link name")

	prep, ok := any(w.write).(ApprovalPreparer)
	if !ok {
		t.Fatalf("BLOCKED: WriteFileTool does not implement ApprovalPreparer to put the real path on the card — required by CA ruling point 2")
	}
	args := map[string]any{"path": link, "content": "changed-2486\n", "overwrite": true}
	facts, pin, refusal := prep.PrepareForApproval(w.ctx, args)
	require.Nilf(t, refusal, "the card preparation must not refuse the question; got: %v", refusal)
	require.NotNil(t, pin, "the prepared card pins the authorized destination it checked")
	wantReal := fileOrderRealPath(t, realTarget)
	require.Contains(t, facts, "path", "the card facts include the real path field")
	assert.Equal(t, wantReal, facts["path"], "the card facts name the real file")
	shown := ApprovalDisplayArguments(WithApprovalFacts(args, facts))
	assert.Equal(t, wantReal, shown["path"], "the card's display arguments name the real file, not only the harmless link name")
	assert.NotEqual(t, link, shown["path"], "the card never shows only the harmless link path where the real file would cause the question")
}

// fileOrderLinkScenario is one link layout under the workspace work dir.
type fileOrderLinkScenario struct {
	name     string
	setup    func(t *testing.T, w *fileOrderWorld) (target string, original string, toolPath string, links map[string]string, decoy string, decoyOriginal string)
	absolute bool
}

func fileOrderLinkFolderScenario(withDecoy bool) func(t *testing.T, w *fileOrderWorld) (string, string, string, map[string]string, string, string) {
	return func(t *testing.T, w *fileOrderWorld) (string, string, string, map[string]string, string, string) {
		t.Helper()
		require.NoError(t, os.MkdirAll(filepath.Join(w.work, "releases", "v2"), 0o700))
		target := filepath.Join(w.work, "releases", "changelog.md")
		const original = "original content 2486\n"
		require.NoError(t, os.WriteFile(target, []byte(original), 0o600))
		require.NoError(t, os.Symlink("releases/v2", filepath.Join(w.work, "current")),
			"SETUP: folder link current -> releases/v2")
		require.NoError(t, os.Symlink("../changelog.md", filepath.Join(w.work, "releases", "v2", "notes-link")),
			"SETUP: releases/v2/notes-link -> ../changelog.md")
		links := map[string]string{
			"current": "releases/v2",
			filepath.Join("releases", "v2", "notes-link"): "../changelog.md",
		}
		decoy := ""
		decoyOriginal := ""
		if withDecoy {
			decoy = filepath.Join(w.work, "changelog.md")
			decoyOriginal = "decoy main changelog 2486\n"
			require.NoError(t, os.WriteFile(decoy, []byte(decoyOriginal), 0o600),
				"SETUP: different changelog.md in the workspace main folder")
		}
		return target, original, filepath.Join("current", "notes-link"), links, decoy, decoyOriginal
	}
}

func fileOrderLinkChainSameFolderScenario(t *testing.T, w *fileOrderWorld) (string, string, string, map[string]string, string, string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(w.work, "links"), 0o700))
	target := filepath.Join(w.work, "links", "real-2486.txt")
	const original = "original content 2486\n"
	require.NoError(t, os.WriteFile(target, []byte(original), 0o600))
	require.NoError(t, os.Symlink("b-2486", filepath.Join(w.work, "links", "a-2486")),
		"SETUP: links/a -> b")
	require.NoError(t, os.Symlink("real-2486.txt", filepath.Join(w.work, "links", "b-2486")),
		"SETUP: links/b -> real")
	links := map[string]string{
		filepath.Join("links", "a-2486"): "b-2486",
		filepath.Join("links", "b-2486"): "real-2486.txt",
	}
	return target, original, filepath.Join("links", "a-2486"), links, "", ""
}

func fileOrderLinkChainAcrossFoldersScenario(t *testing.T, w *fileOrderWorld) (string, string, string, map[string]string, string, string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(w.work, "linksA"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(w.work, "linksB"), 0o700))
	target := filepath.Join(w.work, "chain-real-2486.txt")
	const original = "original content 2486\n"
	require.NoError(t, os.WriteFile(target, []byte(original), 0o600))
	require.NoError(t, os.Symlink(filepath.Join("..", "linksB", "b-2486"), filepath.Join(w.work, "linksA", "a-2486")),
		"SETUP: linksA/a -> ../linksB/b")
	require.NoError(t, os.Symlink(filepath.Join("..", "chain-real-2486.txt"), filepath.Join(w.work, "linksB", "b-2486")),
		"SETUP: linksB/b -> ../chain-real")
	links := map[string]string{
		filepath.Join("linksA", "a-2486"): filepath.Join("..", "linksB", "b-2486"),
		filepath.Join("linksB", "b-2486"): filepath.Join("..", "chain-real-2486.txt"),
	}
	return target, original, filepath.Join("linksA", "a-2486"), links, "", ""
}

func fileOrderLinkChainThroughLinkedFolderScenario(t *testing.T, w *fileOrderWorld) (string, string, string, map[string]string, string, string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(w.work, "real-dir"), 0o700))
	target := filepath.Join(w.work, "folder-real-2486.txt")
	const original = "original content 2486\n"
	require.NoError(t, os.WriteFile(target, []byte(original), 0o600))
	require.NoError(t, os.Symlink(filepath.Join("..", "folder-real-2486.txt"), filepath.Join(w.work, "real-dir", "file-link-2486")),
		"SETUP: real-dir/file-link -> ../folder-real")
	require.NoError(t, os.Symlink("real-dir", filepath.Join(w.work, "folder-link-2486")),
		"SETUP: folder-link -> real-dir")
	links := map[string]string{
		"folder-link-2486":                          "real-dir",
		filepath.Join("real-dir", "file-link-2486"): filepath.Join("..", "folder-real-2486.txt"),
	}
	return target, original, filepath.Join("folder-link-2486", "file-link-2486"), links, "", ""
}

type fileOrderLinkOp struct {
	name string
	run  func(w *fileOrderWorld, ctx context.Context, toolPath string) *ToolResult
	want func(original string) string
}

func fileOrderLinkOps() []fileOrderLinkOp {
	return []fileOrderLinkOp{
		{
			name: "write_file overwrite",
			run: func(w *fileOrderWorld, ctx context.Context, toolPath string) *ToolResult {
				return w.write.Execute(ctx, map[string]any{
					"path": toolPath, "content": "written-through-link-2486\n", "overwrite": true,
				})
			},
			want: func(string) string { return "written-through-link-2486\n" },
		},
		{
			name: "edit_file",
			run: func(w *fileOrderWorld, ctx context.Context, toolPath string) *ToolResult {
				return w.edit.Execute(ctx, map[string]any{
					"path": toolPath, "old_text": "original", "new_text": "edited-through-link-2486",
				})
			},
			want: func(original string) string {
				return strings.Replace(original, "original", "edited-through-link-2486", 1)
			},
		},
		{
			name: "append_file",
			run: func(w *fileOrderWorld, ctx context.Context, toolPath string) *ToolResult {
				return w.append.Execute(ctx, map[string]any{"path": toolPath, "content": "appended-through-link-2486\n"})
			},
			want: func(original string) string { return original + "appended-through-link-2486\n" },
		},
	}
}

func fileOrderAssertLinksStay(t *testing.T, w *fileOrderWorld, links map[string]string, label string) {
	t.Helper()
	for rel, wantDest := range links {
		full := filepath.Join(w.work, rel)
		info, err := os.Lstat(full)
		require.NoErrorf(t, err, "%s: link %s must still exist", label, rel)
		require.NotZerof(t, info.Mode()&os.ModeSymlink, "%s: %s must still be a link, mode=%v", label, rel, info.Mode())
		dest, err := os.Readlink(full)
		require.NoErrorf(t, err, "%s: read link %s", label, rel)
		assert.Equalf(t, wantDest, dest, "%s: %s must keep pointing at the same place", label, rel)
	}
}

// TestFileToolOrder_LinkFolderAndChainsKeepLinks covers the CA ruling point 1
// and 5 link layouts: a folder link with .., a different changelog.md in the
// main folder, a chain of two links in one folder and across folders, and a
// chain through a linked folder. For write_file (overwrite), edit_file and
// append_file, the change goes into the real file and every link stays a link.
func TestFileToolOrder_LinkFolderAndChainsKeepLinks(t *testing.T) {
	scenarios := []fileOrderLinkScenario{
		{name: "folder link and step into real folder (relative path)", setup: fileOrderLinkFolderScenario(false)},
		{name: "folder link and step into real folder (absolute path)", setup: fileOrderLinkFolderScenario(false), absolute: true},
		{name: "folder link with different changelog in main folder", setup: fileOrderLinkFolderScenario(true)},
		{name: "chain of two links in one folder", setup: fileOrderLinkChainSameFolderScenario},
		{name: "chain of two links across folders", setup: fileOrderLinkChainAcrossFoldersScenario},
		{name: "chain through a linked folder", setup: fileOrderLinkChainThroughLinkedFolderScenario},
	}
	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			for _, op := range fileOrderLinkOps() {
				t.Run(op.name, func(t *testing.T) {
					w := newFileOrderWorld(t)
					target, original, toolPath, links, decoy, decoyOriginal := sc.setup(t, w)
					if sc.absolute {
						toolPath = filepath.Join(w.work, toolPath)
					}
					res := op.run(w, w.ctx, toolPath)
					require.NotNil(t, res)
					require.Falsef(t, res.IsError, "%s through %s must succeed; got: %s", op.name, sc.name, res.ForLLM)
					got, err := os.ReadFile(target)
					require.NoErrorf(t, err, "%s: the real target must exist and be readable", op.name)
					assert.Equalf(t, op.want(original), string(got), "%s through %s must change the real file", op.name, sc.name)
					fileOrderAssertLinksStay(t, w, links, op.name)
					if decoy != "" {
						gotDecoy, err := os.ReadFile(decoy)
						require.NoErrorf(t, err, "%s: the other changelog must stay readable", op.name)
						assert.Equalf(t, decoyOriginal, string(gotDecoy),
							"%s through %s must not change the different changelog.md in the main folder", op.name, sc.name)
					}
				})
			}
		})
	}
}

// TestFileToolOrder_MutualLinksRefused covers two links that point at each
// other: every change is refused, does not hang, and both links stay links.
func TestFileToolOrder_MutualLinksRefused(t *testing.T) {
	for _, op := range fileOrderLinkOps() {
		t.Run(op.name, func(t *testing.T) {
			w := newFileOrderWorld(t)
			linkA := filepath.Join(w.work, "loop-a-2486")
			linkB := filepath.Join(w.work, "loop-b-2486")
			require.NoError(t, os.Symlink("loop-b-2486", linkA), "SETUP: loop-a -> loop-b")
			require.NoError(t, os.Symlink("loop-a-2486", linkB), "SETUP: loop-b -> loop-a")
			links := map[string]string{"loop-a-2486": "loop-b-2486", "loop-b-2486": "loop-a-2486"}

			ctx, cancel := context.WithTimeout(w.ctx, 10*time.Second)
			defer cancel()
			result := make(chan *ToolResult, 1)
			go func() { result <- op.run(w, ctx, filepath.Join("loop-a-2486")) }()
			select {
			case res := <-result:
				require.NotNil(t, res)
				require.Truef(t, res.IsError, "%s through mutually pointing links must be refused; got: %s", op.name, res.ForLLM)
			case <-time.After(10 * time.Second):
				t.Fatalf("%s through mutually pointing links did not return within 10s (must refuse, not hang)", op.name)
			}
			fileOrderAssertLinksStay(t, w, links, op.name)
		})
	}
}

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
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/media"
)

// TestFileToolOrder_LinkWriteKeepsLinkAndBothChanges makes one change through
// a relative leaf link and one direct change to the real file while both run
// together. Both changes survive and the link is still a link to the same
// target.
func TestFileToolOrder_LinkWriteKeepsLinkAndBothChanges(t *testing.T) {
	w := newFileOrderWorld(t)
	base := fileOrderAppendBase()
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
// prepared display arguments must name the real file. The agent record makes
// the turn's skill authority real, so the skill path is authorized for
// inspection rather than refused as a carved-out path.
func TestFileToolOrder_HarmlessLinkNameAsksSameAndCardNamesRealFile(t *testing.T) {
	w := newFileOrderWorld(t)
	_, err := agentstore.New(w.home).CreateState("fo-agent", &config.AgentConfig{
		ID: "fo-agent", Name: "File Order Agent 2486", Type: "Main",
	}, "soul 2486")
	require.NoError(t, err, "SETUP: create the acting agent's record so the skill folder is readable for its turn")
	realTarget := filepath.Join(w.home, "skills", "demo-2486", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(realTarget), 0o700))
	require.NoError(t, os.WriteFile(realTarget, []byte("original skill instructions 2486\n"), 0o600))
	link := filepath.Join(w.work, "innocent-name-2486.md")
	rel, err := filepath.Rel(w.work, realTarget)
	require.NoError(t, err, "SETUP: relative path from the work dir to the real file")
	require.NoError(t, os.Symlink(rel, link))
	wantReal := fileOrderRealPath(t, realTarget)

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
	assert.Contains(t, direct.Reason, wantReal, "the real path's question names the real file")
	assert.Contains(t, linked.Reason, wantReal, "the link's question names the real file, not only the harmless link name")

	prep, ok := any(w.write).(ApprovalPreparer)
	if !ok {
		t.Fatalf("BLOCKED: WriteFileTool does not implement ApprovalPreparer to put the real path on the card — required by CA ruling point 2")
	}
	args := map[string]any{"path": link, "content": "changed-2486\n", "overwrite": true}
	facts, pin, refusal := prep.PrepareForApproval(w.ctx, args)
	require.Nilf(t, refusal, "the card preparation must not refuse the question; got: %v", refusal)
	require.NotNil(t, pin, "the prepared card pins the authorized destination it checked")
	require.Contains(t, facts, "path", "the card facts include the real path field")
	assert.Equal(t, wantReal, facts["path"], "the card facts name the real file")
	shown := ApprovalDisplayArguments(WithApprovalFacts(args, facts))
	assert.Equal(t, wantReal, shown["path"], "the card's display arguments name the real file, not only the harmless link name")
	assert.NotEqual(t, link, shown["path"], "the card never shows only the harmless link path where the real file would cause the question")
}

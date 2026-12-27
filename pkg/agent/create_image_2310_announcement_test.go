package agent

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/media"
	medialibrary "github.com/elicify-ai/omnipus/pkg/media/library"
	"github.com/elicify-ai/omnipus/pkg/media/mediatest"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// T-32 (S-11/S-12, ADR D5): inspect the text the model actually receives, not
// the helper's return in isolation. The chat provider is the only stand-in.
func TestImage2310LibraryAttachmentAnnouncesOnlyReadablePath(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	peer := &scriptChatProvider{fallback: "seen"}
	loop, _ := newChatTargetAskUserLoop(t, peer)
	// Like a booted gateway, give the real PDF presenter a loaded model list.
	// Read only the embedded snapshot so the test cannot make a live catalog call.
	capabilities, err := catalog.NewCatalog(catalog.EmbeddedSnapshot)
	require.NoError(t, err, "fixture: load the embedded model list")
	loop.SetCapabilityCatalog(capabilities)
	inst, ok := loop.GetRegistry().GetAgent("mia")
	require.True(t, ok, "fixture: Mia is registered")
	const own = testHarnessWorkspaceMembershipID
	const other = "image-2310-other"
	ownLib, err := medialibrary.New(home, own)
	require.NoError(t, err)
	otherLib, err := medialibrary.New(home, other)
	require.NoError(t, err)
	store := mediatest.NewFileMediaStore(t)
	store.SetWorkspaceLibraryProvider(func(id string) (media.WorkspaceLibraryResolver, error) {
		switch id {
		case own:
			return ownLib, nil
		case other:
			return otherLib, nil
		default:
			return nil, os.ErrNotExist
		}
	})
	loop.SetMediaStore(store)
	work := filepath.Join(home, "workspaces", own, "work")
	png := mustEncodeTestPNG(t, 8, 8)
	const pdfText = "Lighthouse on the harbour"
	cases := []struct {
		name, path, mime string
		data             []byte
	}{
		{"picture", "images/boat.png", "image/png", png},
		{"PDF", "documents/offer.pdf", "application/pdf", makeSyntheticPDF(t, true, pdfText)},
	}

	run := func(t *testing.T, ctx context.Context, channel, ref string) providers.Message {
		t.Helper()
		sessions := loop.GetSessionStore()
		chat, err := sessions.NewSession(session.SessionTypeChat, channel, inst.ID)
		require.NoError(t, err)
		ws := own
		require.NoError(t, sessions.SetMeta(chat.ID, session.MetaPatch{WorkspaceID: &ws}))
		before := peer.callCount()
		const prompt = "Please look at the attachment."
		answer, err := loop.runAgentLoop(ctx, inst, processOptions{
			SessionKey: chat.ID, TranscriptSessionID: chat.ID, TranscriptStore: sessions,
			ChatID: chat.ID, Channel: channel, WorkspaceID: own, UserMessage: prompt,
			Media: []string{ref},
		})
		require.NoError(t, err, "fixture: real turn must reach the scripted model")
		require.Equal(t, "seen", answer)
		require.Equal(t, before+1, peer.callCount(), "exactly one model request for this turn")
		messages, ok := peer.lastMessages(before + 1)
		require.True(t, ok)
		for i := len(messages) - 1; i >= 0; i-- {
			if m := messages[i]; m.Role == "user" && strings.Contains(m.Content, prompt) {
				return m
			}
		}
		t.Fatal("model request does not contain the attachment's user message")
		return providers.Message{}
	}
	read := tools.NewReadFileTool(inst.Home, true, tools.MaxReadFileSize)
	readCtx := tools.WithTurnWorkspaceDir(tools.WithWorkspaceID(tools.WithAgentID(context.Background(), inst.ID), own), work)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := filepath.Base(tc.path)
			// Real upload through the workspace media library. Reproduce the web
			// upload handler's durable association and staged file at the agent boundary.
			upload := ".library/upload-" + base
			image2310WriteAttachment(t, work, upload, tc.data)
			uploadRef := image2310AttachLibraryEntry(t, ownLib, "upload-"+base, upload, tc.data)
			RecordUploadWorkPath(uploadRef, upload)
			control := run(t, context.Background(), "webchat", uploadRef)
			require.Contains(t, control.Content, "[user uploaded: "+upload+"]", "T-32 positive control: a real upload is announced at the model")

			path := image2310WriteAttachment(t, work, tc.path, tc.data)
			libraryRef := image2310AttachLibraryEntry(t, ownLib, base, tc.path, tc.data)
			t.Run("opens announced Library file", func(t *testing.T) {
				got := run(t, context.Background(), "webchat", libraryRef)
				_, tail, ok := strings.Cut(got.Content, "[user uploaded: ")
				require.True(t, ok, "S-11: want [user uploaded: %s], got %q", tc.path, got.Content)
				announced, _, ok := strings.Cut(tail, "]")
				require.True(t, ok, "S-11: unterminated upload announcement: %q", got.Content)
				assert.Equal(t, tc.path, announced, "S-11: the existing path, not a guessed .library filename")
				assert.Equal(t, 1, strings.Count(got.Content, "[user uploaded: "), "S-11: only one path for this file")
				result := read.Execute(readCtx, map[string]any{"path": announced})
				require.False(t, result.IsError, "S-11: real read_file could not open announced path %q: %s", announced, result.ForLLM)
				if tc.mime == "image/png" {
					require.Len(t, result.InspectionImages, 1)
					assert.Equal(t, "image/png", result.InspectionImages[0].MIMEType)
					assert.Equal(t, tc.data, result.InspectionImages[0].Bytes, "read_file must return the original picture")
				} else {
					require.Len(t, result.InspectionPDFs, 1)
					assert.Equal(t, tc.data, result.InspectionPDFs[0].Bytes, "read_file must open the original PDF")
					assert.Contains(t, result.ForLLM, pdfText, "read_file extracts the PDF's content")
				}
			})

			// The binary media row can still exist after the actual Library file
			// disappears or becomes a folder. Sending the blob is not proof of a path.
			missing := "missing/" + base
			_, err := os.Stat(filepath.Join(work, filepath.FromSlash(missing)))
			require.ErrorIs(t, err, os.ErrNotExist)
			missingRef := image2310AttachLibraryEntry(t, ownLib, base, missing, tc.data)
			folder := "folder/" + base
			require.NoError(t, os.MkdirAll(filepath.Join(work, filepath.FromSlash(folder)), 0o700))
			folderRef := image2310AttachLibraryEntry(t, ownLib, base, folder, tc.data)
			foreign := "foreign/" + base
			image2310WriteAttachment(t, filepath.Join(home, "workspaces", other, "work"), foreign, tc.data)
			foreignRef := image2310AttachLibraryEntry(t, otherLib, base, foreign, tc.data)

			// A confined turn working in its resumed subtree cannot read the
			// Library's regular file. Check the real rule, not chmod (which root can bypass).
			resumed := filepath.Join(work, "resumed-work")
			require.NoError(t, os.MkdirAll(resumed, 0o700))
			confined := tools.WithReadConfined(context.Background(), true)
			denied := read.Execute(tools.WithTurnWorkspaceDir(tools.WithReadConfined(readCtx, true), resumed), map[string]any{"path": path})
			require.True(t, denied.IsError, "fixture: this file really is unreadable from the confined turn")
			require.Contains(t, denied.ForLLM, `"permission_denied"`, "fixture: refusal must be policy, not a missing file")
			for _, invalid := range []struct {
				name, ref, rel string
				ctx            context.Context
			}{
				{"deleted", missingRef, missing, context.Background()},
				{"folder", folderRef, folder, context.Background()},
				{"unreadable for this turn", libraryRef, tc.path, WithResumeWorkDirOverride(confined, resumed)},
				{"another workspace", foreignRef, foreign, context.Background()},
			} {
				t.Run(invalid.name, func(t *testing.T) {
					got := run(t, invalid.ctx, "webchat", invalid.ref)
					assert.NotContains(t, got.Content, "[user uploaded:", "S-12: do not announce a path for an unusable file")
					assert.NotContains(t, got.Content, invalid.rel, "S-12: do not give the unusable path in another line")
					assert.NotContains(t, got.Content, invalid.ref, "S-12: do not give the opaque file ref as a path")
					assert.Regexp(t, `(?i)\b(?:re-?attach\b|attach\b[^.\n]*\bagain\b)`, got.Content,
						"S-12: ask for the file to be attached again; no exact sentence is specified")
				})
			}
		})
	}

	t.Run("Telegram photo still has no extra text", func(t *testing.T) {
		path := image2310WriteAttachment(t, t.TempDir(), "photo.png", png)
		ref, err := store.Store(path, media.MediaMeta{Filename: "photo.png", ContentType: "image/png", Source: "telegram"}, "telegram:photo-chat")
		require.NoError(t, err)
		got := run(t, context.Background(), "telegram", ref)
		assert.Equal(t, "Please look at the attachment.", got.Content, "ADR D5 control: no announcement or reattach note for Telegram's non-Library photo")
		require.Len(t, got.Media, 1, "the Telegram picture must still reach the model")
		assert.True(t, strings.HasPrefix(got.Media[0], "data:image/"), "the model receives picture data, not a media ref")
	})
}

func image2310WriteAttachment(t *testing.T, root, rel string, data []byte) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, data, 0o600))
	return path
}

func image2310AttachLibraryEntry(t *testing.T, lib *medialibrary.Library, name, rel string, data []byte) string {
	t.Helper()
	ref, _, err := lib.Upload(name, generated.MediaLibraryEntrySourceUserUpload, bytes.NewReader(data))
	require.NoError(t, err)
	_, id, ok := media.ParseWorkspaceRef(ref)
	require.True(t, ok, "fixture: expected a workspace Library ref")
	require.NoError(t, lib.SetLibraryPath(id, rel))
	return ref
}

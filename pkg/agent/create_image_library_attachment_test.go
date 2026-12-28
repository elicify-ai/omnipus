//go:build s1seams

package agent

import (
	"bytes"
	"context"
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/media"
	medialibrary "github.com/elicify-ai/omnipus/pkg/media/library"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func loopImageAttachmentRef(t *testing.T, f *loopImageFixture, path, name, mime string) string {
	t.Helper()
	ref, err := f.media.Store(path, media.MediaMeta{
		Filename: name, ContentType: mime, CleanupPolicy: media.CleanupPolicyForgetOnly,
	}, "library-attachment-fixture")
	require.NoError(t, err)
	return ref
}

func loopImageAttachmentTurn(t *testing.T, f *loopImageFixture, refs ...string) string {
	t.Helper()
	meta, err := f.store.NewSession(session.SessionTypeChat, loopImageChat, loopImageAgent)
	require.NoError(t, err)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}))
	ctx, cancel := context.WithTimeout(context.Background(), loopImageWait)
	defer cancel()
	_, err = f.loop.runAgentLoop(ctx, f.tool, processOptions{
		SessionKey: meta.ID, Channel: loopImageChat, ChatID: meta.ID, WorkspaceID: ws,
		UserMessage: "Read the attached file using the announced path.", DefaultResponse: defaultResponse,
		TranscriptSessionID: meta.ID, TranscriptStore: f.store, Media: refs,
	})
	require.NoError(t, err)
	return meta.ID
}

func TestA2CreateImageLibraryAdvertisesOnlyWhatReadFileCanOpenInSameTurn(t *testing.T) {
	const name, payload = "readable.txt", "Exact fixture content visible only after reading the file."
	// Use a real resolver and read_file. The scripted model takes only what the
	// actual request tells it; the expected relative path is checked separately.
	var f *loopImageFixture
	var announced string
	calls := make([]providers.ToolCall, 1)
	step := loopImageStep(calls...)
	step.onCall = func() {
		for _, m := range f.provider.Requests()[0] {
			if m.Role != "user" {
				continue
			}
			for _, line := range strings.Split(m.Content, "\n") {
				if announcement, ok := strings.CutPrefix(line, "[user uploaded: "); ok {
					if announcedPath, valid := strings.CutSuffix(announcement, "]"); valid {
						announced = announcedPath
					}
				}
			}
		}
		calls[0] = loopFixtureCall("read-announced", "read_file", map[string]any{"path": announced})
	}
	f = newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		offerToolLevels(cfg, "read_file")
		cfg.Sandbox.ToolPolicies = map[string]string{"create_image": "allow", "read_file": "allow"}
		cfg.Agents.Defaults.RestrictToWorkspace = true
		cfg.Agents.Defaults.AllowReadOutsideWorkspace = false
	}, step, loopImageTerminal())
	p := filepath.Join(f.workDir, name)
	require.NoError(t, os.WriteFile(p, []byte(payload), 0o600))
	good := loopImageAttachmentRef(t, f, p, name, "text/plain")
	// A directory within the same Library is not a readable attachment. Call
	// it an image at the media edge to exercise the same announcement point
	// without a document offload manufacturing a second, unrelated path.
	folder := filepath.Join(f.workDir, "private-fixture-directory")
	require.NoError(t, os.Mkdir(folder, 0o700))
	unreadable := loopImageAttachmentRef(t, f, folder, "folder.png", "image/png")
	// The legacy shape does not carry a workspace ID. For this fixture the
	// normal read_file check does not supply an announcement path. This is
	// distinct from the workspace-ref caller guard; later presentation of
	// a plain reference is separate.
	const otherWorkspace = "other-attachment-library"
	provisionTestWorkspace(t, otherWorkspace)
	otherDir := workspace.WorkDir(config.OmnipusHomeDir(), otherWorkspace)
	require.NoError(t, os.MkdirAll(otherDir, 0o700))
	otherPath := filepath.Join(otherDir, "other.png")
	require.NoError(t, os.WriteFile(otherPath, imagefixture.Picture(t, color.NRGBA{B: 156, A: 255}), 0o600))
	other := loopImageAttachmentRef(t, f, otherPath, "other.png", "image/png")
	sid := loopImageAttachmentTurn(t, f, good, unreadable, other)
	assert.Equal(t, name, announced, "S-11: a file inside this turn's work directory is announced by its relative path")
	assert.Equal(t, "success", f.savedCall(t, sid, "read-announced").Status)
	assert.Contains(t, loopImageModelText(t, f, "read-announced"), payload)
	var contents []string
	for _, m := range f.provider.Requests()[0] {
		if m.Role == "user" {
			contents = append(contents, m.Content)
		}
	}
	user := strings.Join(contents, "\n")
	assert.Contains(t, user, "[user uploaded: readable.txt]")
	assert.Contains(t, user, "[attached file can't be used: folder.png. Ask the user to attach it again.]")
	assert.Contains(t, user, "[attachment unavailable: other.png]")
	assert.Equal(t, 1, strings.Count(user, "[user uploaded: "), "the positive path is published; the other two announcements add no path")
	assert.NotContains(t, user, "private-fixture-directory")
	assert.NotContains(t, user, otherPath)
}

func TestOwnLibraryPDFThatCannotBeReadAsksAgainExactlyOnce(t *testing.T) {
	const name = "unreadable.pdf"
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Agents.Defaults.RestrictToWorkspace = true
		cfg.Agents.Defaults.AllowReadOutsideWorkspace = false
	}, loopImageTerminal())
	// A directory at a PDF attachment path cannot be read as a file, even as root.
	path := filepath.Join(f.workDir, name)
	require.NoError(t, os.Mkdir(path, 0o700))
	_, err := os.ReadFile(path)
	require.Error(t, err, "the attachment metadata is present but its path cannot be read as a file")
	ref := loopImageAttachmentRef(t, f, path, name, "application/pdf")

	loopImageAttachmentTurn(t, f, ref)
	requests := f.provider.Requests()
	require.Len(t, requests, 1, "the chat model receives the attachment turn once")
	var userMessages []providers.Message
	var noticeCount int
	for _, msg := range requests[0] {
		// The runtime time note has the user role but is not the person's message.
		if msg.Role == "user" && !msg.Volatile {
			userMessages = append(userMessages, msg)
		}
		noticeCount += strings.Count(msg.Content, "[attached file can't be used:")
	}
	require.Len(t, userMessages, 1, "exactly one message from the person")
	user := userMessages[0]
	require.True(t, strings.HasPrefix(user.Content, "Read the attached file using the announced path."), "inspect the person's prompt")
	const notice = "[attached file can't be used: " + name + ". Ask the user to attach it again.]"
	assert.Contains(t, user.Content, notice, "the notice names the PDF and asks to attach it again")
	assert.Equal(t, 1, noticeCount, "exactly one attach-again notice across the whole request")
	assert.NotContains(t, user.Content, "[attachment unavailable:", "no second notice, even on the same line")
	assert.NotContains(t, user.Content, "[user uploaded:", "no announced path")
	assert.NotContains(t, user.Content, path, "no host path")
	assert.Empty(t, user.Media, "no unreadable PDF data reaches the model")
}

func TestA2CreateImageMissingLibraryAttachmentsAskAgainButOtherRefusalsDoNot(t *testing.T) {
	f := newLoopImageFixture(t, loopImageTerminal())
	picture := imagefixture.Picture(t, color.NRGBA{B: 75, A: 255})
	moveAfterRegistration := func(dir, name string) string {
		t.Helper()
		p := filepath.Join(dir, name)
		require.NoError(t, os.WriteFile(p, picture, 0o600))
		ref := loopImageAttachmentRef(t, f, p, name, "image/png")
		require.NoError(t, os.Rename(p, p+".moved"), "preserve the fixture while making the recorded path absent")
		return ref
	}
	gonePlainLibrary := moveAfterRegistration(f.workDir, "gone-library.png")
	outside := moveAfterRegistration(t.TempDir(), "gone-non-library.png")
	ws := testHarnessWorkspaceMembershipID
	lib, err := medialibrary.New(config.OmnipusHomeDir(), ws)
	require.NoError(t, err)
	valid, _, err := lib.UploadFixture("present.png", bytes.NewReader(picture))
	require.NoError(t, err)
	f.media.SetWorkspaceLibraryProvider(func(id string) (media.WorkspaceLibraryResolver, error) {
		if id != ws {
			return nil, os.ErrNotExist
		}
		return lib, nil
	})
	goneEntry := fmt.Sprintf("media://workspace/%s/00000000-0000-4000-8000-000000000033", ws)
	const wrongWorkspace = "wrong-attachment-workspace"
	provisionTestWorkspace(t, wrongWorkspace)
	messages := func(ref string) []providers.Message {
		return []providers.Message{{Role: "user", Content: "inspect attachment", Media: []string{ref}}}
	}
	resolve := func(t *testing.T, ref, caller string) providers.Message {
		t.Helper()
		got := resolveMediaRefsForTurn(messages(ref), f.media, 1<<20, "", "claude-sonnet-4", nil, nil, nil, caller, nil, nil)
		require.Len(t, got, 1)
		return got[0]
	}
	goodPath, _, err := f.media.ResolveWithMetaOpts(valid, media.WithCallerWorkspace(ws))
	require.NoError(t, err)
	require.FileExists(t, goodPath)
	got := resolve(t, valid, ws)
	require.Len(t, got.Media, 1, "positive control: this resolver yields the registered image actually present in the workspace")
	assert.True(t, strings.HasPrefix(got.Media[0], "data:image/png;base64,"))
	for _, row := range []struct{ name, ref, caller, marker string }{
		{"missing plain Library file", gonePlainLibrary, ws, "[attached file can't be used: gone-library.png. Ask the user to attach it again.]"},
		{"absent workspace Library entry", goneEntry, ws, "[attached file can't be used: " + goneEntry + ". Ask the user to attach it again.]"},
		{"missing non-Library file", outside, ws, "[attachment unavailable: gone-non-library.png]"},
		{"present entry refused in another workspace", valid, wrongWorkspace, "[attachment unavailable: " + valid + "]"},
	} {
		t.Run(row.name, func(t *testing.T) {
			got := resolve(t, row.ref, row.caller)
			note, ok := strings.CutPrefix(got.Content, "inspect attachment")
			require.True(t, ok, "the person's prompt remains intact")
			assert.Equal(t, row.marker, strings.TrimSpace(note), "exact marker after the original prompt")
			assert.Empty(t, got.Media, "missing or refused attachment has no bytes")
		})
	}
}

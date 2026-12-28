//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageFollowsTheTurnWorkFolderInEachWorkspace(t *testing.T) {
	const (
		firstID = testHarnessWorkspaceMembershipID
		teamID  = "picture-second-team"
		name    = "workspace-picture.png"
	)
	first := imagefixture.Picture(t, color.NRGBA{B: 120, A: 255})
	second := imagefixture.Picture(t, color.NRGBA{R: 142, A: 255})
	server := loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		if req.Fields["prompt"] == "second" {
			return loopImageReply(second)
		}
		return loopImageReply(first)
	})
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("first", "first", name)), loopImageTerminal(),
		loopImageStep(loopImageCall("second", "second", name)), loopImageTerminal())
	provisionTestWorkspace(t, teamID, loopImageAgent)
	firstChat, err := f.store.NewSession(session.SessionTypeChat, loopImageChat, loopImageAgent)
	require.NoError(t, err)
	runImageSaveRootTurn(t, f, firstChat.ID, firstID, "first workspace")
	f.assertDisk(t, name, first)
	out := loopImageAssertResult(t, f, firstChat.ID, "first", name, true)
	require.Equal(t, &generated.LibraryRef{WorkspaceId: firstID, Path: "images/" + name}, out.LibraryRef)
	require.Len(t, f.mediaFor(t, firstChat.ID), 1, "the first picture reached its chat")

	// The same agent opens a separate conversation in the second workspace.
	// The same picture name must work in both folders without a suffix.
	secondChat, err := f.store.NewSession(session.SessionTypeChat, loopImageChat, loopImageAgent)
	require.NoError(t, err)
	require.NotEqual(t, firstChat.ID, secondChat.ID)
	runImageSaveRootTurn(t, f, secondChat.ID, teamID, "second workspace")
	assertLoopImageRequests(t, server, "first", "second")
	secondDir := workspace.WorkDir(config.OmnipusHomeDir(), teamID)
	got, err := os.ReadFile(filepath.Join(secondDir, "images", name))
	require.NoError(t, err, "the second chat writes to its own working folder")
	require.Equal(t, second, got)
	f.assertDisk(t, name, first)
	out = loopImageAssertResult(t, f, secondChat.ID, "second", name, true)
	require.Equal(t, &generated.LibraryRef{WorkspaceId: teamID, Path: "images/" + name}, out.LibraryRef)
	require.Len(t, f.mediaFor(t, secondChat.ID), 1, "the second picture reached its chat")
}

func TestA2CreateImageWorkspaceLessChatSavesPrivatelyAndOmitsLibraryLink(t *testing.T) {
	const controlName, privateName = "bound-picture.png", "private-picture.png"
	picture := imagefixture.Picture(t, color.NRGBA{G: 152, A: 255})
	server := loopImageProvider(t, func(_ imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("bound-picture", "bound-picture", controlName)), loopImageTerminal(),
		loopImageStep(loopImageCall("private-picture", "private-picture", privateName)), loopImageTerminal())
	bound, err := f.store.NewSession(session.SessionTypeChat, loopImageChat, loopImageAgent)
	require.NoError(t, err)
	runImageSaveRootTurn(t, f, bound.ID, testHarnessWorkspaceMembershipID, "workspace control")
	f.assertDisk(t, controlName, picture)
	out := loopImageAssertResult(t, f, bound.ID, "bound-picture", controlName, true)
	require.Equal(t, &generated.LibraryRef{WorkspaceId: testHarnessWorkspaceMembershipID, Path: "images/" + controlName}, out.LibraryRef)
	require.Len(t, f.mediaFor(t, bound.ID), 1)

	unbound, err := f.store.NewSession(session.SessionTypeChat, loopImageChat, loopImageAgent)
	require.NoError(t, err)
	meta, err := f.store.GetMeta(unbound.ID)
	require.NoError(t, err)
	require.Empty(t, meta.WorkspaceID, "no workspace selection or binding for this chat")
	runImageSaveRootTurn(t, f, unbound.ID, "", "workspace-less chat")
	assertLoopImageRequests(t, server, "bound-picture", "private-picture")
	out = loopImageAssertResult(t, f, unbound.ID, "private-picture", privateName, true)
	assert.Nil(t, out.LibraryRef, "a chat without a workspace cannot claim a Library location")
	assert.Contains(t, strings.ToLower(loopImageModelText(t, f, "private-picture")), "not in a library", "FR-23: tell the agent why the link is absent")
	got, err := os.ReadFile(filepath.Join(f.tool.Home, "images", privateName))
	require.NoError(t, err, "a workspace-less chat writes in the private working folder")
	require.Equal(t, picture, got)
	f.assertDisk(t, privateName, nil)
}

func runImageSaveRootTurn(t *testing.T, f *loopImageFixture, sid, ws, humanPrompt string) {
	t.Helper()
	if ws != "" {
		require.NoError(t, f.store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))
	}
	ctx, cancel := context.WithTimeout(context.Background(), loopImageWait)
	defer cancel()
	_, err := f.loop.runAgentLoop(ctx, f.tool, processOptions{
		SessionKey: sid, Channel: loopImageChat, ChatID: sid, WorkspaceID: ws,
		UserMessage: humanPrompt, DefaultResponse: defaultResponse, TranscriptSessionID: sid, TranscriptStore: f.store,
	})
	require.NoError(t, err)
}

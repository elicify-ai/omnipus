//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The person is at the approval boundary; the loop still creates and settles
// its actual receipt and runs the actual Stop and dispatch checks.
type pictureApprovalAnswer struct {
	asked chan PolicyApprovalReq
	yes   <-chan struct{}
}

func (a pictureApprovalAnswer) RequestApproval(ctx context.Context, req PolicyApprovalReq) (bool, string, bool) {
	select {
	case a.asked <- req:
	case <-ctx.Done():
		return false, "cancel", false
	}
	select {
	case <-a.yes:
		return true, "", false // Approve once.
	case <-ctx.Done():
		return false, "cancel", false
	}
}

func TestApprovedPictureStoppedBeforeStartSettlesReloadedReceipt(t *testing.T) {
	const id = "approved-picture"
	picture := imagefixture.Picture(t, color.NRGBA{B: 168, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["create_image"] = "ask"
		cfg.Sandbox.AutoApprove = false
	}, loopImageStep(loopImageCall(id, "approve then Stop", "approved.png")), loopImageTerminal())
	require.Equal(t, "ask", f.loop.ResolveApprovalToolPolicy(loopImageAgent, "create_image"))
	reply := make(chan struct{})
	asked := make(chan PolicyApprovalReq)
	f.loop.SetToolApprover(pictureApprovalAnswer{asked: asked, yes: reply})
	gate := newLoopImageGate()
	defer gate.unblock()
	t.Cleanup(testseam.SetBeforeToolStart(func(callID string) {
		if callID == id {
			gate.enter.Do(func() { close(gate.arrived) })
			<-gate.open
		}
	}))

	meta, err := f.store.NewSession(session.SessionTypeChat, "webchat", loopImageAgent)
	require.NoError(t, err)
	sid := meta.ID
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))
	ctx, cancel := context.WithTimeout(t.Context(), loopImageWait)
	defer cancel()
	turn := make(chan error, 1)
	go func() { turn <- runPictureRecheckChat(ctx, f, sid) }()
	req := loopImageAwait(t, asked, "person's picture approval request")
	require.Equal(t, id, req.ToolCallID)
	require.Equal(t, sid, req.SessionID)
	require.Equal(t, "create_image", req.ToolName)
	require.Equal(t, "pending", f.savedCall(t, sid, id).Status, "the real Ask path wrote a pending receipt")
	close(reply)
	loopImageAwait(t, gate.arrived, "approved call reached the start gate")
	require.Empty(t, f.started(sid), "approval was accepted but dispatch did not start")
	assertLoopImageRequests(t, server)
	f.stop(t, sid)
	gate.unblock()
	require.NoError(t, loopImageAwait(t, turn, "stopped approved turn finished"))
	assertLoopImageRequests(t, server)
	assert.Empty(t, f.started(sid), "there was no live execution start for the stopped call")
	f.assertDisk(t, "approved.png", nil)
	f.assertCount(t, sid, 0)

	reopened, err := session.NewUnifiedStore(f.store.BaseDir())
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, reopened.Close()) })
	page, err := reopened.ReadChatHistoryPage(ctx, sid, session.ChatHistoryPageOptions{
		Limit: session.DefaultChatHistoryLimit,
		Weigh: func(_ context.Context, page session.ChatHistoryPage) (session.ChatHistoryWeight, error) {
			n := int64(256 + len(page.Entries)*128) // Fixture sizing, not a byte-budget oracle.
			return session.ChatHistoryWeight{RESTBytes: n, WSBytes: n, ProjectedBytes: n}, nil
		},
	})
	require.NoError(t, err, "reopen the stored chat history")
	var matching []session.ToolCall
	for _, group := range page.Entries {
		for _, call := range group.Entry.ToolCalls {
			if string(call.ID) == id {
				matching = append(matching, call)
			}
		}
	}
	require.Len(t, matching, 1, "one settled receipt for the prior approval")
	assert.Equal(t, "denied", matching[0].Status,
		"the settled receipt reloads as a refusal, never as pending/running")
	assert.Equal(t, map[string]any{
		"error":     true,
		"permanent": true,
		"reason":    "stop accepted",
		"text":      "Not run: the turn was stopped before this tool call could start.",
	}, matching[0].Result, "only the refusal fields are saved: no picture, media, path or Library data")
}

func runPictureRecheckChat(ctx context.Context, f *loopImageFixture, sid string) error {
	_, _, err := f.loop.processMessage(ctx, bus.InboundMessage{
		Channel: "webchat", ChatID: sid, Sender: bus.SenderInfo{CanonicalID: "fixture-person"},
		Content: "Make the requested picture.", SessionID: sid, UserInitiated: true,
		Metadata: map[string]string{"agent_id": loopImageAgent},
	})
	return err
}

func TestUnboundWebChatPictureKeepsItsValidatedLibraryLink(t *testing.T) {
	const id = "unbound-picture"
	const ws = testHarnessWorkspaceMembershipID
	for _, tc := range []struct {
		label, filename, linkPath string
		shown                     bool
	}{
		{"shown", "unbound picture.png", "images/unbound%20picture.png", true},
		// The existing registration-failure fixture matches this basename.
		{"saved without handover", "target.png", "images/target.png", false},
	} {
		t.Run(tc.label, func(t *testing.T) {
			name := tc.filename
			rel := "images/" + name
			link := "link: omnipus://file/" + ws + "/" + tc.linkPath
			picture := imagefixture.Picture(t, color.NRGBA{G: 155, A: 255})
			server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
			f := newLoopImageFixture(t, loopImageStep(loopImageCall(id, "one Library picture", name)), loopImageTerminal())
			assertSinglePictureWorkspace(t, ws)
			var storage *loopImageStorageFault
			if !tc.shown {
				storage = &loopImageStorageFault{FileMediaStore: f.media, mode: "register"}
				f.loop.SetMediaStore(storage)
			}
			meta, err := f.store.NewSession(session.SessionTypeChat, "webchat", loopImageAgent)
			require.NoError(t, err)
			require.Empty(t, meta.WorkspaceID, "unbound chat is not stamped with a workspace")
			ctx, cancel := context.WithTimeout(t.Context(), loopImageWait)
			defer cancel()
			require.NoError(t, runPictureRecheckChat(ctx, f, meta.ID))
			persisted, err := f.store.GetMeta(meta.ID)
			require.NoError(t, err)
			require.Empty(t, persisted.WorkspaceID, "the exercised chat stayed unbound")
			assertLoopImageRequests(t, server, "one Library picture")
			f.assertDisk(t, name, picture)
			if storage != nil {
				require.Equal(t, 1, storage.faultHits, "the intended handover fault actually fired")
				require.Empty(t, f.mediaFor(t, meta.ID), "a saved picture without handover emits no media")
			}
			result := loopImageAssertResult(t, f, meta.ID, id, name, tc.shown)
			require.Equal(t, &generated.LibraryRef{WorkspaceId: ws, Path: rel}, result.LibraryRef,
				"the real tool validated the picture as a Library file")
			model := loopImageModelText(t, f, id)
			for _, carrier := range []struct{ name, text string }{
				{"model", model},
				{"live", f.liveEnd(t, meta.ID, id).Result},
				{"saved", loopImageSavedText(t, f.savedCall(t, meta.ID, id))},
			} {
				assert.Equal(t, []string{link}, imageLibraryLinkLines(carrier.text), "%s: exact standard file link", carrier.name)
				if tc.shown {
					assert.True(t, strings.HasSuffix(carrier.text, link+"\nThe picture is already shown, answer in one short sentence."),
						"%s: the link is before the final delivery instruction", carrier.name)
				}
			}
			for _, line := range imageLibraryLinkLines(model) {
				assertImageLinkOpensFile(t, line, ws, rel, filepath.Join(f.workDir, filepath.FromSlash(rel)))
			}
		})
	}
}

func assertSinglePictureWorkspace(t *testing.T, want string) {
	t.Helper()
	require.False(t, coreagent.HasCrossWorkspaceSetupAuthority(loopImageAgent))
	home := config.OmnipusHomeDir()
	ids, err := workspace.ListWorkspaceIDs(home)
	require.NoError(t, err)
	var joined []string
	for _, id := range ids {
		record, err := workspace.LoadRecord(home, id)
		require.NoError(t, err)
		for _, member := range record.CoreTeam {
			if member == loopImageAgent {
				joined = append(joined, id)
			}
		}
	}
	require.Equal(t, []string{want}, joined, "the ordinary agent has exactly one workspace membership")
}

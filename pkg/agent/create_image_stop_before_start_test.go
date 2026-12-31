//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestAcceptedStopSkipsImageCallWaitingForItsStart(t *testing.T) {
	const first, waiting = "first-picture", "waiting-picture"
	picture := imagefixture.Picture(t, color.NRGBA{B: 149, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixture(t, loopImageStep(
		loopImageCall(first, first, "first.png"), loopImageCall(waiting, waiting, "waiting.png"),
	), loopImageTerminal())
	gate := newLoopImageGate()
	defer gate.unblock()
	t.Cleanup(testseam.SetBeforeToolStart(func(id string) {
		if id == waiting {
			gate.enter.Do(func() { close(gate.arrived) })
			<-gate.open
		}
	}))
	sid, turn := f.start(t, loopImageChat)
	loopImageAwait(t, gate.arrived, "waiting call reached the start reservation")
	require.Equal(t, []string{first}, f.started(sid), "the first call started; the waiting call did not")
	require.Eventually(t, func() bool { return len(server.Requests()) == 1 }, 5*time.Second, 10*time.Millisecond, "first picture request reached the server before Stop")
	assertLoopImageRequests(t, server, first)
	f.stop(t, sid)
	gate.unblock()
	require.NoError(t, loopImageAwait(t, turn, "stopped turn completed"))

	require.Equal(t, []string{first}, f.started(sid))
	assertLoopImageRequests(t, server, first)
	f.assertDisk(t, "first.png", picture)
	f.assertCount(t, sid, 1)
	_, err := os.Stat(filepath.Join(f.workDir, "images", "waiting.png"))
	require.ErrorIs(t, err, os.ErrNotExist)

	archive, err := session.NewArchiveDayStore(f.store.BaseDir(), sid)
	require.NoError(t, err)
	var paired []string
	var records []session.ToolCall
	require.NoError(t, archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
		if m := record.ModelMessage; m != nil && m.Role == "tool" && m.ToolCallID == waiting {
			require.NotNil(t, record.ToolResultFor)
			require.Equal(t, waiting, record.ToolResultFor.ToolCallID)
			require.NotEmpty(t, record.ToolResultFor.AssistantEntryID)
			paired = append(paired, m.Content)
		}
		for _, call := range record.ToolCalls {
			if string(call.ID) == waiting {
				records = append(records, call)
			}
		}
		return true
	}))
	require.Equal(t, []string{stopSkipMessage}, paired, "the issuing assistant still has exactly one paired skip result")
	require.Empty(t, records, "waiting call has no started-tool record")
	require.Equal(t, "success", f.savedCall(t, sid, first).Status, "the started call did leave a tool record")

	require.NoError(t, f.store.Close(), "the first store on this folder must close before the chat is reopened")
	reopened, err := session.NewUnifiedStore(f.store.BaseDir())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Close()) })
	page, err := reopened.ReadChatHistoryPage(context.Background(), sid, session.ChatHistoryPageOptions{
		Limit: session.DefaultChatHistoryLimit,
		// This meter is for fixture sizing only; the assertion is about which calls are visible.
		Weigh: func(_ context.Context, page session.ChatHistoryPage) (session.ChatHistoryWeight, error) {
			n := int64(256 + len(page.Entries)*128)
			return session.ChatHistoryWeight{RESTBytes: n, WSBytes: n, ProjectedBytes: n}, nil
		},
	})
	require.NoError(t, err, "reopening the chat must actually load history")
	var visible []string
	for _, group := range page.Entries {
		for _, call := range group.Entry.ToolCalls {
			visible = append(visible, string(call.ID))
		}
	}
	require.Equal(t, []string{first}, visible, "only the started call appears on the reopened chat history page")
}

func TestToolRateLimitStillAnnouncesTheRefusedImageCall(t *testing.T) {
	const first, refused = "within-limit", "over-limit"
	picture := imagefixture.Picture(t, color.NRGBA{B: 149, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Sandbox.RateLimits.MaxAgentToolCallsPerMinute = 1
	}, loopImageStep(loopImageCall(first, first, "within-limit.png"), loopImageCall(refused, refused, "over-limit.png")), loopImageTerminal())

	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, turn, "the rate limit refuses one call, not the turn"))
	assertLoopImageRequests(t, server, first)
	f.assertDisk(t, "within-limit.png", picture)
	f.assertCount(t, sid, 1)
	require.Contains(t, loopImageModelText(t, f, refused), "tool_call limit 1/1m0s exceeded", "the second call was refused by the tool rate limit")
	require.Equal(t, []string{first, refused}, f.started(sid), "the rate-limited call still appears as started in live chat")
}

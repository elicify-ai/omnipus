//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"net/http/httptrace"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

const (
	latePictureID   = "late-paid-picture"
	latePictureFile = "late-paid-picture.png"
	lateCrashLine   = "Tool execution panic recovered"
)

// TestToolCallsTogether_LatePaidPictureIsSavedOnce: the provider has sent the
// whole picture, and the call has not handed it over yet when the turn ends.
// The picture is paid for, so it is saved and counted once, but the ended call
// stays cancelled and the chat shows no picture.
func TestToolCallsTogether_LatePaidPictureIsSavedOnce(t *testing.T) {
	t.Run("stop", func(t *testing.T) { runLatePaidPicture(t, false) })
	t.Run("time limit", func(t *testing.T) { runLatePaidPicture(t, true) })
	t.Run("control: a crash in a tool is seen in the captured log", latePictureCrashControl)
}

func runLatePaidPicture(t *testing.T, deadline bool) {
	t.Helper()
	readLog := captureAgentLog(t)
	watchdog := deadlineCaseWatchdog(t)
	picture := imagefixture.Picture(t, color.NRGBA{R: 40, G: 90, B: 210, A: 255})
	provider := newLoopImageGate()
	defer provider.unblock()
	images := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply {
		provider.wait(context.Background())
		return loopImageReply(picture)
	})
	search := newDeadlineSearchServer(t, func(query string) string {
		if query == deadlineBirch {
			return deadlineBirchReply
		}
		return ""
	})
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies["search_web"] = "allow"
		offerToolLevels(cfg, "search_web")
	}, loopImageStep(loopImageCall(latePictureID, latePictureID, latePictureFile), deadlineCaseSearchCall(deadlineBirch)))
	installDeadlineCaseSearch(t, f.tool, search.URL)
	ready := make(chan int, 2)
	f.loop.onToolReplyBodyReady = func(pos int) { ready <- pos }

	meta, err := f.store.NewSession(session.SessionTypeChat, loopImageChat, loopImageAgent)
	require.NoError(t, err)
	sid, ws := meta.ID, testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(sid, session.MetaPatch{WorkspaceID: &ws}))

	// The connection goes back to the pool when the last byte of an answer has
	// arrived and before the reader hears of the end. Holding it there keeps
	// the complete picture just in front of the hand-over.
	complete := newLoopImageGate()
	defer complete.unblock()
	var armed atomic.Bool
	traced := httptrace.WithClientTrace(watchdog, &httptrace.ClientTrace{PutIdleConn: func(error) {
		if armed.CompareAndSwap(true, false) {
			complete.wait(watchdog)
		}
	}})
	turnCtx, cancel := context.WithCancel(traced)
	if deadline {
		turnCtx, cancel = context.WithTimeout(traced, 15*time.Second)
	}
	defer cancel()
	done := startDeadlineCaseTurn(t, turnCtx, func(ctx context.Context) error {
		_, runErr := f.loop.ProcessScheduled(ctx, loopImageAgent, sid, "Make the picture and run the independent search.", loopImageChat, sid)
		return runErr
	})
	awaitDeadlineCase(t, watchdog, provider.arrived, "picture request at the provider")
	require.Equal(t, 1, awaitDeadlineCase(t, watchdog, ready, "the search to finish while the picture is made"))
	armed.Store(true)
	provider.unblock()
	awaitDeadlineCase(t, watchdog, complete.arrived, "the complete picture to arrive")
	require.NoError(t, turnCtx.Err(), "fixture: the picture arrived before the turn ended")
	f.assertDisk(t, latePictureFile, nil)
	f.assertCount(t, sid, 0)

	if deadline {
		require.ErrorIs(t, awaitDeadlineCase(t, watchdog, done, "the turn to end at its time limit"), context.DeadlineExceeded)
	} else {
		stage := f.stop(t, sid)
		require.Equal(t, "hard", loopImageAwait(t, stage, "the hard stop while the picture is held"))
		require.NoError(t, awaitDeadlineCase(t, watchdog, done, "the stopped turn to end"))
	}
	require.Empty(t, ready, "fixture: the picture call is still held after the turn")
	complete.unblock()
	require.Equal(t, 0, awaitDeadlineCase(t, watchdog, ready, "the late picture call to return"))

	assertLoopImageRequests(t, images, latePictureID)
	f.assertDisk(t, latePictureFile, picture)
	f.assertCount(t, sid, 1)
	assert.Empty(t, f.mediaFor(t, sid), "the late picture is not handed to the chat")
	assert.True(t, f.liveEnd(t, sid, latePictureID).Cancelled, "the one live end is cancelled")
	saved := f.savedCall(t, sid, latePictureID)
	assert.Equal(t, "cancelled", saved.Status, "the saved call stays cancelled")
	assert.NotContains(t, saved.Result, "media", "the late picture is no replayable chat media")
	// A Stop cancels every call whose result was not shown yet, also a finished
	// one behind the picture; a time limit keeps it.
	birch := "cancelled"
	if deadline {
		birch = "success"
	}
	assert.Equal(t, []deadlineCaseOutcome{{latePictureID, "cancelled"}, {deadlineBirch, birch}},
		deadlineCaseSavedOutcomes(deadlineCaseReadCalls(t, f.store, sid)), "one saved end per call, in reply order")
	assert.NotContains(t, readLog(), lateCrashLine, "the late save must not crash")
}

func latePictureCrashControl(t *testing.T) {
	readLog := captureAgentLog(t)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("late-crash-control", "list_mcp_servers", `{}`),
	}).WithText("done after the crash")
	al := newRepeatStopLoop(t, provider)
	var once sync.Once
	entered := make(chan struct{})
	al.RegisterTool(systools.NewMCPListTool(&systools.Deps{GetCfg: func() *config.Config {
		once.Do(func() { close(entered) })
		panic("late picture crash control")
	}}))
	allowToolsForAllAgents(t, al, "list_mcp_servers")
	turn := startTogetherTranscriptTurn(t, al, nil, nil)
	loopImageAwait(t, entered, "the crashing tool to run")
	turn.wait(togetherSettleWait)
	assert.Contains(t, readLog(), lateCrashLine, "the capture sees the line of a crashed tool")
}

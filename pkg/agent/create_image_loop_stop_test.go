//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

type loopImageGate struct {
	arrived chan struct{}
	open    chan struct{}
	enter   sync.Once
	release sync.Once
}

func newLoopImageGate() *loopImageGate {
	return &loopImageGate{arrived: make(chan struct{}), open: make(chan struct{})}
}

func (g *loopImageGate) unblock() { g.release.Do(func() { close(g.open) }) }

func (g *loopImageGate) wait(ctx context.Context) {
	g.enter.Do(func() { close(g.arrived) })
	select {
	case <-g.open:
	case <-ctx.Done():
	}
}

type loopImageToolGate struct {
	before func(context.Context, *ToolCallHookRequest)
	after  func(context.Context, *ToolResultHookResponse)
}

func (g loopImageToolGate) BeforeTool(ctx context.Context, call *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	if g.before != nil {
		g.before(ctx, call)
	}
	return nil, HookDecision{}, nil
}

func (g loopImageToolGate) AfterTool(ctx context.Context, call *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	if g.after != nil {
		g.after(ctx, call)
	}
	return nil, HookDecision{}, nil
}

func loopImageControl(t *testing.T, f *loopImageFixture, server *imagefixture.Server, picture []byte) {
	t.Helper()
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, turn, "uninterrupted positive-control turn"))
	assertLoopImageRequests(t, server, "control")
	require.Equal(t, []string{"control"}, f.started(sid), "the start observer reports the real picture tool")
	f.assertDisk(t, "control.png", picture)
	f.assertCount(t, sid, 1)
	messages := f.mediaFor(t, sid)
	require.Len(t, messages, 1, "uninterrupted control must reach the real media bus")
	f.assertHandedOver(t, messages[0], "control", "control.png", picture)
	saved := f.savedCall(t, sid, "control")
	require.Equal(t, "success", saved.Status)
	require.Contains(t, saved.Result, "media", "positive control establishes the transcript media observer")
	live := f.liveEnd(t, sid, "control")
	assert.False(t, live.Cancelled)
	assert.Equal(t, "images/control.png", loopImageResult(t, live.Result).Path)
}

func TestA2CreateImageStopBeforeDispatchSendsNothing(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{B: 200, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
		loopImageStep(loopImageCall("waiting", "waiting", "waiting.png")), loopImageTerminal())
	loopImageControl(t, f, server, picture)
	g := newLoopImageGate()
	defer g.unblock()
	require.NoError(t, f.loop.MountHook(NamedHook("picture-before-dispatch", loopImageToolGate{
		before: func(ctx context.Context, call *ToolCallHookRequest) {
			if call.Tool == "create_image" && call.Arguments["prompt"] == "waiting" {
				g.wait(ctx)
			}
		},
	})))
	sid, turn := f.start(t, loopImageChat)
	loopImageAwait(t, g.arrived, "named picture call before dispatch")
	assert.Empty(t, f.started(sid), "fixture barrier is ahead of actual start")
	f.stop(t, sid)
	g.unblock()
	require.NoError(t, loopImageAwait(t, turn, "turn stopped before any picture request"))
	assert.Empty(t, f.started(sid), "T-26 / FR-36: waiting call must never start after accepted Stop")
	assertLoopImageRequests(t, server, "control")
	f.assertDisk(t, "waiting.png", nil)
	f.assertCount(t, sid, 0)
	assert.Empty(t, f.mediaFor(t, sid), "the waiting call must hand nothing over")
}

type loopImageHeldAnswer struct {
	gate    *loopImageGate
	flushed chan error
	exited  chan bool
}

func newLoopImageHeldAnswer() loopImageHeldAnswer {
	return loopImageHeldAnswer{newLoopImageGate(), make(chan error, 1), make(chan bool, 1)}
}

func (a loopImageHeldAnswer) reply(picture []byte) imagefixture.Reply {
	r := loopImageReply(picture)
	r.Release, r.Flushed, r.Exited = a.gate.open, a.flushed, a.exited
	return r
}

func TestA2CreateImageStopWithIncompleteAnswerClosesRequest(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{R: 80, A: 255})
	a := newLoopImageHeldAnswer()
	defer a.gate.unblock()
	server := loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		if req.Fields["prompt"] == "cut" {
			return a.reply(picture)
		}
		return loopImageReply(picture)
	})
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
		loopImageStep(loopImageCall("cut", "cut", "cut.png")), loopImageTerminal())
	loopImageControl(t, f, server, picture)
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, a.flushed, "server flushed all answer bytes except the last"))
	require.Equal(t, []string{"cut"}, f.started(sid))
	assertLoopImageRequests(t, server, "control", "cut")
	stage := f.stop(t, sid)
	require.Equal(t, "hard", loopImageAwait(t, stage, "real hard-cut stage"))
	require.True(t, loopImageAwait(t, a.exited, "HTTP peer canceled unfinished response"), "S-20: the request must close without the last byte")
	a.gate.unblock()
	require.NoError(t, loopImageAwait(t, turn, "turn ending at the hard cut"))
	assertLoopImageRequests(t, server, "control", "cut")
	f.assertDisk(t, "cut.png", nil)
	f.assertCount(t, sid, 0)
	assert.Empty(t, f.mediaFor(t, sid), "incomplete image never reached the media bus")
	assert.True(t, f.liveEnd(t, sid, "cut").Cancelled, "live status selects Stopped, not image_failed")
	saved := f.savedCall(t, sid, "cut")
	assert.Equal(t, "cancelled", saved.Status, "saved status selects Stopped on reopening")
	assert.NotContains(t, saved.Result, "media", "no saved media descriptor for the incomplete image")
}

func TestA2CreateImageAnswerBeforeStopSavesWithoutHandoverInGrace(t *testing.T) {
	loopImageStopWithCompleteAnswerInGrace(t, true)
}

func TestA2CreateImageAnswerAfterStopSavesWithoutHandoverInGrace(t *testing.T) {
	loopImageStopWithCompleteAnswerInGrace(t, false)
}

func loopImageStopWithCompleteAnswerInGrace(t *testing.T, answerBeforeStop bool) {
	t.Helper()
	picture := imagefixture.Picture(t, color.NRGBA{G: 130, A: 255})
	a := newLoopImageHeldAnswer()
	defer a.gate.unblock()
	server := loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		if req.Fields["prompt"] == "save" && !answerBeforeStop {
			return a.reply(picture)
		}
		return loopImageReply(picture)
	})
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
		loopImageStep(loopImageCall("save", "save", "save.png")), loopImageTerminal())
	loopImageControl(t, f, server, picture)
	if answerBeforeStop {
		g := newLoopImageGate()
		defer g.unblock()
		require.NoError(t, f.loop.MountHook(NamedHook("picture-after-save", loopImageToolGate{
			after: func(ctx context.Context, call *ToolResultHookResponse) {
				if call.Tool == "create_image" && call.Arguments["prompt"] == "save" {
					g.wait(ctx)
				}
			},
		})))
		sid, turn := f.start(t, loopImageChat)
		loopImageAwait(t, g.arrived, "answer checked, counted and saved, but not handed over")
		f.assertDisk(t, "save.png", picture)
		stage := f.stop(t, sid)
		g.unblock()
		assertLoopImageStoppedSave(t, f, server, sid, turn, stage, picture)
		return
	}
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, a.flushed, "incomplete provider answer before Stop"))
	stage := f.stop(t, sid)
	a.gate.unblock()
	require.False(t, loopImageAwait(t, a.exited, "server released final byte after Stop"), "this is a complete answer in grace, not the S-20 transport cutoff")
	assertLoopImageStoppedSave(t, f, server, sid, turn, stage, picture)
}

func assertLoopImageStoppedSave(t *testing.T, f *loopImageFixture, server *imagefixture.Server, sid string,
	turn <-chan error, stage <-chan string, picture []byte,
) {
	t.Helper()
	require.NoError(t, loopImageAwait(t, turn, "picture turn completing in grace"))
	select {
	case got := <-stage:
		t.Fatalf("fixture: expected finish before hard cut, observed %q", got)
	default:
	}
	assertLoopImageRequests(t, server, "control", "save")
	f.assertDisk(t, "save.png", picture)
	f.assertCount(t, sid, 1)
	assert.Empty(t, f.mediaFor(t, sid), "S-21: saved picture cannot be handed over after accepted Stop")
	live := f.liveEnd(t, sid, "save")
	assert.False(t, live.Cancelled, "finish in grace is not a cancelled call")
	assert.False(t, live.IsError, "saved, not shown is a success")
	liveResult := loopImageResult(t, live.Result)
	assert.Equal(t, "images/save.png", liveResult.Path)
	assert.False(t, liveResult.Shown)
	saved := f.savedCall(t, sid, "save")
	assert.Equal(t, "success", saved.Status)
	assert.NotContains(t, saved.Result, "media", "suppressed picture must not acquire replayable media")
	text, ok := saved.Result["text"].(string)
	require.True(t, ok, "saved result must preserve the text with its JSON line")
	assert.Equal(t, liveResult, loopImageResult(t, text), "same structured result live and on disk")
}

func TestA2CreateImageAnswerBeforeStopSavingPastHardCut(t *testing.T) {
	loopImageStopWithSaveAfterHardCut(t, true)
}

func TestA2CreateImageAnswerAfterStopSavingPastHardCut(t *testing.T) {
	loopImageStopWithSaveAfterHardCut(t, false)
}

func loopImageStopWithSaveAfterHardCut(t *testing.T, answerBeforeStop bool) {
	t.Helper()
	const callID, filename = "late-save", "late-save.png"
	picture := imagefixture.Picture(t, color.NRGBA{G: 145, B: 74, A: 255})
	a := newLoopImageHeldAnswer()
	defer a.gate.unblock()
	server := loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		if req.Fields["prompt"] == callID && !answerBeforeStop {
			return a.reply(picture)
		}
		return loopImageReply(picture)
	})
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
		loopImageStep(loopImageCall(callID, callID, filename)), loopImageTerminal())
	loopImageControl(t, f, server, picture)

	save := newLoopImageGate()
	defer save.unblock()
	t.Cleanup(testseam.SetBeforePictureSave(func(id string) {
		if id == callID {
			// Stop must not release this hold; only the test releases the real write.
			save.wait(context.Background())
		}
	}))
	sid, turn := f.start(t, loopImageChat)
	if answerBeforeStop {
		loopImageAwait(t, save.arrived, "complete answer at the file-write barrier before Stop")
	} else {
		require.NoError(t, loopImageAwait(t, a.flushed, "provider answer still missing its final byte before Stop"))
	}
	require.Equal(t, []string{callID}, f.started(sid), "the target picture call started before Stop")
	stage := f.stop(t, sid)
	if !answerBeforeStop {
		a.gate.unblock()
		require.False(t, loopImageAwait(t, a.exited, "HTTP peer released the final byte after accepted Stop"))
		loopImageAwait(t, save.arrived, "complete answer at the file-write barrier in grace")
		select {
		case got := <-stage:
			t.Fatalf("fixture: expected the complete answer in grace before escalation; observed %q", got)
		default:
		}
	}
	require.Equal(t, "hard", loopImageAwait(t, stage, "real hard cutoff while the file write is held"))
	f.assertDisk(t, filename, nil)

	save.unblock()
	// The picture tool runs synchronously on the scheduled turn. The join
	// observes the real write returning even though the call is already stopped.
	require.NoError(t, loopImageAwait(t, turn, "scheduled turn after the held picture write returned"))
	assertLoopImageRequests(t, server, "control", callID)
	f.assertDisk(t, filename, picture)
	f.assertCount(t, sid, 1)
	assert.Empty(t, f.mediaFor(t, sid), "the late picture must not reach the chat media bus")
	assert.True(t, f.liveEnd(t, sid, callID).Cancelled, "the late live call stays Stopped after the file exists")
	saved := f.savedCall(t, sid, callID)
	assert.Equal(t, "cancelled", saved.Status, "the saved call stays Stopped after the file exists")
	assert.NotContains(t, saved.Result, "media", "a late save must not create replayable media")
}

func TestA2CreateImageStopHandsOverOnlyTheFirstPicture(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{R: 210, B: 36, A: 255})
	a := newLoopImageHeldAnswer()
	defer a.gate.unblock()
	wantPrompts := []any{"first", "second", "third"}
	arrived := make(chan struct{}, len(wantPrompts))
	server := loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		// The server records every request before this callback, including extras.
		select {
		case arrived <- struct{}{}:
		default:
		}
		if req.Fields["prompt"] == "second" {
			return a.reply(picture)
		}
		return loopImageReply(picture)
	})
	assertRequests := func() {
		t.Helper()
		got := server.Requests()
		require.Len(t, got, len(wantPrompts), "request count at the image server")
		prompts := make([]any, 0, len(got))
		for _, req := range got {
			prompt := req.Fields["prompt"]
			prompts = append(prompts, prompt)
			assert.Equal(t, "POST", req.Method, "method for prompt %v", prompt)
			assert.Equal(t, "/api/v1/images", req.Path, "path for prompt %v", prompt)
			assert.Equal(t, imagefixture.Model, req.Fields["model"], "model for prompt %v", prompt)
		}
		require.ElementsMatch(t, wantPrompts, prompts, "exactly one request per picture prompt")
	}
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("first", "first", "first.png"),
			loopImageCall("second", "second", "second.png"), loopImageCall("third", "third", "third.png")),
		loopImageTerminal())
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, a.flushed, "second picture request in progress"))
	for range wantPrompts {
		loopImageAwait(t, arrived, "all three picture requests at the server before Stop")
	}
	assertRequests()
	first := loopImageAwait(t, f.bus.OutboundMediaChan(), "first picture handed over before Stop")
	f.assertHandedOver(t, first, "first", "first.png", picture)
	f.stop(t, sid)
	a.gate.unblock()
	require.False(t, loopImageAwait(t, a.exited, "second response delivered in grace"))
	require.NoError(t, loopImageAwait(t, turn, "three-call turn after Stop"))
	assert.Equal(t, []string{"first", "second", "third"}, f.started(sid), "all three had started before Stop")
	assertRequests()
	assert.Empty(t, f.mediaFor(t, sid), "nothing new handed over after Stop")
	f.assertDisk(t, "first.png", picture)
	f.assertDisk(t, "second.png", picture)
	f.assertDisk(t, "third.png", picture)
	f.assertCount(t, sid, 3)
	require.Contains(t, f.savedCall(t, sid, "first").Result, "media", "already shown media survives Stop in the chat record")
	second := f.savedCall(t, sid, "second")
	assert.Equal(t, "success", second.Status)
	assert.NotContains(t, second.Result, "media", "active picture saves without handing over")
	third := f.savedCall(t, sid, "third")
	assert.Equal(t, "success", third.Status, "third picture saves successfully")
	assert.NotContains(t, third.Result, "media", "third picture saves without handing over")
}

func TestA2CreateImageStopDoesNotStartWaitingShellCall(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{G: 88, A: 255})
	a := newLoopImageHeldAnswer()
	defer a.gate.unblock()
	server := loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		if req.Fields["prompt"] == "hold" {
			return a.reply(picture)
		}
		return loopImageReply(picture)
	})
	shellControl := loopFixtureCall("shell-control", "bash", map[string]any{"command": "printf '%s' shell-control"})
	shellWaiting := loopFixtureCall("shell-waiting", "bash", map[string]any{"command": "printf '%s' shell-waiting"})
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		offerToolLevels(cfg, "bash")
		cfg.Sandbox.ToolPolicies = map[string]string{"bash": "allow"}
	}, loopImageStep(shellControl), loopImageTerminal(),
		loopImageStep(loopImageCall("image", "hold", "hold.png"), shellWaiting), loopImageTerminal())
	f.tool.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{"bash": "allow", "create_image": "allow"}})
	control, done := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, done, "shell control completes"))
	require.Equal(t, []string{"shell-control"}, f.started(control), "the actual shell tool can start in this fixture")
	require.Equal(t, "success", f.savedCall(t, control, "shell-control").Status)
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, a.flushed, "first tool is executing while shell waits"))
	f.stop(t, sid)
	a.gate.unblock()
	require.False(t, loopImageAwait(t, a.exited, "first tool can finish within grace"))
	require.NoError(t, loopImageAwait(t, turn, "turn with waiting shell call"))
	assertLoopImageRequests(t, server, "hold")
	assert.Equal(t, []string{"image"}, f.started(sid), "Q4(a): Stop applies to a waiting shell call, not just pictures")
}

func TestA2CreateImageStopKeepsSendFileMediaFinishingInGrace(t *testing.T) {
	// Q4(b): suppress created pictures only. This is the real send_file tool.
	picture := imagefixture.Picture(t, color.NRGBA{G: 17, B: 190, A: 255})
	call := loopFixtureCall("grace-file", "send_file", map[string]any{"path": "sent.png"})
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		offerToolLevels(cfg, "send_file")
		cfg.Sandbox.ToolPolicies["send_file"] = "allow"
	}, loopImageStep(call), loopImageTerminal())
	require.NoError(t, os.WriteFile(filepath.Join(f.workDir, "sent.png"), picture, 0o600))
	g := newLoopImageGate()
	defer g.unblock()
	require.NoError(t, f.loop.MountHook(NamedHook("sent-file-finishing", loopImageToolGate{
		after: func(ctx context.Context, call *ToolResultHookResponse) {
			if call.Tool == "send_file" && call.Result != nil && len(call.Result.Media) == 1 {
				g.wait(ctx)
			}
		},
	})))
	sid, turn := f.start(t, loopImageChat)
	loopImageAwait(t, g.arrived, "registered send_file media before handover")
	require.Equal(t, []string{"grace-file"}, f.started(sid))
	stage := f.stop(t, sid)
	g.unblock()
	require.NoError(t, loopImageAwait(t, turn, "send_file finishing in grace"))
	select {
	case got := <-stage:
		t.Fatalf("fixture: ordinary send_file did not finish in grace; observed %q", got)
	default:
	}
	sends := f.mediaFor(t, sid)
	require.Len(t, sends, 1, "the already-running ordinary send_file still hands over once after Stop")
	f.assertHandedOver(t, sends[0], "", "sent.png", picture)
	saved := f.savedCall(t, sid, "grace-file")
	assert.Equal(t, "success", saved.Status)
	assert.Contains(t, saved.Result, "media", "ordinary sent-file media survives reopening")
}

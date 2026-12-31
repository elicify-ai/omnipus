//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

const (
	picture2486First  = "completed-sibling-2486"
	picture2486Target = "returned-target-2486"
	picture2486AFile  = "completed-sibling-2486.png"
	picture2486BFile  = "returned-target-2486.png"
)

func TestToolCallsTogether_PictureSaveFailureAndReturnedStop2486(t *testing.T) {
	t.Run("actual_picture_write_fails_without_resend", testPicture2486WriteFailure)
	t.Run("returned_response_saves_without_handover_after_stop", testPicture2486ReturnedStop)
}

// #2486 R1/R6 and #2310 Error lines (Not saved), FR-34/37/39: a paid
// answer whose file write fails is counted once but is not a delivered image.
func testPicture2486WriteFailure(t *testing.T) {
	p := newPicture2486Settlement(t)
	var mu sync.Mutex
	var armed bool
	var operations []string
	t.Cleanup(testseam.SetNewFileFailure(func(operation string) error {
		mu.Lock()
		defer mu.Unlock()
		if !armed {
			return nil
		}
		operations = append(operations, operation)
		if operation != testseam.NewFileWrite {
			return nil // Exercise real unfinished-file cleanup.
		}
		path := filepath.Join(p.workDir, "images", picture2486BFile)
		if stat, err := os.Stat(path); err != nil || !stat.Mode().IsRegular() || stat.Size() != 0 {
			t.Errorf("fixture: expected an opened, empty target file at the write fault; stat=%v err=%v", stat, err)
		}
		return os.ErrPermission
	}))
	sid, turn, sibling := p.atTargetSave(t, func() {
		mu.Lock()
		armed = true
		mu.Unlock()
	})
	p.save.unblock()
	require.NoError(t, loopImageAwait(t, turn, "picture-write failure is returned to the model as a tool outcome"))
	mu.Lock()
	gotOperations := append([]string(nil), operations...)
	mu.Unlock()
	require.Equal(t, []string{testseam.NewFileWrite, testseam.NewFileCleanup}, gotOperations,
		"one real target write refusal and one cleanup, with no second write attempt")
	p.assertFilesAndHandover(t, sid, nil, picture2486AFile)
	p.assertAccounting(t, sid)

	saved := p.assertTerminalCalls(t, sid, sibling, "error", true)
	const notSaved = `{"error":"image_failed","tool":"create_image","kind":"other","reason":"The picture was made and may be charged, but I couldn't save it.","message":"The picture may already be charged. Do not try again unless the user asks."}`
	require.JSONEq(t, notSaved, saved.Error, "reopened call carries the exact not-saved failure, never a transport failure")
	require.Empty(t, saved.Result, "the failed call has no saved success or media")
	require.JSONEq(t, notSaved, p.end(t, picture2486Target).result, "exact live failure")

	requests := p.provider.Requests()
	require.Len(t, requests, 2, "one tool-group request and one continuation, no retry of the turn")
	var ids []string
	for _, msg := range requests[1] {
		if msg.Role != "tool" {
			continue
		}
		ids = append(ids, msg.ToolCallID)
		if msg.ToolCallID == picture2486Target {
			require.JSONEq(t, notSaved, msg.Content, "the model receives the exact no-retry failure")
			require.Empty(t, msg.Media, "the failed call never supplies model media")
		}
	}
	require.Equal(t, []string{picture2486First, picture2486Target}, ids, "one result per call in reply order")
}

// #2486 S2.1/B6 and #2310 S-21/T-27: a returned answer that finishes in
// grace stays saved and counted, but Stop owns delivery admission. The
// already handed-over sibling is not rolled back or delivered again.
func testPicture2486ReturnedStop(t *testing.T) {
	p := newPicture2486Settlement(t)
	sid, turn, sibling := p.atTargetSave(t, nil)
	stage := p.stop(t, sid)
	p.assertPendingTarget(t, sid)
	p.save.unblock()
	require.NoError(t, loopImageAwait(t, turn, "Stop completes after the released picture write and tool end"))
	select {
	case got := <-stage:
		t.Fatalf("fixture: expected settlement in grace, got Stop stage %q", got)
	default:
	}
	require.Equal(t, 1, p.provider.CallCount(), "accepted Stop prevents a model continuation")
	p.assertFilesAndHandover(t, sid, p.pictureB, picture2486AFile, picture2486BFile)
	p.assertAccounting(t, sid)

	saved := p.assertTerminalCalls(t, sid, sibling, "success", false)
	require.Empty(t, saved.Error, "a returned answer saved in grace is not a failed or cancelled call")
	require.NotContains(t, saved.Result, "media", "Stop prevents delivery on reopen as well as live")
	want := generated.CreateImageResult{
		Path: "images/" + picture2486BFile, Shown: false,
		LibraryRef: &generated.LibraryRef{WorkspaceId: testHarnessWorkspaceMembershipID, Path: "images/" + picture2486BFile},
	}
	live := loopImageResult(t, p.end(t, picture2486Target).result)
	require.Equal(t, want, live, "live result identifies the exact saved picture and does not claim delivery")
	require.Equal(t, want, loopImageResult(t, loopImageSavedText(t, saved)), "reopened result preserves the same outcome")
}

type picture2486Settlement struct {
	*loopImageFixture
	server             *imagefixture.Server
	dst                *loopImageDestination
	events             *togetherExitCapture
	bodyA, bodyB, save *loopImageGate
	ready              chan int
	pictureA, pictureB []byte
}

func newPicture2486Settlement(t *testing.T) *picture2486Settlement {
	t.Helper()
	p := &picture2486Settlement{
		bodyA: newLoopImageGate(), bodyB: newLoopImageGate(), save: newLoopImageGate(), ready: make(chan int, 2),
		pictureA: imagefixture.Picture(t, color.NRGBA{R: 221, G: 65, A: 255}),
		pictureB: imagefixture.Picture(t, color.NRGBA{G: 155, B: 205, A: 255}),
	}
	p.server = loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		switch req.Fields["prompt"] {
		case picture2486First:
			p.bodyA.wait(context.Background())
			return loopImageReply(p.pictureA)
		case picture2486Target:
			p.bodyB.wait(context.Background())
			return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(p.pictureB,
				`{"prompt_tokens":12,"completion_tokens":23,"total_tokens":35}`)}
		default:
			t.Errorf("fixture: unexpected image provider prompt %q", req.Fields["prompt"])
			return imagefixture.Reply{Status: http.StatusBadRequest}
		}
	})
	p.loopImageFixture = newLoopImageFixture(t,
		loopImageStep(loopImageCall(picture2486First, picture2486First, picture2486AFile),
			loopImageCall(picture2486Target, picture2486Target, picture2486BFile)), loopImageTerminal())
	p.dst = &loopImageDestination{} // No destination fault in either case.
	p.loop.SetChannelManager(newStartedTestChannelManager(t, p.bus, p.media, "telegram", p.dst))
	p.events = newTogetherExitCapture(t, p.loop)
	p.loop.onToolReplyBodyReady = func(pos int) { p.ready <- pos }
	return p
}

func (p *picture2486Settlement) atTargetSave(t *testing.T, arm func()) (string, <-chan error, session.ToolCall) {
	t.Helper()
	t.Cleanup(testseam.SetBeforePictureSave(func(id string) {
		if id == picture2486Target {
			p.save.wait(context.Background())
			if arm != nil {
				arm()
			}
		}
	}))
	sid, turn := p.start(t, "telegram")
	t.Cleanup(func() {
		p.bodyA.unblock()
		p.bodyB.unblock()
		p.save.unblock()
	})
	loopImageAwait(t, p.bodyA.arrived, "first exact prompt inside the provider")
	loopImageAwait(t, p.bodyB.arrived, "second exact prompt inside the provider while the first is held")
	p.bodyB.unblock()
	require.Equal(t, 1, loopImageAwait(t, p.ready, "worker buffered the returned answer-second body"),
		"the second call returned before Stop or a write fault; the first provider response is still held")
	p.bodyA.unblock()
	loopImageAwait(t, p.save.arrived, "exact answer-second call reached the real pre-save boundary")
	p.assertPendingTarget(t, sid)
	return sid, turn, p.savedCall(t, sid, picture2486First)
}

func (p *picture2486Settlement) assertPendingTarget(t *testing.T, sid string) {
	t.Helper()
	p.assertSingleHandover(t, sid)
	p.assertDisk(t, picture2486BFile, nil)
	saved := p.savedCall(t, sid, picture2486Target)
	require.Equal(t, "running", saved.Status, "the held save has not settled the target receipt")
	events := p.events.snapshot()
	require.Equal(t, 1, togetherExitCount(events, EventKindToolExecEnd, picture2486First), "the first end is already live")
	require.Zero(t, togetherExitCount(events, EventKindToolExecEnd, picture2486Target), "the held target has no live end")
	require.Zero(t, togetherExitCount(events, EventKindTurnEnd, ""), "the turn cannot end while the target save is held in grace")
}

func (p *picture2486Settlement) assertSingleHandover(t *testing.T, sid string) {
	t.Helper()
	attempts, received := p.dst.messages()
	require.Len(t, attempts, 1, "only the completed sibling may be attempted, once")
	require.Len(t, received, 1, "only the completed sibling may arrive, once")
	for _, msg := range append(attempts, received...) {
		require.Equal(t, sid, msg.ChatID, "delivery belongs to the exact chat")
		p.assertHandedOver(t, msg, picture2486First, picture2486AFile, p.pictureA)
	}
}

func (p *picture2486Settlement) assertFilesAndHandover(t *testing.T, sid string, target []byte, wantFiles ...string) {
	t.Helper()
	p.assertSingleHandover(t, sid)
	p.assertDisk(t, picture2486AFile, p.pictureA)
	p.assertDisk(t, picture2486BFile, target)
	entries, err := os.ReadDir(filepath.Join(p.workDir, "images"))
	require.NoError(t, err)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	require.Equal(t, wantFiles, names, "no duplicate, alternate-name or unfinished files")
	require.Empty(t, p.mediaFor(t, sid), "no fallback handover on the live media bus")
}

func (p *picture2486Settlement) assertAccounting(t *testing.T, sid string) {
	t.Helper()
	records := p.imageRecords(t, sid)
	tokens := make([][3]int, 0, len(records))
	for _, row := range records {
		require.Equal(t, loopImageAgent, row.AgentID)
		require.Equal(t, imagefixture.Provider, row.ProviderID)
		require.Equal(t, imagefixture.Model, row.ModelID)
		tokens = append(tokens, [3]int{row.PromptTokens, row.CompletionTokens, row.Tokens})
	}
	require.Equal(t, [][3]int{{10, 20, 30}, {12, 23, 35}}, tokens, "one distinct paid answer per call in reply order")
	meta, err := p.store.GetMeta(sid)
	require.NoError(t, err)
	require.Equal(t, 2, meta.Stats.ByModel[imagefixture.Model].Pictures, "a paid answer is counted even when it cannot be saved or shown")

	requests := p.server.Requests()
	prompts := make([]string, 0, len(requests))
	for _, req := range requests {
		require.Equal(t, http.MethodPost, req.Method)
		require.Equal(t, "/api/v1/images", req.Path)
		require.Equal(t, imagefixture.Model, req.Fields["model"])
		prompt, ok := req.Fields["prompt"].(string)
		require.True(t, ok, "fixture: every request carries a prompt")
		prompts = append(prompts, prompt)
	}
	require.ElementsMatch(t, []string{picture2486First, picture2486Target}, prompts, "exactly one real request for each call; no resend")
}

func (p *picture2486Settlement) assertTerminalCalls(t *testing.T, sid string, sibling session.ToolCall, status string, failed bool) session.ToolCall {
	t.Helper()
	saved, err := readTogetherToolCalls(p.store, sid)
	require.NoError(t, err)
	require.Equal(t, []string{picture2486First, picture2486Target}, togetherCallIDs(saved), "one saved record per exact call, in reply order")
	require.Equal(t, []string{"success", status}, togetherStatuses(saved))
	require.Equal(t, sibling, saved[0], "the completed sibling is unchanged after the target settles")
	require.True(t, loopImageResult(t, loopImageSavedText(t, saved[0])).Shown, "the sibling is still shown on reopen")
	require.Contains(t, saved[0].Result, "media", "the sibling's delivered media remains replayable")
	var ends []string
	events := p.events.snapshot()
	for _, event := range events {
		if event.kind == EventKindToolExecEnd {
			ends = append(ends, event.id)
		}
	}
	require.Equal(t, []string{picture2486First, picture2486Target}, ends, "one live end/notice per exact call, in reply order")
	require.Equal(t, 1, togetherExitCount(events, EventKindTurnEnd, ""), "one terminal turn event")
	require.Greater(t, togetherExitIndex(events, EventKindTurnEnd, ""), togetherExitIndex(events, EventKindToolExecEnd, picture2486Target),
		"the turn ends only after the target end")
	require.Zero(t, togetherExitCount(events, EventKindError, ""), "no false turn-level or duplicate save error notice")
	require.Zero(t, togetherExitCount(events, EventKindNotification, ""), "no extra user notification")
	end := p.end(t, picture2486Target)
	require.Equal(t, failed, end.isError)
	require.False(t, end.cancelled)
	return saved[1]
}

func (p *picture2486Settlement) end(t *testing.T, id string) togetherExitEvent {
	t.Helper()
	events := p.events.snapshot()
	index := togetherExitIndex(events, EventKindToolExecEnd, id)
	require.GreaterOrEqual(t, index, 0, "missing live end for %s", id)
	return events[index]
}

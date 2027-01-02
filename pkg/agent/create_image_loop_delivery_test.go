//go:build s1seams

package agent

import (
	"context"
	"errors"
	"image/color"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/channels"
	"github.com/elicify-ai/omnipus/pkg/media"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func loopImageSavedText(t *testing.T, call session.ToolCall) string {
	t.Helper()
	text, ok := call.Result["text"].(string)
	require.True(t, ok, "saved call %s has a result text carrier", call.ID)
	return text
}

func loopImageModelText(t *testing.T, f *loopImageFixture, id string) string {
	t.Helper()
	var matching []string
	for _, req := range f.provider.Requests() {
		for _, m := range req {
			if m.Role == "tool" && m.ToolCallID == id {
				matching = append(matching, m.Content)
			}
		}
	}
	require.NotEmpty(t, matching, "positive control: the chat model actually received the tool result for %s", id)
	return matching[0]
}

func loopImageAssertResult(t *testing.T, f *loopImageFixture, sid, id, filename string, shown bool) generated.CreateImageResult {
	t.Helper()
	live := f.liveEnd(t, sid, id)
	assert.False(t, live.IsError, "a saved picture stays a success")
	assert.False(t, live.Cancelled)
	call := f.savedCall(t, sid, id)
	assert.Equal(t, "success", call.Status)
	texts := []string{live.Result, loopImageSavedText(t, call), loopImageModelText(t, f, id)}
	for i, text := range texts {
		out := loopImageResult(t, text)
		assert.Equal(t, "images/"+filename, out.Path, "carrier %d", i)
		assert.Equal(t, shown, out.Shown, "carrier %d handed-over state", i)
		assert.Equal(t, loopImageResult(t, live.Result), out, "carrier %d structured result", i)
		assert.Contains(t, text, "Saved as images/"+filename+".", "positive text control in carrier %d", i)
		assert.NotContains(t, text, "Local artifact paths", "carrier %d", i)
		assert.NotContains(t, text, "send_file", "carrier %d", i)
	}
	return loopImageResult(t, live.Result)
}

// Only the explicitly selected media-storage operation fails; the real file
// store still registers and resolves the positive-control picture.
type loopImageStorageFault struct {
	*media.FileMediaStore
	mode         string
	registerName string
	mu           sync.Mutex
	faultHits    int
	seedErr      error
	seededRef    string
}

var errImageStorage = errors.New("fixture media storage refused")

func (s *loopImageStorageFault) Store(p string, meta media.MediaMeta, scope string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	name := s.registerName
	if name == "" {
		name = "target.png"
	}
	if s.mode == "register" && filepath.Base(p) == name {
		s.faultHits++
		return "", errImageStorage
	}
	return s.FileMediaStore.Store(p, meta, scope)
}

func (s *loopImageStorageFault) RefByPath(p string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.mode == "pin" && filepath.Base(p) == "target.png" {
		if s.seededRef == "" {
			s.seededRef, s.seedErr = s.FileMediaStore.Store(p, media.MediaMeta{
				Filename: "target.png", ContentType: "image/png", CleanupPolicy: media.CleanupPolicyForgetOnly,
			}, "fixture-previously-registered")
		}
		return s.seededRef, s.seedErr == nil
	}
	return s.FileMediaStore.RefByPath(p)
}

func (s *loopImageStorageFault) PinRef(ref, scope string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ref == s.seededRef {
		s.faultHits++
		return errImageStorage
	}
	return s.FileMediaStore.PinRef(ref, scope)
}

type loopImageDestination struct {
	fakeChannel
	failName string
	mu       sync.Mutex
	attempts []bus.OutboundMediaMessage
	received []bus.OutboundMediaMessage
}

func (d *loopImageDestination) SendMedia(_ context.Context, msg bus.OutboundMediaMessage) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.attempts = append(d.attempts, msg)
	if len(msg.Parts) == 1 && msg.Parts[0].Filename == d.failName {
		return channels.ErrSendFailed // A permanent failure, not a transient retry.
	}
	d.received = append(d.received, msg)
	return nil
}

func (d *loopImageDestination) messages() ([]bus.OutboundMediaMessage, []bus.OutboundMediaMessage) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]bus.OutboundMediaMessage(nil), d.attempts...), append([]bus.OutboundMediaMessage(nil), d.received...)
}

func TestA2CreateImageMediaFailurePreservesFileCountAndResult(t *testing.T) {
	for _, mode := range []string{"register", "pin", "send"} {
		t.Run(mode, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{B: 106, A: 255})
			s := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
			f := newLoopImageFixture(t,
				loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
				loopImageStep(loopImageCall("target", "target", "target.png")), loopImageTerminal())
			storage := &loopImageStorageFault{FileMediaStore: f.media, mode: mode}
			f.loop.SetMediaStore(storage)
			dst := &loopImageDestination{}
			if mode == "send" {
				dst.failName = "target.png"
			}
			f.loop.SetChannelManager(newStartedTestChannelManager(t, f.bus, storage, "telegram", dst))
			control, done := f.start(t, "telegram")
			require.NoError(t, loopImageAwait(t, done, "media storage/destination positive control"))
			attempts, received := dst.messages()
			require.Len(t, attempts, 1)
			require.Len(t, received, 1)
			f.assertHandedOver(t, received[0], "control", "control.png", picture)
			loopImageAssertResult(t, f, control, "control", "control.png", true)
			require.Contains(t, f.savedCall(t, control, "control").Result, "media")
			f.assertDisk(t, "control.png", picture)
			f.assertCount(t, control, 1)

			sid, turn := f.start(t, "telegram")
			require.NoError(t, loopImageAwait(t, turn, "picture survives media failure"))
			assertLoopImageRequests(t, s, "control", "target")
			f.assertDisk(t, "target.png", picture)
			f.assertCount(t, sid, 1)
			result := loopImageAssertResult(t, f, sid, "target", "target.png", false)
			require.Equal(t, &generated.LibraryRef{WorkspaceId: testHarnessWorkspaceMembershipID, Path: "images/target.png"}, result.LibraryRef)
			assert.NotContains(t, f.savedCall(t, sid, "target").Result, "media", "failed handover cannot surface media on reload")
			attempts, received = dst.messages()
			require.Len(t, received, 1, "only the control reached the destination")
			if mode == "send" {
				require.Len(t, attempts, 2, "target reached the failing channel exactly once")
				f.assertHandedOver(t, attempts[1], "target", "target.png", picture)
				assert.Zero(t, storage.faultHits, "send failure is distinct from registration/pin")
			} else {
				assert.Len(t, attempts, 1, "storage failure must not attempt a media send")
				assert.Equal(t, 1, storage.faultHits, "selected storage fault fired once")
				assert.NoError(t, storage.seedErr)
			}
		})
	}
}

func TestA2CreateImageHookCopyCannotAlterSavedPicture(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{R: 142, A: 255})
	s := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixture(t, loopImageStep(loopImageCall("hook", "hook", "hook.jpg")), loopImageTerminal())
	view := make(chan generated.CreateImageResult, 1)
	require.NoError(t, f.loop.MountHook(NamedHook("mutate-private-picture-copy", loopImageToolGate{
		after: func(_ context.Context, call *ToolResultHookResponse) {
			if call.Tool != "create_image" || call.Result == nil || call.Result.CreatedPicture == nil {
				return
			}
			hookPicture := call.Result.CreatedPicture
			hookPicture.Path = "hook must not change this path"
			if hookPicture.LibraryRef != nil {
				hookPicture.LibraryRef.Path = "hook must not change the library path"
			}
			if hookPicture.SavedAs != nil {
				*hookPicture.SavedAs = "WebP"
			}
			view <- *hookPicture
		},
	})))
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, turn, "after-tool hook and original result"))
	changed := loopImageAwait(t, view, "hook actually receives and changes its copy")
	require.Equal(t, "hook must not change this path", changed.Path)
	require.NotNil(t, changed.LibraryRef)
	require.Equal(t, "hook must not change the library path", changed.LibraryRef.Path)
	require.NotNil(t, changed.SavedAs)
	require.EqualValues(t, "WebP", *changed.SavedAs)
	out := loopImageAssertResult(t, f, sid, "hook", "hook.png", true)
	require.Equal(t, &generated.LibraryRef{WorkspaceId: testHarnessWorkspaceMembershipID, Path: "images/hook.png"}, out.LibraryRef)
	require.NotNil(t, out.SavedAs)
	assert.EqualValues(t, "PNG", *out.SavedAs, "both nested pointers are independent")
	assertLoopImageRequests(t, s, "hook")
}

func TestA2CreateImageResultLineSurvivesWarningAndLongTail(t *testing.T) {
	// The warning is an existing admission rule; the asked name provokes it.
	// Only excess prose is supplied by the hook, not the structured result.
	picture := imagefixture.Picture(t, color.NRGBA{R: 79, B: 123, A: 255})
	s := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixture(t, loopImageStep(loopImageCall("long", "long", "return met.png")), loopImageTerminal())
	const normalLimit = 64_000 // T-30, How CreateImageResult travels.
	const distinctTail = "\nT-30 trailing note."
	longText := "\n" + strings.Repeat("normal result prose ", normalLimit/10) + distinctTail
	hook := loopImageReplaceResult(func(r *ToolResultHookResponse) {
		if r.Tool == "create_image" && r.Result != nil {
			r.Result.ForLLM += longText
		}
	})
	require.NoError(t, f.loop.MountHook(NamedHook("image-result-long-tail", hook)))
	sid, done := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, done, "long result turn"))
	assertLoopImageRequests(t, s, "long")
	out := loopImageAssertResult(t, f, sid, "long", "return met.png", true)
	assert.Equal(t, "images/return met.png", out.Path)
	modelText := loopImageModelText(t, f, "long")
	assert.True(t, strings.HasPrefix(modelText, "UNTRUSTED DATA — INJECTION SIGNATURE DETECTED (return met)\n"))
	assert.Less(t, len(modelText), len(longText), "positive control: the too-long payload actually went through the cap")
	assert.Contains(t, modelText, distinctTail, "the ordinary trailing note is not the first valid result line")
}

// Invokes the real AfterTool interceptor protocol for a deliberate test input
// transformation; it never implements image creation or sending.
type loopImageReplaceResult func(*ToolResultHookResponse)

func (g loopImageReplaceResult) BeforeTool(_ context.Context, _ *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	return nil, HookDecision{}, nil
}

func (g loopImageReplaceResult) AfterTool(_ context.Context, r *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	g(r)
	return r, HookDecision{Action: HookActionModify}, nil
}

func TestA2CreateImageChatAppsOnlyClaimShownWhereSupported(t *testing.T) {
	for _, tc := range []struct {
		name, channel string
		shown, fail   bool
		attempts      int
		keptInMain    bool
	}{
		{name: "Telegram", channel: "telegram", shown: true, attempts: 1},
		{name: "Discord", channel: "discord", shown: true, attempts: 1},
		{name: "LINE", channel: "line", attempts: 1},
		{name: "WeCom upload refused", channel: "wecom", fail: true, attempts: 1},
		{name: "IRC has no media sender", channel: "irc"},
		{name: "connector-fed Main", channel: "telegram", keptInMain: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{B: 99, A: 255})
			s := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
			f := newLoopImageFixture(t,
				loopImageStep(loopImageCall("web", "web", "web.png")), loopImageTerminal(),
				loopImageStep(loopImageCall("app", "app", "app.png")), loopImageTerminal())
			control, done := f.start(t, loopImageChat)
			require.NoError(t, loopImageAwait(t, done, "image handover control without a web viewer"))
			messages := f.mediaFor(t, control)
			require.Len(t, messages, 1)
			f.assertHandedOver(t, messages[0], "web", "web.png", picture)
			loopImageAssertResult(t, f, control, "web", "web.png", true)

			dst := &loopImageDestination{}
			var app channels.Channel = dst
			if tc.fail {
				dst.failName = "app.png"
			}
			if tc.channel == "irc" {
				app = &fakeChannel{} // Implements text, deliberately not MediaSender.
			}
			f.loop.SetChannelManager(newStartedTestChannelManager(t, f.bus, f.media, tc.channel, app))
			var sid string
			if tc.keptInMain {
				meta, err := f.store.GetOrCreateMainSession(testHarnessWorkspaceMembershipID, loopImageAgent)
				require.NoError(t, err)
				sid = meta.ID
				_, err = f.loop.ProcessScheduled(context.Background(), loopImageAgent, sid, "Make a picture in the Main conversation.", tc.channel, "fixture-app")
				require.NoError(t, err)
			} else {
				var turn <-chan error
				sid, turn = f.start(t, tc.channel)
				require.NoError(t, loopImageAwait(t, turn, "app picture turn"))
			}
			assertLoopImageRequests(t, s, "web", "app")
			f.assertDisk(t, "app.png", picture)
			f.assertCount(t, sid, 1)
			loopImageAssertResult(t, f, sid, "app", "app.png", tc.shown)
			attempts, received := dst.messages()
			assert.Len(t, attempts, tc.attempts)
			const shownLine = "The picture is already shown, answer in one short sentence."
			text := loopImageModelText(t, f, "app")
			if tc.shown {
				trimmed := strings.TrimSpace(text)
				lastLine := trimmed[strings.LastIndexByte(trimmed, '\n')+1:]
				assert.Equal(t, shownLine, lastLine, "the shown result ends with the short-answer instruction")
				require.Len(t, received, 1)
				f.assertHandedOver(t, received[0], "app", "app.png", picture)
				assert.Equal(t, tc.channel, received[0].Channel)
				assert.Equal(t, sid, received[0].ChatID)
			} else {
				assert.NotContains(t, text, shownLine)
				assert.NotContains(t, text, "The picture is shown in the chat.")
				assert.Contains(t, text, "Saved as images/app.png.")
			}
			if tc.keptInMain {
				assert.Empty(t, received)
				assert.Contains(t, f.savedCall(t, sid, "app").Result, "media", "picture remains in the Main web conversation")
				assert.Contains(t, loopImageModelText(t, f, "app"), "answer_request", "agent learns how to send it explicitly")
			}
		})
	}
}

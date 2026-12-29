//go:build s1seams

package agent

import (
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/library"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// "How CreateImageResult travels", point 4 and the following paragraph:
// saved Library pictures get a web-chat link before the final delivery line.
func TestA2CreateImageLibraryLinkFollowsChatAndHandover(t *testing.T) {
	const (
		filename   = "library picture.png"
		path       = "images/library picture.png"
		ws         = testHarnessWorkspaceMembershipID
		link       = "link: omnipus://file/" + ws + "/images/library%20picture.png"
		shownText  = "The picture is already shown, answer in one short sentence."
		savedText  = "The picture is saved, but it was not shown in this chat."
		toolCallID = "library-picture"
	)
	for _, tc := range []struct {
		name, channel, closing string
		shown, wantLink        bool
	}{
		{name: "web chat shown", channel: "webchat", closing: shownText, shown: true, wantLink: true},
		{name: "chat app shown", channel: "telegram", closing: shownText, shown: true},
		{name: "web chat saved not shown", channel: "webchat", closing: savedText, wantLink: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			picture := imagefixture.Picture(t, color.NRGBA{B: 75, A: 255})
			server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
			f := newLoopImageFixture(t, loopImageStep(loopImageCall(toolCallID, "lake at dawn", filename)), loopImageTerminal())
			var storage *loopImageStorageFault
			var app *loopImageDestination
			if !tc.shown {
				storage = &loopImageStorageFault{FileMediaStore: f.media, mode: "register", registerName: filename}
				f.loop.SetMediaStore(storage)
			}
			if tc.channel == "telegram" {
				app = &loopImageDestination{}
				f.loop.SetChannelManager(newStartedTestChannelManager(t, f.bus, f.media, tc.channel, app))
			}
			sid, turn := f.start(t, tc.channel)
			require.NoError(t, loopImageAwait(t, turn, "picture link turn"))
			assertLoopImageRequests(t, server, "lake at dawn")
			f.assertDisk(t, filename, picture)
			out := loopImageAssertResult(t, f, sid, toolCallID, filename, tc.shown)
			require.Equal(t, &generated.LibraryRef{WorkspaceId: ws, Path: path}, out.LibraryRef,
				"all three cases save to a Library, including the chat app")

			call := f.savedCall(t, sid, toolCallID)
			switch {
			case storage != nil:
				require.Equal(t, 1, storage.faultHits, "the real save reached the failing registration")
				require.Empty(t, f.mediaFor(t, sid))
				require.NotContains(t, call.Result, "media")
			case app != nil:
				_, received := app.messages()
				require.Len(t, received, 1)
				f.assertHandedOver(t, received[0], toolCallID, filename, picture)
			default:
				messages := f.mediaFor(t, sid)
				require.Len(t, messages, 1)
				f.assertHandedOver(t, messages[0], toolCallID, filename, picture)
			}

			model := loopImageModelText(t, f, toolCallID)
			var wantLinks []string
			if tc.wantLink {
				wantLinks = []string{link}
			}
			for _, carrier := range []struct{ name, text string }{
				{"model", model},
				{"live", f.liveEnd(t, sid, toolCallID).Result},
				{"saved", loopImageSavedText(t, call)},
			} {
				lines := strings.Split(carrier.text, "\n")
				assert.Equal(t, tc.closing, lines[len(lines)-1], "%s: delivery sentence is the final line", carrier.name)
				assert.Equal(t, wantLinks, imageLibraryLinkLines(carrier.text), "%s: complete list of link lines", carrier.name)
			}
			if tc.wantLink {
				links := imageLibraryLinkLines(model)
				require.Len(t, links, 1, "the tool provided one link to the model")
				assertImageLinkOpensFile(t, links[0], ws, path, filepath.Join(f.workDir, filepath.FromSlash(path)))
			}
		})
	}
}

func imageLibraryLinkLines(text string) []string {
	var links []string
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "link:") {
			links = append(links, line)
		}
	}
	return links
}

func assertImageLinkOpensFile(t *testing.T, line, wantWS, wantRel, savedPath string) {
	t.Helper()
	href, ok := strings.CutPrefix(line, "link: ")
	require.True(t, ok, "ready-made file link prefix")
	ws, rel, ok := library.ParseLibraryLink(href)
	require.True(t, ok, "valid Library file link")
	require.Equal(t, wantWS, ws)
	require.Equal(t, wantRel, rel)
	root, err := library.OpenRoot(config.OmnipusHomeDir(), ws)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, root.Close()) })
	file, linked, err := root.OpenFileForDownload(rel)
	require.NoError(t, err, "the linked file opens through the Library")
	t.Cleanup(func() { assert.NoError(t, file.Close()) })
	saved, err := os.Stat(savedPath)
	require.NoError(t, err)
	assert.True(t, os.SameFile(saved, linked), "the link opens the exact saved file, not a copy or a different picture")
}

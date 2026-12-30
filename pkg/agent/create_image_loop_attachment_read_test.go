//go:build s1seams

package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/media"
	medialibrary "github.com/elicify-ai/omnipus/pkg/media/library"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageAnnouncedPictureAndPDFPathsOpenInTheSameTurn(t *testing.T) {
	png := imagefixture.Picture(t, color.NRGBA{B: 88, G: 24, A: 255})
	pdf := pdf1968TextPDF(t, 1, true)
	for _, row := range []struct {
		name, path, mime string
		data             []byte
		workspaceRef     bool
	}{
		{"picture-plain-ref", "images/boat.png", "image/png", png, false},
		{"picture-workspace-ref", ".library/uploaded-boat.png", "image/png", png, true},
		{"PDF-plain-ref", "documents/offer.pdf", "application/pdf", pdf, false},
		{"PDF-workspace-ref", ".library/uploaded-offer.pdf", "application/pdf", pdf, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			const human = "Open my attachment with read_file in this turn."
			var f *loopImageFixture
			announced := make(chan []string, 1)
			script := make([]providers.ToolCall, 1)
			step := loopImageStep(script...)
			step.onCall = func() {
				var paths []string
				for _, m := range f.provider.Requests()[0] {
					if m.Role != "user" || !strings.HasPrefix(m.Content, human) {
						continue
					}
					for _, line := range strings.Split(m.Content, "\n") {
						if payload, found := strings.CutPrefix(line, "[user uploaded: "); found {
							if announcedPath, valid := strings.CutSuffix(payload, "]"); valid {
								paths = append(paths, announcedPath)
							}
						}
					}
				}
				announced <- paths
				actual := ""
				if len(paths) == 1 {
					actual = paths[0]
				}
				script[0] = loopFixtureCall("read-announced-binary", "read_file", map[string]any{"path": actual})
			}
			f = newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
				offerToolLevels(cfg, "read_file")
				cfg.Sandbox.ToolPolicies = map[string]string{"create_image": "allow", "read_file": "allow"}
			}, step, loopImageTerminal())
			if row.mime == "application/pdf" {
				f.loop.SetCapabilityCatalog(pdf1968Catalog(t, []pdf1968ProviderRow{
					pdf1968CapableRow("fx/attachment-reader", "scripted-model", nil),
				}))
			}
			reads := make(chan attachedReadEvidence, 1)
			require.NoError(t, f.loop.MountHook(NamedHook("observe-real-attachment-read", loopImageToolGate{
				after: func(_ context.Context, call *ToolResultHookResponse) {
					if call.Tool == "read_file" && call.Result != nil {
						out := attachedReadEvidence{Path: call.Arguments["path"], Error: call.Result.IsError}
						for _, item := range call.Result.InspectionImages {
							out.Images = append(out.Images, bytes.Clone(item.Bytes))
						}
						for _, item := range call.Result.InspectionPDFs {
							out.PDFs = append(out.PDFs, bytes.Clone(item.Bytes))
						}
						reads <- out
					}
				},
			})))
			ref := makeA2BinaryAttachment(t, f, row.path, row.mime, row.data, row.workspaceRef)
			meta, err := f.store.NewSession(session.SessionTypeChat, loopImageChat, loopImageAgent)
			require.NoError(t, err)
			ws := testHarnessWorkspaceMembershipID
			require.NoError(t, f.store.SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &ws}))
			ctx, cancel := context.WithTimeout(context.Background(), loopImageWait)
			defer cancel()
			_, err = f.loop.runAgentLoop(ctx, f.tool, processOptions{
				SessionKey: meta.ID, Channel: loopImageChat, ChatID: meta.ID, WorkspaceID: ws,
				UserMessage: human, DefaultResponse: defaultResponse, TranscriptSessionID: meta.ID, TranscriptStore: f.store, Media: []string{ref},
			})
			require.NoError(t, err)
			require.Equal(t, []string{row.path}, loopImageAwait(t, announced, "exact path announced to the model"))
			want := attachedReadEvidence{Path: row.path}
			if row.mime == "image/png" {
				want.Images = [][]byte{row.data}
			} else {
				want.PDFs = [][]byte{row.data}
			}
			require.Equal(t, want, loopImageAwait(t, reads, "the real read_file result and captured bytes"),
				"exact announced path must open the original PNG/PDF, not the attachment's display derivative")
			require.Equal(t, "success", f.savedCall(t, meta.ID, "read-announced-binary").Status)
		})
	}
}

func TestA2CreateImageResolverWithoutTurnKeepsOrdinaryUploadAnnouncement(t *testing.T) {
	const human, rel = "Look at the photo.", ".library/uploaded-boat.png"
	f := newLoopImageFixture(t)
	png := imagefixture.Picture(t, color.NRGBA{G: 112, A: 255})
	for _, row := range []struct {
		name         string
		workspaceRef bool
		wantText     string
	}{
		{"recorded workspace upload", true, human + "\n\n[user uploaded: " + rel + "]"},
		{"legacy reference", false, human},
	} {
		t.Run(row.name, func(t *testing.T) {
			ref := makeA2BinaryAttachment(t, f, rel, "image/png", png, row.workspaceRef)
			input := []providers.Message{{Role: "user", Content: human, Media: []string{ref}}}
			got := resolveMediaRefsWithOffload(input, f.media, 1<<20, "", "scripted-model", nil, nil, nil, testHarnessWorkspaceMembershipID)
			require.Len(t, got, 1)
			require.Equal(t, row.wantText, got[0].Content)
			require.Equal(t, []string{"data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}, got[0].Media,
				"without a turn both references still deliver the original PNG")
		})
	}
}

// Paired with the Telegram channel's real downloader/bus control. This half
// starts at that carrier, without replacing the production media presentation.
func TestA2CreateImageTelegramPhotoStaysInlineWithoutInventingALibraryPath(t *testing.T) {
	const human = "A photo from the person\n[image: photo]"
	f := newLoopImageFixture(t, loopImageTerminal())
	photo := imagefixture.TelegramPhoto(t)
	dir := media.TempDir()
	require.NoError(t, os.MkdirAll(dir, 0o700))
	path := filepath.Join(dir, "telegram-fixture-photo.jpg")
	require.NoError(t, os.WriteFile(path, photo, 0o600))
	ref, err := f.media.Store(path, media.MediaMeta{Filename: "photo.jpg", Source: "telegram", CleanupPolicy: media.CleanupPolicyForgetOnly},
		"telegram-photo-attachment-fixture")
	require.NoError(t, err)
	sid, err := f.store.NewSession(session.SessionTypeChat, "telegram", loopImageAgent)
	require.NoError(t, err)
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, f.store.SetMeta(sid.ID, session.MetaPatch{WorkspaceID: &ws}))
	ctx, cancel := context.WithTimeout(context.Background(), loopImageWait)
	defer cancel()
	_, err = f.loop.runAgentLoop(ctx, f.tool, processOptions{
		SessionKey: sid.ID, Channel: "telegram", ChatID: "91", WorkspaceID: ws,
		UserMessage: human, DefaultResponse: defaultResponse, TranscriptSessionID: sid.ID, TranscriptStore: f.store, Media: []string{ref},
	})
	require.NoError(t, err)
	requests := f.provider.Requests()
	require.Len(t, requests, 1, "the connector photo reaches a real chat-model request")
	var matching []providers.Message
	for _, msg := range requests[0] {
		if msg.Role == "user" && strings.HasPrefix(msg.Content, human) {
			matching = append(matching, msg)
		}
	}
	require.Len(t, matching, 1)
	require.Len(t, matching[0].Media, 1, "the attached photo is on the same model input")
	// ADR-051 normalizes decodable images to PNG at this size. Compare the
	// actual pixels with the downloaded JPEG, not its compressed encoding.
	want, err := jpeg.Decode(bytes.NewReader(photo))
	require.NoError(t, err)
	got := decodePNGDataURL(t, matching[0].Media[0])
	require.Equal(t, want.Bounds(), got.Bounds())
	for y := want.Bounds().Min.Y; y < want.Bounds().Max.Y; y++ {
		for x := want.Bounds().Min.X; x < want.Bounds().Max.X; x++ {
			require.Equal(t, color.NRGBAModel.Convert(want.At(x, y)), color.NRGBAModel.Convert(got.At(x, y)), "photo pixel (%d, %d)", x, y)
		}
	}
	require.Equal(t, human, matching[0].Content, "the as-before chat-app photo is not given a made-up Library path")
}

type attachedReadEvidence struct {
	Path   any
	Error  bool
	Images [][]byte
	PDFs   [][]byte
}

func makeA2BinaryAttachment(t *testing.T, f *loopImageFixture, rel, mime string, data []byte, workspaceRef bool) string {
	t.Helper()
	path := filepath.Join(f.workDir, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, data, 0o600))
	name := filepath.Base(path)
	if !workspaceRef {
		return loopImageAttachmentRef(t, f, path, name, mime)
	}
	ws := testHarnessWorkspaceMembershipID
	lib, err := medialibrary.New(config.OmnipusHomeDir(), ws)
	require.NoError(t, err)
	ref, _, err := lib.UploadFixture(name, bytes.NewReader(data))
	require.NoError(t, err)
	_, id, parsed := media.ParseWorkspaceRef(ref)
	require.True(t, parsed, "the fixture produced a real workspace-media reference")
	require.NoError(t, lib.SetLibraryPath(id, rel))
	RecordUploadWorkPath(ref, rel) // This fixture sets up the existing upload association; T-44 uses the actual REST upload handler.
	f.media.SetWorkspaceLibraryProvider(func(id string) (media.WorkspaceLibraryResolver, error) {
		if id != ws {
			return nil, os.ErrNotExist
		}
		return lib, nil
	})
	return ref
}

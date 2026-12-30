//go:build s1seams

package agent

import (
	"context"
	"fmt"
	"image/color"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageRecordsTwoSameModelCallsBeforeWritingEachFile(t *testing.T) {
	const firstID, secondID = "first-image-record", "second-image-record"
	first := imagefixture.Picture(t, color.NRGBA{B: 142, A: 255})
	second := imagefixture.Picture(t, color.NRGBA{R: 142, A: 255})
	server := loopImageProvider(t, func(req imagefixture.Request) imagefixture.Reply {
		if req.Fields["prompt"] == firstID {
			return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(first, loopImageUsage)}
		}
		return imagefixture.Reply{Status: http.StatusOK, Body: imagefixture.Answer(second, `{"prompt_tokens":5,"completion_tokens":7}`)}
	})
	f := newLoopImageFixture(t, loopImageStep(loopImageCall(firstID, firstID, "first.png")),
		loopImageStep(loopImageCall(secondID, secondID, "second.png")), loopImageTerminal())
	sid := imageRecordingSession(t, f).ID
	paths := map[string]string{firstID: "first.png", secondID: "second.png"}
	beforeFile := make(chan a2RecordBeforeFile, 2)
	realRecord := f.loop.recordImageCall(f.tool.ID)
	// Use the real tool, provider and recorder. Observe around the recorder
	// synchronously, while file creation is still ordered by the tool itself.
	f.tool.Tools.RegisterReplacing(tools.NewCreateImageTool(tools.CreateImageDeps{
		AgentHome: f.tool.Home, MediaStore: f.media, MaxPictureBytes: 1 << 20,
		Setting: f.loop.imageSetting, Facts: f.loop.imageFacts, CanChange: f.loop.imageCanChange,
		Caller: func(provider string, recheck func() error) (images.Caller, error) {
			return providers.NewImageCaller(provider, 1<<20, f.loop.imageStores, recheck)
		},
		Record: func(ctx context.Context, call tools.ImageCall) error {
			name, known := paths[call.CallID]
			if !known {
				return fmt.Errorf("fixture: unexpected call id %q", call.CallID)
			}
			path := filepath.Join(f.workDir, "images", name)
			_, before := os.Stat(path)
			appendErr := realRecord(ctx, call)
			rows, scanErr := a2ReadImageRecords(f.store.BaseDir(), sid)
			_, after := os.Stat(path)
			select {
			case beforeFile <- a2RecordBeforeFile{call.CallID, before, appendErr, scanErr, after, rows}:
			default:
				return fmt.Errorf("fixture: extra recorder call %q", call.CallID)
			}
			return appendErr
		},
	}))
	imageRecordingRunTurn(t, f, sid, nil)
	assertLoopImageRequests(t, server, firstID, secondID)
	wantTokens := [][3]int{{10, 20, 30}, {5, 7, 12}}
	for i, id := range []string{firstID, secondID} {
		got := loopImageAwait(t, beforeFile, "durable archive inspected before file write")
		require.Equal(t, id, got.id)
		require.ErrorIs(t, got.before, os.ErrNotExist, "file must not predate recording")
		require.NoError(t, got.appendErr)
		require.NoError(t, got.scanErr)
		require.ErrorIs(t, got.after, os.ErrNotExist, "the durable entry must exist while the named picture still does not")
		a2AssertSameModelImageRecords(t, got.rows, wantTokens[:i+1])
	}
	require.Empty(t, beforeFile)
	a2AssertSameModelImageRecords(t, f.imageRecords(t, sid), wantTokens)
	meta, err := f.store.GetMeta(sid)
	require.NoError(t, err)
	require.Equal(t, session.ModelTokens{In: 15, Out: 27, Total: 42, Pictures: 2}, meta.Stats.ByModel[imagefixture.Model])
	f.assertDisk(t, "first.png", first)
	f.assertDisk(t, "second.png", second)
	loopImageAssertResult(t, f, sid, firstID, "first.png", true)
	loopImageAssertResult(t, f, sid, secondID, "second.png", true)
}

type a2RecordBeforeFile struct {
	id                                string
	before, appendErr, scanErr, after error
	rows                              []session.TranscriptEntry
}

func a2ReadImageRecords(base, sid string) ([]session.TranscriptEntry, error) {
	archive, err := session.NewArchiveDayStore(base, sid)
	if err != nil {
		return nil, err
	}
	var rows []session.TranscriptEntry
	err = archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
		if record.Type == "image_call" {
			rows = append(rows, record.TranscriptEntry)
		}
		return true
	})
	return rows, err
}

func a2AssertSameModelImageRecords(t *testing.T, rows []session.TranscriptEntry, tokens [][3]int) {
	t.Helper()
	require.Len(t, rows, len(tokens))
	for i, entry := range rows {
		require.Equal(t, [3]string{loopImageAgent, imagefixture.Provider, imagefixture.Model}, [3]string{entry.AgentID, entry.ProviderID, entry.ModelID})
		require.Equal(t, tokens[i], [3]int{entry.PromptTokens, entry.CompletionTokens, entry.Tokens})
	}
}

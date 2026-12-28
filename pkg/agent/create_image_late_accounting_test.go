//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestCreateImageSavesWhileAccountingOutcomeIsUnknown(t *testing.T) {
	const id, name = "late-count-picture", "late-count.png"
	picture := imagefixture.Picture(t, color.NRGBA{G: 165, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixture(t, loopImageStep(loopImageCall(id, id, name)), loopImageTerminal())
	readToolLog := captureLogFile(t, logger.INFO)
	lateLog, err := os.Create(filepath.Join(t.TempDir(), "late-count.jsonl"))
	require.NoError(t, err)
	oldLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(lateLog, nil)))
	t.Cleanup(func() {
		slog.SetDefault(oldLogger)
		require.NoError(t, lateLog.Close())
	})

	type finishedWrite struct {
		sid  string
		late bool
		err  error
	}
	ended := make(chan finishedWrite, 2)
	begun := make(chan string, 2)
	gate := newLoopImageGate()
	defer gate.unblock()
	t.Cleanup(testseam.SetImageCallWrite(func(sid string) {
		begun <- sid
		<-gate.open
	}, func(sid string, late bool, err error) {
		ended <- finishedWrite{sid, late, err}
	}))
	saved := make(chan struct{}, 1)
	require.NoError(t, f.loop.MountHook(NamedHook("observe-picture-saved", loopImageToolGate{
		after: func(_ context.Context, call *ToolResultHookResponse) {
			if call.Tool == "create_image" {
				saved <- struct{}{}
			}
		},
	})))

	sid, turn := f.start(t, loopImageChat)
	require.Equal(t, sid, loopImageAwait(t, begun, "real count writer entered the session lock"))
	// The file is already there when the tool returns, while the actual count
	// writer is still held. The real finish deadline, not a sleep, allows that.
	loopImageAwait(t, saved, "picture saved without waiting for the count to finish")
	f.assertDisk(t, name, picture)
	require.Empty(t, ended, "the count has not finished while the writer is held")
	toolLog := readToolLog()
	require.Equal(t, 1, strings.Count(toolLog, "it is not known yet whether the picture was counted"))
	require.Contains(t, toolLog, "the write has started and its outcome is not known yet")
	require.Contains(t, toolLog, "context deadline exceeded")
	require.NotContains(t, toolLog, "the picture was not counted", "the tool cannot report a definite outcome yet")

	gate.unblock()
	finish := loopImageAwait(t, ended, "admitted count eventually finished")
	require.Equal(t, sid, finish.sid)
	require.True(t, finish.late, "accounting finished after the caller stopped waiting")
	require.NoError(t, finish.err)
	require.NoError(t, loopImageAwait(t, turn, "picture turn completed"))
	log, err := os.ReadFile(lateLog.Name())
	require.NoError(t, err)
	var matching []string
	for line := range strings.SplitSeq(string(log), "\n") {
		if strings.Contains(line, "after its caller stopped waiting") {
			matching = append(matching, line)
		}
	}
	require.Len(t, matching, 1, "one late accounting diagnostic")
	require.Contains(t, matching[0], "image call counted after its caller stopped waiting")
	require.Contains(t, matching[0], `"session_id":"`+sid+`"`)
	require.Contains(t, matching[0], `"call_id":"`+id+`"`)
	require.Empty(t, begun, "the tool did not retry accounting")
	require.Empty(t, ended, "there was exactly one finished count write")
	f.assertCount(t, sid, 1)
	loopImageAssertResult(t, f, sid, id, name, true)
	assertLoopImageRequests(t, server, id)
}

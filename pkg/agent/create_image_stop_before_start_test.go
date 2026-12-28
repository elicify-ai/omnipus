//go:build s1seams

package agent

import (
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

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
}

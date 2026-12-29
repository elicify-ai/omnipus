//go:build s1seams

package agent

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestA2CreateImageClosedBusKeepsPictureSuccessAndLogsOneWarning(t *testing.T) {
	const warning = "Failed to hand tool media to the bus"
	picture := imagefixture.Picture(t, color.NRGBA{G: 79, B: 54, A: 255})
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixture(t,
		loopImageStep(loopImageCall("control", "control", "control.png")), loopImageTerminal(),
		loopImageStep(loopImageCall("bus-failure", "closed-bus", "closed-bus.png")), loopImageTerminal())
	require.NoError(t, f.loop.MountHook(NamedHook("fixture-close-media-bus", loopImageToolGate{
		after: func(_ context.Context, call *ToolResultHookResponse) {
			if call.Tool == "create_image" && call.Result != nil && call.Result.CreatedPicture != nil &&
				call.Result.CreatedPicture.Path == "images/closed-bus.png" {
				f.bus.Close()
			}
		},
	})))
	readLog := captureLogFile(t, logger.INFO)
	loopImageControl(t, f, server, picture)
	assert.Zero(t, strings.Count(readLog(), warning), "the real successful bus handover writes no failure warning")
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, turn, "picture sent to a closed bus"))
	assertLoopImageRequests(t, server, "control", "closed-bus")
	f.assertDisk(t, "closed-bus.png", picture)
	f.assertCount(t, sid, 1)
	loopImageAssertResult(t, f, sid, "bus-failure", "closed-bus.png", false)
	assert.NotContains(t, f.savedCall(t, sid, "bus-failure").Result, "media")
	assert.Equal(t, 1, strings.Count(readLog(), warning), "one failure at this boundary, one warning")
	select {
	case _, open := <-f.bus.OutboundMediaChan():
		assert.False(t, open, "the bus fault actually closed the observed destination")
	default:
		t.Fatal("fixture did not close the media bus")
	}
}

func TestA2CreateImageStopRefusesWaitingAutoApprovedToolWithoutAuditRow(t *testing.T) {
	picture := imagefixture.Picture(t, color.NRGBA{B: 149, A: 255})
	a := newLoopImageHeldAnswer()
	defer a.gate.unblock()
	server := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return a.reply(picture) })
	control := loopFixtureCall("read-control", "read_file", map[string]any{"path": "read-control.txt"})
	waiting := loopFixtureCall("read-waiting", "read_file", map[string]any{"path": "read-waiting.txt"})
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		offerToolLevels(cfg, "read_file")
		cfg.Sandbox.AutoApprove = true
		cfg.Sandbox.ToolPolicies = map[string]string{"read_file": "ask", "create_image": "allow"}
	}, loopImageStep(control), loopImageTerminal(),
		loopImageStep(loopImageCall("picture", "hold", "hold-for-audit.png"), waiting), loopImageTerminal())
	f.tool.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{"read_file": "ask", "create_image": "allow"}})
	for _, name := range []string{"read-control.txt", "read-waiting.txt"} {
		require.NoError(t, os.WriteFile(filepath.Join(f.workDir, name), []byte("opened in Auto: "+name), 0o600))
	}
	readAudit := swapAuditLogger(t, f.loop)
	controlID, controlTurn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, controlTurn, "Auto-approved control"))
	require.Equal(t, []string{"read-control"}, f.started(controlID))
	assert.Contains(t, loopImageModelText(t, f, "read-control"), "opened in Auto: read-control.txt")
	sid, turn := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, a.flushed, "picture running before Stop"))
	f.stop(t, sid)
	a.gate.unblock()
	require.False(t, loopImageAwait(t, a.exited, "picture answer completed in grace"))
	require.NoError(t, loopImageAwait(t, turn, "turn with skipped waiting read"))
	assert.Equal(t, []string{"picture"}, f.started(sid))
	assertLoopImageRequests(t, server, "hold")
	rows := auditRowsFor(readAudit(), audit.EventToolAutoApproved, "read_file")
	require.Len(t, rows, 1, "the two eligible reads produce only the control's Auto approval, never the one refused after Stop")
	assert.Equal(t, "agent:"+loopImageAgent+":session:"+controlID, rows[0]["session_id"], "the remaining approval belongs to the turn that really ran read_file")
}

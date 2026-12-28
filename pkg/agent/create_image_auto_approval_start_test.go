//go:build s1seams

package agent

import (
	"image/color"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/imagefixture"
)

func TestCreateImageAutoApprovalIsAuditedOnlyAfterStartAdmission(t *testing.T) {
	const admitted, waiting = "admitted-picture", "waiting-picture"
	picture := imagefixture.Picture(t, color.NRGBA{B: 149, A: 255})
	peer := loopImageProvider(t, func(imagefixture.Request) imagefixture.Reply { return loopImageReply(picture) })
	f := newLoopImageFixtureWithConfig(t, func(cfg *config.Config) {
		cfg.Sandbox.AutoApprove = true
		cfg.Sandbox.ToolPolicies["create_image"] = "ask"
	}, loopImageStep(loopImageCall(admitted, admitted, "admitted.png")), loopImageTerminal(),
		loopImageStep(loopImageCall(waiting, waiting, "waiting.png")), loopImageTerminal())
	f.tool.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{"create_image": "ask"}})
	readAudit := swapAuditLogger(t, f.loop)
	gate := newLoopImageGate()
	defer gate.unblock()
	t.Cleanup(testseam.SetBeforeToolStart(func(id string) {
		if id == waiting {
			gate.enter.Do(func() { close(gate.arrived) })
			<-gate.open
		}
	}))

	controlID, control := f.start(t, loopImageChat)
	require.NoError(t, loopImageAwait(t, control, "admitted turn completed"))
	require.Equal(t, []string{admitted}, f.started(controlID))
	assertLoopImageRequests(t, peer, admitted)
	f.assertDisk(t, "admitted.png", picture)
	sid, turn := f.start(t, loopImageChat)
	loopImageAwait(t, gate.arrived, "waiting picture reached the start gate")
	f.stop(t, sid)
	gate.unblock()
	require.NoError(t, loopImageAwait(t, turn, "stopped turn completed"))
	require.Empty(t, f.started(sid), "Stop wins the start reservation")
	assertLoopImageRequests(t, peer, admitted)
	f.assertDisk(t, "waiting.png", nil)
	archive, err := session.NewArchiveDayStore(f.store.BaseDir(), sid)
	require.NoError(t, err)
	var paired []string
	require.NoError(t, archive.ScanAll(func(_ session.ArchiveAddress, record session.ArchiveRecord) bool {
		if m := record.ModelMessage; m != nil && m.Role == "tool" && m.ToolCallID == waiting {
			require.NotNil(t, record.ToolResultFor)
			require.Equal(t, waiting, record.ToolResultFor.ToolCallID)
			paired = append(paired, m.Content)
		}
		return true
	}))
	require.Equal(t, []string{stopSkipMessage}, paired)
	// Reading the audit closes its writer. Wait until both turns have exited.
	approved := auditRowsFor(readAudit(), audit.EventToolAutoApproved, "create_image")
	approvedSessions := make([]any, len(approved))
	for i, row := range approved {
		approvedSessions[i] = row["session_id"]
	}
	require.Equal(t, []any{"agent:" + loopImageAgent + ":session:" + controlID}, approvedSessions,
		"exactly one Auto approval, for the call admitted to start")
}

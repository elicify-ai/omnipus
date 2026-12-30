package agent

import (
	"context"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/stretchr/testify/require"
)

func TestOneOrigin01WebKeepsLoginWhenNonPersonInputJoins(t *testing.T) {
	t.Run("helper_report", oneOriginWebHelperReport)
	t.Run("judge_result", func(t *testing.T) {
		oneOriginWebNotice(t, "verdict", "The Judge found that the work meets the criteria.")
	})
	t.Run("restart_notice", func(t *testing.T) {
		oneOriginWebNotice(t, "restart", "A helper stopped during restart; continue the work here.")
	})
	t.Run("reminder", func(t *testing.T) { oneOriginWebNotice(t, "reminder", "Request fixture-request is still unanswered.") })
}

func oneOriginWebHelperReport(t *testing.T) {
	w := newOneOriginWorld(t, false)
	leadGate, childGate := oneOriginHold(t), oneOriginHold(t)
	const report = "The helper finished preparing the report."
	w.observeModel(t, func(ctx context.Context, sid string, n int) error {
		if sid == w.lead && n == 1 {
			return leadGate.wait(ctx)
		}
		if sid == w.lead || n != 0 {
			return nil
		}
		if err := childGate.wait(ctx); err != nil {
			return err
		}
		return w.installHelperScript(ctx, sid, n, wu5Stop(report))
	})
	w.model.setScript(w.lead, []providers.LLMResponse{oneOriginDelegate("launch-reporting-helper"), wu5BashCall("report-boundary", "echo ready"), oneOriginProbe("after-helper-report"), wu5Stop("joined work finished")})
	finish := w.start(t, w.input(t, "web", "Ask the helper to prepare the report, then run the command."))
	oneOriginAwait(t, leadGate.entered, "lead still active after launching helper")
	oneOriginAwait(t, childGate.entered, "actual helper model request")
	childGate.open()
	joinGoalFixtureRuns(t, w.al)
	leadGate.open()
	finish()
	w.helperID(t, w.lead, "launch-reporting-helper")
	w.sawInput(t, 2, report)
	oneOriginCheck(t, w.model.resultForCall(w.lead, "after-helper-report"), true, "")
}

func oneOriginWebNotice(t *testing.T, reason, text string) {
	t.Helper()
	w := newOneOriginWorld(t, false)
	gate := oneOriginHold(t)
	w.observeModel(t, func(ctx context.Context, sid string, n int) error {
		if sid == w.lead && n == 0 {
			return gate.wait(ctx)
		}
		return nil
	})
	w.model.setScript(w.lead, []providers.LLMResponse{wu5BashCall("notice-boundary", "echo ready"), oneOriginProbe("after-notice-join"), wu5Stop("joined work finished")})
	finish := w.start(t, w.input(t, "web", "Keep working and take account of an incoming notice."))
	oneOriginAwait(t, gate.entered, "web turn waiting at the model")
	if reason == "reminder" {
		// The request has already been delivered and remains unanswered.
		const request = "fixture-request"
		w.al.pendingRequests.Store(request, w.lead)
		w.al.deliveredRequests.Store(request, struct{}{})
		w.al.remindUnansweredRequests(w.lead)
		msg := w.inbound(t, func(msg bus.InboundMessage) bool {
			return msg.Metadata[requestReminderMetadataKey] == "1" && msg.SessionID == w.lead
		})
		require.NoError(t, w.al.enqueueSteeringFromMessage(msg))
	} else {
		// Deliver a notice at the producer boundary; the result/restart itself
		// is upstream of the wake and does not run as part of this test.
		delivery, err := w.al.WakeSession(context.Background(), w.lead, reason, w.lead+":fixture-notice", text)
		require.NoError(t, err)
		require.Equal(t, steer.DeliveryQueuedIntoLiveTurn, delivery.Outcome)
	}
	gate.open()
	finish()
	w.sawInput(t, 1, text)
	oneOriginCheck(t, w.model.resultForCall(w.lead, "after-notice-join"), true, "")
}

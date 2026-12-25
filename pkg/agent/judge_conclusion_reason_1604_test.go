package agent

// Notifications spec §13.2 (judge_conclusion_failed), §11.4 item 4 and S-132:
// only a failed save with a known cause names that cause, in plain words. A
// failed delivery and an unknown cause keep the plain sentence, with the error
// in the detail only. The line never carries raw error text or a file path.

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// judgeConclusionPlain is the catalogue's plain sentence for the code
// (contracts/asyncapi.yaml).
const judgeConclusionPlain = "The Judge's conclusion could not be fully saved or delivered. " +
	"Check disk space, file permissions and the chat's channel connection, then reload the chat. " +
	"Set Detail level to Verbose in chat settings for details."

// judgeConclusionSaveFailures runs a real adjudication whose conclusion save
// fails with fault and returns the notices raised.
func judgeConclusionSaveFailures(t *testing.T, fault error) []ErrorPayload {
	t.Helper()
	noJudgeWait(t)
	original := appendGoalConclusionFn
	t.Cleanup(func() { appendGoalConclusionFn = original })
	appendGoalConclusionFn = func(*AgentLoop, *session.UnifiedStore, string, string, string) error {
		return fault // the file-system write is the only thing that fails
	}
	al, agentInst, _, sid := newChannelGoal(t, "webchat", "c1604-reason")
	sub := al.SubscribeEvents(256)
	t.Cleanup(func() { al.UnsubscribeEvents(sub.ID) })
	drainOutbound(al.bus)

	al.redriveGoalAdjudication(&goalDeferredAdjudicationWork{
		agentInst: agentInst, sessionID: sid, claimText: "RESULT-1604-REASON done",
	})

	payloads := r3DrainConclusionPayloads(sub)
	require.NotEmpty(t, payloads, "a failed conclusion save must be raised visibly")
	return payloads
}

func TestJudgeConclusionFailureLineNamesOnlyKnownCauses(t *testing.T) {
	const notes = "/var/lib/omnipus-1604/private-notes.jsonl"
	rows := []struct {
		name string
		// fault is what the save returns; detailHas is part of it that
		// stays in the detail; notOnLine must not reach the line.
		fault     error
		want      string
		detailHas string
		notOnLine []string
	}{
		{
			name:      "an unknown cause keeps the plain sentence",
			fault:     errors.New("the record index rejected the entry"),
			want:      judgeConclusionPlain,
			detailHas: "rejected the entry",
			notOnLine: []string{"rejected the entry", "record index"},
		},
		{
			name:      "an unknown cause naming a file keeps the plain sentence",
			fault:     &fs.PathError{Op: "write", Path: notes, Err: syscall.EIO},
			want:      judgeConclusionPlain,
			detailHas: "input/output error",
			notOnLine: []string{"/var/lib", "private-notes", "input/output"},
		},
		{
			name:      "a full disk is named without the file or the raw error",
			fault:     &fs.PathError{Op: "write", Path: notes, Err: syscall.ENOSPC},
			want:      "I couldn't save the Judge's conclusion: the disk is full. Reload the chat; if it repeats, check disk space.",
			detailHas: "no space left on device",
			notOnLine: []string{"/var/lib", "private-notes", "no space left"},
		},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			for _, payload := range judgeConclusionSaveFailures(t, row.fault) {
				wire := WireLLMError(payload)

				assert.Equal(t, row.want, payload.Message)
				assert.Equal(t, row.want, wire.Message)
				for _, raw := range row.notOnLine {
					assert.NotContains(t, wire.Message, raw)
				}
				assert.Contains(t, r3InternalConclusionDetail(t, payload), row.detailHas)
			}
		})
	}
}

func TestJudgeConclusionDeliveryFailureKeepsThePlainSentence(t *testing.T) {
	al, _, _, sid := newChannelGoal(t, "telegram", "tg-1604-delivery")
	events, stop := recordAgentEvents(t, al)
	al.bus.Close() // the real transport rejects publication

	al.deliverGoalConclusionToRoute(sid, "Not verified: RESULT-1604-DELIVERY: done")
	stop()

	payloads := r3ConclusionErrorPayloads(events)
	require.NotEmpty(t, payloads, "a failed delivery must be raised visibly")
	for _, payload := range payloads {
		wire := WireLLMError(payload)

		assert.Equal(t, judgeConclusionPlain, payload.Message)
		assert.Equal(t, judgeConclusionPlain, wire.Message)
		assert.Contains(t, r3InternalConclusionDetail(t, payload), "could not be delivered")
	}
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// task_failed_cause_2358_test.go pins issue #2358: when a task run fails
// because the provider rejected the API key, the failure notification
// (task_failed, or schedule_failed for a Calendar run) must name that cause,
// as the task card already does, and must not say the cause is unknown.
//
// Oracles: the expected cause is the generated message catalogue's sentence for
// provider_auth_failed outside a chat (the neutral form, or the message itself
// where the catalogue gives no neutral form: a sentence without "I" serves
// both); the task's own result sentence is the one the operator-fix rows in
// task_run_operator_fix_test.go pin.
package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// outsideChatSentence is the catalogue sentence a surface outside a chat shows
// for code.
func outsideChatSentence(code string) string {
	if neutral := generated.LLMErrorNeutralMessages[code]; neutral != "" {
		return neutral
	}
	return generated.LLMErrorUserMessages[code]
}

func TestTaskFailureNotification_NamesTheRejectedKey_2358(t *testing.T) {
	want := outsideChatSentence("provider_auth_failed")
	unknown := outsideChatSentence("unknown")
	require.NotEmpty(t, want, "instrument: the catalogue has a sentence for a rejected key")
	require.NotEmpty(t, unknown, "instrument: the catalogue has the unknown-cause sentence")
	require.NotEqual(t, unknown, want, "instrument: the two sentences differ")

	cases := []struct {
		name     string
		calendar bool
		kind     generated.NotificationKind
	}{
		{name: "task run", kind: generated.NotificationKindTaskFailed},
		{name: "scheduled task run", calendar: true, kind: generated.NotificationKindScheduleFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			worker := &failingWorker{err: func() error {
				return &providers.FailoverError{
					Reason: providers.FailoverAuth, Provider: "acme-llm", Model: "test-model", Status: 401,
					Wrapped: &common.ProviderError{Status: 401, Body: opFixRawBody, BodyPreview: opFixRawBody},
				}
			}}
			al, judgeInst := newGoalLoopTestLoop(t, worker, nil)
			t.Cleanup(tools.SetTaskGoalEndedHook(al.recordTaskGoalOutcome))
			judgeInst.Provider = &b6ScriptedJudge{metFromCall: 1, reason: "unused"}
			tk := newRunLoopTask(t, al, nil)
			if tc.calendar {
				// The Calendar fire shape: a recurring trigger, then the
				// scheduler's reset before the triggered run.
				t2AttachRecurringTrigger(t, al, tk.ID)
				_, err := al.taskStore.SpawnReset(tk.ID)
				require.NoError(t, err, "fixture: the scheduler's re-fire reset")
			}

			log := &t2EventLog{}
			al.SetTaskNotificationHook(log.record)

			require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil))
			outcomes := t2WaitOutcome(t, log, 1)
			require.Len(t, outcomes, 1, "one outcome per run")
			require.Equal(t, tc.kind, outcomes[0].Kind)
			require.Equal(t, tk.ID, outcomes[0].TaskID)

			assert.NotEqual(t, unknown, outcomes[0].Cause,
				"#2358: the notification must not call a rejected key an unknown cause")
			assert.Equal(t, want, outcomes[0].Cause,
				"#2358: the notification names the rejected key")

			final, err := al.taskStore.Get(tk.ID)
			require.NoError(t, err)
			assert.Equal(t,
				"The task could not run: the provider key for acme-llm was rejected. "+
					"Fix it in Settings → Providers, then run the task again.",
				final.Result, "the task card keeps naming the rejected key")
		})
	}
}

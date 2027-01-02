//go:build !windows

package agent

// resume_identity_dispatch_1604_test.go — #1604. A delegation whose CLI never
// announced a conversation id cannot be continued. The continuation is answered
// with the resume-unavailable refusal, selected by error identity from the real
// driver's refusal. Spec: notifications-spec.md §13.8.3 row W14 (resume
// unavailable, chat and neutral forms, {cli} from the closed display names) and
// §13.8.5 row B16a (delegation_not_resumable, chat line and parent tool
// result); session-core-spec.md FR-043 and BDD-05.6 (visible failure, no fresh
// conversation).
//
// Retained session, vendor drivers and processes are all real; only the CLI is
// a stub program, which announces no conversation id and records its own argv.

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent/runner"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExternalRunResume_NoConversationIDIsRefusedAsResumeUnavailable(t *testing.T) {
	cases := []struct {
		cli, display, doneLine string
	}{
		{"claude-code", "Claude Code", `{"type":"result","subtype":"success","result":"ok"}`},
		{"codex", "Codex", `{"type":"turn.completed","usage":{"input_tokens":1,"output_tokens":1}}`},
		{"opencode", "OpenCode", `{"type":"session.complete"}`},
	}
	for _, tc := range cases {
		t.Run(tc.cli, func(t *testing.T) {
			t.Setenv(config.EnvHome, t.TempDir())
			al, ts := newExternalTestLoop(t, tc.cli, "")
			ts.agent.MaxIterations = extTestEffectiveLimit
			program, marker := t11bNativeProgram(t, t11bNativeCLI{cli: tc.cli, doneLine: tc.doneLine}, "program")
			t11bSaveRunSettings(t, al, tc.cli, program, "")
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()

			_, err := runExternalCLISubTurn(ctx, al, ts, "initial instruction")
			require.NoError(t, err, "instrument: the first run succeeds")
			require.Len(t, t11bNativeCalls(t, marker), 1, "instrument: the program really ran once")

			ts.opts.ExternalCLIResume = true
			result, resumeErr := runExternalCLISubTurn(ctx, al, ts, "new continuation instruction")

			require.Error(t, resumeErr)
			assert.ErrorIs(t, resumeErr, runner.ErrNoNativeConversation,
				"the driver's refusal keeps its identity through the dispatch")
			assert.ErrorIs(t, resumeErr, errExternalResumeUnavailable,
				"B16a: classes are selected by errors.Is on this sentinel")

			// The chat form is read from the generated catalogue, the neutral form
			// is the spec's sentence; both fill {cli} with the display name.
			chatTemplate := gen.LLMErrorUserMessages["delegation_not_resumable"]
			require.Contains(t, chatTemplate, "{cli}", "instrument: the catalogue sentence has its slot")
			wantChat := strings.ReplaceAll(chatTemplate, "{cli}", tc.display)
			require.True(t, strings.HasSuffix(wantChat,
				"its previous conversation can't be resumed. Start a new delegation."),
				"instrument: the catalogue sentence is the resume-unavailable form of W14")
			wantNeutral := "This delegation could not continue in " + tc.display +
				": its previous conversation can't be resumed. Start a new delegation."

			llm := TranslateTurnError(resumeErr)
			assert.Equal(t, CodeDelegationNotResumable, llm.Code)
			assert.Equal(t, wantChat, llm.Message)
			assert.Equal(t, wantNeutral, llm.NeutralMessage)

			require.NotNil(t, result, "B16a: the parent gets a tool result")
			assert.ErrorIs(t, result.Err, errExternalResumeUnavailable)
			assert.Contains(t, result.ForLLM, "delegation_not_resumable")
			assert.Contains(t, result.ForLLM, wantNeutral)

			assert.Len(t, t11bNativeCalls(t, marker), 1,
				"FR-043: a refused continuation starts no program again, fresh or otherwise")
		})
	}
}

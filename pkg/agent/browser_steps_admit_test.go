package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A refused call of its own keeps its one result in the conversation, word for
// word; only a step of browser_steps keeps its refusal for the list.
func TestAdmitAndCheckpoint_OnlyAStepKeepsItsRefusal(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCall("browser_click", `{}`).
		WithText("done")
	al := newAutoTestLoop(t, provider, false, nil)
	stub := installAutoStubs(t, al, "mia", []string{"browser_click"})["browser_click"]
	al.SetToolApprover(&autoRecordingApprover{approve: false})

	_, err := al.processDirectPrimaryForTest(context.Background(), "click", "steps-admit")
	require.NoError(t, err)
	assert.Zero(t, stub.calls.Load())

	var results []string
	for _, m := range provider.LastMessages() {
		if m.Role == "tool" {
			results = append(results, m.Content)
		}
	}
	cls, known := ClassifyDenial("user")
	require.True(t, known)
	assert.Equal(t, []string{denialPayloadJSON("browser_click", "user", cls)}, results)

	step := &agentLoopRunTurnToolsExecute{step: &stepCall{}}
	require.NoError(t, step.admitAndCheckpoint(toolResultAdmission{Content: "no", IsError: true}),
		"a step has no conversation to write to")
	assert.Equal(t, &tools.ToolResult{ForLLM: "no", IsError: true}, step.step.refusal)
}

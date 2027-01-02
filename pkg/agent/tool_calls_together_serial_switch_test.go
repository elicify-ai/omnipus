//go:build s1seams

package agent

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/providers"
)

// TestToolCallsTogether_SerialSwitchRunsTheSameCallsOneByOne: the same two
// lookups from one answer run at the same time, and one after the other when
// the switch is on. The results and their order are the same both times.
func TestToolCallsTogether_SerialSwitchRunsTheSameCallsOneByOne(t *testing.T) {
	const (
		callA, pathA, textA = "switch-a", "/switch-a", "SWITCH-BODY-A-2486"
		callB, pathB, textB = "switch-b", "/switch-b", "SWITCH-BODY-B-2486"
	)
	for _, serial := range []bool{false, true} {
		name := "together"
		if serial {
			name = "one by one"
		}
		t.Run(name, func(t *testing.T) {
			gate := newTogetherGate(pathA, pathB)
			t.Cleanup(gate.releaseAll)
			server := togetherFetchGateServer(t, gate, map[string]string{pathA: textA, pathB: textB}, nil)
			provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
				togetherFetchCall(callA, server.URL+pathA),
				togetherFetchCall(callB, server.URL+pathB),
			}).WithText("both lookups are done")
			al := newRepeatStopLoop(t, provider)
			registerTogetherFetchTool(t, al)
			al.SetToolCallsSerialForTest(serial)
			turn := startTogetherTranscriptTurn(t, al, nil, nil)

			if serial {
				_, ok := waitTogetherPaths(gate, []string{pathA}, togetherOverlapWait)
				require.True(t, ok, "the first lookup starts")
				<-time.After(togetherAbsenceWindow)
				require.Equal(t, []string{pathA}, gate.enteredPaths(), "the second lookup waits for the first")
				gate.releaseOne(pathA)
				_, ok = waitTogetherPaths(gate, []string{pathA, pathB}, togetherOverlapWait)
				require.True(t, ok, "the second lookup starts after the first")
				require.Equal(t, []string{pathA}, gate.finishedPaths(), "the first lookup had ended by then")
				gate.releaseOne(pathB)
			} else {
				entered, ok := waitTogetherPaths(gate, []string{pathA, pathB}, togetherOverlapWait)
				require.True(t, ok, "both lookups run at the same time; entered %v", entered)
				gate.releaseOne(pathB)
				gate.releaseOne(pathA)
			}
			require.True(t, turn.wait(togetherSettleWait), "the turn ends")
			require.NoError(t, turn.err)

			wantMax := 2
			if serial {
				wantMax = 1
			}
			assert.Equal(t, wantMax, togetherGateMaxActive(gate), "lookups open at the same time")
			results := togetherToolMessages(provider.LastMessages())
			require.Len(t, results, 2)
			for i, want := range []struct{ id, text string }{{callA, textA}, {callB, textB}} {
				assert.Equal(t, want.id, results[i].ToolCallID, "result %d", i+1)
				assert.Contains(t, results[i].Content, want.text, "result %d", i+1)
			}
		})
	}
}

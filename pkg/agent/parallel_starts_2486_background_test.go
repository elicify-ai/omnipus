//go:build !windows

package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// #2486 follow-on decision, case 5; bash-tool-spec.md FR-B9.
func TestParallelStarts2486_ThreeTenSecondBashJobsOverlapAndReportOnce(t *testing.T) {
	const trace = "case-five-order.txt"
	labels := []string{"qa-job-a", "qa-job-b", "qa-job-c"}
	calls := make([]providers.ToolCall, 0, len(labels))
	for _, label := range labels {
		command := fmt.Sprintf("printf 'start-%s\\n' >> %s && sleep 10 && printf 'end-%s\\n' >> %s && printf 'completed-%s\\n'", label, trace, label, trace, label)
		calls = append(calls, autoToolCall(label, "bash", fmt.Sprintf(`{"command":%q,"run_in_background":true}`, command)))
	}
	r, msgBus, tracePath := starts2486BashRig(t, trace, calls)
	r.endParent()
	done := r.startParent(t)
	jobs := make(map[string]string, len(labels))
	jobIDs := make(map[string]bool, len(labels))
	for range labels {
		reply := starts2486Receive(t, r.replies, "background start tool reply")
		require.Equal(t, "bash", reply.Tool)
		require.Contains(t, labels, string(reply.ToolCallID))
		require.NotContains(t, jobs, string(reply.ToolCallID), "same tool call answered twice")
		require.False(t, reply.IsError, "Bash denied its benign fixture command: %s", reply.Result)
		var result generated.BashSessionResult
		require.NoError(t, json.Unmarshal([]byte(reply.Result), &result))
		require.Equal(t, "running", result.Status)
		require.NotEmpty(t, result.SessionId)
		require.NotContains(t, jobIDs, result.SessionId, "two commands shared one session ID")
		jobs[string(reply.ToolCallID)] = result.SessionId
		jobIDs[result.SessionId] = true
	}
	require.NoError(t, starts2486Receive(t, done, "originating model turn ends"))

	reported := make(map[string]int, len(labels))
	for range labels {
		msg := starts2486Receive(t, msgBus.InboundChan(), "published Bash completion")
		starts2486RecordBashCompletion(t, r.parent, labels, jobs, msg, reported)
	}
	for draining := true; draining; {
		select {
		case msg := <-msgBus.InboundChan():
			starts2486RecordBashCompletion(t, r.parent, labels, jobs, msg, reported)
		default:
			draining = false
		}
	}
	for _, label := range labels {
		require.Equal(t, 1, reported[label], "one exact job completion for %s", label)
	}
	data, err := os.ReadFile(tracePath)
	require.NoError(t, err, "real process trace in the owned workspace")
	order := strings.Split(strings.TrimSpace(string(data)), "\n")
	require.Len(t, order, 6, "three actual process starts and three actual process ends")
	require.ElementsMatch(t, []string{"start-qa-job-a", "start-qa-job-b", "start-qa-job-c"}, order[:3], "all three commands started before any of them ended")
	require.ElementsMatch(t, []string{"end-qa-job-a", "end-qa-job-b", "end-qa-job-c"}, order[3:], "each ten-second command reached its end marker once")
	t.Logf("shared Bash process trace: %v; published completion counts: %v", order, reported)
}

func starts2486RecordBashCompletion(t *testing.T, parent string, labels []string, jobs map[string]string, msg bus.InboundMessage, counts map[string]int) {
	t.Helper()
	require.Equal(t, "async:bash", msg.Sender.CanonicalID)
	require.Equal(t, parent, msg.AsyncTranscriptSessionID, "notification must be delivered to the originating chat")
	var matched []string
	for _, label := range labels {
		if strings.Contains(msg.Content, "completed-"+label) {
			matched = append(matched, label)
		}
	}
	require.Len(t, matched, 1, "one real command output per completion; got %q", msg.Content)
	label := matched[0]
	require.Contains(t, msg.Content, jobs[label], "completion belongs to the started background session")
	counts[label]++
	require.Equal(t, 1, counts[label], "duplicate published completion for %s", label)
}

func starts2486BashRig(t *testing.T, trace string, calls []providers.ToolCall) (*starts2486Rig, *bus.MessageBus, string) {
	t.Helper()
	_, ws := iso1979Home(t)
	cfg, _ := baseLoopDenialTestConfig(t)
	cfg.Sandbox.ToolPolicies = config.DefaultToolPolicyCeiling()
	cfg.Sandbox.ToolPolicies["bash"] = "allow"
	offerToolLevels(cfg, "bash")
	p := &starts2486Provider{calls: calls, finishParent: make(chan struct{})}
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustNewAgentLoop(t, cfg, msgBus, p)
	t.Cleanup(al.Close)
	parent := newTestSteeringSession(t, al, "ws-1")
	p.parent = parent
	require.Equal(t, "allow", al.ResolveApprovalToolPolicy(testDefaultAgentID, "bash"))
	inst, ok := al.GetRegistry().GetAgent(testDefaultAgentID)
	require.True(t, ok)
	tool, ok := inst.Tools.Get("bash")
	require.True(t, ok)
	require.IsType(t, &tools.ExecTool{}, tool, "exercise the ordinary registered Bash tool")
	replies := make(chan ToolExecEndPayload, 12)
	al.SetEventSyncTap(func(event Event) {
		if p, ok := event.Payload.(ToolExecEndPayload); ok && p.SessionID == parent {
			replies <- p
		}
	})
	end := func() {
		select {
		case <-p.finishParent:
		default:
			close(p.finishParent)
		}
	}
	return &starts2486Rig{parent: parent, al: al, provider: p, replies: replies, endParent: end}, msgBus, filepath.Join(ws, "work", trace)
}

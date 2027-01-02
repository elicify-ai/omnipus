// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// #2305 part one: a finished task run that the system wakes has nobody to
// answer, and the God Mode note names the God Mode list.
//
// Specification source:
//   - FR-017 and S-35: refuse at once, without a card, what would ask for a
//     finished run that is woken; under Auto that is what asks in a chat,
//     emails too, and a website login nobody approved.
//   - Section 3: a run that is already finished and is woken by the system
//     still refuses.
//   - "Texts that would be wrong afterwards": the God Mode note names the God
//     Mode list in place of its one exception; the rest of the note, with its
//     closing sentence about Omnipus's internal files, stays.

package agent

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// woken2305FinishedRun runs a task with Auto on to its end and returns the
// loop and the chat of that run.
func woken2305FinishedRun(t *testing.T, taskID string) (*AgentLoop, string) {
	t.Helper()
	al := newAutoTestLoop(t, testutil.NewScenario().WithText("fixture turn settled"), true, func(cfg *config.Config) {
		cfg.Agents.List = append(cfg.Agents.List, judgeAgentConfigForTaskTests(t))
	})
	final := p2305RunTaskOnce(t, al, taskID, false, "Finish.")
	al.taskExecutor.wg.Wait()
	require.True(t, task.IsTerminal(final.Status), "setup: the task run is finished")
	require.NotEmpty(t, final.SessionID, "setup: the run has its own chat")
	require.True(t, al.inTaskRun(final.SessionID), "setup: the chat belongs to a task run")
	require.True(t, al.SessionAutoApprove(final.SessionID), "setup: Auto is on for the run")
	return al, final.SessionID
}

// woken2305Wake wakes the run's chat with a system message, as a finished
// background job does, and lets the model make one call in that turn. It
// returns the result of the call as the model read it.
func woken2305Wake(t *testing.T, al *AgentLoop, runChat, tool string) string {
	t.Helper()
	const callID = "woken-2305-call"
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall(callID, tool, "{}")}).
		WithText("woken turn settled")
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.Provider = provider
	_, err := al.processSystemMessage(context.Background(), bus.InboundMessage{
		Channel: "system", ChatID: "webchat:woken-2305", Content: "Task 'job' completed.\n\nResult:\ndone",
		Sender:                   bus.SenderInfo{CanonicalID: "async:job"},
		AsyncOriginAgentID:       "mia",
		AsyncTranscriptSessionID: runChat,
	})
	require.NoError(t, err)
	return toolResultText(t, provider, callID)
}

func TestWokenFinishedTaskRun_EmailIsRefusedAtOnce(t *testing.T) {
	for _, toolName := range []string{"send_email", "reply"} {
		t.Run(toolName, func(t *testing.T) {
			al, runChat := woken2305FinishedRun(t, "woken-2305-mail-"+toolName)
			stub := p2305RegisterAskStub(t, al, toolName)
			approver := &autoRecordingApprover{approve: true}
			al.SetToolApprover(approver)

			result := woken2305Wake(t, al, runChat, toolName)

			assert.Zero(t, stub.calls.Load(), "the email must not be sent")
			assert.Empty(t, approver.requests(), "nobody is there, so no card")
			var refusal map[string]any
			require.NoError(t, json.Unmarshal([]byte(result), &refusal), "the result is a refusal, got %q", result)
			assert.Equal(t, "permission_denied", refusal["error"])
			assert.Equal(t, toolName, refusal["tool"])
		})
	}
}

// woken2305LoginProbe asks, from inside the woken turn, whether this run may
// type a saved website login.
type woken2305LoginProbe struct {
	autoStubTool
	al  *AgentLoop
	mu  sync.Mutex
	got []tools.LoginUse
}

func (p *woken2305LoginProbe) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	use := (&agentLoopBrowserResolver{al: p.al}).LoginUse(ctx, "2305-login-reference")
	p.mu.Lock()
	p.got = append(p.got, use)
	p.mu.Unlock()
	return &tools.ToolResult{ForLLM: "probed"}
}

func TestWokenFinishedTaskRun_UnapprovedLoginIsNotUsable(t *testing.T) {
	al, runChat := woken2305FinishedRun(t, "woken-2305-login")
	probe := &woken2305LoginProbe{autoStubTool: autoStubTool{name: "login_probe"}, al: al}
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.Tools.Register(probe)
	next := *inst.LoadToolPolicy()
	policies := map[string]config.ToolPolicy{probe.name: config.ToolPolicyAllow}
	for name, policy := range next.Policies {
		policies[name] = policy
	}
	next.Policies = policies
	inst.StoreToolPolicy(&next)
	offerToolLevels(al.GetConfig(), probe.name)

	woken2305Wake(t, al, runChat, probe.name)

	probe.mu.Lock()
	defer probe.mu.Unlock()
	assert.Equal(t, []tools.LoginUse{tools.LoginNotApproved}, probe.got,
		"a login nobody approved for the task must not be used by a woken finished run")
}

// The God Mode list of the spec.
var godModeList2305 = []string{
	"add_mcp_server", "configure_channel", "connect_channel", "connect_mailbox",
	"delete_workspace", "enable_channel", "remove_mcp_server", "remove_secret",
	"reply", "select_secret_version", "send_email", "set_channel_outbound",
}

func TestGodModeNote_NamesExactlyTheGodModeList(t *testing.T) {
	// A tool is named when a word of the note is the name of a registered
	// tool, or is written like one (with an underscore).
	known := tools.AutoApproveClassTable()
	var named []string
	for _, word := range regexp.MustCompile(`[a-z]+(?:_[a-z]+)*`).FindAllString(omnipusGodModeNote, -1) {
		_, registered := known[word]
		if registered || strings.Contains(word, "_") || slices.Contains(godModeList2305, word) {
			named = append(named, word)
		}
	}
	slices.Sort(named)
	assert.Equal(t, godModeList2305, slices.Compact(named), "the note names the twelve tools and no other")
}

func TestGodModeNote_ClosesWithTheProtectionOfInternalFiles(t *testing.T) {
	assert.True(t, strings.HasSuffix(omnipusGodModeNote, " Omnipus's internal files stay protected."),
		"the note must end by saying that internal files stay protected, got %q", omnipusGodModeNote)
}

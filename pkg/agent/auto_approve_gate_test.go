// auto_approve_gate_test.go: ADR-092 D9 loop wiring — tests T1 (loop half),
// T3, T4, T5, T11, T12, T14, T15 and the production-wiring reachability test
// (docs/internal/specs/adr-092-auto-for-other-tools-design.md §9).
//
// Expected values come from the spec and the founder file
// (/Users/danielpiatkowski/Desktop/auto-approve-choices.json), never from the
// implementation. The instrument is a recording approver: one prompt shown
// to a human is exactly one RequestApproval call.

package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// #2305 part one §2: the 21 tools that ask in chats and tasks under Auto.
var goldenAutoAskList = []string{
	"request_mount", "set_agent_permissions", "create_agent", "update_agent", "delete_agent",
	"update_workspace", "delete_workspace", "set_config", "configure_provider", "add_mcp_server",
	"remove_mcp_server", "connect_channel", "configure_channel", "enable_channel", "set_channel_outbound",
	"connect_mailbox", "remove_secret", "select_secret_version", "install_skill", "edit_skill", "delete_task",
}

// goldenAutoAskInChatsList: the two email tools ask in a chat and run in a task
// with Auto on (#2305 part one §2). A chat turn is driven here, so both ask.
var goldenAutoAskInChatsList = []string{"send_email", "reply"}

// autoRunsSample is T4's sample of unconditional RUNS tools (§9 T4).
var autoRunsSample = []string{"delegate", "browser_navigate", "send_message", "knowledge_edit", "get_config"}

// runStubTurn drives one real turn in which the model calls every named stub
// once, and returns the approver and the stubs.
func runStubTurn(t *testing.T, autoApprove bool, names []string) (*autoRecordingApprover, map[string]*autoStubTool, *AgentLoop) {
	t.Helper()
	provider := testutil.NewScenario().WithToolCalls(stubToolCalls(names)).WithText("done")
	al := newAutoTestLoop(t, provider, autoApprove, nil)
	stubs := installAutoStubs(t, al, "mia", names)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	_, err := al.processDirectPrimaryForTest(context.Background(), "use the tools", "auto-gate-turn")
	require.NoError(t, err)
	return approver, stubs, al
}

// Under Auto with a kernel sandbox enforcing, the 21 tools of #2305 §2 and
// the two email tools prompt once each in a chat, and the other tools run
// without a prompt.
func TestAutoApprove_T3_OnlyDeleteToolsPrompt(t *testing.T) {
	require.Len(t, goldenAutoAskList, 21, "#2305 part one §2: the 21 tools that ask in chats and tasks")
	require.Len(t, goldenAutoAskInChatsList, 2, "#2305 part one §2: the two email tools")
	withKernelSandbox(t)
	nowRuns := []string{
		"environment_setup", "serve_web", "browser_evaluate", "browser_upload_file",
		"run_doctor", "test_provider", "disable_channel", "test_channel",
	}
	prompting := append(append([]string(nil), goldenAutoAskList...), goldenAutoAskInChatsList...)
	names := append(append([]string(nil), prompting...), nowRuns...)
	approver, stubs, _ := runStubTurn(t, true, names)
	for _, name := range nowRuns {
		assert.Zero(t, approver.countFor(name), "#2305 §2: %s runs without a card", name)
		assert.Equal(t, int32(1), stubs[name].calls.Load(), "%s must still run once", name)
	}
	assert.Len(t, approver.requests(), len(prompting))
	for _, name := range prompting {
		assert.Equal(t, 1, approver.countFor(name), "%s must prompt once under Auto in a chat", name)
		assert.Equal(t, int32(1), stubs[name].calls.Load(), "%s runs after the human approved it", name)
	}
}

// T4 + T11 + T12: unconditional RUNS tools on Ask run with zero approver
// calls, each writes exactly one tool.auto_approved row with class "runs",
// and none records a grant. A prompted ASKS call in the same turn writes no
// tool.auto_approved row.
func TestAutoApprove_T4_T11_T12_RunsToolsRunWithoutPrompt(t *testing.T) {
	withKernelSandbox(t)
	names := append(append([]string(nil), autoRunsSample...), "delete_task")
	provider := testutil.NewScenario().WithToolCalls(stubToolCalls(names)).WithText("done")
	al := newAutoTestLoop(t, provider, true, nil)
	stubs := installAutoStubs(t, al, "mia", names)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	readAudit := swapAuditLogger(t, al)

	_, err := al.processDirectPrimaryForTest(context.Background(), "use the tools", "auto-runs-turn")
	require.NoError(t, err)

	for _, name := range autoRunsSample {
		assert.Zero(t, approver.countFor(name), "T4: %s is RUNS and must not prompt under Auto", name)
		assert.Equal(t, int32(1), stubs[name].calls.Load(), "T4: %s must run", name)
		sessionID, agentID := stubs[name].identity()
		require.NotEmpty(t, sessionID)
		assert.False(t, al.ApprovalGrants().IsAllowed(sessionID, agentID, name, map[string]any{}),
			"T12: an auto-approved %s call must record no grant", name)
	}
	assert.Equal(t, 1, approver.countFor("delete_task"), "the ask-list tool in the same turn still prompts")

	rows := readAudit()
	for _, name := range autoRunsSample {
		got := auditRowsFor(rows, audit.EventToolAutoApproved, name)
		require.Len(t, got, 1, "T11: exactly one tool.auto_approved row for %s", name)
		details, _ := got[0]["details"].(map[string]any)
		assert.Equal(t, "runs", details["class"], "T11: class for %s", name)
		assert.Equal(t, "mia", got[0]["agent_id"])
	}
	assert.Empty(t, auditRowsFor(rows, audit.EventToolAutoApproved, "delete_task"),
		"T11: a prompted call writes no tool.auto_approved row")
}

// T5 (rewritten 2026-09-24, founder decision — supersedes J13): Auto is now
// active regardless of kernel-sandbox enforcement (ADR-092 D1/J13 revised).
// With Auto OFF, T4's RUNS tools still prompt once each, sandbox or no
// sandbox — Auto's own on/off switch, not the kernel predicate, is what
// gates the prompt now. This rewrite keeps T5's original coverage of
// "Auto not active still prompts"; the "Auto on but no kernel sandbox"
// case, which T5 used to assert prompted, is now covered by
// TestAutoApprove_T5b_AutoOnNoKernelSandboxStillRuns below, which asserts
// the OPPOSITE (no prompt) — the behavior this ADR revision requires.
func TestAutoApprove_T5_InactiveAutoPrompts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sandbox bool
	}{
		{"auto off, sandbox enforcing", true},
		{"auto off, no kernel sandbox", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.sandbox {
				withKernelSandbox(t)
			} else {
				sandbox.RegisterTurnPolicyBase(nil)
			}
			approver, _, _ := runStubTurn(t, false, autoRunsSample)
			for _, name := range autoRunsSample {
				assert.Equal(t, 1, approver.countFor(name), "%s must prompt when Auto is off", name)
			}
		})
	}
}

// T5b [2026-09-24, founder decision]: Auto ON with NO kernel sandbox
// enforcing now runs T4's RUNS tools with zero approver calls — the exact
// behavior the old FR-008/J13 fallback used to forbid. This is the positive
// proof that the founder's decision (Auto no longer requires an enforcing
// kernel sandbox) actually took effect in the loop, not only in a unit-level
// predicate test. The audit row for each call must also record
// kernel_sandbox=false, so an operator can find every auto-approval that ran
// unconfined by the kernel.
func TestAutoApprove_T5b_AutoOnNoKernelSandboxStillRuns(t *testing.T) {
	sandbox.RegisterTurnPolicyBase(nil)
	names := append([]string(nil), autoRunsSample...)
	provider := testutil.NewScenario().WithToolCalls(stubToolCalls(names)).WithText("done")
	al := newAutoTestLoop(t, provider, true, nil)
	stubs := installAutoStubs(t, al, "mia", names)
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	readAudit := swapAuditLogger(t, al)

	_, err := al.processDirectPrimaryForTest(context.Background(), "use the tools", "auto-nosandbox-turn")
	require.NoError(t, err)

	for _, name := range autoRunsSample {
		assert.Zero(t, approver.countFor(name), "%s is RUNS and must not prompt under Auto, even with no kernel sandbox", name)
		assert.Equal(t, int32(1), stubs[name].calls.Load(), "%s must run", name)
	}

	rows := readAudit()
	for _, name := range autoRunsSample {
		got := auditRowsFor(rows, audit.EventToolAutoApproved, name)
		require.Len(t, got, 1, "exactly one tool.auto_approved row for %s", name)
		details, _ := got[0]["details"].(map[string]any)
		assert.Equal(t, false, details["kernel_sandbox"],
			"%s's auto_approved row must record kernel_sandbox=false when no kernel sandbox is enforcing", name)
	}
}

// writeFileTurn drives one real turn in which the model makes the scripted
// write_file calls against the agent's real write_file tool, with write_file
// on Ask and a denying recording approver.
func writeFileTurn(t *testing.T, autoApprove bool, mutate func(*config.Config), calls ...providers.ToolCall) (*autoRecordingApprover, *testutil.ScenarioProvider) {
	t.Helper()
	scripted := testutil.NewScenario().WithToolCalls(calls).WithText("done")
	al := newAutoTestLoop(t, scripted, autoApprove, mutate)
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	_, registered := inst.Tools.Get("write_file")
	require.True(t, registered, "the production wiring registers write_file")
	installAutoStubs(t, al, "mia", nil, "write_file")
	approver := &autoRecordingApprover{approve: false}
	al.SetToolApprover(approver)
	_, err := al.processDirectPrimaryForTest(context.Background(), "write the files", "auto-write-turn")
	require.NoError(t, err)
	return approver, scripted
}

// T1 (loop half): write_file on Ask, Auto on, kernel sandbox enforcing. A
// path in the work folder runs with no approver call; a path outside the
// workspace is refused with no card (#2305 FR-004).
func TestAutoApprove_T1_WriteFileInsideRunsOutsideRefused(t *testing.T) {
	withKernelSandbox(t)
	outside := filepath.Join(t.TempDir(), "outside.md")
	approver, provider := writeFileTurn(t, true, nil,
		autoToolCall("wf-inside", "write_file", `{"path":"notes/t1.md","content":"inside"}`),
		autoToolCall("wf-outside", "write_file", `{"path":"`+outside+`","content":"outside"}`),
	)
	reqs := approver.requests()
	require.Empty(t, reqs, "#2305 FR-004: outside writes are refused without a card")
	inside := toolResultText(t, provider, "wf-inside")
	assert.Contains(t, inside, "File written: notes/t1.md", "the inside write must run")
	assert.Contains(t, toolResultText(t, provider, "wf-outside"), "permission_denied")
	_, statErr := os.Stat(outside)
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "the denied outside write must not happen")
}

// T1b [2026-09-24, founder decision]: T1's exact scenario with NO kernel
// sandbox enforcing. write_file is not bash — its Auto boundary is the J2
// app-level workspace check, which never depended on a kernel sandbox — so
// this must behave IDENTICALLY to T1: the in-workspace path runs unprompted,
// the outside path is refused without a card. This is the direct brief proof that
// "no sandbox + Auto on: an in-workspace write_file auto-runs with zero
// approver calls" holds in the real loop, not just in the predicate.
func TestAutoApprove_T1b_NoKernelSandbox_WriteFileInsideRunsOutsideRefused(t *testing.T) {
	sandbox.RegisterTurnPolicyBase(nil)
	t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })
	outside := filepath.Join(t.TempDir(), "outside.md")
	approver, provider := writeFileTurn(t, true, nil,
		autoToolCall("wf-inside", "write_file", `{"path":"notes/t1b.md","content":"inside"}`),
		autoToolCall("wf-outside", "write_file", `{"path":"`+outside+`","content":"outside"}`),
	)
	reqs := approver.requests()
	require.Empty(t, reqs, "#2305 FR-004: outside writes are refused without a card")
	inside := toolResultText(t, provider, "wf-inside")
	assert.Contains(t, inside, "File written: notes/t1b.md", "the inside write must run with no kernel sandbox enforcing")
	assert.Contains(t, toolResultText(t, provider, "wf-outside"), "permission_denied")
	_, statErr := os.Stat(outside)
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "the denied outside write must not happen")
}

// T1c [2026-09-24, founder decision]: the brief's "delete_task still prompts
// once" proof under Auto with NO kernel sandbox — delete_task is on the
// ask-list (goldenAutoAskList), so Auto never runs it regardless of kernel
// enforcement.
func TestAutoApprove_T1c_NoKernelSandbox_DeleteTaskStillPromptsOnce(t *testing.T) {
	sandbox.RegisterTurnPolicyBase(nil)
	t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })
	approver, stubs, _ := runStubTurn(t, true, []string{"delete_task"})
	assert.Equal(t, 1, approver.countFor("delete_task"), "delete_task is on the ask-list and must still prompt, sandbox or no sandbox")
	assert.Equal(t, int32(1), stubs["delete_task"].calls.Load(), "delete_task runs only after the human approved it")
}

// writeFileTurnWithOwnPolicy drives one real write_file turn whose policy is
// built the way the program builds it: from the configuration through
// agentToolsCfgToPolicy when the registry is constructed. The global
// write_file policy is Allow, so the agent's own stored value is the subject.
// Both callers (T14 and T14b) are active God Mode rows and require the policy
// God Mode mark to be true. installAutoStubs is left untouched for the other
// tests: it replaces the
// snapshot after construction and carries no God Mode mark.
func writeFileTurnWithOwnPolicy(t *testing.T, autoApprove bool, own config.ToolPolicy, mutate func(*config.Config), calls ...providers.ToolCall) (*autoRecordingApprover, *testutil.ScenarioProvider) {
	t.Helper()
	scripted := testutil.NewScenario().WithToolCalls(calls).WithText("done")
	wrapped := func(c *config.Config) {
		if mutate != nil {
			mutate(c)
		}
		c.Sandbox.ToolPolicies = map[string]string{"write_file": string(config.ToolPolicyAllow)}
		if len(c.Agents.List) == 0 {
			c.Agents.List = []config.AgentConfig{{ID: "mia"}}
		}
		c.Agents.List[0].Tools = &config.AgentToolsCfg{
			Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"write_file": own}},
		}
		offerToolLevels(c, "write_file")
	}
	al := newAutoTestLoop(t, scripted, autoApprove, wrapped)
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	_, registered := inst.Tools.Get("write_file")
	require.True(t, registered, "the production wiring registers write_file")
	policy := inst.LoadToolPolicy()
	require.NotNil(t, policy)
	require.Equal(t, own, policy.Policies["write_file"], "instrument: write_file policy came from the configuration")
	require.Equal(t, config.ToolPolicyAllow, policy.GlobalPolicies["write_file"], "instrument: the global write_file policy is Allow")
	require.Equal(t, GodModeActive(al.GetConfig()), policy.GodMode, "instrument: God Mode mark came from the configuration")
	require.True(t, policy.GodMode, "instrument: God Mode is in force for this row")
	approver := &autoRecordingApprover{approve: false}
	al.SetToolApprover(approver)
	_, err := al.processDirectPrimaryForTest(context.Background(), "write the files", "auto-write-turn")
	require.NoError(t, err)
	return approver, scripted
}

// T14: active God Mode lifts the agent's own Ask on write_file (#2305 §1);
// Auto is inactive under God Mode, but the lifted Ask lets an in-workspace
// write run without a card.
func TestAutoApprove_T14_GodModeLiftsOwnAsk(t *testing.T) {
	withKernelSandbox(t)
	setGodModeAvailable(true)
	t.Cleanup(func() { setGodModeAvailable(false) })
	t.Run("write_file own Ask lifted", func(t *testing.T) {
		approver, provider := writeFileTurnWithOwnPolicy(t, true, config.ToolPolicyAsk,
			func(c *config.Config) { c.Sandbox.GodMode = true },
			autoToolCall("wf-god", "write_file", `{"path":"notes/t14.md","content":"x"}`),
		)
		assert.Zero(t, approver.countFor("write_file"), "active God Mode lifts own Ask")
		assert.Contains(t, toolResultText(t, provider, "wf-god"), "File written: notes/t14.md")
	})
	// #2305 part one §2: a tool of the God Mode list asks with its stored Ask
	// under active God Mode; God Mode does not lift it. send_email is on the
	// list and asks in a chat.
	t.Run("listed send_email own Ask asks", func(t *testing.T) {
		approver, stub, provider := godModeListedToolOwnAskTurn(t, "send_email")
		assert.Equal(t, 1, approver.countFor("send_email"), "a God Mode list tool set to Ask still asks in a chat")
		assert.Zero(t, stub.calls.Load(), "the denied call must not run")
		assert.Contains(t, toolResultText(t, provider, "call-send_email"), "permission_denied")
	})
}

// godModeListedToolOwnAskTurn drives one chat turn under active God Mode in
// which the agent calls toolName, set to Ask in the global ceiling and its own
// policy, with a denying recording approver.
func godModeListedToolOwnAskTurn(t *testing.T, toolName string) (*autoRecordingApprover, *autoStubTool, *testutil.ScenarioProvider) {
	t.Helper()
	scripted := testutil.NewScenario().WithToolCalls(stubToolCalls([]string{toolName})).WithText("done")
	wrapped := func(c *config.Config) {
		c.Sandbox.GodMode = true
		c.Sandbox.ToolPolicies = map[string]string{toolName: string(config.ToolPolicyAsk)}
		if len(c.Agents.List) == 0 {
			c.Agents.List = []config.AgentConfig{{ID: "mia"}}
		}
		c.Agents.List[0].Tools = &config.AgentToolsCfg{
			Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{toolName: config.ToolPolicyAsk}},
		}
		offerToolLevels(c, toolName)
	}
	al := newAutoTestLoop(t, scripted, true, wrapped)
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.Tools.Unregister(toolName)
	stub := &autoStubTool{name: toolName}
	inst.Tools.Register(stub)
	offerToolLevels(al.GetConfig(), toolName)
	policy := inst.LoadToolPolicy()
	require.NotNil(t, policy)
	require.True(t, policy.GodMode, "instrument: God Mode is in force for this row")
	approver := &autoRecordingApprover{approve: false}
	al.SetToolApprover(approver)
	_, err := al.processDirectPrimaryForTest(context.Background(), "use the tool", "auto-godmode-listed-turn")
	require.NoError(t, err)
	return approver, stub, scripted
}

// T14b counter row: the agent's own Deny stays Deny under active God Mode.
func TestAutoApprove_T14b_GodModeKeepsOwnDeny(t *testing.T) {
	withKernelSandbox(t)
	setGodModeAvailable(true)
	t.Cleanup(func() { setGodModeAvailable(false) })
	approver, provider := writeFileTurnWithOwnPolicy(t, true, config.ToolPolicyDeny,
		func(c *config.Config) { c.Sandbox.GodMode = true },
		autoToolCall("wf-god-deny", "write_file", `{"path":"notes/t14-denied.md","content":"x"}`),
	)
	assert.Zero(t, approver.countFor("write_file"), "active God Mode does not lift own Deny")
	result := toolResultText(t, provider, "wf-god-deny")
	assert.Contains(t, result, `"error":"permission_denied"`, "the agent's own Deny still refuses under God Mode")
	assert.NotContains(t, result, "File written: notes/t14-denied.md", "the denied write did not run")
}

// delegateUnderAutoChat spawns a real delegated child session (SteerLauncher.
// Launch + Dispatch — pkg/agent/steer_launcher.go, the production launch
// path the deleted subturn.go used to own) to agent "worker" from a parent
// chat whose per-chat Auto modifier is ON while the GLOBAL Auto default is
// OFF. The worker calls knowledge_edit — an unconditional RUNS tool — on
// Ask.
//
// This is a functional/reachability proof, not a direct call into
// inheritSessionPermissions the way inherit_session_permissions_test.go
// already unit-tests the copy semantics: it drives a REAL turn through the
// REAL launch path so it also proves the ADR-092 FR-005 hand-over is wired
// into steer_launcher.go::SteerLauncher.Launch (inheritDelegatePermissions),
// not merely reachable in isolation. Before that wiring existed, this
// helper's parent-chat modifier never reached the child at all — the worker
// always resolved Auto from the global default only, so the
// delegate would have wrongly prompted every time (global Auto is OFF here) instead of
// running the RUNS tool unprompted.
//
// MERGE TODO note this replaces (release/v0.1.1 → feat/adr-092-shell-
// permissions, 2026-09-24): the original helper drove its child turn
// through the pre-ADR-091 spawnSubTurn/SubTurnConfig synchronous API,
// deleted by release commit d5f5d7c82 "refactor(delegate): delete retired
// subturn mechanism" along with stiMintParentSession,
// testMaxConcurrentSubTurns and ephemeralSessionStore. Ported onto
// SteerLauncher.Launch/Dispatch, following steering_test.go/
// steer_dispatch_race_test.go's own async pattern (launchSteeredChild,
// newTestSteeringSession, waitFor) — Dispatch runs the child's turn on a
// detached goroutine (admission.go::goSteeredTurn), so the assertions below
// poll rather than assume synchronous completion.
func delegateUnderAutoChat(t *testing.T) (*autoRecordingApprover, *autoStubTool) {
	t.Helper()
	return delegateToolUnderAutoChat(t, "knowledge_edit", config.ToolPolicyAsk)
}

// delegateToolUnderAutoChat is delegateUnderAutoChat for an arbitrary stub
// tool and the worker's own per-agent policy for it.
func delegateToolUnderAutoChat(t *testing.T, toolName string, workerPolicy config.ToolPolicy) (*autoRecordingApprover, *autoStubTool) {
	t.Helper()

	home := filepath.Join(t.TempDir(), "home")
	require.NoError(t, os.MkdirAll(home, 0o700))
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("t15-"+toolName, toolName, `{}`),
	}).WithText("done")

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              home,
				DefaultModel:      config.DefaultModel{Model: "test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{
				{ID: testDefaultAgentID, Home: home},
				{ID: "worker", Home: home},
			},
		},
	}
	// Global Auto is OFF: the only way the worker ever resolves Auto=true is
	// by inheriting the parent chat's own per-chat modifier (below) — this
	// is the exact hole named in loop.go's approvalGrants doc comment before
	// inheritDelegatePermissions was wired in.
	cfg.Sandbox.AutoApprove = false

	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), provider)
	// D2 admission requires the genuine current boot epoch before Dispatch.
	mintGenuineBootEpochForLoop(t, al)
	t.Cleanup(func() { al.Close() })
	lifecycle := session.NewLifecycleStore(filepath.Join(home, "session_lifecycle"))
	inbox := session.NewMessageInboxStore(filepath.Join(home, "session_messages"))
	al.SetSessionMessagingStores(inbox, lifecycle)

	stubs := installAutoStubs(t, al, "worker", []string{toolName})
	stub := stubs[toolName]
	if inst, ok := al.GetRegistry().GetAgent("worker"); ok {
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: map[string]config.ToolPolicy{toolName: workerPolicy}})
	}

	approver := &autoRecordingApprover{approve: false}
	al.SetToolApprover(approver)

	parentID := newTestSteeringSession(t, al, "")
	// A human turned Auto ON for THIS chat only — the per-chat modifier
	// ResolveAutoApprove documents as "may loosen".
	al.SessionModes().Set(parentID, true)

	launcher := NewSteerLauncher(al)
	launch, err := launcher.Launch(context.Background(), steer.LaunchRequest{
		SteeringSessionID: parentID,
		TargetAgentID:     "worker",
		Task:              "edit the knowledge base",
		Origin:            steer.Origin{Kind: steer.OriginKindDelegate, CallID: "call-t15"},
	})
	require.NoError(t, err, "Launch(worker delegate)")
	if _, dispatchErr := launcher.Dispatch(context.Background(), launch.SessionID, launch.Generation); dispatchErr != nil {
		t.Fatalf("Dispatch(worker delegate): %v", dispatchErr)
	}

	// The child's turn runs on a detached goroutine; wait for its one tool
	// call to either run (stub) or be prompted (approver) — whichever this
	// case resolves to is the only tool call the scripted turn ever makes.
	// The scripted turn is one tool call then a text reply, so the second model
	// request marks the call as resolved (run, prompted or denied alike).
	waitFor(t, 10*time.Second, func() bool { return provider.CallCount() >= 2 })
	// Give the turn a moment to finish writing its final text response after
	// the tool call resolves, so a caller reading stub.calls right after
	// this return sees the settled value, not a write still in flight.
	if ts := al.getActiveTurnState(launch.SessionID); ts != nil {
		select {
		case <-ts.Finished():
		case <-time.After(10 * time.Second):
			t.Fatal("the worker delegate's turn did not finish within 10s of its tool call resolving")
		}
	}
	return approver, stub
}

// T15: a helper delegated from a chat with Auto on is auto-approved exactly
// as its parent: it runs a RUNS tool unprompted although the global default
// is off (the inherited per-chat modifier is the only source of Auto here).
func TestAutoApprove_T15_DelegateInheritsParentAuto(t *testing.T) {
	approver, stub := delegateUnderAutoChat(t)
	assert.Zero(t, approver.countFor("knowledge_edit"))
	assert.Equal(t, int32(1), stub.calls.Load())
}

// Reachability through the production wiring: policies come from config (no
// hand-stored policy, no stubs), the agent's tools are the ones NewAgentLoop
// registers. With Auto on and a kernel sandbox, an in-workspace write_file on
// Ask runs with zero approver calls and delete_task prompts once.
func TestAutoApprove_Reachability_ProductionWiring(t *testing.T) {
	withKernelSandbox(t)
	provider := testutil.NewScenario().WithToolCalls([]providers.ToolCall{
		autoToolCall("reach-write", "write_file", `{"path":"notes/reach.md","content":"reachable"}`),
		autoToolCall("reach-delete", "delete_task", `{"task_id":"no-such-task"}`),
	}).WithText("done")
	al := newAutoTestLoop(t, provider, true, func(c *config.Config) {
		c.Sandbox.ToolPolicies = map[string]string{"write_file": "ask", "delete_task": "ask"}
		// Skills & Tools C-6, D7 row 18: delete_task starts Hidden on a fresh
		// install, and this test's subject is the approval prompt, not tool
		// discovery — the install stores delete_task at Full. Storing the
		// fresh-install levels plus the one override keeps write_file at its
		// fresh-install Full; a one-entry map would drop write_file to Hidden.
		c.Sandbox.ToolVisibility = freshInstallLevels(map[string]string{"delete_task": config.VisibilityFull})
	})
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	for _, name := range []string{"write_file", "delete_task"} {
		_, registered := inst.Tools.Get(name)
		require.True(t, registered, "%s must be registered by the production wiring", name)
		require.Equal(t, "ask", al.ResolveApprovalToolPolicy("mia", name), "%s resolves to ask from config", name)
	}
	approver := &autoRecordingApprover{approve: false}
	al.SetToolApprover(approver)

	_, err := al.processDirectPrimaryForTest(context.Background(), "write and delete", "auto-reach-turn")
	require.NoError(t, err)

	reqs := approver.requests()
	require.Len(t, reqs, 1, "exactly one prompt in the turn")
	assert.Equal(t, "delete_task", reqs[0].ToolName, "delete_task is on the ask-list")
	written := toolResultText(t, provider, "reach-write")
	assert.Contains(t, written, "File written: notes/reach.md", "write_file must run unprompted")
	assert.Contains(t, toolResultText(t, provider, "reach-delete"), "permission_denied")
}

// TestAutoApprove_RuleC_MidTurnFlipChangesNextToolCall proves the founder's
// ADR-092 rule C (2026-09-24): in a chat that already has a real session, the
// per-chat Auto choice takes effect at the NEXT tool-call dispatch, including
// the very next call of a turn already in progress — not merely "the next
// turn". One turn scripts two separate ask-policy tool calls, each its own
// LLM round-trip: an unclassified tool first (asks unconditionally whenever
// Auto is not active — see pkg/tools/auto_approve.go::ClassifyAutoApprove's
// "unclassified tools ask" branch, unrelated to the per-chat modifier under
// test), then one of T4's own catalog RUNS tools (autoRunsSample) — a tool
// that DOES auto-run once Auto is active, so its dispatch is a real
// discriminator between "Auto active" and "Auto not active". Global Auto is
// OFF and no per-chat modifier is set when the turn starts, so the FIRST
// call must prompt. The recording approver's onRequest hook flips the
// per-chat modifier ON the instant that first prompt is shown — standing in
// for pkg/gateway/ws_session_mode.go::handleSessionModeUpdateFrame running
// concurrently on the WS read loop's own goroutine while this turn's
// goroutine is blocked waiting on the prompt, exactly as AutoApprovePicker's
// `handleToggle` can send at any moment (no isStreaming gate — see
// AutoApprovePicker.tsx's doc comment). The SECOND call must then be
// auto-approved with ZERO further approver calls, proving
// pkg/agent/auto_approve_gate.go::autoApproveActive reads SessionModeStore
// fresh at each dispatch rather than a value snapshotted once at turn start.
func TestAutoApprove_RuleC_MidTurnFlipChangesNextToolCall(t *testing.T) {
	withKernelSandbox(t)
	names := []string{"ask_tool_unclassified", autoRunsSample[0]} // autoRunsSample[0] == "delegate"
	provider := testutil.NewScenario().
		WithToolCall(names[0], "{}").
		WithToolCall(names[1], "{}").
		WithText("done")
	al := newAutoTestLoop(t, provider, false, nil) // global Auto OFF at turn start
	stubs := installAutoStubs(t, al, "mia", names)

	approver := &autoRecordingApprover{approve: true}
	approver.onRequest = func(req PolicyApprovalReq) {
		if req.ToolName == names[0] {
			al.SessionModes().Set(req.SessionID, true)
		}
	}
	al.SetToolApprover(approver)

	_, err := al.processDirectPrimaryForTest(context.Background(), "use the tools", "auto-gate-rule-c-turn")
	require.NoError(t, err)

	assert.Equal(t, 1, approver.countFor(names[0]),
		"the first ask-policy call must prompt — no per-chat modifier is set at turn start")
	assert.Zero(t, approver.countFor(names[1]),
		"the second call must be auto-approved with ZERO approver calls once the mid-turn flip landed")
	assert.Equal(t, int32(1), stubs[names[0]].calls.Load(), "%s runs after the human approved it", names[0])
	assert.Equal(t, int32(1), stubs[names[1]].calls.Load(), "%s runs unprompted after the flip", names[1])
}

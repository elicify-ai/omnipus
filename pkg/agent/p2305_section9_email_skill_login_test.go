package agent

// #2305 part one, section 9 numbers 1, 2, 5 and 6.

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// p2305TaskRootHelper fabricates an attended manual task run: its run chat
// (task origin, meta.TaskID) and a helper chat whose parent is that run chat.
func p2305TaskRootHelper(t *testing.T, al *AgentLoop, taskID string, askBeforeApprovalSteps bool) (rootID, helperID string) {
	t.Helper()
	if al.GetSessionLifecycleStore() == nil {
		installTestSessionLauncher(t, al)
	}
	sessions := al.GetSessionStore()
	lifecycle := al.GetSessionLifecycleStore()
	require.NotNil(t, lifecycle, "fixture: the loop has a session lifecycle store")
	require.NotNil(t, sessions, "fixture: the loop has a session store")
	root, err := sessions.NewSession(session.SessionTypeTask, "", "mia")
	require.NoError(t, err)
	tk := &task.Task{ID: taskID, Title: taskID, AgentID: "mia", WorkspaceID: testHarnessWorkspaceMembershipID,
		Status: task.StatusInProgress, AskBeforeApprovalSteps: askBeforeApprovalSteps, SessionID: root.ID}
	require.NoError(t, GetTaskStore(al).Create(tk))
	require.NoError(t, sessions.SetMeta(root.ID, session.MetaPatch{TaskID: &tk.ID}))
	require.NoError(t, lifecycle.Persist(&session.LifecycleRecord{SessionID: root.ID, Generation: 1, State: session.LifecycleRunning,
		Origin: &session.Origin{Kind: session.OriginKindTask, TaskID: tk.ID}, AgentID: "mia",
		WorkspaceID: testHarnessWorkspaceMembershipID, OwnerScopeKind: session.OwnerScopeHuman}))
	require.NotNil(t, GetTaskExecutor(al).openRun(tk.ID, nil, task.RunKindManual, root.ID), "fixture: the run record opens")
	helper, err := sessions.NewSession(session.SessionTypeChat, "", "mia")
	require.NoError(t, err)
	require.NoError(t, sessions.SetMeta(helper.ID, session.MetaPatch{ParentSessionID: &root.ID}))
	require.NoError(t, lifecycle.Persist(&session.LifecycleRecord{SessionID: helper.ID, Generation: 1, State: session.LifecycleRunning,
		Origin: &session.Origin{Kind: session.OriginKindDelegate, CallID: "p2305-helper"}, AgentID: "mia",
		WorkspaceID: testHarnessWorkspaceMembershipID, OwnerScopeKind: session.OwnerScopeHuman}))
	return root.ID, helper.ID
}

func p2305HelperMessage(helperID string) bus.InboundMessage {
	return bus.InboundMessage{
		Channel: "webchat", ChatID: "chat-" + helperID, SessionID: helperID,
		SessionKey: "agent:mia:session:" + helperID, Content: "do the work",
	}
}

// Section 9 number 1: each of the 21 tools shows one card in a chat and one
// in a task with Auto on (one table test, one subtest per tool).
func TestP2305Section9_1_AskListOneCardPerTool(t *testing.T) {
	names := append([]string(nil), goldenAutoAskList...)
	require.Len(t, names, 21)
	t.Run("chat", func(t *testing.T) {
		provider := testutil.NewScenario().WithToolCalls(stubToolCalls(names)).WithText("done")
		al := newAutoTestLoop(t, provider, true, nil)
		stubs := installAutoStubs(t, al, "mia", names)
		approver := &autoRecordingApprover{approve: true}
		al.SetToolApprover(approver)
		_, err := al.processDirectPrimaryForTest(context.Background(), "use the tools", "p2305-s91-chat")
		require.NoError(t, err)
		for _, name := range names {
			t.Run(name, func(t *testing.T) {
				assert.Equal(t, 1, approver.countFor(name), "%s asks once in a chat with Auto on", name)
				assert.Equal(t, int32(1), stubs[name].calls.Load(), "%s runs once after the yes", name)
			})
		}
		require.Equal(t, 1, approver.countFor("delete_task"), "positive control: an always-ask tool reached the gate in a chat")
	})
	t.Run("task_auto_on", func(t *testing.T) {
		provider := testutil.NewScenario().WithToolCalls(stubToolCalls(names)).WithText("fixture turn settled")
		al := newAutoTestLoop(t, provider, true, func(cfg *config.Config) {
			cfg.Agents.List = append(cfg.Agents.List, judgeAgentConfigForTaskTests(t))
		})
		stubs := installAutoStubs(t, al, "mia", names)
		approver := &autoRecordingApprover{approve: true}
		al.SetToolApprover(approver)
		final := p2305RunTaskOnce(t, al, "p2305-s91-task", false, "Use the tools.")
		p2305RequireScriptedModelEndedTask(t, final, provider)
		for _, name := range names {
			t.Run(name, func(t *testing.T) {
				assert.Equal(t, 1, approver.countFor(name), "%s asks once in a task with Auto on", name)
				assert.Equal(t, int32(1), stubs[name].calls.Load(), "%s runs once after the yes", name)
			})
		}
		require.Equal(t, 1, approver.countFor("delete_task"), "positive control: an always-ask tool reached the gate in a task")
	})
}

// p2305RequireScriptedModelEndedTask checks how the task ended: Failed with
// exactly the reason the run records when the scripted model has no further
// answer. A different state or reason turns the test red.
func p2305RequireScriptedModelEndedTask(t *testing.T, final *task.Task, provider *testutil.ScenarioProvider) {
	t.Helper()
	require.Equal(t, task.StatusFailed, final.Status, "the task ends Failed")
	require.Equal(t, 1, final.AttemptCount, "one attempt was used")
	require.Equal(t,
		"Task failed after 1 attempt(s) (max 1).\n\nWhy the last run failed:\n"+
			"unknown: This reply failed with an error. Retry, or switch model if it repeats.\n\n"+
			"Progress/remaining/blockers: review the run transcript for details; the task has been marked failed and its owner notified.",
		final.Result, "the end reason is the scripted model having no further answer")
	require.Zero(t, provider.Remaining(), "the scripted model has no further answer")
}

// p2305EmailCall is one scripted call of an email tool; the stubs take "{}".
func p2305EmailScript(id, tool string) *testutil.ScenarioProvider {
	return testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall(id, tool, "{}")}).
		WithText("fixture turn settled")
}

func p2305RegisterAskStub(t *testing.T, al *AgentLoop, toolName string) *autoStubTool {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	stub := &autoStubTool{name: toolName}
	inst.Tools.Unregister(toolName)
	inst.Tools.Register(stub)
	var next tools.ToolPolicyCfg
	if policy := inst.LoadToolPolicy(); policy != nil {
		next = *policy
	}
	policies := map[string]config.ToolPolicy{}
	for k, v := range next.Policies {
		policies[k] = v
	}
	policies[toolName] = config.ToolPolicyAsk
	next.Policies = policies
	inst.StoreToolPolicy(&next)
	offerToolLevels(al.GetConfig(), toolName)
	return stub
}

// Section 9 number 2: send_email and reply — chat with Auto (card), chat in
// God Mode (card), task with Auto on (runs), its helper (runs), task with
// Auto off (card), heartbeat (refused, no card).
func TestP2305Section9_2_EmailToolsEverywhere(t *testing.T) {
	for _, toolName := range []string{"send_email", "reply"} {
		t.Run(toolName+"/chat_auto", func(t *testing.T) {
			provider := p2305EmailScript("p2305-mail", toolName)
			al := newAutoTestLoop(t, provider, true, nil)
			stub := p2305RegisterAskStub(t, al, toolName)
			approver := &autoRecordingApprover{approve: false}
			al.SetToolApprover(approver)
			_, err := al.processDirectPrimaryForTest(context.Background(), "send it", "p2305-s92-chat-auto")
			require.NoError(t, err)
			assert.Equal(t, 1, approver.countFor(toolName), "%s asks in a chat with Auto on", toolName)
			assert.Zero(t, stub.calls.Load(), "a declined email does not run")
		})
		t.Run(toolName+"/chat_god_mode", func(t *testing.T) {
			withGodModeAvailable(t, true)
			provider := p2305EmailScript("p2305-mail", toolName)
			al := newAutoTestLoop(t, provider, false, func(c *config.Config) { c.Sandbox.GodMode = true })
			stub := p2305RegisterAskStub(t, al, toolName)
			approver := &autoRecordingApprover{approve: false}
			al.SetToolApprover(approver)
			_, err := al.processDirectPrimaryForTest(context.Background(), "send it", "p2305-s92-chat-god")
			require.NoError(t, err)
			assert.Equal(t, 1, approver.countFor(toolName), "%s asks in a chat in God Mode", toolName)
			assert.Zero(t, stub.calls.Load())
		})
		t.Run(toolName+"/task_auto_on", func(t *testing.T) {
			provider := p2305EmailScript("p2305-mail", toolName)
			al := newAutoTestLoop(t, provider, true, func(cfg *config.Config) {
				cfg.Agents.List = append(cfg.Agents.List, judgeAgentConfigForTaskTests(t))
			})
			stub := p2305RegisterAskStub(t, al, toolName)
			approver := &autoRecordingApprover{approve: false}
			al.SetToolApprover(approver)
			final := p2305RunTaskOnce(t, al, "p2305-s92-task-on", false, "Email.")
			p2305RequireScriptedModelEndedTask(t, final, provider)
			assert.Zero(t, approver.countFor(toolName), "%s runs in a task with Auto on without a card", toolName)
			assert.Equal(t, int32(1), stub.calls.Load(), "%s runs once", toolName)
		})
		t.Run(toolName+"/task_helper_auto_on", func(t *testing.T) {
			provider := p2305EmailScript("p2305-mail", toolName)
			al := newAutoTestLoop(t, provider, false, nil)
			_, helperID := p2305TaskRootHelper(t, al, "p2305-s92-helper-task-"+toolName, false)
			stub := p2305RegisterAskStub(t, al, toolName)
			approver := &autoRecordingApprover{approve: false}
			al.SetToolApprover(approver)
			_, _, err := al.processMessageAsPrimaryForTest(context.Background(), p2305HelperMessage(helperID))
			require.NoError(t, err)
			assert.Zero(t, approver.countFor(toolName), "%s runs in a helper of a task with Auto on", toolName)
			assert.Equal(t, int32(1), stub.calls.Load(), "%s runs once", toolName)
		})
		t.Run(toolName+"/task_auto_off", func(t *testing.T) {
			provider := p2305EmailScript("p2305-mail", toolName)
			al := newAutoTestLoop(t, provider, true, func(cfg *config.Config) {
				cfg.Agents.List = append(cfg.Agents.List, judgeAgentConfigForTaskTests(t))
			})
			stub := p2305RegisterAskStub(t, al, toolName)
			approver := &autoRecordingApprover{approve: false}
			al.SetToolApprover(approver)
			final := p2305RunTaskOnce(t, al, "p2305-s92-task-off", true, "Email.")
			p2305RequireScriptedModelEndedTask(t, final, provider)
			assert.Equal(t, 1, approver.countFor(toolName), "%s asks in a task with Auto off", toolName)
			assert.Zero(t, stub.calls.Load(), "a declined email does not run")
		})
		t.Run(toolName+"/heartbeat_refused", func(t *testing.T) {
			provider := p2305EmailScript("p2305-mail", toolName)
			al := newAutoTestLoop(t, provider, true, nil)
			stub := p2305RegisterAskStub(t, al, toolName)
			approver := &autoRecordingApprover{approve: true}
			al.SetToolApprover(approver)
			meta, err := al.GetSessionStore().NewScheduledSession("mia")
			require.NoError(t, err)
			_, err = al.ProcessScheduled(context.Background(), "mia", meta.ID, "run the job", "scheduled", meta.ID)
			require.NoError(t, err)
			assert.Empty(t, approver.requests(), "a heartbeat refuses an ask-policy email without a card")
			assert.Zero(t, stub.calls.Load(), "the refused email does not run")
			assert.Contains(t, toolResultText(t, provider, "p2305-mail"), "auto-denied",
				"instrument: the real tool result reached the model and was refused")
		})
	}
}

// Section 9 number 5: an unapproved skill version with Auto on shows one card
// in a chat; a task waits for the person instead of refusing at once.
func TestP2305Section9_5_UnapprovedSkillAutoChatCardAndTaskWaits(t *testing.T) {
	t.Run("chat_one_card", func(t *testing.T) {
		provider := testutil.NewScenario().
			WithToolCalls([]providers.ToolCall{p12305SkillCall("on")}).
			WithText("fixture turn settled")
		al, approver, _, rev := p12305SkillLoop(t, provider, true, false, false, "allow", "", "ask")
		p12305Turn(t, al, "p2305-s95-chat")
		cards := approver.requests()
		require.Len(t, cards, 1, "one card for the unapproved skill version in a chat with Auto on")
		require.NotNil(t, cards[0].Skill)
		assert.Equal(t, []string{"trust"}, cards[0].Skill.OpenChecks)
		assert.Equal(t, rev, cards[0].Skill.Revision)
	})
	t.Run("task_waits", func(t *testing.T) {
		const slug = p12305Skill
		provider := testutil.NewScenario().
			WithToolCalls([]providers.ToolCall{p12305SkillCall("task-skill")}).
			WithText("fixture turn settled")
		home := t.TempDir()
		t.Setenv(config.EnvHome, home)
		t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
		t.Setenv(config.EnvBuiltinSkills, t.TempDir())
		withGodModeAvailable(t, false)
		root := filepath.Join(home, "skills")
		dir := filepath.Join(root, slug)
		require.NoError(t, os.MkdirAll(dir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"),
			[]byte("---\nname: notes-helper\ndescription: Notes helper.\n---\n\n"+p12305SkillBody+"\n"), 0o600))
		agentCfg := config.AgentConfig{ID: "mia", Skills: []string{slug}, Tools: &config.AgentToolsCfg{
			Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"bash": config.ToolPolicyAsk}},
		}}
		persisted := persistSkillGrantFixture(t, home, agentCfg)
		cfg := config.DefaultConfig()
		cfg.Agents.Defaults.Home = filepath.Join(home, "workspace")
		cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "scripted-model"}
		cfg.Agents.List = []config.AgentConfig{persisted, judgeAgentConfigForTaskTests(t)}
		cfg.Sandbox.AutoApprove, cfg.Sandbox.GodMode = true, false
		cfg.Sandbox.ToolPolicies["bash"], cfg.Sandbox.ToolPolicies["Skill"] = "allow", "allow"
		cfg.Sandbox.SkillPolicies = map[string]string{slug: "allow"}
		cfg.Sandbox.SkillTrust = config.SkillTrustAsk
		offerToolLevels(cfg, "Skill", "bash")
		mb := bus.NewMessageBus()
		t.Cleanup(mb.Close)
		al := mustNewAgentLoop(t, cfg, mb, provider)
		t.Cleanup(al.Close)
		inst, ok := al.GetRegistry().GetAgent("mia")
		require.True(t, ok)
		inst.ContextBuilder.WithSkillAllowlist(persisted.Skills).WithSkillBindings(persisted.SkillGrants)
		answers := newTaskApprovalAnswers2305(t)
		al.SetToolApprover(answers)

		_, err := workspace.EnsureWorkDir(home, testHarnessWorkspaceMembershipID)
		require.NoError(t, err)
		bindMetSoftTierJudge(t, al)
		one := 1
		tk := &task.Task{
			ID: "p2305-s95-task", Title: "p2305 s95 task", Prompt: "Load the skill.", AgentID: "mia",
			WorkspaceID: testHarnessWorkspaceMembershipID, Action: task.ActionLLM,
			Status: task.StatusNext, Priority: 3, MaxAttempts: &one,
			Criteria: []task.AcceptanceCriterion{proseCriterion("c1", "The fixture turn completed.")},
		}
		legacy6CreateTaskWithGoal(t, al, tk, []task.AcceptanceCriterion{proseCriterion("d1", "The fixture turn completed.")})
		require.NoError(t, al.taskExecutor.ExecuteTask(context.Background(), tk.ID, nil), "fixture: the task starts")
		req := awaitTaskApprovalRequest2305(t, answers)
		require.Equal(t, "Skill", req.ToolName, "the task asks about the unapproved skill version")
		require.NotNil(t, req.Skill)
		assert.Equal(t, []string{"trust"}, req.Skill.OpenChecks)
		stored, gerr := GetTaskStore(al).Get("p2305-s95-task")
		require.NoError(t, gerr)
		assert.Equal(t, task.StatusInProgress, stored.Status, "the task waits while the card is open")
		// Never give the yes here: a no records nothing.
		req.answer <- false
		final := waitForUnattendedRunEnd(t, al, tk.ID)
		p2305RequireScriptedModelEndedTask(t, final, provider)
		records, err := skills.TrustApprovalsFor(root, slug)
		require.NoError(t, err)
		assert.Empty(t, records, "a no records no trust approval")
	})
}

// Section 9 number 6: a website login in a task with Auto on is used without a
// card, also by a helper; the same with Auto off and God Mode on. Decision
// level (agentLoopBrowserResolver.LoginUse): this pod has no browser binary;
// the typing rows run in the Chrome end-to-end suite.
func TestP2305Section9_6_LoginUseInTaskAutoOnAndGodMode(t *testing.T) {
	for _, row := range []struct {
		name    string
		autoOff bool
		god     bool
		helper  bool
		want    tools.LoginUse
	}{
		{"task_auto_on", false, false, false, tools.LoginUsable},
		{"task_auto_on_helper", false, false, true, tools.LoginUsable},
		{"task_auto_off_god_mode", true, true, false, tools.LoginUsable},
		{"task_auto_off_god_mode_helper", true, true, true, tools.LoginUsable},
		{"task_auto_off_unticked_waits", true, false, false, tools.LoginNotApproved},
	} {
		t.Run(row.name, func(t *testing.T) {
			withGodModeAvailable(t, row.god)
			al := newAutoTestLoop(t, testutil.NewScenario().WithText("unused"), false, func(c *config.Config) {
				c.Sandbox.GodMode = row.god
			})
			rootID, helperID := p2305TaskRootHelper(t, al, "p2305-s96-"+row.name, row.autoOff)
			if row.autoOff {
				// A task with Auto off stores the per-chat Auto-off choice for
				// the chats of its run.
				al.SessionModes().Set(rootID, false)
				al.SessionModes().Set(helperID, false)
			}
			ctx := tools.WithScheduledRun(context.Background(), true)
			ctx = tools.WithAgentID(ctx, "mia")
			ctx = tools.WithWorkspaceID(ctx, testHarnessWorkspaceMembershipID)
			if row.helper {
				ctx = tools.WithTranscriptSessionID(ctx, helperID)
				ctx = tools.WithDelegateSessionID(ctx, helperID)
			} else {
				ctx = tools.WithTranscriptSessionID(ctx, rootID)
			}
			got := (&agentLoopBrowserResolver{al: al}).LoginUse(ctx, "2305-login-reference")
			assert.Equal(t, row.want, got, "login decision for %s", row.name)
		})
	}
}

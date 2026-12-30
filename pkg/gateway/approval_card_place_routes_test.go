package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// A command asked by a grandchild can be answered in the starting chat. Yes
// runs the command once; No reaches the grandchild without running it.
func TestApprovalCardPlaceNestedCommandAnswersReachOnlyAskingHelper(t *testing.T) {
	for _, answer := range []string{"allow_once", "deny"} {
		t.Run(answer, func(t *testing.T) {
			pinNoKernelSandboxFor2181(t)
			const call, file = "approval-shell", "placement-count.txt"
			const command = "echo one >> " + file
			leaf := l11263Script(l11263Call(call, "bash", map[string]any{"command": command}))
			h, root, middle, release := placementNestedHarness(t, leaf, placementShellRule)
			id := createPlacementTask(t, h)
			chat, run := startPlacementTaskFromChat(t, h, id)
			acting := placementHelperChain(t, h, run, root, middle)
			entry := placementEntry(t, h, leaf, call, "bash", acting)
			require.Equal(t, command, entry.Args["command"])
			require.Equal(t, "rule_ask", entry.Args["adr092_kind"])
			placementLive(t, h, entry, chat, placementWorkspace, false)
			path := filepath.Join(h.workDir, file)
			require.NoFileExists(t, path, "the waiting command must not run")
			placementAnswer(t, h, entry.ApprovalID, answer, http.StatusOK)
			result := placementReceipt(t, leaf, call)
			if answer == "deny" {
				require.Contains(t, result, "was not approved (user)", "the refusal reaches the asking helper")
				require.NoFileExists(t, path, "No must leave the file absent")
			}
			h.awaitHelperTerminal(t, acting)
			release()
			h.awaitTaskAnswered(t, id)
			h.requireOneApprovalEntryTotal(t)
			for _, other := range []*l11263Provider{root, middle} {
				_, received := other.result(call)
				require.False(t, received, "the result must not be delivered under the same call ID to another session")
			}
			if answer == "allow_once" {
				data, err := os.ReadFile(path)
				require.NoError(t, err, "Yes runs the shell command")
				require.Equal(t, "one\n", strings.ReplaceAll(string(data), "\r\n", "\n"), "an extra execution would append another line")
			} else {
				require.NoFileExists(t, path, "No still leaves the file absent after the run ends")
			}
		})
	}
}

// A request two levels below a run marks the main for the starting chat,
// not the main for the run, until the visible card is answered.
func TestApprovalCardPlaceNestedSidebarClearsAfterAnswer(t *testing.T) {
	pinNoKernelSandboxFor2181(t)
	const call, command = "sidebar-check", "echo sidebar-check"
	leaf := l11263Script(l11263Call(call, "bash", map[string]any{"command": command}))
	h, root, middle, release := placementNestedHarness(t, leaf, placementShellRule)
	id := createPlacementTask(t, h)
	store := h.api.agentLoop.GetSessionStore()
	personMain, err := store.GetOrCreateMainSession(placementWorkspace, "mia")
	require.NoError(t, err)
	runMain, err := store.GetOrCreateMainSession(placementWorkspace, l11263Agent)
	require.NoError(t, err)
	require.NotEqual(t, personMain.ID, runMain.ID)
	unmarked := map[string]bool{personMain.ID: false, runMain.ID: false}
	require.Equal(t, unmarked, placementSidebar(t, h, personMain.ID, runMain.ID), "neither chat is marked before the request")

	chat, run := startPlacementTaskFromChat(t, h, id)
	acting := placementHelperChain(t, h, run, root, middle)
	entry := placementEntry(t, h, leaf, call, "bash", acting)
	require.Equal(t, map[string]bool{personMain.ID: true, runMain.ID: false},
		placementSidebar(t, h, personMain.ID, runMain.ID), "only the main for the starting chat is marked")
	placementLive(t, h, entry, chat, placementWorkspace, false)

	placementAnswer(t, h, entry.ApprovalID, "allow_once", http.StatusOK)
	placementResolved(t, h, entry, chat)
	require.Equal(t, "sidebar-check", strings.TrimSpace(placementReceipt(t, leaf, call)))
	require.Equal(t, unmarked, placementSidebar(t, h, personMain.ID, runMain.ID), "the answer clears the sidebar mark")
	h.awaitHelperTerminal(t, acting)
	release()
	h.awaitTaskAnswered(t, id)
}

// Tool, skill and destructive-command cards from a helper all use the chat
// where the task was started, while retaining the helper as the asking session.
func TestApprovalCardPlaceHelperCardKindsOpenStartingChat(t *testing.T) {
	const call = "approval-write"
	for _, kind := range []string{"ordinary", "skill", "destructive"} {
		t.Run(kind, func(t *testing.T) {
			leaf := l11263Script(l11263Write())
			tool := "write_file"
			mark := ""
			var configure []func(*config.Config)
			switch kind {
			case "skill":
				tool = "Skill"
				leaf = l11263Script(l11263Call(call, tool, map[string]any{"name": placementSkill}))
				configure = append(configure, func(cfg *config.Config) {
					cfg.Sandbox.ToolPolicies["Skill"] = "allow"
					cfg.Sandbox.SkillPolicies = map[string]string{placementSkill: "ask"}
					cfg.Sandbox.SkillTrust = config.SkillTrustAllow
					cfg.Sandbox.SkillVisibility = map[string]string{placementSkill: config.VisibilityFull}
					offerToolLevels(cfg, "Skill")
				})
			case "destructive":
				pinNoKernelSandboxFor2181(t)
				tool, mark = "bash", "destructive"
				// The command names only the test repository and the card is refused.
				leaf = l11263Script(l11263Call(call, tool, map[string]any{"command": destructiveResetCommand2305}))
				configure = append(configure, func(cfg *config.Config) {
					cfg.Sandbox.AutoApprove = true
					cfg.Sandbox.ToolPolicies["bash"] = "ask"
				})
			}
			gate := newL11263Latch()
			root := l11263Script(l11263Delegate(l11263Leaf), l11263Claim())
			root.steps[1].wait = gate.ch
			h := newPlacementHarness(t, map[string]*l11263Provider{l11263Agent: root, l11263Leaf: leaf}, configure...)
			t.Cleanup(gate.release)
			id := createPlacementTask(t, h)
			var scratchFile string
			if kind == "skill" {
				seedPlacementSkill(t, h)
				live := h.api.agentLoop.GetConfig()
				require.Equal(t, "ask", live.Sandbox.SkillPolicies[placementSkill], "the running loop must see the skill-specific Ask")
				require.Equal(t, config.SkillTrustAllow, live.Sandbox.EffectiveSkillTrust(), "the skill card must be for permission, not trust")
			}
			if kind == "destructive" {
				scratchFile = prepareJudgeScratchRepo2305(t, h.workDir)
				require.Equal(t, destructiveUncommitted2305, readFixtureFile2305(t, scratchFile))
				// The destructive-command check applies under Auto; the command
				// must ask even with the task's optional approvals switched off.
				resp := patchTask(t, h.api, id, `{"ask_before_approval_steps":false}`)
				require.Equal(t, http.StatusOK, resp.Code, "%s", resp.Body.String())
			}
			chat, run := startPlacementTaskFromChat(t, h, id)
			placementReceipt(t, root, "delegate-"+l11263Leaf)
			acting := l11263DelegateSession(t, root, l11263Leaf)
			h.requireParent(t, acting, run)
			entry := placementEntry(t, h, leaf, call, tool, acting)
			if mark != "" {
				require.Equal(t, mark, entry.Args["adr092_kind"], "the command must actually use the destructive approval path")
				require.Equal(t, destructiveResetCommand2305, entry.Args["command"])
				require.Equal(t, destructiveUncommitted2305, readFixtureFile2305(t, scratchFile), "the pending command leaves the file unchanged")
			}
			placementLive(t, h, entry, chat, placementWorkspace, false)
			placementNotification(t, h, notifications.TypeApprovalRequested, "approval:"+entry.ApprovalID, chat, placementWorkspace)
			if kind == "skill" {
				card := placementPendingCard(t, h, chat, entry.ApprovalID)
				skill, ok := card["skill"].(map[string]any)
				require.True(t, ok, "this is a skill approval, not a generic tool approval")
				require.Equal(t, placementSkill, skill["key"])
				require.Equal(t, []any{"permission"}, skill["open_checks"])
			}
			placementAnswer(t, h, entry.ApprovalID, "deny", http.StatusOK)
			placementReceipt(t, leaf, call)
			h.awaitHelperTerminal(t, acting)
			if scratchFile != "" {
				require.Equal(t, destructiveUncommitted2305, readFixtureFile2305(t, scratchFile), "No leaves the file unchanged")
			}
			gate.release()
			h.awaitTaskAnswered(t, id)
		})
	}
}

// An attended start from a chat can use the saved login. A Calendar fire
// instead needs its own approval before any typing, in the new run's chat.
func TestApprovalCardPlaceLoginOpensStartingChat(t *testing.T) {
	t.Setenv("OMNIPUS_BROWSER_TEST_CHROME", heldWireChrome(t))
	for _, start := range []string{"attended-starting-chat", "scheduled-run-chat"} {
		t.Run(start, func(t *testing.T) {
			pages := browserpages.Start(t)
			model := loginBrowserScript2305(pages)
			h := loginModeHarness2305(t, model, "allow")
			site, err := credentials.WebsiteOf(pages.MainURL("/login"))
			require.NoError(t, err)
			seedWaitLogin2305(t, h.api.credStore, l11263Agent, site, "first")
			if start == "attended-starting-chat" {
				h.api.taskExecutor.SetMainSessionResolver(taskMainResolver{api: h.api})
				id := createPlacementTask(t, h)
				chat, run := startPlacementTaskFromChat(t, h, id)
				require.NotEqual(t, chat, run, "the chat has started a separate task run")
				placementReceipt(t, model, "2305-login-fill")
				placementReceipt(t, model, "2305-login-submit")
				assertLoginPageSubmission2305(t, pages, true, 1)
				h.awaitTaskAnswered(t, id)
				h.reg.mu.Lock()
				cards := len(h.reg.entries)
				h.reg.mu.Unlock()
				require.Zero(t, cards, "an attended run must not raise a saved-login card, even one that already resolved")
				return
			}

			id := fireLoginTask2305(t, h)
			run := h.awaitTaskRunSession(t, id)
			h.requireTaskOrigin(t, run)
			entry := placementEntry(t, h, model, "2305-login-fill", "browser_type", run)
			runs, err := h.api.taskStore.ListRuns(id)
			require.NoError(t, err)
			require.Len(t, runs, 1)
			require.Equal(t, task.RunKindScheduled, runs[0].Kind)
			require.Equal(t, run, runs[0].SessionID)
			require.Equal(t, site, entry.Args["website"])
			require.Equal(t, "Main account", entry.Args["login_label"])
			placementLive(t, h, entry, run, placementWorkspace, false)
			placementSnapshot(t, h, run, entry, run, placementWorkspace)
			placementNotification(t, h, notifications.TypeApprovalRequested, "approval:"+entry.ApprovalID, run, placementWorkspace)
			assertPasswordField2305(t, h, run, pages.MainURL("/login"), false)
			require.Empty(t, pages.Of("login"), "the login form must not be submitted while approval is pending")
			answer := answerLoginCard2305(h, entry.ApprovalID, "deny", false)
			require.Equal(t, http.StatusOK, answer.Code, "%s", answer.Body.String())
			placementReceipt(t, model, "2305-login-submit")
			assertLoginPageSubmission2305(t, pages, false, 1)
			h.awaitTaskAnswered(t, id)
		})
	}
}

// Helpers of a person-started or scheduled task ask in that run's chat.
func TestApprovalCardPlacePersonAndScheduleUseRunChat(t *testing.T) {
	for _, start := range []string{"person", "schedule"} {
		t.Run(start, func(t *testing.T) {
			leaf := l11263Script(l11263Write())
			h, root, middle, release := placementNestedHarness(t, leaf)
			created := h.createTask(t, "")
			enablePlacementTaskApprovals(t, h, created.Id)
			h.startPump(t)
			if start == "person" {
				h.startBoard(t, created)
			} else {
				armLoginTask2305(t, h, created.Id, newCalendarScheduler2305(t, h))
			}
			run := h.awaitTaskRunSession(t, created.Id)
			acting := placementHelperChain(t, h, run, root, middle)
			entry := placementEntry(t, h, leaf, "approval-write", "write_file", acting)
			placementLive(t, h, entry, run, placementWorkspace, false)
			placementSnapshot(t, h, run, entry, run, placementWorkspace)
			placementAnswer(t, h, entry.ApprovalID, "deny", http.StatusOK)
			placementReceipt(t, leaf, "approval-write")
			h.awaitHelperTerminal(t, acting)
			release()
			h.awaitTaskAnswered(t, created.Id)
		})
	}
}

// An ordinary chat helper keeps its card in its parent chat with a time limit.
func TestApprovalCardPlaceOrdinaryHelperKeepsChatAndTimeLimit(t *testing.T) {
	gate := newL11263Latch()
	caller := l11263Script(l11263Delegate(l11263Leaf))
	caller.finalGate = gate.ch
	leaf := l11263Script(l11263Write())
	h := newPlacementHarness(t, map[string]*l11263Provider{l11263Leaf: leaf})
	t.Cleanup(gate.release)
	chat := openPlacementChat(t, h, placementWorkspace)
	h.startPump(t)
	sendPlacementChat(t, h, caller, chat, placementWorkspace)
	placementReceipt(t, caller, "delegate-"+l11263Leaf)
	acting := l11263DelegateSession(t, caller, l11263Leaf)
	h.requireParent(t, acting, chat)
	entry := placementEntry(t, h, leaf, "approval-write", "write_file", acting)
	placementLive(t, h, entry, chat, placementWorkspace, true)
	placementAnswer(t, h, entry.ApprovalID, "deny", http.StatusOK)
	placementReceipt(t, leaf, "approval-write")
	h.awaitHelperTerminal(t, acting)
	gate.release()
	h.awaitTurnSettled(t, chat)
}

// A question the task asks itself still belongs to the task's chat; moving
// approval cards must not move either this question or its notification.
// An isolated task run is its own audience; boot-wired question routing
// must keep its card and notification in its own chat (ADR-053 D2).
func TestApprovalCardPlaceRunQuestionKeepsRunChat(t *testing.T) {
	question := "Which report should I prepare?"
	worker := l11263Script(l11263Call("placement-question", tools.AskUserQuestionToolName, map[string]any{
		"questions": []any{map[string]any{"header": "Report", "question": question, "options": []any{
			map[string]any{"label": "Daily"}, map[string]any{"label": "Weekly"},
		}}},
	}), l11263Claim())
	h := newPlacementHarness(t, map[string]*l11263Provider{l11263Agent: worker}, func(cfg *config.Config) {
		cfg.Sandbox.ToolPolicies[tools.AskUserQuestionToolName] = "allow"
		offerToolLevels(cfg, tools.AskUserQuestionToolName)
	})
	reg := askuser.NewRegistry(h.api.agentLoop.GetSessionStore(), &askUserResumeDispatcher{msgBus: h.ws.msgBus},
		askuser.Options{Sink: &askUserCardSink{h: h.ws}})
	t.Cleanup(reg.Quiesce)
	h.ws.askUserReg = reg
	h.api.agentLoop.SetAskUserRegistry(reg)
	boot := &setupAndStartServicesState{
		ctx: context.Background(), agentLoop: h.api.agentLoop, wsHandler: h.ws,
		tExecutor: h.api.taskExecutor, lifecycleStore: h.api.agentLoop.GetSessionLifecycleStore(),
		runningServices: &services{},
	}
	t.Cleanup(func() {
		SetGatewaySteerAudienceDeps(nil, nil)
		gatewaySteerCancellers.Delete(h.api.agentLoop)
	})
	boot.wireSteerDeps()
	assertPointerFieldNonNil(t, reg, "steerAudience")
	assertPointerFieldNonNil(t, reg, "steerDeliverer")

	id := createPlacementTask(t, h)
	resp := patchTask(t, h.api, id, `{"run_isolated":true}`)
	require.Equal(t, http.StatusOK, resp.Code, "set this task to isolated: %s", resp.Body.String())
	stored, err := h.api.taskStore.Get(id)
	require.NoError(t, err)
	require.True(t, stored.RunIsolated, "isolated is stored, not just implied by a missing resolver")
	chat, run := startPlacementTaskFromChat(t, h, id)
	require.NotEqual(t, chat, run)
	record, err := boot.lifecycleStore.Load(run)
	require.NoError(t, err)
	require.Empty(t, record.SteeringSessionID(), "an isolated run is not steered by either main chat")
	frame := placementFrame(t, h.tab, "ask_user_question")
	raw, err := json.Marshal(frame)
	require.NoError(t, err)
	var wire gen.AskUserQuestionFrame
	require.NoError(t, json.Unmarshal(raw, &wire))
	require.Equal(t, run, wire.Card.SessionId)
	require.Equal(t, "pending", wire.Card.Status)
	require.Len(t, wire.Card.Questions, 1)
	require.Equal(t, question, wire.Card.Questions[0].Question)
	placementNotification(t, h, notifications.TypeQuestionAsked, "ask:"+wire.Card.CardId, run, placementWorkspace)
	require.Empty(t, h.reg.pendingApprovals(), "a question must not create an approval request as well")
	require.NoError(t, reg.CancelByUser(wire.Card.CardId, run))
}

// A group request card remains attached to the receiving chat and names the
// original group delivery, not a separate task or person chat.
func TestApprovalCardPlaceGroupKeepsReceiverAndDelivery(t *testing.T) {
	h := wu15NewHarness(t)
	room := h.create("squad", "Planning", "mia", "jim")
	h.receiverPolicy("mia", "ask")
	conn := h.connect()
	h.attach(conn, room.Id, 0)
	h.post(room.Id, "placement-group", "@Mia prepare the report")
	var card gen.ToolApprovalRequiredFrame
	require.NoError(t, json.Unmarshal(wu15ReadFrame(t, conn, "tool_approval_required"), &card))
	request := wu15Delivery(t, wu15FindEntry(t, h.snapshot(room.Id), "placement-group"), "mia")
	require.Equal(t, h.main("mia"), card.SessionId)
	shown := card.SessionId
	if card.RootSessionId != nil {
		shown = *card.RootSessionId
	}
	require.Equal(t, h.main("mia"), shown, "only the receiving chat shows the request")
	require.Equal(t, &gen.RoomRef{RoomId: room.Id, RoomName: room.Name, RequestId: request.RequestId, Role: "request"}, card.RoomRef)
	require.NotNil(t, card.OriginLabel)
	require.Equal(t, "for group Planning", *card.OriginLabel)
	require.True(t, h.room(room.Id).NeedsAttention, "a waiting request marks the group")
	status, body := h.http(http.MethodPost, "/api/v1/tool-approvals/"+card.ApprovalId, gen.ToolApprovalActionRequest{Action: gen.ToolApprovalActionRequestActionAllowOnce})
	require.Equal(t, http.StatusOK, status, "the group request is still answerable: %s", body)
	capture, found, err := h.al.RequestLedger().Get(h.main("mia"), request.RequestId)
	require.NoError(t, err)
	require.True(t, found, "the approved delivery must reach the receiving chat")
	require.Equal(t, request.RequestId, capture.RequestID)
}

func placementNestedHarness(t *testing.T, leaf *l11263Provider, configure ...func(*config.Config)) (*l11263Harness, *l11263Provider, *l11263Provider, func()) {
	t.Helper()
	gate := newL11263Latch()
	root := l11263Script(l11263Delegate(l11263Middle), l11263Claim())
	middle := l11263Script(l11263Delegate(l11263Leaf), l11263Call("placement-progress", "message_parent", map[string]any{"kind": "progress", "text": "Work complete"}))
	root.steps[1].wait, middle.steps[1].wait = gate.ch, gate.ch
	h := newPlacementHarness(t, map[string]*l11263Provider{l11263Agent: root, l11263Middle: middle, l11263Leaf: leaf}, configure...)
	t.Cleanup(gate.release)
	return h, root, middle, gate.release
}

func placementHelperChain(t *testing.T, h *l11263Harness, run string, root, middle *l11263Provider) string {
	t.Helper()
	placementReceipt(t, root, "delegate-"+l11263Middle)
	middleChat := l11263DelegateSession(t, root, l11263Middle)
	placementReceipt(t, middle, "delegate-"+l11263Leaf)
	leafChat := l11263DelegateSession(t, middle, l11263Leaf)
	h.requireParent(t, middleChat, run)
	h.requireParent(t, leafChat, middleChat)
	return leafChat
}

const placementSkill = "placement-notes"

func seedPlacementSkill(t *testing.T, h *l11263Harness) {
	t.Helper()
	home := h.api.homePath
	dir := filepath.Join(home, "skills", placementSkill)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: placement-notes\ndescription: Prepare the notes.\n---\n\nSummarize the report.\n"), 0o600))
	store := agentstore.New(home)
	record := config.AgentConfig{ID: l11263Leaf, Name: "Notes", Type: config.AgentTypeCustom, Skills: []string{placementSkill}}
	require.NoError(t, store.Create(record.ID, &record))
	persisted, err := store.Get(record.ID)
	require.NoError(t, err)
	require.NotEmpty(t, persisted.SkillGrants[placementSkill], "the grant names the installed skill version")
	instance, ok := h.api.agentLoop.GetRegistry().GetAgent(record.ID)
	require.True(t, ok)
	instance.ContextBuilder.WithSkillAllowlist(persisted.Skills).WithSkillBindings(persisted.SkillGrants)
	raw := []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[],"sandbox":{"skill_policies":{"placement-notes":"ask"},"skill_trust":"allow","skill_visibility":{"placement-notes":"full"}}}`)
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), raw, 0o600))
	_, resolved := instance.ContextBuilder.ResolveSkillFullForWorkspace(placementWorkspace, placementSkill)
	require.True(t, resolved, "the helper can find the granted skill")
}

func placementPendingCard(t *testing.T, h *l11263Harness, chat, id string) map[string]any {
	t.Helper()
	wc := &wsConn{userID: h.tab.userID, sendCh: make(chan []byte, 8), doneCh: make(chan struct{})}
	h.ws.emitSessionState(wc, chat)
	frame := placementFrame(t, wc, "session_state")
	rows, ok := frame["pending_approvals"].([]any)
	require.True(t, ok)
	require.Len(t, rows, 1)
	card, ok := rows[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, id, card["approval_id"])
	return card
}

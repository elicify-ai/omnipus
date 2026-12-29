package gateway

// Needs-you producers of the notification centre (notifications spec §6,
// §8.1, §13.6): tool approvals and ask-user cards. Both follow R1 on the root
// chat and resolve on their own terminal transition, whatever the recipients'
// switches are now (FR-066).

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agent"
	generated "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/askuser"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/plan"
)

// approvalSummaryMaxRunes bounds the short summary in an approval entry body.
const approvalSummaryMaxRunes = 120

// notificationEmitter returns the handler's live-push target, or nil.
func (h *WSHandler) notificationEmitter() notificationEmitter {
	if h == nil || h.agentLoop == nil {
		return nil
	}
	return h.agentLoop
}

// notificationAudience applies R1 to sessionID through the handler's session
// stores.
func (h *WSHandler) notificationAudience(sessionID string) notifications.Audience {
	var accounts []string
	if h.agentLoop != nil {
		accounts = configuredAccounts(h.agentLoop.GetConfig)
	}
	return sessionAudience(h.resolveSessionStore, sessionID, accounts)
}

func (h *WSHandler) chatLabel(sessionID string) string {
	if h.agentLoop == nil {
		return "an untitled chat"
	}
	return h.agentLoop.NotificationChatLabel(sessionID)
}

// notifyApprovalRequested raises approval_requested for a pending approval.
// The entry opens the chat where the card is shown (ctx.RootSessionID) and goes
// to the owner of that chat.
func (h *WSHandler) notifyApprovalRequested(entry *approvalEntry, ctx approvalContext) {
	if h == nil || entry == nil {
		return
	}
	if h.notifStore == nil {
		slog.Error("ws: approval notification store unavailable; no centre entry", "approval_id", entry.ApprovalID)
		return
	}
	agentName := "An agent"
	if name := h.approvalActingAgentName(entry.AgentID); name != nil {
		agentName = *name
	}
	chat := h.chatLabel(ctx.RootSessionID)
	body := fmt.Sprintf("%s in %s", entry.ToolName, chat)
	if summary := approvalSummary(entry.ApprovalID, entry.Args); summary != "" {
		body = fmt.Sprintf("%s: %s in %s", entry.ToolName, summary, chat)
	}
	deliverNotifications(h.notificationEmitter(), h.notifStore.Notify(notifications.Event{
		Kind:        notifications.TypeApprovalRequested,
		Title:       fmt.Sprintf("%s is waiting for your approval", agentName),
		Body:        body,
		Target:      notifications.Target{Screen: notifications.ScreenChat, SessionID: ctx.RootSessionID},
		CoalesceKey: "approval:" + entry.ApprovalID,
		WorkspaceID: ctx.WorkspaceID,
		AgentID:     entry.AgentID,
		Audience:    h.notificationAudience(ctx.RootSessionID),
	}))
}

// approvalSummary is the short summary of an approval: the command of a
// command-carrying tool, bounded. Other tools carry no summary; the tool name
// alone describes them. The whole command is masked before it is shortened
// (maskBeforeShortening); the router masks the final body again (§15.1).
func approvalSummary(approvalID string, args map[string]any) string {
	cmd, _ := args["command"].(string)
	cmd = maskBeforeShortening(notifications.TypeApprovalRequested, approvalID, cmd)
	cmd = strings.Join(strings.Fields(cmd), " ")
	return truncateRunes(cmd, approvalSummaryMaxRunes)
}

// notificationMasker is the masker maskBeforeShortening calls: always
// logger.MaskSecretTextOrFailure in production. It is a variable only so a
// test can substitute a failing masker (§15.1's failure path, S-94), which no
// input can trigger through the real one.
var notificationMasker = logger.MaskSecretTextOrFailure

// maskBeforeShortening masks a producer's external text whole (§15.1) before
// the producer shortens or reshapes it. A cut made first can split a secret
// into a fragment that the router's final masking no longer recognises — a
// registered value cut in two is no longer that value. The router still masks
// the final title and body. Text whose masking fails is dropped (""), with
// one ERROR that does not carry it (§15.1, last paragraph) but names the
// entry's kind, the id of what it is about (approval, task, plan or goal) and
// why masking failed (panic type and stack). A caller that quotes the text
// uses the no-quote form when it comes back empty (quotedTitle).
func maskBeforeShortening(kind, id, text string) string {
	masked, failure := notificationMasker(text)
	if failure != nil {
		slog.Error("notification text could not be masked and was dropped",
			"kind", kind, "id", id, "panic_type", failure.PanicType, "stack", failure.Stack)
		return ""
	}
	return masked
}

// quotedTitle is "<lead> "<name>" <tail>", or the no-quote form "<lead>
// <tail>" when name is empty — dropped because its masking failed, or never
// given — so a title never shows empty quotes (§15.1, last paragraph).
func quotedTitle(lead, name, tail string) string {
	if name == "" {
		return lead + " " + tail
	}
	return fmt.Sprintf("%s %q %s", lead, name, tail)
}

// resolveApprovalNotification marks the approval's entry handled everywhere
// (§6: resolved on tool_approval_resolved).
func (h *WSHandler) resolveApprovalNotification(approvalID string) {
	if h == nil || h.notifStore == nil || approvalID == "" {
		return
	}
	deliverNotifications(h.notificationEmitter(),
		h.notifStore.Resolve(notifications.TypeApprovalRequested, "approval:"+approvalID))
}

// notifyQuestionCard raises question_asked for a pending card and resolves it
// on any terminal status (answered, cancelled, auto-defaulted).
func (h *WSHandler) notifyQuestionCard(set *askuser.PendingSet) {
	if h == nil || set == nil {
		return
	}
	h.notifyQuestion("ask:"+set.CardID, set.TranscriptSessionID, set.AgentID, set.Status == askuser.StatusPending)
}

// notifyQuestion raises question_asked for a card that waits for the person, and
// resolves it when the card is closed. key names the card.
func (h *WSHandler) notifyQuestion(key, sessionID, agentID string, waiting bool) {
	if h.notifStore == nil {
		slog.Error("ws: question notification store unavailable; no centre entry", "card", key)
		return
	}
	if !waiting {
		deliverNotifications(h.notificationEmitter(), h.notifStore.Resolve(notifications.TypeQuestionAsked, key))
		return
	}
	ctx := h.approvalSessionContext(sessionID)
	agentName := "An agent"
	if name := h.approvalActingAgentName(agentID); name != nil {
		agentName = *name
	}
	deliverNotifications(h.notificationEmitter(), h.notifStore.Notify(notifications.Event{
		Kind:        notifications.TypeQuestionAsked,
		Title:       fmt.Sprintf("%s asked you a question", agentName),
		Body:        "in " + h.chatLabel(ctx.RootSessionID),
		Target:      notifications.Target{Screen: notifications.ScreenChat, SessionID: ctx.RootSessionID},
		CoalesceKey: key,
		WorkspaceID: ctx.WorkspaceID,
		AgentID:     agentID,
		Audience:    h.notificationAudience(sessionID),
	}))
}

// taskNotifier turns a task execution's start or outcome into its centre entry
// (§6, §8.1): R2 (every configured account), target the task with the run id
// and the run's session id when a run record exists (§7.6). A later done run resolves the task's open
// task_failed entry, and the next successful Calendar run resolves its
// schedule_failed entry.
func taskNotifier(store *notifications.Store, emitter notificationEmitter, getCfg func() *config.Config) agent.TaskNotificationFunc {
	return func(ev agent.TaskNotificationEvent) {
		if store == nil {
			slog.Error("task: notification store unavailable; no centre entry", "task_id", ev.TaskID, "kind", string(ev.Kind))
			return
		}
		kind := string(ev.Kind)
		// %q rewrites line breaks as \n, which hides a registered value split
		// across lines from the router's masking; mask the whole title first.
		taskTitle := maskBeforeShortening(kind, ev.TaskID, ev.TaskTitle)
		var title, key string
		switch ev.Kind {
		case generated.NotificationKindTaskStarted:
			title = quotedTitle("Task", taskTitle, "started")
		case generated.NotificationKindTaskFinished:
			title, key = quotedTitle("Task", taskTitle, "finished"), "task:"+ev.TaskID
			deliverNotifications(emitter, store.Resolve(notifications.TypeTaskFailed, key))
		case generated.NotificationKindTaskFailed:
			title, key = quotedTitle("Task", taskTitle, "failed"), "task:"+ev.TaskID
		case generated.NotificationKindScheduleFinished:
			title, key = quotedTitle("Scheduled task", taskTitle, "finished"), "schedule:"+ev.TaskID
			deliverNotifications(emitter, store.Resolve(notifications.TypeScheduleFailed, key))
		case generated.NotificationKindScheduleFailed:
			title, key = quotedTitle("Scheduled task", taskTitle, "failed"), "schedule:"+ev.TaskID
		default:
			slog.Error("task: notification kind has no task producer; no centre entry", "task_id", ev.TaskID, "kind", kind)
			return
		}
		target := notifications.Target{
			Screen: notifications.ScreenTask, WorkspaceID: ev.WorkspaceID, TaskID: ev.TaskID, RunID: ev.RunID,
		}
		if ev.RunID != "" {
			// §7.6: run_id and session_id travel together, only when a run exists.
			target.SessionID = ev.SessionID
		}
		deliverNotifications(emitter, store.Notify(notifications.Event{
			Kind:        kind,
			Title:       title,
			Body:        taskFailureBody(kind, ev),
			Target:      target,
			CoalesceKey: key,
			WorkspaceID: ev.WorkspaceID,
			AgentID:     ev.AgentID,
			Audience:    notifications.Audience{Scope: notifications.AudienceEveryone, Accounts: configuredAccounts(getCfg)},
		}))
	}
}

// taskFailureBody is the body of a task's entry (§13.6): the reason the agent
// gave when it reported itself that it could not go on, on one line, at most 160
// characters, in quotation marks; otherwise the neutral cause sentence, "" for a
// run that did not fail. The whole reason is masked before it is shortened
// (§15.1).
func taskFailureBody(kind string, ev agent.TaskNotificationEvent) string {
	if strings.TrimSpace(ev.AgentReason) == "" {
		return ev.Cause // no reason, so there is nothing to mask
	}
	reason := strings.Join(strings.Fields(maskBeforeShortening(kind, ev.TaskID, ev.AgentReason)), " ")
	if reason == "" {
		return ev.Cause
	}
	return `"` + truncateRunes(reason, agentReasonMaxRunes) + `"`
}

// agentReasonMaxRunes bounds an agent's reason in a task entry (§13.6).
const agentReasonMaxRunes = 160

// planStateNotifier turns an engine plan transition into its centre entry
// (§8.1): the first running → task_started, done → task_finished, failed →
// task_failed; a user Stop (failed_reason stopped_by_user) is the user's own
// action and produces nothing. REST never moves a plan to running, done or
// failed other than that Stop, so every other such transition is the
// engine's. Plan entries are never resolved (§6).
func planStateNotifier(store *notifications.Store, emitter notificationEmitter, getCfg func() *config.Config) func(*plan.Plan, plan.State, string) {
	return func(p *plan.Plan, _ plan.State, prevStartedAt string) {
		if store == nil || p == nil {
			return
		}
		var kind, outcome string
		switch {
		case p.State == plan.StateRunning && prevStartedAt == "":
			kind, outcome = notifications.TypeTaskStarted, "started"
		case p.State == plan.StateDone:
			kind, outcome = notifications.TypeTaskFinished, "finished"
		case p.State == plan.StateFailed && p.FailedReason != plan.FailedReasonStoppedByUser:
			kind, outcome = notifications.TypeTaskFailed, "failed"
		default:
			return
		}
		// Mask the whole title before %q rewrites its line breaks (§15.1),
		// as taskNotifier does.
		title := quotedTitle("Task", maskBeforeShortening(kind, p.ID, p.Title), outcome)
		key := ""
		if kind != notifications.TypeTaskStarted {
			key = "plan:" + p.ID
		}
		deliverNotifications(emitter, store.Notify(notifications.Event{
			Kind:        kind,
			Title:       title,
			Target:      notifications.Target{Screen: notifications.ScreenPlan, WorkspaceID: p.WorkspaceID, PlanID: p.ID},
			CoalesceKey: key,
			WorkspaceID: p.WorkspaceID,
			AgentID:     p.OwnerAgentID,
			Audience:    notifications.Audience{Scope: notifications.AudienceEveryone, Accounts: configuredAccounts(getCfg)},
		}))
	}
}

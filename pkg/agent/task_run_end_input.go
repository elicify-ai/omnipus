package agent

import (
	"context"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

// runEndHandOnTestHook is a test-only seam, nil in production and never set
// outside a _test.go file (CA ruling #cross-team 1583436185949315226). It
// fires after the ended run's queued person messages are taken and before
// they are handed on, so a test can let another message revive the run
// first. Ids only.
var runEndHandOnTestHook func(sessionID string)

// settleRunEndInput hands on a person's messages that reached a task run's
// steering queue while the run was ending (#2181 2(b)).
//
// The window: the run's last turn has already ended (nothing polls the
// queue any more), but the run session's lifecycle is not terminal yet, so
// the person's message is accepted as steering for a turn that will never
// read it. It is called once the lifecycle is terminal and the run is
// closed; from then on new messages take the revive path themselves, so only
// the ones accepted before that point are left here.
//
// One revive carries every such message, in arrival order (CA ruling
// #cross-team 1583461887763550249): the revived run's first turn sends them
// together as the person's latest message. If another message revived the run
// first, each one joins that run's queue, as it would have a moment later. A
// revive that fails is an error, never swallowed: it is logged and shown to
// each person the same way the later message's revive error is
// (deliverHumanHelperInput). A person's message is recognised by its saved
// row or by the person on its origin; when every carried message has a saved
// row, the revive names the newest one and stores nothing again. Any other
// queued item is put back unchanged and logged as an error, because nothing
// reads the ended run's queue.
func (te *TaskExecutor) settleRunEndInput(taskSessionID string) {
	sessionID := strings.TrimSpace(taskSessionID)
	if te == nil || te.agentLoop == nil || te.agentLoop.steering == nil || sessionID == "" {
		return
	}
	al := te.agentLoop
	items := al.steering.takeHumanItemsScope(sessionID)
	if len(items) == 0 {
		return
	}
	agentID := ""
	if rec, err := al.loadLifecycleRecord(sessionID); err == nil && rec != nil {
		agentID = strings.TrimSpace(rec.AgentID)
	}
	if runEndHandOnTestHook != nil {
		runEndHandOnTestHook(sessionID)
	}
	var others, person []steeringQueueItem
	for _, item := range items {
		if strings.TrimSpace(item.transcriptEntryID) == "" && strings.TrimSpace(item.origin.gatewayUser) == "" {
			others = append(others, item)
			continue
		}
		person = append(person, item)
	}
	if len(person) > 0 {
		te.handOnRunEndMessages(sessionID, agentID, person)
	}
	if len(others) > 0 {
		al.steering.prependItemsScope(sessionID, others)
		logger.ErrorCF("task_executor", "Queued input that is not a person's message was left in a task run that has ended; nothing will read it",
			map[string]any{"session_id": sessionID, "count": len(others)})
	}
}

// handOnRunEndMessages starts one new turn for the person messages left in
// the ending run's queue, carrying all of them, or, when another message
// revived the run first, queues each for that run.
func (te *TaskExecutor) handOnRunEndMessages(sessionID, agentID string, items []steeringQueueItem) {
	al := te.agentLoop
	msgs := make([]providers.Message, 0, len(items))
	var unsaved []providers.Message
	for _, item := range items {
		msgs = append(msgs, item.message)
		if strings.TrimSpace(item.transcriptEntryID) == "" {
			unsaved = append(unsaved, item.message)
		}
	}
	// The model is shown every carried message once, joined. The person's
	// chat already shows each message that has a saved row: when all have
	// one, the newest saved row names what the person sees and nothing new
	// is stored; otherwise the new row holds only the unsaved messages
	// (CA ruling 18:03Z), so no message is shown twice.
	storedEntryID, transcriptText := "", ""
	if len(unsaved) == 0 {
		storedEntryID = strings.TrimSpace(items[len(items)-1].transcriptEntryID)
	} else {
		transcriptText = joinSteeringContent(unsaved)
	}
	by := steer.Principal{Kind: steer.PrincipalKindHuman, ID: items[0].origin.gatewayUser}
	ok, err := al.reviveStoppedSessionWith(context.Background(), sessionID, by, joinSteeringContent(msgs), false, storedEntryID, transcriptText)
	if err != nil {
		for _, item := range items {
			te.surfaceRunEndError(sessionID, strings.TrimSpace(item.transcriptEntryID), item.origin, err)
		}
		return
	}
	if ok {
		logger.InfoCF("task_executor", "A message sent while a task run was ending started a new turn",
			map[string]any{"session_id": sessionID, "entry_id": storedEntryID, "count": len(items)})
		return
	}
	// The run is live again: a later message revived it first. Each message
	// joins that run's queue, as it would have a moment later.
	for _, item := range items {
		entryID := strings.TrimSpace(item.transcriptEntryID)
		if _, _, qerr := al.enqueueInboundSteeringMessage(sessionID, agentID, item.message, entryID, item.origin); qerr != nil {
			te.surfaceRunEndError(sessionID, entryID, item.origin, qerr)
		}
	}
}

// surfaceRunEndError reports a failed hand-on: an error log, and the error
// sent to the person's chat as the later message's revive error is.
func (te *TaskExecutor) surfaceRunEndError(sessionID, entryID string, origin inputOrigin, err error) {
	logger.ErrorCF("task_executor", "A message sent while a task run was ending could not start a new turn",
		map[string]any{"session_id": sessionID, "entry_id": entryID, "error": err.Error()})
	if origin.channel == "" || origin.chatID == "" {
		logger.ErrorCF("task_executor", "The error for a message sent while a task run was ending has no chat to go to",
			map[string]any{"session_id": sessionID, "entry_id": entryID})
		return
	}
	replyCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if pubErr := te.agentLoop.bus.PublishOutbound(replyCtx, bus.OutboundMessage{
		Channel: origin.channel, ChatID: origin.chatID, SessionID: sessionID,
		Content: userVisibleTurnError(err),
	}); pubErr != nil {
		logger.ErrorCF("task_executor", "The error for a message sent while a task run was ending could not be sent",
			map[string]any{"session_id": sessionID, "entry_id": entryID, "error": pubErr.Error()})
	}
}

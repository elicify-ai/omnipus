package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/steer"
)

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
// Each such message is handled exactly as if it had arrived a moment later
// (re-entry follows the root): the first one revives the finished run
// session, naming the already saved row, and any further ones queue for that
// revived turn. A revive that fails is an error, never swallowed: it is
// logged and shown to the person the same way the later message's revive
// error is (deliverHumanHelperInput). Queued items that are not a person's
// saved message are put back unchanged.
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
	var others []steeringQueueItem
	revived := false
	for _, item := range items {
		entryID := strings.TrimSpace(item.transcriptEntryID)
		if entryID == "" {
			others = append(others, item)
			continue
		}
		if err := te.handOnRunEndMessage(sessionID, agentID, item, entryID, &revived); err != nil {
			te.surfaceRunEndError(sessionID, entryID, item.origin, err)
		}
	}
	if len(others) > 0 {
		al.steering.prependItemsScope(sessionID, others)
	}
}

// errRunEndNotRevived is the error when the finished run session could not
// be brought back for a person's message although no revive error was given.
var errRunEndNotRevived = errors.New("this run had just finished and could not start again for your message; send it again to continue")

// handOnRunEndMessage starts (or joins) the new turn for one person message
// left in the ending run's queue. revived reports whether an earlier message
// already revived the session.
func (te *TaskExecutor) handOnRunEndMessage(sessionID, agentID string, item steeringQueueItem, entryID string, revived *bool) error {
	al := te.agentLoop
	if !*revived {
		by := steer.Principal{Kind: steer.PrincipalKindHuman, ID: item.origin.gatewayUser}
		ok, err := al.reviveStoppedSessionWith(context.Background(), sessionID, by, item.message.Content, false, entryID)
		if err != nil {
			return err
		}
		if !ok {
			return errRunEndNotRevived
		}
		*revived = true
		logger.InfoCF("task_executor", "A message sent while a task run was ending started a new turn",
			map[string]any{"session_id": sessionID, "entry_id": entryID})
		return nil
	}
	_, _, err := al.enqueueInboundSteeringMessage(sessionID, agentID, item.message, entryID, item.origin)
	return err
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

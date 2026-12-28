package agent

// turn_model_choice.go — the model and effort a person picks for a message hold
// for that message and for every turn that continues it in the same chat, until
// the person's next message (#2162). The pick is kept in the chat's own meta.json
// (session.SessionMeta.ModelPick); the shared agent is never changed by it.

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers/effortdialect"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// frameModelKey is the bus metadata key carrying the chat frame's model.
const frameModelKey = "model_name"

// modelPickFromMetadata returns what the sender of a message picked for it.
func modelPickFromMetadata(meta map[string]string) session.ModelPick {
	return session.ModelPick{
		Provider:        frameProvider(meta),
		Model:           strings.TrimSpace(meta[frameModelKey]),
		ReasoningEffort: strings.TrimSpace(meta[effortdialect.EffortOptionKey]),
	}
}

// turnModelPicked reports whether a person picked the model of the turn with
// this metadata. An effort alone picks no model.
func turnModelPicked(meta map[string]string) bool {
	pick := modelPickFromMetadata(meta)
	return pick.Model != "" || pick.Provider != ""
}

// savePersonModelPick keeps the pick of a person's message for the turns that
// continue it, or clears the previous one when the message has none. Any other
// message leaves it alone. A chat with no saved session has nothing that could
// be continued.
func savePersonModelPick(msg bus.InboundMessage, store *session.UnifiedStore, sessionID string) error {
	if !msg.OperatorPrompt || store == nil || sessionID == "" {
		return nil
	}
	return saveModelPick(modelPickFromMetadata(msg.Metadata), store, sessionID)
}

// SavePersonModelPick is savePersonModelPick for a person's message that starts
// no turn in its own chat because it is addressed to another agent. The answer
// comes back to this chat and continues that message.
func (al *AgentLoop) SavePersonModelPick(sessionID string, metadata map[string]string) error {
	store := al.ResolveSessionStore(sessionID)
	if store == nil {
		return &messageNotSavedError{role: "user", cause: fmt.Errorf("model pick: no store for session %q", sessionID)}
	}
	return saveModelPick(modelPickFromMetadata(metadata), store, sessionID)
}

func saveModelPick(pick session.ModelPick, store *session.UnifiedStore, sessionID string) error {
	saved, err := storedModelPick(store, sessionID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err == nil {
		if saved == pick {
			return nil
		}
		err = store.SetMeta(sessionID, session.MetaPatch{ModelPick: &pick})
	}
	if err != nil {
		return &messageNotSavedError{role: "user", cause: fmt.Errorf("model pick: %w", err)}
	}
	return nil
}

// joiningModelPickSaver returns savePersonModelPick for a message that joins the
// turn running under sessionKey, or nil when it has nothing to save. The queue
// runs it under its own lock, so everything but the save is looked up here. A
// channel message can arrive without a session id; the running turn knows its
// chat.
func (al *AgentLoop) joiningModelPickSaver(msg bus.InboundMessage, sessionKey string) func() error {
	if !msg.OperatorPrompt {
		return nil
	}
	sessionID := strings.TrimSpace(msg.SessionID)
	if sessionID == "" {
		if ts := al.getActiveTurnState(sessionKey); ts != nil {
			sessionID = ts.transcriptSessionID
		}
	}
	if sessionID == "" {
		return nil
	}
	store := al.ResolveSessionStore(sessionID)
	return func() error { return savePersonModelPick(msg, store, sessionID) }
}

func storedModelPick(store *session.UnifiedStore, sessionID string) (session.ModelPick, error) {
	meta, err := store.GetMeta(sessionID)
	if err != nil {
		return session.ModelPick{}, err
	}
	return meta.ModelPick, nil
}

// loadContinuedModelPick gives a turn that continues the person's latest
// message the pick saved with it, in the turn's Metadata, where the pick of an
// ordinary message is. Every later step then treats both the same. It returns
// an error when the pick could not be saved or read.
func loadContinuedModelPick(ts *turnState) error {
	if ts.opts.modelPickErr != nil {
		return ts.opts.modelPickErr
	}
	if !ts.opts.continuesChat || ts.opts.TranscriptStore == nil || ts.opts.TranscriptSessionID == "" {
		return nil
	}
	pick, err := storedModelPick(ts.opts.TranscriptStore, ts.opts.TranscriptSessionID)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%w: %w", &curatedTurnError{
			text: "I couldn't read which model was picked for this chat, so I stopped here — please try again later.",
		}, err)
	}
	if pick == (session.ModelPick{}) {
		return nil
	}
	meta := maps.Clone(ts.opts.Metadata) // shared with the inbound message
	if meta == nil {
		meta = make(map[string]string, 3)
	}
	for key, value := range map[string]string{
		frameModelKey:                 pick.Model,
		frameProviderKey:              pick.Provider,
		effortdialect.EffortOptionKey: pick.ReasoningEffort,
	} {
		if value != "" {
			meta[key] = value
		}
	}
	ts.opts.Metadata = meta
	return nil
}

// refuseModelPick ends the turn before any provider call when the chat's pick
// could not be saved or read: running on a guessed model would hide it.
func (rp *agentLoopRunTurnPrepare) refuseModelPick(cause error) (agentLoopRunTurnConductorFlow, bool) {
	rt := rp.rc.rx.rr.rq.ri.rf.rt
	rp.rc.rx.rr.rq.ri.turnStatus = TurnEndStatusError
	logger.ErrorCF("agent", "the model picked for this chat could not be saved or read; no provider call made",
		map[string]any{
			"agent_id":   rt.ts.agentID,
			"session_id": rt.ts.transcriptSessionID,
			"error":      cause.Error(),
		})
	if flow, stop := rp.saveRefusedInput(); stop {
		return flow, true
	}
	llm := TranslateTurnError(cause)
	llm.Message = userVisibleTurnError(cause)
	rt.al.emitTurnErrorFrame(rt.ts, rt.ts.eventMeta("runTurn", "turn.error"), "model_switch", "model_switch", llm)
	rp.rc.ret0 = turnResult{}
	rp.rc.ret1 = cause
	return agentLoopRunTurnConductorReturn, true
}

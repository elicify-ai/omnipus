package agent

import (
	"strings"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// saveTurnInput stores the text and attachments that started the turn in the
// session, unless the model window already holds them. When that fails, the
// turn ends with the storage error (stop is true).
func (rp *agentLoopRunTurnPrepare) saveTurnInput() (flow agentLoopRunTurnConductorFlow, stop bool) {
	rt := rp.rc.rx.rr.rq.ri.rf.rt
	ts := rt.ts
	if ts.opts.NoHistory || ts.userInputInWindow || (strings.TrimSpace(ts.userMessage) == "" && len(ts.media) == 0) {
		return agentLoopRunTurnConductorNext, false
	}
	msg := providers.Message{
		Role:    "user",
		Content: ts.userMessage,
		Media:   append([]string(nil), ts.media...),
	}
	slot, err := ts.appendWindowMessage(msg, rt.al.inputProducer(ts))
	if err != nil {
		// §13.8.5 B7 root: this append runs before any model call or
		// tool of the turn, so the message was not sent and nothing ran.
		err = markNotSavedStage(err, notSavedRootAdmission)
		var status TurnEndStatus
		rp.rc.ret0, status, rp.rc.ret1 = rt.al.contextWindowTurnExit(ts, rt.iteration, rt.llmModel, err)
		rp.rc.rx.rr.rq.ri.turnStatus = status
		return agentLoopRunTurnConductorReturn, true
	}
	ts.skillTurnStart = slot.Ordinal + 1
	return agentLoopRunTurnConductorNext, false
}

// saveRefusedInput is saveTurnInput for a turn refused before its history was
// read. It closes tool calls an earlier crash left open and checks for input
// that is already stored, as the assembly does for a turn that runs.
func (rp *agentLoopRunTurnPrepare) saveRefusedInput() (flow agentLoopRunTurnConductorFlow, stop bool) {
	rt := rp.rc.rx.rr.rq.ri.rf.rt
	ts := rt.ts
	if !ts.opts.NoHistory {
		RecoverOrphanedToolCalls(ts.agent.Sessions, ts.sessionKey, rt.al.auditLogger)
	}
	if store, ok := ts.agent.Sessions.(session.ContextWindowStore); ok && !ts.opts.NoHistory && ts.opts.InputAlreadyArchived {
		snap, err := store.WindowView(rt.turnCtx, ts.sessionKey)
		if err != nil {
			// saveTurnInput reports it: whether the input is stored is unknown.
			ts.setContextWindowError(err)
		} else {
			history, _ := recoveryWindowHistory(snap)
			ts.userInputInWindow = newestLineIsInput(history, ts.userMessage)
		}
	}
	return rp.saveTurnInput()
}

// newestLineIsInput reports whether input is the newest line of the model
// window. Spaces around the text do not count: a restarted helper's instruction
// is stored trimmed, while the chat keeps it as typed.
func newestLineIsInput(history []providers.Message, input string) bool {
	if len(history) == 0 {
		return false
	}
	last := history[len(history)-1]
	return last.Role == "user" && strings.TrimSpace(last.Content) == strings.TrimSpace(input)
}

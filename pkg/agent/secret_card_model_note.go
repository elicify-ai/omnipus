package agent

import (
	"context"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
)

// secretCardWriter comes only from a web message composed by a person, not a
// system wake or a card-submit continuation. A mixed-account batch or a prompt
// without a verified principal is not entitled to any card status.
type secretCardWriter struct {
	owner   string
	present bool
}

// A revived helper reconstructs its input from the archive. Keep the fresh
// web input's identity with this admission, not with a later boot or wake.
// A different transcript entry cannot inherit the revival's principal.
type secretCardRevival struct {
	entryID string
	writer  secretCardWriter
}

type secretCardRevivalKey struct{}

func secretCardRevivalContext(msg bus.InboundMessage) context.Context {
	writer := inboundInputOrigin(msg).secretCardWriter
	if id := strings.TrimSpace(msg.TranscriptEntryID); writer.owner != "" && id != "" {
		return context.WithValue(context.Background(), secretCardRevivalKey{}, secretCardRevival{entryID: id, writer: writer})
	}
	return context.Background()
}

func (w *secretCardWriter) add(other secretCardWriter) {
	switch {
	case !other.present:
	case !w.present:
		*w = other
	case w.owner != other.owner:
		w.owner = ""
	}
}

func (ri *agentLoopRunTurnIteration) initSecretCardWriter() {
	if ri.secretCardWriterInitialized {
		return
	}
	ri.secretCardWriterInitialized = true
	opts := ri.rf.rt.ts.opts
	ri.secretCardWriter = opts.InputOrigin.secretCardWriter
	for _, input := range opts.ConsumedInputOrigins {
		ri.secretCardWriter.add(input.secretCardWriter)
	}
}

type secretCardNoteDelivery struct {
	registry       *secretrequest.Registry
	note           secretrequest.ModelNote
	finalCandidate bool // The latest real tool-free response saw the intact note.
}

func (rq *agentLoopRunTurnRequest) stageSecretCardNote() {
	rq.secretCardDelivery = secretCardNoteDelivery{}
	rq.ri.initSecretCardWriter()
	scope := rq.ri.secretCardWriter
	rt := rq.ri.rf.rt
	if rq.ri.gracefulTerminal || scope.owner == "" || rt.ts.channel != "webchat" || rt.ts.agent == nil || rt.ts.transcriptSessionID == "" {
		return
	}
	registry := rt.al.SecretRequests()
	if registry == nil {
		return
	}
	note, err := registry.ModelNoteForChat(rt.ts.transcriptSessionID, rt.ts.agent.ID, scope.owner)
	if err != nil {
		rq.secretCardNoteErr = &curatedTurnError{text: err.Error()}
		return
	}
	rq.secretCardDelivery = secretCardNoteDelivery{registry: registry, note: note}
	rq.ri.rf.callMessages = appendVolatileNote(rq.ri.rf.callMessages, note.Text)
}

// recordSecretCardResponse runs before response hooks and repairs. A tool call
// or a synthetic answer cannot confirm delivery, and a hook can omit the note.
func (rq *agentLoopRunTurnRequest) recordSecretCardResponse(resp *providers.LLMResponse) {
	if resp == nil {
		return
	}
	// An automatic continuation must not reuse a steering input that already
	// reached the model. The current turn keeps its writer for tool rounds.
	rq.ri.inTurnSteeringOrigin.secretCardWriter = secretCardWriter{}
	if len(resp.ToolCalls) == 0 && strings.TrimSpace(resp.Content) != "" {
		_, rq.secretCardDelivery.finalCandidate = rq.secretCardDelivery.withoutNote(rq.ri.rf.callMessages)
	}
}

// completeSecretCardNote only runs after finalization. A response that was
// retried, replaced by a fallback, or discarded at Stop does not spend the note.
func (rz *agentLoopRunTurnFinalize) completeSecretCardNote() error {
	rx := rz.rc.rx
	rq := rx.rr.rq
	delivery := rq.secretCardDelivery
	if !delivery.finalCandidate || !rx.finalIsModelAnswer {
		return nil
	}
	rf := rq.ri.rf
	ts := rf.rt.ts
	if ts.stopRequested.Load() || ts.hardAbortRequested() || rf.response == nil || len(rf.response.ToolCalls) != 0 {
		return nil
	}
	ts.mu.RLock()
	failed := ts.turnFailed
	ts.mu.RUnlock()
	if failed {
		return nil
	}
	if err := delivery.registry.AcknowledgeModelNote(delivery.note); err != nil {
		// The answer may already be streamed. Report the storage fault on the
		// error path, not only as a reply the stream deduplicator may drop.
		curated := &curatedTurnError{text: err.Error()}
		rq.ri.turnStatus = TurnEndStatusError
		ts.markTurnFailed()
		llm := TranslateTurnError(curated)
		llm.Message = curated.Error()
		rf.rt.al.emitEvent(EventKindError, ts.eventMeta("runTurn", "turn.error"), ErrorPayload{
			Stage: "session_save", ChatID: ts.opts.ChatID, SessionID: string(ts.routingSessionID),
			Code: string(llm.Code), Message: llm.Message,
		})
		return curated
	}
	return nil
}

func (delivery secretCardNoteDelivery) withoutNote(messages []providers.Message) ([]providers.Message, bool) {
	if delivery.note.Text == "" {
		return messages, false
	}
	for i, m := range messages {
		if !m.Volatile {
			continue
		}
		blocks := strings.Split(m.Content, "\n\n")
		index := slices.Index(blocks, delivery.note.Text)
		if index < 0 {
			continue
		}
		out := slices.Clone(messages)
		if len(blocks) == 1 {
			return slices.Delete(out, i, i+1), true
		}
		out[i].Content = strings.Join(slices.Delete(blocks, index, index+1), "\n\n")
		return out, true
	}
	return messages, false
}

func (rq *agentLoopRunTurnRequest) formatRequestMessagesForLog() string {
	messages, _ := rq.secretCardDelivery.withoutNote(rq.ri.rf.callMessages)
	return formatMessagesForLog(messages)
}

// A timeout rebuild starts from live history, which never contains this note.
// Restore only a block that survived the original request's hooks.
func (rq *agentLoopRunTurnRequest) keepSecretCardNoteOnRetry(rebuilt []providers.Message) []providers.Message {
	if _, present := rq.secretCardDelivery.withoutNote(rq.ri.rf.callMessages); present {
		return appendVolatileNote(rebuilt, rq.secretCardDelivery.note.Text)
	}
	return rebuilt
}

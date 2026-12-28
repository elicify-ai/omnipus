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
	registry *secretrequest.Registry
	note     secretrequest.ModelNote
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

// completeSecretCardNote is called only after a real provider response. A hook
// may have removed the note; only acknowledge an intact volatile block. Output
// repair can reuse callMessages, so remove the delivered block there too.
func (rq *agentLoopRunTurnRequest) completeSecretCardNote() error {
	rq.ri.secretCardWriter = secretCardWriter{}
	rq.ri.inTurnSteeringOrigin.secretCardWriter = secretCardWriter{}
	delivery := rq.secretCardDelivery
	rq.secretCardDelivery = secretCardNoteDelivery{}
	messages, sent := delivery.withoutNote(rq.ri.rf.callMessages)
	if !sent {
		return nil
	}
	rq.ri.rf.callMessages = messages
	if err := delivery.registry.AcknowledgeModelNote(delivery.note); err != nil {
		rq.secretCardNoteErr = &curatedTurnError{text: err.Error()}
	}
	return rq.secretCardNoteErr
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

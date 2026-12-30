// handover_notice.go: an agent asks the person to do something in the browser. The
// browser stays free for both; the person learns of it in the chat.

package browser

import (
	"errors"
	"sync"
	"time"
)

// HandoverNotice is one request of an agent to the person.
type HandoverNotice struct {
	// ChatSessionID is the chat of the agent that asks. The request goes there.
	ChatSessionID string
	// Reason is what the person should do, in the agent's words, already trimmed
	// and cut to 200 characters by the tool.
	Reason string
	// AskedAtUnixNano is when the agent asked. The id of the message in the chat
	// comes from it, so the live message and the saved one are the same.
	AskedAtUnixNano int64
}

// HandoverNoticeSink receives every request. There is one for the whole program,
// set by the gateway: an agent can ask in tabs that no panel ever showed.
//
// It runs in the call of the agent with no lock held: the gateway writes to disk and
// sends to the browser there. An error says why the request is not in the chat.
type HandoverNoticeSink func(n HandoverNotice) error

var (
	handoverNoticeSinkMu sync.RWMutex
	handoverNoticeSink   HandoverNoticeSink
)

// SetHandoverNoticeSink registers fn. nil clears it; without a sink nobody is told, and
// AskPerson says so.
func SetHandoverNoticeSink(fn HandoverNoticeSink) {
	handoverNoticeSinkMu.Lock()
	defer handoverNoticeSinkMu.Unlock()
	handoverNoticeSink = fn
}

// AskPerson tells the person in the chat that the agent needs them in these tabs. The
// same request is told once in a turn, also when there was another one in between. An
// error means that it did not get into the chat, so that they may never see it.
func (r *LiveViewRegistry) AskPerson(chatSessionID, turnID, sessionID, reason string) error {
	lv := r.view(r.resolveSessionID(sessionID))
	lv.mu.Lock()
	if turnID == "" || lv.askedTurn != turnID {
		lv.askedTurn, lv.askedFor = turnID, make(map[string]bool)
	}
	asked := lv.askedFor
	again := asked[reason]
	asked[reason] = true
	lv.mu.Unlock()
	if again {
		return nil
	}
	handoverNoticeSinkMu.RLock()
	sink := handoverNoticeSink
	handoverNoticeSinkMu.RUnlock()
	err := errors.New("there is no chat to ask in")
	if sink != nil {
		err = sink(HandoverNotice{
			ChatSessionID:   chatSessionID,
			Reason:          reason,
			AskedAtUnixNano: time.Now().UnixNano(),
		})
	}
	if err != nil {
		lv.mu.Lock()
		delete(asked, reason) // nobody was told, so the next try counts
		lv.mu.Unlock()
	}
	return err
}

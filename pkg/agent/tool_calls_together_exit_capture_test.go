//go:build s1seams

package agent

import (
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/session"
)

// Event capture shared by the picture rows. The list is start, end, error and
// turn end in the order the loop published them.

type togetherExitEvent struct {
	kind       EventKind
	id         string
	tool       string
	result     string
	isError    bool
	cancelled  bool
	errPayload ErrorPayload
	turnStatus TurnEndStatus
}

type togetherExitCapture struct {
	mu     sync.Mutex
	events []togetherExitEvent
	notify chan struct{}
}

func newTogetherExitCapture(t *testing.T, al *AgentLoop) *togetherExitCapture {
	t.Helper()
	c := &togetherExitCapture{notify: make(chan struct{}, 1)}
	al.SetEventSyncTap(func(evt Event) {
		var row togetherExitEvent
		row.kind = evt.Kind
		switch p := evt.Payload.(type) {
		case ToolExecStartPayload:
			row.id, row.tool = string(p.ToolCallID), p.Tool
		case ToolExecEndPayload:
			row.id, row.tool, row.result = string(p.ToolCallID), p.Tool, p.Result
			row.isError, row.cancelled = p.IsError, p.Cancelled
		case ErrorPayload:
			row.errPayload = p
		case TurnEndPayload:
			row.turnStatus = p.Status
		}
		c.mu.Lock()
		c.events = append(c.events, row)
		c.mu.Unlock()
		select {
		case c.notify <- struct{}{}:
		default:
		}
	})
	t.Cleanup(func() { al.SetEventSyncTap(nil) })
	return c
}

func (c *togetherExitCapture) snapshot() []togetherExitEvent {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]togetherExitEvent(nil), c.events...)
}

func togetherExitIndex(events []togetherExitEvent, kind EventKind, id string) int {
	for i, e := range events {
		if e.kind == kind && e.id == id {
			return i
		}
	}
	return -1
}

func togetherExitCount(events []togetherExitEvent, kind EventKind, id string) int {
	n := 0
	for _, e := range events {
		if e.kind == kind && e.id == id {
			n++
		}
	}
	return n
}

func readTogetherToolCalls(store *session.UnifiedStore, sid string) ([]session.ToolCall, error) {
	entries, err := store.ReadTranscript(sid)
	if err != nil {
		return nil, err
	}
	var out []session.ToolCall
	for _, e := range entries {
		if e.Type != session.EntryTypeToolCall {
			continue
		}
		out = append(out, e.ToolCalls...)
	}
	return out, nil
}

func togetherCallIDs(calls []session.ToolCall) []string {
	ids := make([]string, 0, len(calls))
	for _, c := range calls {
		ids = append(ids, string(c.ID))
	}
	return ids
}

func togetherStatuses(calls []session.ToolCall) []string {
	out := make([]string, 0, len(calls))
	for _, c := range calls {
		out = append(out, c.Status)
	}
	return out
}

//go:build !windows

package agent

// Issue #1979: a helper's message under the id of its round's result is refused,
// and the round's result still reaches the parent agent.

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

func (m *notice1979Model) parentInputsContain(text string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, input := range m.parentInputs {
		if strings.Contains(input, text) {
			return true
		}
	}
	return false
}

func TestMessageParent1979_ResultStillArrivesAfterAMessageUnderItsID(t *testing.T) {
	for _, c := range []struct {
		name    string
		ownID   bool // the helper names the message after its round's result
		refused bool
	}{
		{"under the id of this round's result", true, true},
		{"without an id", false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newNotice1979Rig(t, false, nil)
			finalID := fmt.Sprintf("%s:%d:final", r.child.id, r.child.generation)
			tool := tools.NewMessageParentTool(r.al.getUpwardDeliverer(), r.al.GetSessionLifecycleStore())
			tool.SetSessionMessagingEnabled(func() bool { return true })
			args := map[string]any{"kind": "progress", "text": "reserved1979 early note"}
			if c.ownID {
				args["message_id"] = finalID
			}
			ctx := tools.WithDelegateSessionID(tools.WithTranscriptSessionID(context.Background(), r.child.id), r.child.id)
			result := tool.Execute(ctx, args)
			if result.IsError != c.refused {
				t.Errorf("message_parent: refused = %v, want %v: %s", result.IsError, c.refused, result.ForLLM)
			}
			r.release()

			if !w1hWaitFor(t, wake1979Wait, "the helper's result in the parent agent's input", func() bool {
				return r.model.parentInputsContain(notice1979Answer)
			}) {
				t.Errorf("the helper's result did not reach the parent agent within %s", wake1979Wait)
			}
			var saved []string
			for _, message := range parentInbox1979(t, r.al, r.parent, r.child.id) {
				if messageIDOf(message) != finalID {
					continue
				}
				kind, err := message.Discriminator()
				if err != nil {
					t.Fatalf("read a saved message: %v", err)
				}
				var text string
				if kind == "handback" {
					v, err := message.AsSessionMessageHandback()
					if err != nil {
						t.Fatalf("read the saved hand-back: %v", err)
					}
					text = v.ResultSoFar
				}
				saved = append(saved, kind+": "+text)
			}
			if len(saved) != 1 || !strings.HasPrefix(saved[0], "handback: ") || !strings.Contains(saved[0], notice1979Answer) {
				t.Errorf("saved under the round's result id %q: %q, want the one hand-back with the helper's result", finalID, saved)
			}
			notes := 1
			if c.refused {
				notes = 0
			}
			if got := notice1979Carriers(t, r.al, r.parent, r.child, "reserved1979 early note"); len(got) != notes {
				t.Errorf("%d saved messages carry the helper's own note, want %d", len(got), notes)
			}
		})
	}
}

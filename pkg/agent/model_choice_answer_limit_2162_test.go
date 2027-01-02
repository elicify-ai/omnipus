package agent

import (
	"testing"
)

func TestModelChoice2162Row10_LargeWindowRestoresConfiguredAnswerLimit(t *testing.T) {
	p := &choiceExtPeer{}
	f := newChoiceExtFixture(t, p)
	sid := f.chatSession(t)
	f.turn(t, choiceChat(sid, "small-window", choiceP2, choiceX))
	f.turn(t, choiceChat(sid, "large-window", choiceP1, choiceDefault))
	p.assertCalls(t, "small-window", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
	p.assertCalls(t, "large-window", choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit))
}

package secretrequest_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Behaviour under test: a card's ending is told only to the agent that raised
// it. Another agent asking with the same chat and owner gets nothing, and its
// acknowledgement uses nothing up.
func TestModelNote_OtherAgentOfTheSameChatAndOwnerGetsNothing(t *testing.T) {
	const cancelled = "was cancelled by the person. Nothing was stored."
	f := newMatrixEnv(t)
	sessionID := f.newSession("mia", "")
	card := f.create(sessionID, "mia", providerInput())
	out, err := f.reg.Submit(card.Card.RequestId, matrixOwner, cancelInput())
	require.NoError(t, err)
	require.Equal(t, "cancelled", out.Card.State, "instrument: the card ended")

	other, err := f.reg.ModelNoteForChat(sessionID, "jim", matrixOwner)
	require.NoError(t, err)
	assert.Empty(t, other.Text, "another agent of the same chat and owner is told nothing")
	require.NoError(t, f.reg.AcknowledgeModelNote(other))

	own, err := f.reg.ModelNoteForChat(sessionID, "mia", matrixOwner)
	require.NoError(t, err)
	require.Contains(t, own.Text, cancelled, "the card's own agent is still told")
	require.NoError(t, f.reg.AcknowledgeModelNote(own))

	again, err := f.reg.ModelNoteForChat(sessionID, "mia", matrixOwner)
	require.NoError(t, err)
	assert.Empty(t, again.Text, "once told and acknowledged it is not told again")
}

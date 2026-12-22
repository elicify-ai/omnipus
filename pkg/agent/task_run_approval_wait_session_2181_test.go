package agent

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

// #2181 CHECK C1-O2: an approval wait is counted against the asking turn's
// own transcript session when the call runs inside a turn, and against the
// session the caller named otherwise.
func TestApprovalWaitSession2181_PicksTheTurnsTranscriptSessionElseTheNamedOne(t *testing.T) {
	const named = "session-named-by-the-caller"

	require.Equal(t, named, approvalWaitSession(context.Background(), named),
		"no turn on the context: the wait is counted against the named session")

	noTranscript := withTurnState(context.Background(), &turnState{})
	require.Equal(t, named, approvalWaitSession(noTranscript, named),
		"a turn with no transcript session: the wait is counted against the named session")

	inTurn := withTurnState(context.Background(), &turnState{transcriptSessionID: "run-chat-of-the-asking-turn"})
	require.Equal(t, "run-chat-of-the-asking-turn", approvalWaitSession(inTurn, named),
		"inside a turn: the wait is counted against that turn's own transcript session")
}

package agent

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The stateful connection exposes Close separately from a drained request. The
// real HTTP adapter still sends and receives bytes; its held reply is allowed
// through even if a Close is attempted, so window drift is independently seen.
type choiceExtStateful struct {
	providers.LLMProvider
	closed atomic.Int32
}

func (p *choiceExtStateful) Close() { p.closed.Add(1) }

func TestModelChoice2162Row11_LiveChatKeepsProviderAndWindow(t *testing.T) {
	enter, release := make(chan struct{}), make(chan struct{})
	p := &choiceExtPeer{reply: func(r *http.Request, marker string, n int) (string, string, string) {
		if marker == "held-chat" && n == 1 {
			close(enter)
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return "", "read_file", `{"path":"choice-window-probe.txt"}`
		}
		return choiceAnswer, "", ""
	}}
	f := newChoiceExtFixture(t, p)
	root, err := workspace.EnsureWorkDir(f.home, testHarnessWorkspaceMembershipID)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, "choice-window-probe.txt"), []byte(choiceProbe), 0o600))
	inst, ok := f.al.GetRegistry().GetAgent(choiceAgent)
	require.True(t, ok)
	pair := providers.FallbackCandidate{Provider: choiceP1, Model: choiceDefault}
	inst.mu.Lock()
	client, err := inst.providerForTurnCandidate(pair, false)
	connection := &choiceExtStateful{LLMProvider: client}
	if err == nil {
		inst.Provider = connection
		inst.storeProviderPoolBuild(providerPoolBuild{routes: map[providers.FallbackCandidate]providers.LLMProvider{pair: connection}, pool: map[string]providers.LLMProvider{choiceP1: connection}})
	}
	inst.mu.Unlock()
	require.NoError(t, err)

	original, other := f.chatSession(t), f.chatSession(t)
	history := choiceChat(original, "long-history", "", "")
	// Synthetic history large enough to fit the 128k window but not 16k.
	history.Content += " " + choiceExtHistory + strings.Repeat(" a b c d e f g h", 3000)
	f.turn(t, history)
	ctx, cancel := context.WithTimeout(t.Context(), 2*choiceWait)
	var work sync.WaitGroup
	defer func() { cancel(); work.Wait() }()
	done := make(chan struct{})
	var answer string
	var runErr error
	work.Add(1)
	go func() {
		defer work.Done()
		answer, _, runErr = f.al.processMessage(ctx, choiceChat(original, "held-chat", "", ""))
		close(done)
	}()
	select {
	case <-enter:
	case <-done:
		t.Fatalf("original turn returned before the transport gate: %q, %v", answer, runErr)
	case <-ctx.Done():
		t.Fatal("original turn never reached its transport")
	}
	f.turn(t, choiceChat(other, "different-chat", choiceP2, choiceX))
	assert.Zero(t, connection.closed.Load(), "other chat may not close the active provider connection")
	close(release)
	select {
	case <-done:
		assert.NoError(t, runErr)
		assert.Equal(t, choiceAnswer, answer, "original request must finish after its tool call")
	case <-ctx.Done():
		t.Fatal("original request did not finish after explicit release")
	}
	assert.Zero(t, connection.closed.Load(), "the original connection remains open through both turns")
	first := choiceExtExpected(choiceP1, choiceDefault, choiceExtLimit)
	first.History = true
	next := first
	next.FileResult = true
	p.assertCalls(t, "long-history", first)
	p.assertCalls(t, "held-chat", first, next)
	p.assertCalls(t, "different-chat", choiceExtExpected(choiceP2, choiceX, choiceExtClamped))
}

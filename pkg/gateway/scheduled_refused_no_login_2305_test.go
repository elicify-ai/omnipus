//go:build goolm && stdjson && s1seams

package gateway

// Order 20 item 7: a scheduled turn that is refused must start no child
// command, show no approval card, and mint no egress login (count 0). The
// operator D3 ask rule makes the refusal deterministic in a scheduled task
// (the same refusal path as TestTrain3Fix1_AutoShellRuleAskEscalation...).
// The testseam mint observer is live only in the s1seams job; the existing
// positive control in pkg/agent TestProgramNetwork_ActualMintHistory proves it
// sees a real once-token mint, and this test re-checks the observer itself
// before resetting the count.

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
	"github.com/elicify-ai/omnipus/pkg/testseam"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

func TestScheduledRefusedTurnNoChildNoCardNoLogin_2305(t *testing.T) {
	const command = "echo rule-ask-control && touch notes/x"
	call := l11263Call("refused-shell", "bash", map[string]any{"command": command})
	worker := l11263Script(call, l11263Claim())
	h := newL11263Harness(t, true, config.ToolPolicyAsk, map[string]*l11263Provider{l11263Agent: worker},
		func(cfg *config.Config) {
			cfg.Sandbox.CommandRules = []shellrule.Rule{{Binary: "echo", Action: shellrule.ActionAsk}}
		})
	require.NoError(t, os.MkdirAll(filepath.Join(h.workDir, "notes"), 0o700))
	marker := filepath.Join(h.workDir, "notes", "x")
	require.NoFileExists(t, marker)

	mgr := tools.GetSharedSessionManager()
	before := map[string]bool{}
	for _, info := range mgr.List() {
		before[info.ID] = true
	}

	var mu sync.Mutex
	var mints []string
	t.Cleanup(testseam.ObserveEgressTokenMints(func(kind string) {
		mu.Lock()
		defer mu.Unlock()
		mints = append(mints, kind)
	}))
	// Instrument control: a real mint reaches the observer, then reset.
	testseam.EgressTokenMinted(testseam.EgressTokenOnce)
	mu.Lock()
	control := append([]string(nil), mints...)
	mints = nil
	mu.Unlock()
	require.Contains(t, control, testseam.EgressTokenOnce,
		"instrument: the mint observer must see a mint when one happens")
	mintCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(mints)
	}

	created := h.createTask(t, "")
	h.startScheduled(t, created)
	final := h.awaitTask(t, created.Id) // awaitTask also calls requireNoApprovals
	h.requireTaskOrigin(t, final.SessionID)
	h.requireNoApprovals(t)

	result, ok := worker.result("refused-shell")
	require.True(t, ok, "the worker receives an immediate result")
	require.Contains(t, result, `"error":"permission_denied"`,
		"the scheduled turn must be refused, not run: %s", result)
	require.NoFileExists(t, marker, "a refused scheduled turn must start no child command")

	for _, info := range mgr.List() {
		if before[info.ID] {
			continue
		}
		sess, err := mgr.Get(info.ID)
		if err == nil && sess.OwnerSessionID == final.SessionID {
			t.Fatalf("a refused scheduled turn started a child process session %s: %q", info.ID, info.Command)
		}
		t.Fatalf("a refused scheduled turn created a new process session %s: %q", info.ID, info.Command)
	}
	require.Zero(t, mintCount(),
		"a refused scheduled turn must mint no egress login (count 0)")
}

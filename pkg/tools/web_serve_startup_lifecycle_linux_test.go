//go:build linux

package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

const previewStartupBody = "response from this preview program"

type previewStartupCall struct {
	fixture *previewprocess.Fixture
	port    int32
	cancel  context.CancelFunc
	start   time.Time
	done    chan struct{}
	result  *ToolResult
	elapsed time.Duration
}

func startPreviewStartupCall(t *testing.T, work, agentHome, invocation, mode, gate, output string) *previewStartupCall {
	t.Helper()
	p := &previewStartupCall{port: previewprocess.FreePort(t), done: make(chan struct{})}
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	t.Cleanup(func() {
		select {
		case <-p.done:
		case <-time.After(7 * time.Second):
			t.Error("serve_web execution still pending after fixture cleanup")
		}
	})
	p.fixture = previewprocess.New(t, filepath.Join(work, invocation))
	p.fixture.TrackLauncher(p.done)
	cmd := p.fixture.Command(mode, "PORT", gate, output)
	quoted := make([]string, 0, len(cmd.Args))
	for _, arg := range cmd.Args {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", "'\"'\"'")+"'")
	}
	const script = "preview-start-fixture.sh"
	cacheToolWrite(t, filepath.Join(work, script), "exec "+strings.Join(quoted, " ")+"\n")
	const command = "sh " + script
	tool := NewWebServeTool(agentHome, "self", testGetConfig("http://127.0.0.1", nil), &stubServedSubdirs{}, reg,
		WebServeDevConfig{PortRange: [2]int32{p.port, p.port}, MaxConcurrent: 2, Tier3Commands: []string{command}}, nil, nil, 60, 86400)
	ctx, cancel := context.WithCancel(cacheToolContext(work))
	p.cancel = cancel
	t.Cleanup(cancel)
	p.start = time.Now()
	go func() {
		p.result = tool.Execute(ctx, map[string]any{"path": ".", "command": command, "port": float64(p.port)})
		p.elapsed = time.Since(p.start)
		close(p.done)
	}()
	return p
}

// A result before the delayed stimulus fails rather than being hidden by sleep.
func (p *previewStartupCall) applyAfter(t *testing.T, label string, delay time.Duration, stimulus func()) {
	t.Helper()
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-p.done:
		t.Fatalf("serve_web returned at %s before %s: %+v", p.elapsed, label, p.result)
	case <-timer.C:
	}
	select {
	case <-p.done:
		t.Fatalf("serve_web returned at %s before %s: %+v", p.elapsed, label, p.result)
	default:
		stimulus()
	}
}

func (p *previewStartupCall) waitingGroup(t *testing.T) (parent, child *previewprocess.Process) {
	t.Helper()
	parent = p.fixture.Ready("parent")
	p.fixture.Release("spawn")
	child = p.fixture.Ready("child")
	pgid, err := unix.Getpgid(child.PID)
	require.NoError(t, err, "read waiting child process group")
	require.Equal(t, parent.PID, pgid, "waiting child must be in the preview group")
	return parent, child
}

func (p *previewStartupCall) await(t *testing.T, bound time.Duration) *ToolResult {
	t.Helper()
	timer := time.NewTimer(time.Until(p.start.Add(bound)))
	defer timer.Stop()
	select {
	case <-p.done:
	case <-timer.C:
		select {
		case <-p.done:
		default:
			t.Fatalf("serve_web did not return within %s", bound)
		}
	}
	require.LessOrEqual(t, p.elapsed, bound, "serve_web result latency")
	require.NotNil(t, p.result, "serve_web must return a tool result")
	return p.result
}

func (p *previewStartupCall) assertServed(t *testing.T, bound time.Duration) {
	t.Helper()
	result := p.await(t, bound)
	require.False(t, result.IsError, "serve_web reported failure: %s", result.ForLLM)
	var published struct {
		Port int32 `json:"port"`
	}
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &published), "decode the published preview")
	require.Equal(t, p.port, published.Port, "result must name the fixture's port")
	body, err := previewprocess.HTTPBody(p.port)
	require.NoError(t, err, "read the live preview after the result")
	require.Equal(t, previewStartupBody, body, "response must come from this preview program")
}

func TestPreviewStartup_WaitsForServerThatAnswersAfterEightSeconds(t *testing.T) {
	_, work, agentHome := cacheToolFixture(t)
	p := startPreviewStartupCall(t, work, agentHome, "slow-start", "serve", "listen", previewStartupBody)
	parent := p.fixture.Ready("parent")
	p.applyAfter(t, "opening the listener gate", 8*time.Second, func() { p.fixture.Release("listen") })
	// Allow the documented 250 ms poll plus scheduling headroom after bind.
	p.assertServed(t, 10*time.Second)
	require.False(t, parent.Exited(), "a successful start must not stop its program")
}

func TestPreviewStartup_ReportsExitCodeAndOutputPromptly(t *testing.T) {
	_, work, agentHome := cacheToolFixture(t)
	p := startPreviewStartupCall(t, work, agentHome, "exits", "exit3", "exit", "boom")
	parent := p.fixture.Ready("parent")
	p.applyAfter(t, "opening the exit gate", time.Second, func() { p.fixture.Release("exit") })
	result := p.await(t, 1500*time.Millisecond)
	require.True(t, result.IsError, "an exit before bind must be reported as a failure")
	require.Equal(t, previewEarlyExitMessage(p.port, "boom"), result.ForLLM)
	require.True(t, parent.Exited(), "the exit-code error must follow the actual process exit")
	require.NoError(t, previewprocess.BindError(p.port), "the port must be bindable after early exit")
}

func TestPreviewStartup_CancelStopsWaitingGroupAndFreesPort(t *testing.T) {
	previewprocess.AdoptOrphans(t)
	_, work, agentHome := cacheToolFixture(t)
	p := startPreviewStartupCall(t, work, agentHome, "cancelled", "tree-idle", "spawn", "")
	parent, child := p.waitingGroup(t)
	p.applyAfter(t, "cancelling the turn", 2*time.Second, p.cancel)
	// Startup cancellation may take up to the full group-stop budget.
	result := p.await(t, 8*time.Second)
	require.True(t, result.IsError, "a cancelled start must be reported as a failure")
	require.Equal(t, "I stopped the preview before it was ready.", result.ForUser, "a stopped start needs its own card sentence")
	require.True(t, result.Silent, "the stopped start should appear only on the card")
	require.Equal(t, "web_serve: the turn was stopped while the dev server was starting, so the server was stopped too. Start the dev server again when it is needed.", result.ForLLM)
	require.True(t, parent.Exited(), "leader must be gone when cancellation is reported")
	require.True(t, child.Exited(), "descendant must be gone when cancellation is reported")
	require.NoError(t, previewprocess.BindError(p.port), "the cancelled preview's port must be bindable")
}

func TestPreviewStartup_ReturnsPromptlyForImmediateServer(t *testing.T) {
	_, work, agentHome := cacheToolFixture(t)
	p := startPreviewStartupCall(t, work, agentHome, "immediate", "serve", "", previewStartupBody)
	// Six 250 ms polls is ample for an immediate listener, but rejects a fixed 3 s wait.
	p.assertServed(t, 1500*time.Millisecond)
}

func TestPreviewStartup_ReportsOnlyTailFromCurrentStart(t *testing.T) {
	_, work, agentHome := cacheToolFixture(t)
	const oldOutput = "first-preview-output"
	first := startPreviewStartupCall(t, work, agentHome, "first-start", "exit3", "", oldOutput)
	firstResult := first.await(t, 5*time.Second)
	require.True(t, firstResult.IsError, "first invocation deliberately ends before binding")
	logPath := filepath.Join(work, ".dev-server.log")
	previous, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(previous), oldOutput, "the shared log must really contain the previous invocation")

	t.Run("short_output_excludes_old_invocation", func(t *testing.T) {
		const output = "second-preview-output"
		assertPreviewCurrentLog(t, work, agentHome, "second-start", output, output)
	})
	t.Run("long_output_ends_at_last_2000_bytes", func(t *testing.T) {
		// 1997 ASCII bytes plus a three-byte UTF-8 character, not 2000 runes.
		tail := strings.Repeat("x", 1997) + "雪"
		assertPreviewCurrentLog(t, work, agentHome, "third-start", "discard-this-current-prefix\n"+tail, tail)
	})
	t.Run("three_output_lines_stay_separate", func(t *testing.T) {
		const output = "starting server\nmissing configuration\nstart aborted"
		assertPreviewCurrentLog(t, work, agentHome, "multiline-start", output, output)
	})
}

func assertPreviewCurrentLog(t *testing.T, work, agentHome, dir, output, wantTail string) {
	t.Helper()
	p := startPreviewStartupCall(t, work, agentHome, dir, "exit3", "", output)
	result := p.await(t, 5*time.Second)
	require.True(t, result.IsError, "command ending before bind must return a failure")
	log, err := os.ReadFile(filepath.Join(work, ".dev-server.log"))
	require.NoError(t, err)
	require.Contains(t, string(log), "first-preview-output", "the older bytes must still be in the same log")
	require.Contains(t, string(log), output, "the fixture wrote the entire current output before exit")
	require.Equal(t, previewEarlyExitMessage(p.port, wantTail), result.ForLLM,
		"failure output must contain only the current invocation's final bytes, followed by the next step")
}

func previewEarlyExitMessage(port int32, output string) string {
	return fmt.Sprintf("web_serve: the dev server command ended before port %d answered (exit code 3). Its last output:\n%s\nCorrect what the output names, then start the dev server again.", port, output)
}

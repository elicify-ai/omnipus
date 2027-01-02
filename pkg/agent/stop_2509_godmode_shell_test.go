//go:build !windows

// #2509 part A — requirement 3: Stop in a God Mode chat while a shell
// command with a started program runs.
//
// Decided behaviour (Chief Architect, 2 Jan 2027): "Stop in a God Mode chat
// while a shell command with a started program runs: the Stop completes, and
// the next message gets an answer."
//
// This test drives the REAL Stop path (real lifecycle store, real message
// bus, real StopSession), a REAL God Mode shell tool (tools.ExecTool with
// GodMode=true, registered as "bash" on the loop), and a fake model only
// (testutil.ScenarioProvider: first reply calls bash, next message's reply is
// a plain answer). The bash command starts a program that holds the shell's
// output open (`sleep N & ...; wait`), the shape in which runUnconstrained's
// cmd.Wait blocks until the started program exits on its own.
//
// On today's code the Stop does not complete within its bound (the shell call
// is blocked in cmd.Wait for the child's full 25 s), the stop fence stays in
// flight, and the next message is refused with stopped_before_delivery.
//
// Build tag !windows: uses POSIX sh and SIGKILL/signal-0 process checks —
// Unix-only (the Windows path has no process groups).

package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/steer"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	stop2509GodModeAgentID = "mia"
	// stop2509GodModeChildLifetimeSeconds: the started program's own life
	// time, much longer than stop2509GodModeStopBound so red and green are
	// clearly apart and a red run still ends by itself inside a minute.
	stop2509GodModeChildLifetimeSeconds = 25
	// stop2509GodModeStopBound: generous "within seconds" bound for the Stop
	// to complete after the shell tool is told to stop.
	stop2509GodModeStopBound = 15 * time.Second
	// stop2509GodModeNextAnswerBound: generous bound for the next message to
	// be answered once the Stop has completed.
	stop2509GodModeNextAnswerBound = 10 * time.Second
	// stop2509GodModeChildPIDFile is recorded by the command in its working
	// directory, somewhere under the test's isolated OMNIPUS_HOME.
	stop2509GodModeChildPIDFile = "stop2509-child.pid"
	// stop2509GodModeAnswerMarker is the fake model's reply to the next
	// message; seeing it on the outbound bus proves the next message got an
	// answer.
	stop2509GodModeAnswerMarker = "stop2509-next-message-answered"
)

// stop2509GodShellMode is the God Mode chat's shell permission resolver: the
// call runs in shell mode God, matching the God Mode ExecTool under test.
type stop2509GodShellMode struct{}

func (stop2509GodShellMode) ResolveShellMode(context.Context, string, string) tools.ShellMode {
	return tools.ShellModeGod
}

// stop2509FindPIDInTree polls root for the PID file the shell command writes
// and returns the PID.
func stop2509FindPIDInTree(t *testing.T, root string) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		pid := 0
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() != stop2509GodModeChildPIDFile {
				return nil
			}
			b, rerr := os.ReadFile(path)
			if rerr != nil {
				return nil
			}
			if p, perr := strconv.Atoi(strings.TrimSpace(string(b))); perr == nil && p > 0 {
				pid = p
			}
			return nil
		})
		if pid > 0 {
			return pid
		}
		if time.Now().After(deadline) {
			t.Fatalf("SETUP: the started program never recorded its PID in %s under %s",
				stop2509GodModeChildPIDFile, root)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// stop2509ProcessAlive reports whether pid is alive (signal 0).
func stop2509ProcessAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || err == syscall.EPERM
}

func TestStop2509_GodModeShellCommandWithStartedChild(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	workspaceDir := filepath.Join(home, "workspace")
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))

	cmd := "sleep " + strconv.Itoa(stop2509GodModeChildLifetimeSeconds) +
		" & echo $! > " + stop2509GodModeChildPIDFile + "; wait"
	toolArgs := `{"command":"` + cmd + `"}`

	// The fake model only: its first reply calls bash with the long-running
	// command; its reply to the next message is a plain answer.
	provider := testutil.NewScenario().
		WithToolCall("bash", toolArgs).
		WithText(stop2509GodModeAnswerMarker)

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              workspaceDir,
				DefaultModel:      config.DefaultModel{Model: "stop2509-godmode-mock"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			List: []config.AgentConfig{{ID: stop2509GodModeAgentID, Name: "Mia", Home: workspaceDir}},
		},
	}
	// A God Mode chat: the global switch on and the process availability gate
	// open, with the real God Mode shell tool registered below.
	cfg.Sandbox.GodMode = true
	withGodModeAvailable(t, true)

	busRef := bus.NewMessageBus()
	t.Cleanup(busRef.Close)

	al := mustNewAgentLoop(t, cfg, busRef, provider)
	installTestSessionLauncher(t, al)
	t.Cleanup(al.Close)

	execTool, err := tools.NewExecToolWithDeps(workspaceDir, false, nil, tools.ExecToolDeps{
		GodMode:   true,
		ShellMode: stop2509GodShellMode{},
	})
	require.NoError(t, err)
	al.RegisterTool(execTool)
	for _, agentID := range al.GetRegistry().ListAgentIDs() {
		ag, ok := al.GetRegistry().GetAgent(agentID)
		if !ok {
			continue
		}
		ag.StoreToolPolicy(&tools.ToolPolicyCfg{
			Policies: map[string]config.ToolPolicy{"bash": "allow"},
		})
	}

	store := al.GetSessionStore()
	require.NotNil(t, store)
	meta, err := store.NewSession(session.SessionTypeChat, "webchat", stop2509GodModeAgentID)
	require.NoError(t, err)
	sessionID := meta.ID

	loopCtx, loopCancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() { runDone <- al.Run(loopCtx) }()
	t.Cleanup(func() {
		loopCancel()
		select {
		case <-runDone:
		case <-time.After(5 * time.Second):
		}
	})

	// A person sends a message; the fake model calls bash with the command
	// that starts a program holding the shell's output open.
	require.NoError(t, busRef.PublishInbound(context.Background(), bus.InboundMessage{
		Channel:       "webchat",
		Sender:        bus.SenderInfo{CanonicalID: "webchat_user"},
		ChatID:        "chat1",
		Content:       "run the long shell command",
		SessionID:     sessionID,
		UserInitiated: true,
		Metadata:      map[string]string{"agent_id": stop2509GodModeAgentID},
	}))

	pid := stop2509FindPIDInTree(t, home)
	t.Cleanup(func() {
		if kerr := syscall.Kill(pid, syscall.SIGKILL); kerr != nil && kerr != syscall.ESRCH {
			t.Logf("cleanup: kill(%d, SIGKILL) failed: %v", pid, kerr)
		}
	})
	require.True(t, stop2509ProcessAlive(pid), "SETUP: the started program must be running before Stop")

	// The person presses Stop through the real Stop path.
	res, err := al.StopSession(context.Background(), StopRequest{
		SessionID: sessionID,
		By:        steer.Principal{Kind: steer.PrincipalKindHuman, ID: "stop2509-godmode-user"},
		Channel:   "web",
	})
	require.NoError(t, err)
	require.NoError(t, res.RootErr)
	require.True(t, res.Fired, "Stop must select the live run")

	// The Stop completes within its bound: no unfinished stop intent, the
	// fence cleared, the session record landed stopped.
	lifecycle := al.GetSessionLifecycleStore()
	require.NotNil(t, lifecycle)
	deadline := time.Now().Add(stop2509GodModeStopBound)
	var (
		lastIntents []session.UnfinishedStopIntent
		lastRec     *session.LifecycleRecord
		landed      bool
	)
	for time.Now().Before(deadline) {
		intents, ierr := lifecycle.UnfinishedStopIntents(sessionID)
		require.NoError(t, ierr)
		rec, lerr := lifecycle.Load(sessionID)
		require.NoError(t, lerr)
		lastIntents, lastRec = intents, rec
		if len(intents) == 0 && rec != nil && !lifecycleInFlightStopFence(rec) && rec.State == session.LifecycleStopped {
			landed = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !landed {
		fence, state := false, ""
		if lastRec != nil {
			fence = lifecycleInFlightStopFence(lastRec)
			state = string(lastRec.State)
		}
		t.Errorf("REPRODUCED: the Stop did not complete within %v while the God Mode shell command ran (%d unfinished intent(s), fence in flight=%v, state=%q)",
			stop2509GodModeStopBound, len(lastIntents), fence, state)
	}

	// The next message gets an answer — and is not refused with
	// stopped_before_delivery.
	const nextEntryID = "stop2509-godmode-next-message"
	require.NoError(t, busRef.PublishInbound(context.Background(), bus.InboundMessage{
		Channel:           "webchat",
		Sender:            bus.SenderInfo{CanonicalID: "webchat_user"},
		ChatID:            "chat1",
		Content:           "are you there after the stop?",
		SessionID:         sessionID,
		UserInitiated:     true,
		TranscriptEntryID: nextEntryID,
		Metadata:          map[string]string{"agent_id": stop2509GodModeAgentID},
	}))

	answerDeadline := time.Now().Add(stop2509GodModeNextAnswerBound)
	answered := false
	var discarded *session.InputDisposition
	for time.Now().Before(answerDeadline) && !answered && discarded == nil {
		select {
		case out := <-busRef.OutboundChan():
			if strings.Contains(out.Content, stop2509GodModeAnswerMarker) {
				answered = true
			}
		default:
		}
		got, derr := store.InputDispositions(sessionID)
		require.NoError(t, derr)
		if row, ok := got[nextEntryID]; ok {
			r := row
			discarded = &r
		}
		if !answered && discarded == nil {
			time.Sleep(50 * time.Millisecond)
		}
	}
	if !answered {
		t.Errorf("the next message got no answer within %v after Stop", stop2509GodModeNextAnswerBound)
	}
	if discarded != nil {
		t.Errorf("REPRODUCED: the next message was refused with state=%q reason=%q", discarded.State, discarded.Reason)
	}
	assert.False(t, answered && discarded != nil, "a message cannot be both answered and refused")
}

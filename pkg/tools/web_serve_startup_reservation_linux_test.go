//go:build linux

package tools

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/tests/helpers/previewprocess"
)

type previewAuditGate struct {
	rfd         int
	logger      *audit.Logger
	done        chan struct{}
	releaseOnce sync.Once
	closeOnce   sync.Once
}

func newPreviewAuditGate(t *testing.T) *previewAuditGate {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "audit.jsonl")
	require.NoError(t, unix.Mkfifo(path, 0o600))
	rfd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	require.NoError(t, err)
	wfd, err := unix.Open(path, unix.O_WRONLY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		_ = unix.Close(rfd)
		t.Fatal(err)
	}
	chunk := make([]byte, 4096)
	for {
		_, writeErr := unix.Write(wfd, chunk)
		if writeErr == nil {
			continue
		}
		if errors.Is(writeErr, unix.EAGAIN) || errors.Is(writeErr, unix.EWOULDBLOCK) {
			break
		}
		_ = unix.Close(wfd)
		_ = unix.Close(rfd)
		t.Fatalf("fill audit pipe: %v", writeErr)
	}
	require.NoError(t, unix.Close(wfd))
	logger, err := audit.NewLogger(audit.LoggerConfig{Dir: dir, RetentionDays: 90})
	if err != nil {
		_ = unix.Close(rfd)
		t.Fatal(err)
	}
	return &previewAuditGate{rfd: rfd, logger: logger}
}

func (g *previewAuditGate) release() {
	g.releaseOnce.Do(func() {
		_ = unix.SetNonblock(g.rfd, false)
		g.done = make(chan struct{})
		go func() {
			buf := make([]byte, 4096)
			for {
				n, err := unix.Read(g.rfd, buf)
				if n > 0 {
					continue
				}
				if err != nil && !errors.Is(err, unix.EINTR) {
					break
				}
				if err == nil {
					break
				}
			}
			close(g.done)
		}()
	})
}

func (g *previewAuditGate) close() {
	g.release()
	g.closeOnce.Do(func() {
		_ = g.logger.Close()
		select {
		case <-g.done:
		case <-time.After(time.Second):
		}
		_ = unix.Close(g.rfd)
	})
}

type previewReservationCall struct {
	fixtureDir string
	port       int32
	start      time.Time
	done       chan struct{}
	result     *ToolResult
}

func startPreviewReservationCall(t *testing.T, work, agentHome string, reg *sandbox.DevServerRegistry, logger *audit.Logger, invocation, mode, output string) *previewReservationCall {
	t.Helper()
	dir := filepath.Join(work, invocation)
	p := &previewReservationCall{
		fixtureDir: dir,
		port:       previewprocess.FreePort(t),
		done:       make(chan struct{}),
	}
	fixture := previewprocess.New(t, dir)
	fixture.TrackLauncher(p.done)
	cmd := fixture.Command(mode, "PORT", "", output)
	quoted := make([]string, 0, len(cmd.Args))
	for _, arg := range cmd.Args {
		quoted = append(quoted, "'"+strings.ReplaceAll(arg, "'", "'\"'\"'")+"'")
	}
	const script = "preview-reservation-fixture.sh"
	cacheToolWrite(t, filepath.Join(work, script), "exec "+strings.Join(quoted, " ")+"\n")
	const command = "sh " + script
	tool := NewWebServeTool(agentHome, "self", testGetConfig("http://127.0.0.1", nil), &stubServedSubdirs{}, reg,
		WebServeDevConfig{PortRange: [2]int32{p.port, p.port}, MaxConcurrent: 2, Tier3Commands: []string{command}}, nil, logger, 60, 86400)
	ctx, cancel := context.WithCancel(cacheToolContext(work))
	t.Cleanup(cancel)
	p.start = time.Now()
	go func() {
		p.result = tool.Execute(ctx, map[string]any{"path": ".", "command": command, "port": float64(p.port)})
		close(p.done)
	}()
	return p
}

func (p *previewReservationCall) await(t *testing.T, bound time.Duration) *ToolResult {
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
	require.NotNil(t, p.result, "serve_web must return a tool result")
	return p.result
}

func previewFixturePIDs(dir string) []int {
	matches, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	needle := []byte(dir)
	var pids []int
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 || !bytes.Contains(data, needle) {
			continue
		}
		pid, err := strconv.Atoi(filepath.Base(filepath.Dir(path)))
		if err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

func requireNoPreviewFixtureProcess(t *testing.T, dir string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var left []int
	err := previewprocess.Until(ctx, func() bool {
		left = previewFixturePIDs(dir)
		return len(left) == 0
	})
	if err != nil {
		t.Fatalf("program processes left after the start ended: %v", left)
	}
}

func TestPreviewStartup_ReservationEndedDuringStartStopsProgram(t *testing.T) {
	for _, reason := range []string{"agent_removed", "registry_closed"} {
		t.Run(reason, func(t *testing.T) {
			previewprocess.AdoptOrphans(t)
			_, work, agentHome := cacheToolFixture(t)
			reg := sandbox.NewDevServerRegistry()
			t.Cleanup(reg.Close)
			gate := newPreviewAuditGate(t)
			t.Cleanup(gate.close)
			p := startPreviewReservationCall(t, work, agentHome, reg, gate.logger, "reservation", "tree-serve", "reservation program")
			t.Cleanup(func() {
				gate.release()
				select {
				case <-p.done:
				case <-time.After(8 * time.Second):
					t.Error("serve_web execution still pending after audit release")
				}
				gate.close()
			})
			ctx, cancel := context.WithTimeout(t.Context(), previewprocess.SetupLimit)
			require.NoError(t, previewprocess.Until(ctx, func() bool { return reg.Count() == 1 }),
				"the reservation must be held before the action")
			cancel()

			var closeDone chan struct{}
			if reason == "agent_removed" {
				require.True(t, reg.UnregisterByAgent("self"), "agent removal must retire the reservation")
			} else {
				closeDone = make(chan struct{})
				go func() {
					reg.Close()
					close(closeDone)
				}()
				waitCtx, waitCancel := context.WithTimeout(t.Context(), previewprocess.SetupLimit)
				require.NoError(t, previewprocess.Until(waitCtx, func() bool { return reg.Count() == 0 }),
					"Close must retire the pending reservation")
				waitCancel()
			}
			require.Zero(t, reg.Count())
			if closeDone != nil {
				// The gate still holds the start under way, so Close must wait.
				select {
				case <-closeDone:
					t.Fatal("Close returned before the start under way ended")
				case <-time.After(100 * time.Millisecond):
				}
			}
			gate.release()
			result := p.await(t, 8*time.Second)
			if closeDone != nil {
				select {
				case <-closeDone:
				case <-time.After(2 * time.Second):
					t.Fatal("Close did not return after the stopped start")
				}
			}
			require.True(t, result.IsError, "a start whose reservation ended must be reported as a failure")
			require.Equal(t, "web_serve: the dev server was stopped right after its start, because its agent was removed or Omnipus is shutting down. Start the dev server again if it is still needed.", result.ForLLM)
			require.Zero(t, reg.Count())
			require.NoError(t, previewprocess.BindError(p.port), "the stopped preview port must be reusable")
			requireNoPreviewFixtureProcess(t, p.fixtureDir)
		})
	}
}

func TestPreviewStartup_ClosedRegistryRefusesStart(t *testing.T) {
	_, work, agentHome := cacheToolFixture(t)
	reg := sandbox.NewDevServerRegistry()
	reg.Close()
	port := previewprocess.FreePort(t)
	cacheToolWrite(t, filepath.Join(work, "preview-closed.sh"), "printf ran > close-ran\n")
	const command = "sh preview-closed.sh"
	tool := NewWebServeTool(agentHome, "self", testGetConfig("http://127.0.0.1", nil), &stubServedSubdirs{}, reg,
		WebServeDevConfig{PortRange: [2]int32{port, port}, MaxConcurrent: 2, Tier3Commands: []string{command}}, nil, nil, 60, 86400)
	ctx, cancel := context.WithCancel(cacheToolContext(work))
	defer cancel()
	result := tool.Execute(ctx, map[string]any{"path": ".", "command": command, "port": float64(port)})
	require.True(t, result.IsError, "a closed registry must refuse a new start")
	require.Equal(t, "web_serve: Omnipus is shutting down, so no dev server was started.", result.ForLLM)
	_, err := os.Lstat(filepath.Join(work, "close-ran"))
	require.ErrorIs(t, err, os.ErrNotExist, "the refused start must not run its program")
	require.Zero(t, reg.Count())
	require.NoError(t, previewprocess.BindError(port), "port must be free after the refusal")
}

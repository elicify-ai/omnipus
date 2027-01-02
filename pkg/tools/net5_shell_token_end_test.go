//go:build linux

package tools

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/shellrule"
)

func net5TestProxy(t *testing.T) *sandbox.EgressProxy {
	t.Helper()
	p, err := sandbox.NewEgressProxy(nil, nil)
	if err != nil {
		t.Fatalf("fixture: create egress proxy: %v", err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

type net5Control struct {
	tool      *ExecTool
	ctx       context.Context
	owner     string
	sessionID string
	token     string
}

func net5StartControl(t *testing.T, proxy *sandbox.EgressProxy) *net5Control {
	t.Helper()
	work := t.TempDir()
	net5WriteFile(t, work, "control.py", `import os, time
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
print("CONTROL", flush=True)
time.sleep(240)
`, 0o600)
	tool, _ := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	owner := net5NewSessionID(t)
	ctx := net5Ctx(t, work, owner)
	t.Cleanup(func() { tool.sessionManager.KillAllForSession(owner) })
	sid := net5BgStart(t, tool, ctx, "python3 control.py", 300, "control")
	token := net5WaitProxyToken(t, work, "control")
	status, _ := net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if status != 502 {
		t.Fatalf("fixture: control token while running status = %d, want 502", status)
	}
	return &net5Control{tool: tool, ctx: ctx, owner: owner, sessionID: sid, token: token}
}

func net5AssertControlOnline(t *testing.T, proxy *sandbox.EgressProxy, control *net5Control, label string) {
	t.Helper()
	status, _ := net5RequestThroughProxy(t, proxy.Addr(), control.token, "http://refused.invalid/")
	if status != 502 {
		t.Errorf("%s: healthy control token while command runs status = %d, want 502", label, status)
	}
}

func net5C2Setup(t *testing.T, proxy *sandbox.EgressProxy, script string, timeoutSeconds int, label string) (*ExecTool, context.Context, string, string, *net5ApprovalCounter) {
	t.Helper()
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	net5WriteFile(t, work, "run.py", script, 0o600)
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	owner := net5NewSessionID(t)
	ctx := net5Ctx(t, work, owner)
	t.Cleanup(func() { tool.sessionManager.KillAllForSession(owner) })
	sid := net5BgStart(t, tool, ctx, "python3 run.py", timeoutSeconds, label)
	token := net5WaitProxyToken(t, work, label)
	return tool, ctx, sid, token, approvals
}

func net5C2CheckWhileRunning(t *testing.T, proxy *sandbox.EgressProxy, token, label string) {
	t.Helper()
	status, _ := net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if status != 502 {
		t.Errorf("C2 %s: token while command runs status = %d, want 502", label, status)
	}
}

func net5C2CheckEnd(t *testing.T, proxy *sandbox.EgressProxy, token, label string) {
	t.Helper()
	status, _ := net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if status != 403 {
		t.Errorf("C2 %s end: status = %d, want 403", label, status)
	}
}

func TestNet5C2BackgroundNaturalEnd(t *testing.T) {
	proxy := net5TestProxy(t)
	tool, ctx, sid, token, approvals := net5C2Setup(t, proxy, `import os, time
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
print("STARTED", flush=True)
time.sleep(4)
print("DONE", flush=True)
`, 30, "natural")
	net5C2CheckWhileRunning(t, proxy, token, "natural")
	status, _ := net5BgWait(t, tool, ctx, sid, 15*time.Second, "C2 natural")
	if status != string(StatusDone) {
		t.Errorf("C2 natural end: status = %q, want done", status)
	}
	net5C2CheckEnd(t, proxy, token, "natural")
	if approvals.count() != 0 {
		t.Errorf("C2 natural end: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5C2BackgroundKilled(t *testing.T) {
	proxy := net5TestProxy(t)
	tool, ctx, sid, token, approvals := net5C2Setup(t, proxy, `import os, time
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
print("STARTED", flush=True)
time.sleep(30)
print("DONE", flush=True)
`, 30, "killed")
	net5C2CheckWhileRunning(t, proxy, token, "killed")
	killRes := tool.Execute(ctx, map[string]any{"action": "kill", "session_id": sid})
	if killRes == nil || killRes.IsError {
		t.Fatalf("fixture: C2 killed kill action failed: %+v", killRes)
	}
	status, _ := net5BgWait(t, tool, ctx, sid, 10*time.Second, "C2 killed")
	if status != string(StatusKilled) {
		t.Errorf("C2 killed end: status = %q, want killed", status)
	}
	net5C2CheckEnd(t, proxy, token, "killed")
	if approvals.count() != 0 {
		t.Errorf("C2 killed end: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5C2BackgroundTimeout(t *testing.T) {
	proxy := net5TestProxy(t)
	tool, ctx, sid, token, approvals := net5C2Setup(t, proxy, `import os, time
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
print("STARTED", flush=True)
time.sleep(30)
print("DONE", flush=True)
`, 3, "timeout")
	net5C2CheckWhileRunning(t, proxy, token, "timeout")
	status, _ := net5BgWait(t, tool, ctx, sid, 15*time.Second, "C2 timeout")
	if status != string(StatusTimeout) {
		t.Errorf("C2 timeout end: status = %q, want timeout", status)
	}
	net5C2CheckEnd(t, proxy, token, "timeout")
	if approvals.count() != 0 {
		t.Errorf("C2 timeout end: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5C2BackgroundChatStopped(t *testing.T) {
	proxy := net5TestProxy(t)
	tool, ctx, sid, token, approvals := net5C2Setup(t, proxy, `import os, time
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
print("STARTED", flush=True)
time.sleep(30)
print("DONE", flush=True)
`, 60, "chat stopped")
	net5C2CheckWhileRunning(t, proxy, token, "chat stopped")
	owner := ToolTranscriptSessionID(ctx)
	killed, _ := tool.sessionManager.KillAllForSession(owner)
	if killed < 1 {
		t.Fatalf("fixture: C2 chat stopped KillAllForSession killed = %d, want at least 1", killed)
	}
	status, _ := net5BgWait(t, tool, ctx, sid, 10*time.Second, "C2 chat stopped")
	if status != string(StatusCanceled) {
		t.Errorf("C2 chat stopped end: status = %q, want canceled", status)
	}
	net5C2CheckEnd(t, proxy, token, "chat stopped")
	if approvals.count() != 0 {
		t.Errorf("C2 chat stopped end: approval requests = %d, want 0", approvals.count())
	}
}

func net5CaptureTokenDuring(t *testing.T, proxy *sandbox.EgressProxy, before map[string]bool, run func() *ToolResult) (string, *ToolResult) {
	t.Helper()
	resCh := make(chan *ToolResult, 1)
	go func() { resCh <- run() }()
	var token string
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		for _, k := range net5ProxyTokens(t, proxy) {
			if !before[k] {
				token = k
				break
			}
		}
		if token != "" {
			break
		}
		select {
		case res := <-resCh:
			for _, k := range net5ProxyTokens(t, proxy) {
				if !before[k] {
					token = k
					break
				}
			}
			if token == "" {
				t.Fatalf("fixture: no new proxy token observed during command: %+v", res)
			}
			return token, res
		default:
		}
		runtime.Gosched()
	}
	if token == "" {
		t.Fatalf("fixture: new proxy token was not observed before deadline")
	}
	select {
	case res := <-resCh:
		return token, res
	case <-time.After(90 * time.Second):
		t.Fatalf("fixture: command did not return after token was observed")
	}
	return "", nil
}

func TestNet5D8AskApprovedBackgroundLoginEnds(t *testing.T) {
	net5ClearProxyEnv(t)
	net5RequirePython(t)
	_, work := net5SetupHome(t)
	net5WriteFile(t, work, "run.py", `import os, time
open("proxy.txt", "w").write(os.environ.get("HTTP_PROXY", ""))
print("STARTED", flush=True)
time.sleep(4)
print("DONE", flush=True)
`, 0o600)
	proxy := net5TestProxy(t)
	answer := &net5CardAnswer{approve: true}
	tool, _ := net5NewTool(t, work, ShellModeAsk, proxy, nil, func(deps *ExecToolDeps) {
		deps.ApprovalRequester = answer
		deps.CommandRules = []shellrule.Rule{{Action: shellrule.ActionAsk, Binary: "python3"}}
	})
	owner := net5NewSessionID(t)
	ctx := net5Ctx(t, work, owner)
	t.Cleanup(func() { tool.sessionManager.KillAllForSession(owner) })
	sid := net5BgStart(t, tool, ctx, "python3 run.py", 30, "D8 ask approved background")
	token := net5WaitProxyToken(t, work, "D8 ask approved background")
	statusWhile, _ := net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if statusWhile != 502 {
		t.Errorf("D8 ask approved: token while command runs status = %d, want 502", statusWhile)
	}
	status, _ := net5BgWait(t, tool, ctx, sid, 15*time.Second, "D8 ask approved")
	if status != string(StatusDone) {
		t.Errorf("D8 ask approved end: status = %q, want done", status)
	}
	if answer.count() != 1 {
		t.Errorf("D8 ask approved end: card answers = %d, want 1", answer.count())
	}
	after, _ := net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if after != 403 {
		t.Errorf("D8 ask approved end: status = %d, want 403", after)
	}
}

func TestNet5C3TokenRefusedProtectedPath(t *testing.T) {
	net5ClearProxyEnv(t)
	home, work := net5SetupHome(t)
	credential := net5WriteFile(t, home, "credentials.json", "{}", 0o600)
	proxy := net5TestProxy(t)
	control := net5StartControl(t, proxy)
	srv := net5StartLocalServer(t, "127.0.0.2")
	source := func(context.Context, []string) *programs.TurnPrograms {
		return &programs.TurnPrograms{Entries: []programs.ProgramEntry{{
			ID:           "net5-protected-cat",
			Kind:         programs.KindCustom,
			DisplayName:  "Net5 Protected Cat",
			ProgramWords: []string{"cat"},
			NetworkSites: []string{"127.0.0.2"},
		}}}
	}
	tool, approvals := net5NewTool(t, work, ShellModeAsk, proxy, source, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	before := net5TokenSet(net5ProxyTokens(t, proxy))
	command := "cat " + credential + " " + strings.Repeat("a", 1_000_000)
	token, res := net5CaptureTokenDuring(t, proxy, before, func() *ToolResult {
		return tool.Execute(ctx, map[string]any{"command": command, "timeout_seconds": 30})
	})
	if res == nil || !res.IsError {
		t.Fatalf("C3 protected path fixture: result = %+v, want protected refusal", res)
	}
	if !strings.Contains(res.ForLLM, ProtectedInternalFileCode) && !strings.Contains(res.ForLLM, "protected internal files") {
		t.Fatalf("C3 protected path fixture: result = %q, want protected refusal", res.ForLLM)
	}
	status, _ := net5RequestThroughProxy(t, proxy.Addr(), token, srv.baseURL)
	if status != 403 {
		t.Errorf("C3 protected path: status = %d, want 403", status)
	}
	net5AssertControlOnline(t, proxy, control, "C3 protected path")
	if approvals.count() != 0 {
		t.Errorf("C3 protected path: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5C3TokenRefusedAuditWriteFails(t *testing.T) {
	net5ClearProxyEnv(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	control := net5StartControl(t, proxy)
	auditLogger, err := audit.NewLogger(audit.LoggerConfig{Dir: t.TempDir(), RetentionDays: 1})
	if err != nil {
		t.Fatalf("fixture: create audit logger: %v", err)
	}
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, func(deps *ExecToolDeps) {
		deps.AuditFailClosed = true
	})
	tool.SetAuditLogger(auditLogger)
	if err := auditLogger.Close(); err != nil {
		t.Fatalf("fixture: close audit logger: %v", err)
	}
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	before := net5TokenSet(net5ProxyTokens(t, proxy))
	command := "echo " + strings.Repeat("a", 1_000_000)
	token, res := net5CaptureTokenDuring(t, proxy, before, func() *ToolResult {
		return tool.Execute(ctx, map[string]any{"command": command, "timeout_seconds": 30})
	})
	if res == nil || !res.IsError || !strings.Contains(res.ForLLM, "audit log write failed") {
		t.Fatalf("C3 audit write fails fixture: result = %+v, want audit failure refusal", res)
	}
	status, _ := net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if status != 403 {
		t.Errorf("C3 audit write fails: status = %d, want 403", status)
	}
	net5AssertControlOnline(t, proxy, control, "C3 audit write fails")
	if approvals.count() != 0 {
		t.Errorf("C3 audit write fails: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5C3TokenRefusedLimitsError(t *testing.T) {
	net5ClearProxyEnv(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	control := net5StartControl(t, proxy)
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	swapFile := filepath.Join(filepath.Dir(work), "net5-swap-file")
	if err := os.WriteFile(swapFile, []byte("x"), 0o600); err != nil {
		t.Fatalf("fixture: create swap file: %v", err)
	}
	before := net5TokenSet(net5ProxyTokens(t, proxy))
	command := "echo " + strings.Repeat("a", 1_000_000)
	resCh := make(chan *ToolResult, 1)
	go func() {
		resCh <- tool.Execute(ctx, map[string]any{"command": command, "timeout_seconds": 30})
	}()
	var token string
	swapped := false
	restore := func() {
		if !swapped {
			return
		}
		if err := unix.Renameat2(unix.AT_FDCWD, work, unix.AT_FDCWD, swapFile, unix.RENAME_EXCHANGE); err != nil {
			t.Fatalf("fixture: restore work directory: %v", err)
		}
		swapped = false
	}
	defer restore()
	deadline := time.Now().Add(90 * time.Second)
	for !swapped && time.Now().Before(deadline) {
		for _, k := range net5ProxyTokens(t, proxy) {
			if !before[k] {
				token = k
				break
			}
		}
		if token != "" {
			if err := unix.Renameat2(unix.AT_FDCWD, work, unix.AT_FDCWD, swapFile, unix.RENAME_EXCHANGE); err != nil {
				t.Fatalf("fixture: swap work directory: %v", err)
			}
			swapped = true
			break
		}
		select {
		case res := <-resCh:
			t.Fatalf("fixture: C3 limits error command returned before token was observed: %+v", res)
		default:
		}
		runtime.Gosched()
	}
	if !swapped {
		t.Fatalf("fixture: C3 limits error token was not observed before deadline")
	}
	var res *ToolResult
	select {
	case res = <-resCh:
	case <-time.After(90 * time.Second):
		t.Fatalf("fixture: C3 limits error command did not return")
	}
	restore()
	if res == nil || !res.IsError || !strings.Contains(res.ForLLM, "sandbox limits error") {
		t.Fatalf("C3 limits error fixture: result = %+v, want sandbox limits error", res)
	}
	status, _ := net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if status != 403 {
		t.Errorf("C3 limits error: status = %d, want 403", status)
	}
	net5AssertControlOnline(t, proxy, control, "C3 limits error")
	if approvals.count() != 0 {
		t.Errorf("C3 limits error: approval requests = %d, want 0", approvals.count())
	}
}

func TestNet5C4BackgroundCannotStart(t *testing.T) {
	net5ClearProxyEnv(t)
	_, work := net5SetupHome(t)
	proxy := net5TestProxy(t)
	control := net5StartControl(t, proxy)
	tool, approvals := net5NewTool(t, work, ShellModeAuto, proxy, nil, nil)
	ctx := net5Ctx(t, work, net5NewSessionID(t))
	before := net5TokenSet(net5ProxyTokens(t, proxy))
	oldPath, hadPath := os.LookupEnv("PATH")
	emptyDir := t.TempDir()
	if err := os.Setenv("PATH", emptyDir); err != nil {
		t.Fatalf("fixture: set empty PATH: %v", err)
	}
	restored := false
	restorePath := func() {
		if restored {
			return
		}
		if hadPath {
			_ = os.Setenv("PATH", oldPath)
		} else {
			_ = os.Unsetenv("PATH")
		}
		restored = true
	}
	defer restorePath()
	command := "cd . # " + strings.Repeat("a", 1_000_000)
	token, res := net5CaptureTokenDuring(t, proxy, before, func() *ToolResult {
		return tool.Execute(ctx, map[string]any{"command": command, "run_in_background": true, "timeout_seconds": 30})
	})
	restorePath()
	if res == nil || !res.IsError || !strings.Contains(res.ForLLM, "failed to start command") {
		t.Fatalf("C4 background command cannot start fixture: result = %+v, want failed to start command", res)
	}
	status, _ := net5RequestThroughProxy(t, proxy.Addr(), token, "http://refused.invalid/")
	if status != 403 {
		t.Errorf("C4 background command cannot start: status = %d, want 403", status)
	}
	net5AssertControlOnline(t, proxy, control, "C4 background command cannot start")
	if approvals.count() != 0 {
		t.Errorf("C4 background command cannot start: approval requests = %d, want 0", approvals.count())
	}
}

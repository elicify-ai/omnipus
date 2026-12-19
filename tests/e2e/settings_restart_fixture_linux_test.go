//go:build linux

package e2e

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const r51dVersion = "0.0.0-r51d"

// Test fixture state, not a gateway/SPA wire format.
type r51dGateway struct {
	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error // Written before closing done; read only after done closes.
	client  *http.Client
	base    string
	home    string
	logPath string
	output  string
	token   string
}

func r51dReserveLoopback(t *testing.T) (net.Listener, int) {
	t.Helper()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EAFNOSUPPORT) {
		t.Skipf("S-14 real restart UNVERIFIED: loopback ephemeral-port prerequisite unavailable: %v", err)
	}
	require.NoError(t, err, "reserve a free loopback port")
	address, ok := listener.Addr().(*net.TCPAddr)
	require.True(t, ok)
	require.Positive(t, address.Port)
	return listener, address.Port
}

func r51dBuildGateway(t *testing.T, root string) (string, string) {
	t.Helper()
	repo, err := filepath.Abs(filepath.Join("..", ".."))
	require.NoError(t, err)
	git := exec.Command("git", "rev-parse", "HEAD")
	git.Dir = repo
	revision, err := git.CombinedOutput()
	require.NoError(t, err, "bind built gateway to its source revision: %s", revision)
	sha := strings.TrimSpace(string(revision))
	require.Regexp(t, `^[0-9a-f]{40}$`, sha)
	// Match the existing e2e binary test's embed prerequisite. An absent SPA
	// is a setup/build failure, never a skip or a behavioural RED result.
	_, err = os.Stat(filepath.Join(repo, "pkg", "gateway", "spa", "index.html"))
	require.NoError(t, err, "BLOCKED: prepare the documented SPA embed stub before running the binary test")
	binary := filepath.Join(root, "omnipus-under-test")
	// Runs serially INSIDE the outer heavy job and inherits its slot/limits.
	// Do not nest heavy here: acquiring a second slot can deadlock two jobs.
	cmd := exec.Command("go", "build", "-p", "1", "-tags", "goolm,stdjson", "-buildvcs=true",
		"-ldflags", "-X github.com/elicify-ai/omnipus/pkg/gateway.Version="+r51dVersion,
		"-o", binary, "./cmd/omnipus/")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	t.Logf("build: %s (inherited heavy slot=%q)", strings.Join(cmd.Args, " "), os.Getenv("HEAVY_SLOT"))
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "gateway build failed (not behavioural RED): %s", output)
	return binary, sha
}

func r51dFileIdentity(t *testing.T, info os.FileInfo) string {
	t.Helper()
	stat, ok := info.Sys().(*syscall.Stat_t)
	require.True(t, ok, "Linux file identity must include the kernel device and inode")
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
}

func (p *r51dGateway) imageIdentity(t *testing.T) string {
	t.Helper()
	path := fmt.Sprintf("/proc/%d/exe", p.cmd.Process.Pid)
	info, err := os.Stat(path)
	if err == nil {
		return r51dFileIdentity(t, info)
	}
	require.ErrorIs(t, err, os.ErrPermission, "owned process image must exist; only hardening-related permission errors may use the observer")
	// PR_SET_DUMPABLE=0 intentionally hides this link from the unprivileged
	// parent. Retain the same kernel identity assertion; do not disable gateway
	// hardening. Elevate only stat on the exact PID we started, never the gateway.
	sudo, lookupErr := exec.LookPath("sudo")
	if errors.Is(lookupErr, exec.ErrNotFound) {
		t.Skipf("S-14 real restart UNVERIFIED: hardened procfs image needs a read-only privileged observer and sudo is unavailable: %v", err)
	}
	require.NoError(t, lookupErr)
	cmd := exec.Command(sudo, "-n", "/usr/bin/stat", "-Lc", "%d:%i", "--", path)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "HOME=" + p.home}
	raw, observeErr := cmd.CombinedOutput() // Synchronous and reaped, with no shell or operator secrets.
	if observeErr != nil && (bytes.Contains(raw, []byte("password is required")) || bytes.Contains(raw, []byte("Permission denied"))) {
		t.Skipf("S-14 real restart UNVERIFIED: no permitted observer for hardened owned PID %d: %v: %s", p.cmd.Process.Pid, observeErr, raw)
	}
	require.NoError(t, observeErr, "read only the owned process's kernel image identity: %s", raw)
	identity := strings.TrimSpace(string(raw))
	require.Regexp(t, `^[0-9]+:[0-9]+$`, identity, "observer must return an actual device/inode pair")
	t.Logf("procfs observer: owned PID=%d device:inode=%s via read-only sudo stat", p.cmd.Process.Pid, identity)
	return identity
}

func r51dGatewayEnv(home, logPath, marker string) []string {
	// Allow-list, not append(os.Environ): no operator provider keys, live home,
	// auth bypass, config-path override or proxy reaches the gateway under test.
	return []string{
		"PATH=/usr/bin:/bin", "HOME=" + home, "TMPDIR=/tmp",
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"OMNIPUS_HOME=" + home, "OMNIPUS_LOG_FILE=" + logPath,
		"OMNIPUS_LOG_LEVEL=info", "OMNIPUS_BEARER_TOKEN=",
		"OMNIPUS_R51D_REPLACEMENT_MARKER=" + marker,
		"GOMAXPROCS=4", "GOMEMLIMIT=5GiB",
	}
}

func r51dMarkerControl(t *testing.T, root string, env []string, marker string) string {
	t.Helper()
	path := filepath.Join(root, "replacement.sh")
	script := []byte("#!/bin/sh\nprintf '%s\\n' replacement-ran > \"$OMNIPUS_R51D_REPLACEMENT_MARKER\"\n")
	require.NoError(t, os.WriteFile(path, script, 0o700))
	cmd := exec.Command(path)
	cmd.Env = env
	out, err := cmd.CombinedOutput() // Synchronous, reaped positive control; script uses shell builtins only.
	require.NoError(t, err, "instrument: replacement must be executable and able to write its marker: %s", out)
	content, err := os.ReadFile(marker)
	require.NoError(t, err)
	require.Equal(t, "replacement-ran\n", string(content), "instrument: marker detector sees the identical replacement script")
	require.NoError(t, os.Remove(marker))
	_, err = os.Stat(marker)
	require.ErrorIs(t, err, os.ErrNotExist, "instrument: marker starts absent after successful positive control")
	t.Log("replacement script positive control: exact marker written, detected, removed; control process reaped")
	return path
}

func r51dStartGateway(t *testing.T, home, binary string, port int, listener net.Listener, env []string, logPath string) *r51dGateway {
	t.Helper()
	// Browser use is outside this test. Disabled warm-up/WebRTC plus a harmless
	// explicit resolution target prevents managed-Chromium downloads/probes;
	// /bin/true is never used as a browser and no model provider is configured.
	cfg := map[string]any{
		"version": 1,
		"gateway": map[string]any{"host": "127.0.0.1", "port": port, "dev_mode_bypass": false},
		"sandbox": map[string]any{"mode": "off", "allowed_paths": []string{}},
		"tools":   map[string]any{"browser": map[string]any{"enabled": false, "webrtc_enabled": false, "exec_path": "/bin/true"}},
	}
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(home, "config.json"), raw, 0o600))
	outputPath := filepath.Join(home, "process-output.log")
	output, err := os.OpenFile(outputPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, output.Close(), "close the test-owned output file") })
	p := &r51dGateway{
		cmd: exec.Command(binary, "gateway", "--sandbox=enforce"), done: make(chan struct{}),
		client: &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true},
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }},
		base: "http://127.0.0.1:" + strconv.Itoa(port), home: home, logPath: logPath, output: outputPath,
	}
	p.cmd.Dir, p.cmd.Env = home, env
	p.cmd.SysProcAttr = &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	p.cmd.Stdout, p.cmd.Stderr = output, output
	require.NoError(t, listener.Close(), "release only the reserved port immediately before the owned gateway binds")
	require.NoError(t, p.cmd.Start(), "start the freshly built gateway")
	go func() { p.waitErr = p.cmd.Wait(); close(p.done) }()
	t.Cleanup(func() { p.cleanup(t) }) // Registered only after successful Start, before any assertion can fail.
	t.Logf("owned gateway PID=%d home=%s port=%d external log=%s", p.cmd.Process.Pid, home, port, logPath)
	r51dAwait(t, p, "own CLI credential and authenticated startup", func() (bool, error) {
		raw, err := os.ReadFile(filepath.Join(home, "cli.token"))
		if err != nil {
			return false, err
		}
		p.token = strings.TrimSpace(string(raw))
		if p.token == "" {
			return false, errors.New("own CLI credential is empty")
		}
		var about gen.AboutResponse
		err = p.get("/api/v1/about", &about)
		return err == nil, err
	})
	return p
}

func (p *r51dGateway) request(method, path, token string, target any) (int, []byte, error) {
	req, err := http.NewRequest(method, p.base+path, nil)
	if err != nil {
		return 0, nil, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err == nil && target != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		err = json.Unmarshal(raw, target)
	}
	return resp.StatusCode, raw, err
}

func (p *r51dGateway) get(path string, target any) error {
	status, _, err := p.request(http.MethodGet, path, p.token, target)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("%s returned HTTP %d, want 200", path, status)
	}
	return nil
}

func (p *r51dGateway) health() error { return p.get("/health", nil) }

func (p *r51dGateway) assertEnforcing(t *testing.T) {
	t.Helper()
	var status gen.SandboxStatus
	require.NoError(t, p.get("/api/v1/security/sandbox-status", &status))
	require.NotNil(t, status.Mode, "S-14: running sandbox mode must be reported")
	require.Equal(t, "enforce", *status.Mode, "S-14: preserve --sandbox=enforce despite saved Off")
	require.NotNil(t, status.KernelSandboxActive, "S-14: kernel policy state must be reported")
	require.True(t, *status.KernelSandboxActive, "S-14: new process applies its own kernel sandbox before serving")
}

func r51dAwait(t *testing.T, p *r51dGateway, description string, ready func() (bool, error)) {
	t.Helper()
	// Same 45-second health budget as the existing private gateway fixture;
	// this bounds a failed test, not a claimed product restart latency.
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var last error
	for {
		select {
		case <-p.done:
			t.Fatalf("S-14: owned gateway exited before %s: %v\n%s", description, p.waitErr, p.diagnostics())
		default:
		}
		ok, err := ready()
		if ok {
			return
		}
		last = err
		select {
		case <-p.done:
			t.Fatalf("S-14: owned gateway exited while awaiting %s: %v\n%s", description, p.waitErr, p.diagnostics())
		case <-deadline.C:
			t.Fatalf("S-14: never observed %s; last cause=%v\n%s", description, last, p.diagnostics())
		case <-ticker.C:
		}
	}
}

func r51dLogRecords(path string) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	lines := bytes.Split(raw, []byte{'\n'})
	count := 0
	// The final unfinished line is not evidence. Complete malformed records
	// remain an error on every poll; they are not silently counted or skipped.
	for _, line := range lines[:len(lines)-1] {
		var record map[string]any
		if err := json.Unmarshal(line, &record); err != nil {
			return 0, fmt.Errorf("gateway log JSON record %d: %w", count+1, err)
		}
		if len(record) == 0 {
			return 0, fmt.Errorf("gateway log record %d has no fields", count+1)
		}
		count++
	}
	return count, nil
}

func (p *r51dGateway) diagnostics() string {
	var result strings.Builder
	for _, path := range []string{p.output, filepath.Join(p.home, "logs", "gateway_panic.log"), p.logPath, p.logPath + ".before-restart", filepath.Join(p.home, "replacement-executed")} {
		raw, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(&result, "%s: %v\n", filepath.Base(path), err)
			continue
		}
		if len(raw) > 32<<10 {
			raw = raw[len(raw)-(32<<10):]
		}
		fmt.Fprintf(&result, "%s:\n%s\n", filepath.Base(path), p.redact(raw))
	}
	return result.String()
}

func (p *r51dGateway) redact(raw []byte) string {
	text := string(raw)
	// On a very early failure, collect the test's own credential solely for
	// redaction, even if startup never got far enough to assign p.token.
	if own, err := os.ReadFile(filepath.Join(p.home, "cli.token")); err == nil {
		if token := strings.TrimSpace(string(own)); token != "" {
			text = strings.ReplaceAll(text, token, "[REDACTED TEST CREDENTIAL]")
		}
	}
	if p.token != "" {
		text = strings.ReplaceAll(text, p.token, "[REDACTED TEST CREDENTIAL]")
	}
	return text
}

func (p *r51dGateway) cleanup(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
	default:
		err := p.cmd.Process.Signal(syscall.SIGTERM) // Exact owned PID only, never a name/group kill.
		if err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("signal owned PID %d: %v", p.cmd.Process.Pid, err)
		}
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case <-p.done:
		case <-timer.C:
			err := p.cmd.Process.Kill() // Still only the same owned process.
			if err != nil && !errors.Is(err, os.ErrProcessDone) {
				t.Errorf("kill owned PID %d: %v", p.cmd.Process.Pid, err)
			}
			<-p.done // Reap before any test-owned directory is removed.
		}
	}
	p.client.CloseIdleConnections()
	_, err := os.Stat(fmt.Sprintf("/proc/%d", p.cmd.Process.Pid))
	assert.ErrorIs(t, err, os.ErrNotExist, "owned gateway PID must be gone after reaping")
	t.Logf("cleanup: owned PID=%d exited and reaped; wait=%v", p.cmd.Process.Pid, p.waitErr)
	if dir := os.Getenv("OMNIPUS_R51D_EVIDENCE_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0o700); !assert.NoError(t, err, "create caller-selected private evidence directory") {
			return
		}
		assert.NoError(t, os.WriteFile(filepath.Join(dir, "gateway-redacted.log"), []byte(p.diagnostics()), 0o600))
	}
}

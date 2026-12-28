//go:build linux

package e2e

import (
	"fmt"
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
	"github.com/stretchr/testify/require"
)

const spMarkerEnv = "OMNIPUS_R51D_REPLACEMENT_MARKER"

// This helper does nothing without its role and is no evidence.
func TestStartupProtectionHelperProcess(t *testing.T) {
	if os.Getenv("SP_HELPER") != "reader" {
		return
	}
	pid, err := strconv.Atoi(os.Getenv("SP_TARGET"))
	require.NoError(t, err)
	raw, readErr := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
	result := "read_error"
	switch {
	case readErr == nil && strings.Contains(string(raw), spMarkerEnv+"="+os.Getenv("SP_MARKER")):
		result = "read_marker_found"
	case readErr == nil:
		result = "read_marker_absent"
	case os.IsPermission(readErr):
		result = "refused"
	}
	fmt.Printf("SP_UID=%d SP_RESULT=%s\n", os.Geteuid(), result)
}

func spStartGateway(t *testing.T, home, binary, mode, marker string) *r51dGateway {
	listener, port := r51dReserveLoopback(t)
	raw := fmt.Sprintf(`{"version":1,"gateway":{"host":"127.0.0.1","port":%d,"dev_mode_bypass":false},"sandbox":{"mode":%q,"allowed_paths":[]},"tools":{"browser":{"enabled":false,"webrtc_enabled":false,"exec_path":"/bin/true"}}}`, port, mode)
	cfg := filepath.Join(home, "config.json")
	require.NoError(t, os.WriteFile(cfg, []byte(raw), 0o600))
	logPath, outputPath := filepath.Join(home, "gateway.log"), filepath.Join(home, "process-output.log")
	output, err := os.OpenFile(outputPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, output.Close()) })
	p := &r51dGateway{cmd: exec.Command(binary, "gateway", "--sandbox="+mode), done: make(chan struct{}),
		client: &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{DisableKeepAlives: true}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		base:   "http://127.0.0.1:" + strconv.Itoa(port), home: home, logPath: logPath, output: outputPath}
	p.cmd.Dir, p.cmd.Env, p.cmd.SysProcAttr = home, r51dGatewayEnv(home, logPath, marker), &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	p.cmd.Stdout, p.cmd.Stderr = output, output
	require.NoError(t, listener.Close())
	require.NoError(t, p.cmd.Start())
	go func() { p.waitErr = p.cmd.Wait(); close(p.done) }()
	t.Cleanup(func() { p.cleanup(t) })
	r51dAwait(t, p, "health and CLI credential", func() (bool, error) {
		raw, err := os.ReadFile(filepath.Join(home, "cli.token"))
		if err != nil {
			return false, err
		}
		p.token = strings.TrimSpace(string(raw))
		err = p.health()
		return err == nil && p.token != "", err
	})
	return p
}

func spReadEnviron(t *testing.T, helper, home string, pid int, marker string) (string, uint32) {
	cmd := exec.Command(helper, "-test.run=^TestStartupProtectionHelperProcess$", "-test.count=1")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "TMPDIR=/tmp", "SP_HELPER=reader", "SP_TARGET=" + strconv.Itoa(pid), "SP_MARKER=" + marker}
	cmd.Dir, cmd.SysProcAttr = home, &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "reader: %s", out)
	uid, result := -1, ""
	for _, field := range strings.Fields(string(out)) {
		if v, ok := strings.CutPrefix(field, "SP_UID="); ok {
			uid, err = strconv.Atoi(v)
			require.NoError(t, err)
		}
		if v, ok := strings.CutPrefix(field, "SP_RESULT="); ok {
			result = v
		}
	}
	require.NotEmpty(t, result, "reader printed no result: %s", out)
	return result, uint32(uid)
}

// TestStartupProtection starts the gateway in off and enforce modes and checks that a same-user reader cannot read its environment.
func TestStartupProtection(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("requires an ordinary user: root bypasses same-user permission checks")
	}
	root := t.TempDir()
	binary, _ := r51dBuildGateway(t, root)
	helper, err := os.Executable()
	require.NoError(t, err)
	marker := fmt.Sprintf("made-up-marker-%d-%d", os.Getpid(), time.Now().UnixNano())
	for _, tc := range []struct{ name, mode string }{{"off", "off"}, {"enforce", "enforce"}} {
		t.Run(tc.name, func(t *testing.T) {
			home := filepath.Join(root, "home-"+tc.mode)
			require.NoError(t, os.Mkdir(home, 0o755))
			control := exec.Command("sleep", "60")
			control.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + home, "TMPDIR=/tmp", spMarkerEnv + "=" + marker}
			control.Dir, control.SysProcAttr = home, &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
			require.NoError(t, control.Start())
			t.Cleanup(func() { _ = control.Process.Kill(); _ = control.Wait() })
			got, ruid := spReadEnviron(t, helper, home, control.Process.Pid, marker)
			require.Equal(t, uint32(os.Geteuid()), ruid, "reader uid")
			require.Equal(t, "read_marker_found", got, "control marker readable")
			p := spStartGateway(t, home, binary, tc.mode, marker)
			var status gen.SandboxStatus
			require.NoError(t, p.get("/api/v1/security/sandbox-status", &status))
			require.NotNil(t, status.Mode)
			require.Equal(t, tc.mode, *status.Mode, "sandbox status mode")
			if tc.mode == "enforce" {
				if status.KernelLevel && status.Available {
					require.NotNil(t, status.KernelSandboxActive, "kernel sandbox active state must be reported")
					require.True(t, *status.KernelSandboxActive, "kernel sandbox active")
				} else {
					t.Logf("no kernel sandbox available: backend=%s available=%v kernel_level=%v", status.Backend, status.Available, status.KernelLevel)
				}
			}
			got, ruid = spReadEnviron(t, helper, home, p.cmd.Process.Pid, marker)
			require.Equal(t, uint32(os.Geteuid()), ruid, "reader uid")
			require.Equal(t, "refused", got, "same-user environment read")
			time.Sleep(2 * time.Second)
			got, ruid = spReadEnviron(t, helper, home, p.cmd.Process.Pid, marker)
			require.Equal(t, uint32(os.Geteuid()), ruid, "reader uid")
			require.Equal(t, "refused", got, "same-user environment read after 2s")
		})
	}
}

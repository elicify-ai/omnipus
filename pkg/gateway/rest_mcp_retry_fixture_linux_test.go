//go:build linux

package gateway

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// not-wire-format: local process evidence, never sent through the gateway.
type retryPeerEvent struct {
	Kind         string `json:"kind"`
	PID          int    `json:"pid"`
	At           int64  `json:"at"`
	Install      bool   `json:"install"`
	Cache        string `json:"cache"`
	PriorHelpers int    `json:"prior_helpers"`
}

func retryEvent(root, kind string) {
	e := retryPeerEvent{Kind: kind, PID: os.Getpid(), At: time.Now().UnixNano(), Cache: os.Getenv("npm_config_cache")}
	if e.Cache != "" {
		_, err := os.Lstat(filepath.Join(e.Cache, "_npx"))
		e.Install = err == nil
	}
	if kind == "start" {
		e.PriorHelpers = retryLiveCount(root, "helper")
	}
	file, err := os.OpenFile(filepath.Join(root, fmt.Sprintf("event-%d.jsonl", e.PID)), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(91)
	}
	if err := json.NewEncoder(file).Encode(e); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(92)
	}
	if err := file.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(93)
	}
}

func retryReadEvents(root string) ([]retryPeerEvent, error) {
	files, err := filepath.Glob(filepath.Join(root, "event-*.jsonl"))
	if err != nil {
		return nil, err
	}
	events := make([]retryPeerEvent, 0, len(files))
	for _, name := range files {
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		for _, line := range bytes.Split(data, []byte{'\n'}) {
			if len(line) == 0 {
				continue
			}
			var event retryPeerEvent
			if err := json.Unmarshal(line, &event); err != nil {
				return nil, err
			}
			events = append(events, event)
		}
	}
	return events, nil
}

func retryRunning(pid int) bool {
	// Zombies are terminated, not running helpers. procfs also avoids PID-0 probes.
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil {
		// An unreadable instrument is not evidence that the process ended.
		return true
	}
	end := bytes.LastIndexByte(data, ')')
	if end < 0 {
		return true
	}
	fields := strings.Fields(string(data[end+1:]))
	return len(fields) == 0 || (fields[0] != "Z" && fields[0] != "X")
}

func retryLiveCount(root, kind string) int {
	events, err := retryReadEvents(root)
	if err != nil {
		return -1
	}
	count := 0
	for _, event := range events {
		if event.Kind == kind && retryRunning(event.PID) {
			count++
		}
	}
	return count
}

func retryStartHelper(root string) error {
	cmd := exec.Command(os.Args[0], "--retry-helper", root)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C", "TZ=UTC"}
	if err := cmd.Start(); err != nil {
		return err
	}
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		events, err := retryReadEvents(root)
		if err != nil {
			return err
		}
		for _, e := range events {
			if e.Kind == "helper" && e.PID == cmd.Process.Pid {
				return nil
			}
		}
		time.Sleep(time.Millisecond)
	}
	return fmt.Errorf("helper %d did not record its start", cmd.Process.Pid)
}

func retryPeer(root, mode string, delay time.Duration, helper bool) int {
	retryEvent(root, "start")
	defer retryEvent(root, "end")
	if mode == "install-first-exit" || mode == "install-exit" {
		install := filepath.Join(os.Getenv("npm_config_cache"), "_npx")
		if os.Getenv("npm_config_cache") == "" {
			return 87
		}
		if err := os.MkdirAll(install, 0o700); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 88
		}
		if err := os.WriteFile(filepath.Join(install, fmt.Sprintf("attempt-%d", os.Getpid())), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 88
		}
		retryEvent(root, "installed")
		mode = strings.TrimPrefix(mode, "install-")
	}
	if helper {
		if err := retryStartHelper(root); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 94
		}
	}
	if mode == "first-exit" || mode == "test-only" {
		file, err := os.OpenFile(filepath.Join(root, "first-start"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		first := err == nil
		if first {
			if closeErr := file.Close(); closeErr != nil {
				return 95
			}
		} else if !errors.Is(err, os.ErrExist) {
			return 96
		}
		if (mode == "first-exit" && first) || (mode == "test-only" && !first) {
			return 23
		}
	}
	if mode == "exit" {
		return 23
	}
	requests := make(chan map[string]json.RawMessage, 4)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			var request map[string]json.RawMessage
			if err := json.Unmarshal(scanner.Bytes(), &request); err != nil {
				return
			}
			select {
			case requests <- request:
			case <-time.After(time.Second):
				return
			}
		}
	}()
	encoder := json.NewEncoder(os.Stdout)
	for {
		select {
		case <-closed:
			return 0
		case request := <-requests:
			id, hasID := request["id"]
			if !hasID || string(id) == "null" {
				continue
			}
			var method string
			if err := json.Unmarshal(request["method"], &method); err != nil {
				return 97
			}
			var result any
			switch method {
			case "initialize":
				retryEvent(root, "initialize")
				select {
				case <-closed:
					return 0
				case <-time.After(delay):
				}
				result = map[string]any{"protocolVersion": retryProtocol(mode), "capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "retry-peer", "version": "1"}}
			case "tools/list":
				retryEvent(root, "tools")
				if mode == "gate-tools" {
					retryEvent(root, "tools-wait")
					for {
						if _, err := os.Stat(filepath.Join(root, "release-tools")); err == nil {
							break
						}
						select {
						case <-closed:
							return 0
						case <-time.After(time.Millisecond):
						}
					}
				}
				result = map[string]any{"tools": []map[string]any{{"name": "zeta", "description": "last", "inputSchema": map[string]any{"type": "object"}}, {"name": "alpha", "description": "first", "inputSchema": map[string]any{"type": "object"}}}}
			case "tools/call":
				result = map[string]any{"content": []map[string]any{{"type": "text", "text": "retry-tool-alive"}}}
			case "ping":
				result = map[string]any{}
			default:
				return 98
			}
			if err := encoder.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result}); err != nil {
				return 99
			}
		}
	}
}

func init() {
	if len(os.Args) >= 3 && os.Args[1] == "--retry-helper" {
		retryEvent(os.Args[2], "helper")
		for {
			time.Sleep(time.Hour)
		}
	}
	if len(os.Args) == 6 && os.Args[1] == "--retry-peer" {
		delay, err := time.ParseDuration(os.Args[4])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(90)
		}
		os.Exit(retryPeer(os.Args[2], os.Args[3], delay, os.Args[5] == "helper"))
	}
	if len(os.Args) == 4 && os.Args[1] == "--retry-write-control" {
		inside := os.WriteFile(os.Args[2], []byte("inside"), 0o600)
		outside := os.WriteFile(os.Args[3], []byte("outside"), 0o600)
		if inside != nil || !errors.Is(outside, os.ErrPermission) {
			fmt.Fprintf(os.Stderr, "inside=%v outside=%v\n", inside, outside)
			os.Exit(89)
		}
		os.Exit(0)
	}
}

func retryIsolate(t *testing.T, mode string) bool {
	t.Helper()
	if os.Getenv("OMNIPUS_TEST_RETRY_CHILD") == t.Name() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	executable := os.Args[0]
	if t.Name() == "TestMCPRetryReportsInstallClearFailure" && os.Geteuid() == 0 {
		identityRoot, err := os.MkdirTemp("/var/tmp", "mcp-retry-identity-")
		require.NoError(t, err)
		require.NoError(t, os.Chmod(identityRoot, 0o755))
		binary, err := os.ReadFile(executable)
		require.NoError(t, err)
		executable = filepath.Join(identityRoot, "retry.test")
		require.NoError(t, os.WriteFile(executable, binary, 0o755))
	}
	cmd := exec.CommandContext(ctx, executable, "-test.v", "-test.count=1", "-test.run=^"+regexp.QuoteMeta(t.Name())+"$")
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LANG=C", "TZ=UTC", "OMNIPUS_TEST_RETRY_CHILD=" + t.Name(), "OMNIPUS_TEST_RETRY_MODE=" + mode}
	if t.Name() == "TestMCPRetryReportsInstallClearFailure" && os.Geteuid() == 0 {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 65534, Gid: 65534}}
	}
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "isolated connection test failed:\n%s", output)
	require.Regexp(t, `(?m)^--- PASS: `+regexp.QuoteMeta(t.Name())+` \(`, string(output), "child must execute this exact test")
	require.NotContains(t, string(output), "--- SKIP:")
	t.Logf("isolated test output:\n%s", output)
	return true
}

func retryFixture(t *testing.T, mode string) (*restAPI, string) {
	t.Helper()
	require.Equal(t, mode, os.Getenv("OMNIPUS_TEST_RETRY_MODE"))
	root, err := os.MkdirTemp("/var/tmp", "mcp-retry-test-")
	require.NoError(t, err)
	t.Setenv("TMPDIR", root)
	api := newTestRestAPIWithHome(t)
	api.agentLoop.SetCentralMCPRegistries(tools.NewMCPRegistry(), nil)
	t.Setenv(config.EnvHome, api.homePath)
	work := filepath.Join(api.homePath, "workspaces", "retry-test", "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	person := filepath.Join(root, "person")
	require.NoError(t, os.MkdirAll(person, 0o700))
	t.Setenv("HOME", person)
	// The boot policy grants os.TempDir: keep that grant inside the workspace,
	// not at root where it would also grant the separate HOME control.
	t.Setenv("TMPDIR", work)
	backend, ok := sandbox.NewLinuxBackend()
	require.True(t, ok, "NOT RUN: Retry confinement rows require actual Landlock")
	policy := sandbox.DefaultBootPolicyForModel(sandbox.FilesystemModelOpen, api.homePath, nil, nil, nil, nil, nil)
	selected := sandbox.ModePermissive
	if mode == "enforce" {
		selected = sandbox.ModeEnforce
	}
	applied := make(chan error, 1)
	go func() { runtime.LockOSThread(); applied <- backend.ApplyWithMode(policy, selected) }()
	require.NoError(t, <-applied)
	require.Equal(t, mode == "enforce", sandbox.StartLockedConfines(), "check actual child confinement, not configuration")
	if mode == "enforce" {
		cmd := exec.Command(os.Args[0], "--retry-write-control", filepath.Join(work, "inside"), filepath.Join(person, "outside"))
		cmd.Env = sandbox.ScrubGatewayEnv()
		var output bytes.Buffer
		cmd.Stdout, cmd.Stderr = &output, &output
		require.NoError(t, sandbox.StartLocked(cmd), output.String())
		require.NoError(t, cmd.Wait(), "actual allowed-workspace / denied-HOME control: %s", output.String())
	}
	return api, work
}

func retryCfg(t *testing.T, root, mode string, delay time.Duration, helper bool) config.MCPServerConfig {
	t.Helper()
	require.NoError(t, os.MkdirAll(root, 0o700))
	flag := "no-helper"
	if helper {
		flag = "helper"
	}
	t.Cleanup(func() {
		events, err := retryReadEvents(root)
		if err != nil {
			t.Errorf("read process evidence for cleanup: %v", err)
			return
		}
		for _, e := range events {
			if (e.Kind == "start" || e.Kind == "helper") && retryRunning(e.PID) {
				if err := syscall.Kill(e.PID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
					t.Errorf("stop exact fixture pid %d: %v", e.PID, err)
				}
			}
		}
	})
	return config.MCPServerConfig{Type: "stdio", Command: os.Args[0], Args: []string{"--retry-peer", root, mode, delay.String(), flag}, Enabled: true}
}

func retryConfigure(t *testing.T, api *restAPI, name string, cfg config.MCPServerConfig, enabled bool) {
	t.Helper()
	cfg.Enabled = enabled
	require.NoError(t, api.agentLoop.MutateConfig(func(c *config.Config) error {
		c.Tools.MCP.Enabled = true
		if c.Tools.MCP.Servers == nil {
			c.Tools.MCP.Servers = make(map[string]config.MCPServerConfig)
		}
		c.Tools.MCP.Servers[name] = cfg
		return nil
	}))
	data, err := json.Marshal(api.agentLoop.GetConfig())
	require.NoError(t, err)
	_, err = config.UpdateConfigFile(filepath.Join(api.homePath, "config.json"), func(doc map[string]any) error {
		if decodeErr := json.Unmarshal(data, &doc); decodeErr != nil {
			return decodeErr
		}
		// The in-memory gateway fixture has no version; removal reloads from disk.
		doc["version"] = config.CurrentVersion
		return nil
	})
	require.NoError(t, err)
}

func retryRoute(api *restAPI, method, name, suffix string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, "/api/v1/mcp-servers/"+name+suffix, nil)
	serveMCPServersWithSnapshot(api, recorder, request)
	return recorder
}

func retryResponse(t *testing.T, recorder *httptest.ResponseRecorder) gen.McpServerTestResponse {
	t.Helper()
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	var answer gen.McpServerTestResponse
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &answer), recorder.Body.String())
	return answer
}

func retryWait(t *testing.T, condition func() bool, allowance time.Duration, reason string) {
	t.Helper()
	for end := time.Now().Add(allowance); time.Now().Before(end); {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s did not happen within %s", reason, allowance)
}

func retryEvents(t *testing.T, root, kind string) []retryPeerEvent {
	t.Helper()
	all, err := retryReadEvents(root)
	require.NoError(t, err)
	selected := make([]retryPeerEvent, 0, len(all))
	for _, event := range all {
		if event.Kind == kind {
			selected = append(selected, event)
		}
	}
	return selected
}

func retrySeed(t *testing.T, home, name string, install bool) environmentsetup.ServerCache {
	t.Helper()
	cache, err := environmentsetup.EnsureServerCache(home, name)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(cache.NPM, "_cacache"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cache.NPM, "_cacache", "marker"), []byte("download-kept"), 0o600))
	if install {
		require.NoError(t, os.MkdirAll(filepath.Join(cache.NPM, "_npx"), 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(cache.NPM, "_npx", "marker"), []byte("install-kept"), 0o600))
	}
	return cache
}

func retryMarker(t *testing.T, path, want string) {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, want, string(data), path)
}

func retryProtocol(mode string) string {
	if mode == "unsupported" {
		return "1900-01-01"
	}
	return "2024-11-05"
}

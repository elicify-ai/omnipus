package mcp

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// sandboxedCommandTransport is an mcp.Transport that spawns a stdio MCP server
// subprocess via sandbox.StartLocked so the child runs under the Landlock
// rules the gateway set up at boot (ADR-019). It is a drop-in replacement for
// mcp.CommandTransport that does NOT bypass the kernel sandbox.
//
// Why not use mcp.CommandTransport directly? CommandTransport.Connect calls
// cmd.Start() on whatever OS thread Go's M:N scheduler happens to have routed
// the spawning goroutine onto — a thread without Landlock rules, so the child
// would run without them too. StartLocked locks a fresh OS thread, re-applies
// the Landlock domain to it, forks the child from THAT thread, and exits
// without unlocking so the runtime retires the (now-restricted) thread. On non-Linux platforms or when
// the sandbox is disabled, StartLocked is a thin wrapper around cmd.Start() —
// graceful degradation per the "graceful degradation" hard constraint.
//
// Process lifecycle (Wait/SIGTERM/SIGKILL on Close) mirrors
// mcp.CommandTransport.pipeRWC.Close so behavior is identical to the upstream
// SDK transport. The Connection returned by Connect is the SDK's own ioConn
// (built via mcp.IOTransport) wrapped in a sandboxedStdioConn that adds the
// process reaping — we cannot construct an ioConn directly because newIOConn is
// unexported in the SDK.
type sandboxedCommandTransport struct {
	// ingest is the ADR-066 D10 per-message bound guard; nil → unbounded
	// (only test wiring constructs the transport without one).
	ingest *ingestGuard
	cmd    *exec.Cmd
	// terminateDuration is how long Close waits after closing stdin for the
	// child to exit before sending SIGTERM, then SIGKILL. Defaults to 5s.
	terminateDuration time.Duration
	// ownGroup starts the child in a process group of its own, which is ended
	// as a whole when the connection closes (RetryServer).
	ownGroup bool
	// endedByItself is set on Close when the child exited without a signal.
	endedByItself atomic.Bool
	// opened is the connection Connect returned. The library can report a
	// failed start without closing it.
	opened *sandboxedStdioConn
}

var _ mcp.Transport = (*sandboxedCommandTransport)(nil)

// newSandboxedCommandTransport wraps an *exec.Cmd (already populated with Env,
// Dir, etc. by the caller) in a sandboxedCommandTransport. The cmd must NOT
// have been Start()ed — Connect does that via StartLocked.
func newSandboxedCommandTransport(cmd *exec.Cmd) *sandboxedCommandTransport {
	return &sandboxedCommandTransport{cmd: cmd, terminateDuration: 5 * time.Second}
}

// Connect implements mcp.Transport. It sets up the stdin/stdout pipes, spawns
// the child through sandbox.StartLocked (under the gateway's Landlock
// rules), and returns a Connection that reaps the process on Close.
func (t *sandboxedCommandTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	// StdoutPipe / StdinPipe must be called BEFORE Start — they install the
	// pipe FDs on cmd.Stdout / cmd.Stdin. Mirrors mcp.CommandTransport.Connect.
	stdout, err := t.cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp stdio: stdout pipe: %w", err)
	}
	// NopCloser on stdout so the SDK only closes the write side (stdin) —
	// matches CommandTransport.pipeRWC semantics ("close the connection by
	// closing stdin, not stdout").
	stdout = io.NopCloser(stdout)
	if t.ingest != nil {
		// ADR-066 D10: bound every JSON-RPC message on the transport read so
		// a runaway response is aborted at bound+1 bytes, never buffered.
		stdout = io.NopCloser(&boundedMessageReader{r: stdout, guard: t.ingest})
	}
	stdin, err := t.cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("mcp stdio: stdin pipe: %w", err)
	}

	// ADR-019: route the spawn through StartLocked so the forked child
	// runs under the gateway's Landlock rules. On non-Linux / fallback
	// sandbox this is a thin wrapper around cmd.Start().
	if t.ownGroup {
		startInOwnGroup(t.cmd)
	}
	if err = sandbox.StartLocked(t.cmd); err != nil {
		return nil, fmt.Errorf("mcp stdio: sandboxed start: %w", err)
	}
	stopKill := func() bool { return true }
	if t.ownGroup {
		// A canceled RetryServer gets no time to finish: the server's folder is
		// deleted next, or Omnipus ends. A time limit ends it the normal way.
		stopKill = context.AfterFunc(ctx, func() {
			if errors.Is(ctx.Err(), context.Canceled) {
				killGroup(t.cmd.Process)
			}
		})
	}

	// Build the Connection via the SDK's exported IOTransport (newIOConn is
	// unexported, so this is the only public way to get an ioConn over raw
	// reader/writer pipes).
	baseConn, err := (&mcp.IOTransport{Reader: stdout, Writer: stdin}).Connect(ctx)
	if err != nil {
		// Spawned but connection setup failed — kill the orphan so we don't
		// leak a process. Best-effort; logged by the caller.
		_ = t.cmd.Process.Kill()
		_, _ = t.cmd.Process.Wait()
		stopKill()
		return nil, fmt.Errorf("mcp stdio: io transport connect: %w", err)
	}
	t.opened = &sandboxedStdioConn{
		Connection:        baseConn,
		cmd:               t.cmd,
		terminateDuration: t.terminateDuration,
		ownGroup:          t.ownGroup,
		stopKill:          stopKill,
		endedByItself:     &t.endedByItself,
	}
	return t.opened, nil
}

// sandboxedStdioConn wraps the mcp.IOTransport Connection and adds process
// lifecycle reaping on Close (Wait → SIGTERM → SIGKILL), mirroring
// mcp.CommandTransport.pipeRWC.Close. Without this, the child would become a
// zombie when the session ends because IOTransport.Close only closes the pipes.
type sandboxedStdioConn struct {
	mcp.Connection
	cmd               *exec.Cmd
	terminateDuration time.Duration
	ownGroup          bool         // see sandboxedCommandTransport
	stopKill          func() bool  // ends the wait for a canceled RetryServer
	endedByItself     *atomic.Bool // see sandboxedCommandTransport; may be nil
	closeOnce         sync.Once
	closeErr          error
}

// Close closes the underlying pipes (EOF to child via stdin) and then reaps
// the process. Errors from both phases are joined. A second call waits for the
// first and returns its result.
func (s *sandboxedStdioConn) Close() error {
	s.closeOnce.Do(func() {
		innerErr := s.Connection.Close()
		reapErr := s.reap()
		s.closeErr = errors.Join(innerErr, reapErr)
	})
	return s.closeErr
}

// reap waits for the child to exit, escalating to SIGTERM then SIGKILL if it
// does not exit within terminateDuration. This is the same sequence
// mcp.CommandTransport uses.
func (s *sandboxedStdioConn) reap() error {
	if s.cmd == nil || s.cmd.Process == nil {
		return nil
	}
	if s.ownGroup {
		defer func() {
			// The child is gone and its number can be given to another program:
			// a later cancel must not signal it.
			s.stopKill()
			// What the child started must not outlive it.
			endGroup(s.cmd.Process)
		}()
	}
	td := s.terminateDuration
	if td <= 0 {
		td = 5 * time.Second
	}
	resChan := make(chan error, 1)
	go func() { resChan <- s.cmd.Wait() }()
	wait := func() (error, bool) {
		select {
		case err := <-resChan:
			return err, true
		case <-time.After(td):
		}
		return nil, false
	}
	if err, ok := wait(); ok {
		if s.endedByItself != nil {
			s.endedByItself.Store(true)
		}
		return err
	}
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err == nil {
		if err, ok := wait(); ok {
			return err
		}
	}
	if err := s.cmd.Process.Kill(); err != nil {
		return err
	}
	if err, ok := wait(); ok {
		return err
	}
	return fmt.Errorf("unresponsive MCP stdio subprocess")
}

// headerTransport is an http.RoundTripper that adds custom headers to requests
type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// Clone the request to avoid modifying the original
	req = req.Clone(req.Context())

	// Add custom headers
	for key, value := range t.headers {
		req.Header.Set(key, value)
	}

	// Use the base transport
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(req)
}

// loadEnvFile loads environment variables from a file in .env format
// Each line should be in the format: KEY=value
// Lines starting with # are comments
// Empty lines are ignored
func loadEnvFile(path string) (map[string]string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open env file: %w", err)
	}
	defer file.Close()

	envVars := make(map[string]string)
	scanner := bufio.NewScanner(file)
	lineNum := 0

	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())

		// Skip empty lines and comments
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		// Parse KEY=value
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("invalid format at line %d: %s", lineNum, line)
		}

		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])

		if key == "" {
			return nil, fmt.Errorf("invalid format at line %d: empty key", lineNum)
		}

		// Remove surrounding quotes if present
		if len(value) >= 2 {
			if (value[0] == '"' && value[len(value)-1] == '"') ||
				(value[0] == '\'' && value[len(value)-1] == '\'') {
				value = value[1 : len(value)-1]
			}
		}

		envVars[key] = value
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("error reading env file: %w", err)
	}

	return envVars, nil
}

// ResolveServerEnvFile resolves a server config's relative EnvFile path
// against workspacePath and returns a COPY of cfg with EnvFile updated; no
// other field is touched. An absolute or empty EnvFile is returned
// unchanged. A relative EnvFile with an empty workspacePath cannot be
// resolved and is reported as an error — the caller decides what to do with
// an unresolvable server (skip it, fail a connectivity test, etc.); this
// function does not have enough context to make that call itself.
//
// This is the single resolution authority for relative env_file paths:
// pkg/agent's MCP reconciliation (building its desired-server set) and the
// gateway's MCP-server test endpoint both call it, so a server's env_file
// resolves identically whether it is being connected live or just tested.
// The semantics mirror LoadFromMCPConfig's original per-server resolution
// above (workspace-relative Join, empty-workspace error) so config drift
// detection (which compares against the resolved config a server was
// connected with) stays consistent across both callers.
func ResolveServerEnvFile(
	cfg config.MCPServerConfig,
	workspacePath string,
) (config.MCPServerConfig, error) {
	if cfg.EnvFile == "" || filepath.IsAbs(cfg.EnvFile) {
		return cfg, nil
	}
	if workspacePath == "" {
		return cfg, fmt.Errorf(
			"workspace path is empty while resolving relative env_file %q",
			cfg.EnvFile,
		)
	}
	resolved := cfg
	resolved.EnvFile = filepath.Join(workspacePath, cfg.EnvFile)
	return resolved, nil
}

// ResolveServerEnvRefs resolves cfg.EnvRefs (credential-store references
// written by add_mcp_server, pkg/sysagent/tools/mcp.go) into real values and
// merges them into a COPY of cfg.Env, which is what buildStdioServerEnv and
// ConnectServer's sse/http path actually read. The merge is in-memory only —
// it never mutates cfg or writes anything back to config.json, so the
// resolved plaintext value exists only for the duration of this connect
// attempt. An EnvRefs entry overrides a same-named literal Env entry (a ref
// is the authoritative, current-generation source; a literal survives only
// for back-compat with servers added before this mechanism existed, or via
// the gateway REST API which does not yet route through the credential
// store).
//
// resolve is the credential-store lookup (credentials.Store.Get has this
// exact signature); passed as a func rather than a *credentials.Store to
// avoid pkg/mcp depending on pkg/credentials. When cfg.EnvRefs is empty this
// is a no-op that returns cfg unchanged, even if resolve is nil — mirroring
// ResolveServerEnvFile's fast path for an unset EnvFile. A non-empty EnvRefs
// with a nil resolve is an error: silently dropping the ref instead would
// spawn the server with a missing secret, which is worse than refusing to
// connect.
func ResolveServerEnvRefs(
	cfg config.MCPServerConfig,
	resolve func(refKey string) (string, error),
) (config.MCPServerConfig, error) {
	if len(cfg.EnvRefs) == 0 {
		return cfg, nil
	}
	if resolve == nil {
		return cfg, fmt.Errorf(
			"server has %d env credential reference(s) but no credential resolver is configured",
			len(cfg.EnvRefs),
		)
	}

	resolved := cfg
	mergedEnv := make(map[string]string, len(cfg.Env)+len(cfg.EnvRefs))
	for k, v := range cfg.Env {
		mergedEnv[k] = v
	}
	for key, credKey := range cfg.EnvRefs {
		value, err := resolve(credKey)
		if err != nil {
			return cfg, fmt.Errorf("resolving env credential %q (ref %q): %w", key, credKey, err)
		}
		mergedEnv[key] = value
	}
	resolved.Env = mergedEnv
	return resolved, nil
}

// ResolveServerHeaderRefs is ResolveServerEnvRefs for sse/http request
// headers (issue #638): each cfg.HeaderRefs entry (key = header name, value =
// credential-store key) is resolved against the same credential-store lookup
// and merged into cfg.Headers IN MEMORY ONLY. A HeaderRefs entry overrides a
// same-named literal Headers entry, mirroring EnvRefs-over-Env. The same
// semantics apply as for env: empty HeaderRefs is a no-op even with a nil
// resolve; non-empty HeaderRefs with a nil resolve is an ERROR — silently
// connecting without the Authorization/Cookie/Proxy-Authorization header the
// operator configured would surface as a baffling remote 401/403 at best, and
// as a successful-looking connection to the wrong endpoint at worst.
func ResolveServerHeaderRefs(
	cfg config.MCPServerConfig,
	resolve func(refKey string) (string, error),
) (config.MCPServerConfig, error) {
	if len(cfg.HeaderRefs) == 0 {
		return cfg, nil
	}
	if resolve == nil {
		return cfg, fmt.Errorf(
			"server has %d header credential reference(s) but no credential resolver is configured",
			len(cfg.HeaderRefs),
		)
	}

	resolved := cfg
	// No summed capacity hint: len+len can overflow (CodeQL
	// go/allocation-size-overflow); the map grows fine unsized.
	mergedHeaders := make(map[string]string)
	for k, v := range cfg.Headers {
		mergedHeaders[k] = v
	}
	for key, credKey := range cfg.HeaderRefs {
		value, err := resolve(credKey)
		if err != nil {
			return cfg, fmt.Errorf("resolving header credential %q (ref %q): %w", key, credKey, err)
		}
		mergedHeaders[key] = value
	}
	resolved.Headers = mergedHeaders
	return resolved, nil
}

// buildStdioServerEnv computes the environment slice for a spawned stdio MCP
// server subprocess, applying the C7 secret-scrub and the documented override
// semantics. It is extracted from ConnectServer so the scrub is unit-testable
// at the integration level (a real spawn is not required to prove the leak is
// closed).
//
// C7: Start from the SCRUBBED gateway environment, NOT the raw parent
// environment. Seeding from os.Environ() would leak gateway secrets —
// OMNIPUS_MASTER_KEY, OMNIPUS_KEY_FILE, OMNIPUS_BEARER_TOKEN, and any future
// sensitive var — into every spawned MCP server subprocess. An MCP server is
// third-party code; a malicious or compromised one could read the master key (a
// total credential-store compromise) straight out of its own environment via
// os.Getenv.
//
// sandbox.ScrubGatewayEnv() applies the same closed allowlist the hardened-exec
// child path uses (allowedChildEnvKeys + the LC_*/XDG_*/OMNIPUS_CHILD_*
// prefixes): PATH, HOME, USER, LOGNAME, SHELL, LANG, TZ, TMPDIR, TERM, and the
// proxy vars all pass through — everything a generic stdio child legitimately
// needs to locate binaries and write per-user caches — while unknown /
// secret-bearing keys are stripped by default (fail-closed).
//
// Any value an MCP server genuinely needs beyond that allowlist must be declared
// explicitly via the server's `env` / `envFile` config, which override these
// base values (and an operator may use the OMNIPUS_CHILD_* rename escape hatch
// the allowlist documents).
//
// Last, when the server will be confined, addServerCache points npx and uvx at
// the server's cache folder.
func buildStdioServerEnv(name string, cfg config.MCPServerConfig) ([]string, error) {
	// Build environment variables with proper override semantics.
	// Use a map to ensure config variables override file variables.
	envMap := make(map[string]string)

	for _, e := range sandbox.ScrubGatewayEnv() {
		if idx := strings.Index(e, "="); idx > 0 {
			envMap[e[:idx]] = e[idx+1:]
		}
	}

	// Load environment variables from file if specified.
	if cfg.EnvFile != "" {
		envVars, err := loadEnvFile(cfg.EnvFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load env file %s: %w", cfg.EnvFile, err)
		}
		for k, v := range envVars {
			envMap[k] = v
		}
		logger.DebugCF("mcp", "Loaded environment variables from file",
			map[string]any{
				"server":    name,
				"envFile":   cfg.EnvFile,
				"var_count": len(envVars),
			})
	}

	// Environment variables from config override those from file.
	for k, v := range cfg.Env {
		envMap[k] = v
	}

	// Without kernel rules the server can write to HOME, so npx and uvx keep
	// their downloads there.
	if sandbox.StartLockedConfines() {
		if err := addServerCache(name, envMap); err != nil {
			return nil, err
		}
	}

	// Convert map to slice.
	env := make([]string, 0, len(envMap))
	for k, v := range envMap {
		env = append(env, fmt.Sprintf("%s=%s", k, v))
	}
	return env, nil
}

// npmCacheVariable tells npm and npx where to keep downloads and installs.
const npmCacheVariable = "npm_config_cache"

// addServerCache sets the four variables that tell npx and uvx where to keep
// what they download, to folders below the data folder. By default both write
// below HOME, which a confined server may not do, so it would not start. HOME
// itself stays as it is. A variable that env already has is the person's own
// value and stays; when all four are set, no folder is created.
func addServerCache(name string, env map[string]string) error {
	isSet := func(key string) bool {
		if _, ok := env[key]; ok {
			return true
		}
		// npm reads its variables in any case; Windows reads all of them so.
		if key != npmCacheVariable && runtime.GOOS != "windows" {
			return false
		}
		for k := range env {
			if strings.EqualFold(k, key) {
				return true
			}
		}
		return false
	}
	var missing []string
	for _, key := range []string{npmCacheVariable, "UV_CACHE_DIR", "UV_TOOL_DIR", "UV_PYTHON_INSTALL_DIR"} {
		if !isSet(key) {
			missing = append(missing, key)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	cache, err := environmentsetup.EnsureServerCache(config.OmnipusHomeDir(), name)
	if err != nil {
		return fmt.Errorf("the server was not started: its download folder could not be prepared: %w", err)
	}
	dirs := map[string]string{
		npmCacheVariable:        cache.NPM,
		"UV_CACHE_DIR":          cache.UV,
		"UV_TOOL_DIR":           cache.UVTools,
		"UV_PYTHON_INSTALL_DIR": cache.UVPython,
	}
	for _, key := range missing {
		env[key] = dirs[key]
	}
	return nil
}

// newStdioServerCmd builds the exec.Cmd for a stdio MCP server child: argv
// from the server config, environment from buildStdioServerEnv — the scrubbed
// child allowlist (FR-239; an MCP server is third-party code) plus the
// server's own declared env/envFile overrides. It is a separate function so
// the constructor and the child-environment assignment live in one block.
func newStdioServerCmd(name string, cfg config.MCPServerConfig) (*exec.Cmd, error) {
	cmd := exec.Command(cfg.Command, cfg.Args...)

	env, err := buildStdioServerEnv(name, cfg)
	if err != nil {
		return nil, err
	}
	cmd.Env = env
	return cmd, nil
}

// ServerConnection represents a connection to an MCP server
type ServerConnection struct {
	Name    string
	Client  *mcp.Client
	Session *mcp.ClientSession
	Tools   []*mcp.Tool
	// Config is the configuration snapshot ConnectServer connected with. Used
	// by reconciliation to detect config drift (reflect.DeepEqual against the
	// desired config) without re-reading config.json.
	Config config.MCPServerConfig
	// ingest records an ADR-066 D10 bound violation on this server's
	// transport so CallTool can name the bound in its failure.
	ingest *ingestGuard
}

// Manager manages multiple MCP server connections
type Manager struct {
	servers map[string]*ServerConnection
	mu      sync.RWMutex
	closed  atomic.Bool    // changed from bool to atomic.Bool to avoid TOCTOU race
	wg      sync.WaitGroup // tracks in-flight CallTool calls
	// ingestBound is ADR-066 D10's ingest_bound_bytes applied to every
	// server connected AFTER it is set (the transport is built at connect).
	ingestBound atomic.Int64
	// trial is set by RetryServer before its one connect. Its connection is
	// closed again at once and stays inside this attempt until then.
	trial *connectAttempt
}

// NewManager creates a new MCP manager bounded at the config default
// ingest bound (config.DefaultIngestBoundBytes).
func NewManager() *Manager {
	m := &Manager{
		servers: make(map[string]*ServerConnection),
	}
	m.ingestBound.Store(int64(config.DefaultIngestBoundBytes))
	return m
}

// SetIngestBoundBytes sets ADR-066 D10's per-message ingest bound for
// servers connected from now on. Values ≤ 0 restore the config default.
func (m *Manager) SetIngestBoundBytes(n int) {
	if n <= 0 {
		n = config.DefaultIngestBoundBytes
	}
	m.ingestBound.Store(int64(n))
}

// LoadFromConfig loads MCP servers from configuration
func (m *Manager) LoadFromConfig(ctx context.Context, cfg *config.Config) error {
	m.SetIngestBoundBytes(cfg.Context.IngestBoundBytes)
	return m.LoadFromMCPConfig(ctx, cfg.Tools.MCP, cfg.AgentHomeBasePath())
}

// LoadFromMCPConfig loads MCP servers from MCP configuration and workspace path.
// This is the minimal dependency version that doesn't require the full Config object.
func (m *Manager) LoadFromMCPConfig(
	ctx context.Context,
	mcpCfg config.MCPConfig,
	workspacePath string,
) error {
	if !mcpCfg.Enabled {
		logger.InfoCF("mcp", "MCP integration is disabled", nil)
		return nil
	}

	if len(mcpCfg.Servers) == 0 {
		logger.InfoCF("mcp", "No MCP servers configured", nil)
		return nil
	}

	logger.InfoCF("mcp", "Initializing MCP servers",
		map[string]any{
			"count": len(mcpCfg.Servers),
		})

	var wg sync.WaitGroup
	errs := make(chan error, len(mcpCfg.Servers))
	enabledCount := 0

	for name, serverCfg := range mcpCfg.Servers {
		if !serverCfg.Enabled {
			logger.DebugCF("mcp", "Skipping disabled server",
				map[string]any{
					"server": name,
				})
			continue
		}

		enabledCount++
		wg.Add(1)
		go func(name string, serverCfg config.MCPServerConfig, workspace string) {
			defer wg.Done()

			// Resolve relative envFile paths relative to workspace
			if serverCfg.EnvFile != "" && !filepath.IsAbs(serverCfg.EnvFile) {
				if workspace == "" {
					err := fmt.Errorf(
						"workspace path is empty while resolving relative envFile %q for server %s",
						serverCfg.EnvFile,
						name,
					)
					logger.ErrorCF("mcp", "Invalid MCP server configuration",
						map[string]any{
							"server":   name,
							"env_file": serverCfg.EnvFile,
							"error":    err.Error(),
						})
					errs <- err
					return
				}
				serverCfg.EnvFile = filepath.Join(workspace, serverCfg.EnvFile)
			}

			if err := m.ConnectServer(ctx, name, serverCfg); err != nil {
				logger.ErrorCF("mcp", "Failed to connect to MCP server",
					map[string]any{
						"server": name,
						"error":  err.Error(),
					})
				errs <- fmt.Errorf("failed to connect to server %s: %w", name, err)
			}
		}(name, serverCfg, workspacePath)
	}

	wg.Wait()
	close(errs)

	// Collect errors
	var allErrors []error
	for err := range errs {
		allErrors = append(allErrors, err)
	}

	connectedCount := len(m.GetServers())

	// If all enabled servers failed to connect, return aggregated error
	if enabledCount > 0 && connectedCount == 0 {
		logger.ErrorCF("mcp", "All MCP servers failed to connect",
			map[string]any{
				"failed": len(allErrors),
				"total":  enabledCount,
			})
		return errors.Join(allErrors...)
	}

	if len(allErrors) > 0 {
		logger.WarnCF("mcp", "Some MCP servers failed to connect",
			map[string]any{
				"failed":    len(allErrors),
				"connected": connectedCount,
				"total":     enabledCount,
			})
		// Don't fail completely if some servers successfully connected
	}

	logger.InfoCF("mcp", "MCP server initialization complete",
		map[string]any{
			"connected": connectedCount,
			"total":     enabledCount,
		})

	return nil
}

// ConnectServer connects to a single MCP server. A server that keeps its
// downloads in a folder of its own waits, up to the end of ctx, for another
// start of the same server: two npx runs in one folder break each other.
func (m *Manager) ConnectServer(
	ctx context.Context,
	name string,
	cfg config.MCPServerConfig,
) error {
	if ownsDownloadFolder(cfg) {
		release, err := startsOf(config.OmnipusHomeDir(), name).take(ctx)
		if err != nil {
			return err
		}
		defer release()
	}
	return m.connect(ctx, name, cfg, nil)
}

// connect is ConnectServer without waiting for other starts. prepare, when set,
// gets the transport of a stdio server before the program is started.
func (m *Manager) connect(
	ctx context.Context,
	name string,
	cfg config.MCPServerConfig,
	prepare func(*sandboxedCommandTransport),
) error {
	// Belt-and-braces: reject up front on an already-closed manager so a
	// racing reconcile pass cannot start a connect attempt against a
	// manager that is tearing down. This does not by itself close the
	// close/connect race — see the re-check at the store site below.
	if m.closed.Load() {
		return fmt.Errorf("manager is closed")
	}

	logger.InfoCF("mcp", "Connecting to MCP server",
		map[string]any{
			"server":     name,
			"command":    cfg.Command,
			"args_count": len(cfg.Args),
		})

	// Create client
	client := mcp.NewClient(&mcp.Implementation{
		Name:    "omnipus",
		Version: "1.0.0",
	}, nil)

	// Create transport based on configuration
	// Auto-detect transport type if not explicitly specified
	var transport mcp.Transport
	var attempt *connectAttempt // remote servers only
	transportType := cfg.Type
	ingest := newIngestGuard(name, m.ingestBound.Load())

	// Auto-detect: if URL is provided, use SSE; if command is provided, use stdio
	if transportType == "" {
		if cfg.URL != "" {
			transportType = "sse"
		} else if cfg.Command != "" {
			transportType = "stdio"
		} else {
			return fmt.Errorf("either URL or command must be provided")
		}
	}

	switch transportType {
	case "sse", "http":
		if cfg.URL == "" {
			return fmt.Errorf("URL is required for SSE/HTTP transport")
		}
		// Data-leaves-machine warning: a remote MCP URL sends prompts, tool
		// arguments, and tool results to a third-party endpoint over HTTP/SSE.
		// The operator should be aware this is NOT a local stdio subprocess —
		// every request body leaves the machine. Logged at WARN on every
		// connect so it is visible without a separate consent gate (the
		// ws_approval infrastructure is per-tool-call, not per-server-config;
		// a full consent gate is tracked separately).
		logger.WarnCF("mcp", "Remote MCP server configured — data leaves the machine",
			map[string]any{
				"server": name,
				"url":    cfg.URL,
				"note":   "prompts, tool args, and tool results are sent to this remote endpoint",
			})
		logger.DebugCF("mcp", "Using SSE/HTTP transport",
			map[string]any{
				"server": name,
				"url":    cfg.URL,
			})

		sseTransport := &mcp.StreamableClientTransport{
			Endpoint: cfg.URL,
		}

		// ADR-066 D10: every POST response body goes through
		// http.MaxBytesReader at the ingest bound. Custom headers, when
		// configured, are injected beneath it.
		var rt = http.DefaultTransport
		if shared, ok := rt.(*http.Transport); ok {
			rt = shared.Clone() // connections of its own, so that they can be closed
		}
		closeIdle := (&http.Client{Transport: rt}).CloseIdleConnections
		if len(cfg.Headers) > 0 {
			rt = &headerTransport{base: rt, headers: cfg.Headers}
			logger.DebugCF("mcp", "Added custom HTTP headers",
				map[string]any{
					"server":       name,
					"header_count": len(cfg.Headers),
				})
		}
		attempt = m.trial
		if attempt == nil {
			attempt = newConnectAttempt(ctx)
			defer attempt.end()
		}
		sseTransport.HTTPClient = &http.Client{
			Transport: &ingestBoundTransport{
				base:  &connectAttemptTransport{base: rt, closeIdle: closeIdle, attempt: attempt, server: name},
				guard: ingest,
			},
		}

		transport = sseTransport
	case "stdio":
		if cfg.Command == "" {
			return fmt.Errorf("command is required for stdio transport")
		}
		logger.DebugCF("mcp", "Using stdio transport",
			map[string]any{
				"server":  name,
				"command": cfg.Command,
			})
		// ADR-019 / FR-5.3: spawn via sandbox.StartLocked so the child
		// runs under the gateway's Landlock rules. The previous raw
		// exec.CommandContext + mcp.CommandTransport path bypassed
		// StartLocked, so the fork happened on an unrestricted worker thread
		// and the child silently escaped the kernel sandbox.
		//
		// Deliberately exec.Command, NOT exec.CommandContext(ctx, ...): ctx
		// here bounds only this ConnectServer call, i.e. the handshake below
		// (client.Connect). Tying the child's os/exec lifetime to it would
		// SIGKILL the subprocess the moment ctx ends — including the routine
		// case of a short-lived per-connect timeout whose deferred cancel()
		// fires right after a successful connect, which silently killed every
		// stdio server reconciliation touched. The child's actual lifetime is
		// owned by sandboxedStdioConn.Close's reap (Wait -> SIGTERM ->
		// SIGKILL), invoked when the session is closed — via DisconnectServer,
		// Manager.Close, or (on a failed/timed-out handshake) the SDK's own
		// Client.Connect error path, which calls ClientSession.Close on every
		// failure branch after the transport connects successfully.
		cmd, err := newStdioServerCmd(name, cfg)
		if err != nil {
			return err
		}

		stdioTransport := newSandboxedCommandTransport(cmd)
		stdioTransport.ingest = ingest
		if prepare != nil {
			prepare(stdioTransport)
		}
		transport = stdioTransport
	default:
		return fmt.Errorf(
			"unsupported transport type: %s (supported: stdio, sse, http)",
			transportType,
		)
	}

	// Connect to server
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return fmt.Errorf("failed to connect: %w", err)
	}

	// Get server info
	initResult := session.InitializeResult()
	logger.InfoCF("mcp", "Connected to MCP server",
		map[string]any{
			"server":        name,
			"serverName":    initResult.ServerInfo.Name,
			"serverVersion": initResult.ServerInfo.Version,
			"protocol":      initResult.ProtocolVersion,
		})

	// List available tools if supported
	var tools []*mcp.Tool
	if initResult.Capabilities.Tools != nil {
		for tool, err := range session.Tools(ctx, nil) {
			if err != nil {
				logger.WarnCF("mcp", "Error listing tool",
					map[string]any{
						"server": name,
						"error":  err.Error(),
					})
				continue
			}
			tools = append(tools, tool)
		}

		logger.InfoCF("mcp", "Listed tools from MCP server",
			map[string]any{
				"server":    name,
				"toolCount": len(tools),
			})
	}

	// Store connection. Re-check closed here, not just at the top of this
	// method: Close() drains m.servers to empty exactly once, under this
	// same lock. If Close() ran the drain before we reach this critical
	// section, storing anyway would leak a live session into a manager that
	// already believes it holds none — nothing will ever close it. Closing
	// the session we just created and returning an error keeps that
	// impossible.
	m.mu.Lock()
	if m.closed.Load() {
		m.mu.Unlock()
		if cerr := session.Close(); cerr != nil {
			logger.ErrorCF("mcp", "Failed to close session after connecting to an already-closed manager",
				map[string]any{
					"server": name,
					"error":  cerr.Error(),
				})
		}
		return fmt.Errorf("manager is closed")
	}
	// From here on the connection has no limit. If its requests were already
	// cut off, it is broken and must not be stored as connected.
	if m.trial == nil && !attempt.stand() {
		m.mu.Unlock()
		if cerr := session.Close(); cerr != nil {
			logger.WarnCF("mcp", "Failed to close session after the connection attempt was cut off",
				map[string]any{"server": name, "error": cerr.Error()})
		}
		return fmt.Errorf("failed to connect: the server stopped answering: %w", ctx.Err())
	}
	m.servers[name] = &ServerConnection{
		Name:    name,
		Client:  client,
		Session: session,
		Tools:   tools,
		Config:  cfg,
		ingest:  ingest,
	}
	m.mu.Unlock()

	return nil
}

// DisconnectServer closes and removes one server connection. Idempotent:
// returns nil if the server is not connected. Safe for concurrent use with
// CallTool/GetServers.
//
// Closed-manager handling deliberately differs from CallTool: CallTool
// returns an error on a closed manager because the caller wants an action to
// happen and none can. DisconnectServer's contract is the opposite — the
// caller wants the server to end up disconnected, and Close() already drains
// m.servers to empty, so "manager closed" and "server not connected" are the
// same end state. The fast m.closed check below is just that idempotent path
// taken early; it is not a distinct error case.
//
// The entry is looked up and removed from m.servers under m.mu, then the
// lock is released BEFORE Session.Close() runs — Close() can block on I/O
// (subprocess teardown / network round trip) and must not hold up
// GetServers/CallTool/ConnectServer for other servers while it drains. One
// consequence: a CallTool already in flight against this server when
// DisconnectServer runs may surface a transport error once Close() tears
// the session down underneath it; wg-based draining in Close() is
// manager-global, so a per-server drain here is out of scope.
func (m *Manager) DisconnectServer(name string) error {
	if m.closed.Load() {
		return nil
	}

	m.mu.Lock()
	conn, ok := m.servers[name]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	delete(m.servers, name)
	m.mu.Unlock()

	logger.InfoCF("mcp", "Disconnecting MCP server",
		map[string]any{
			"server": name,
		})

	if err := conn.Session.Close(); err != nil {
		logger.ErrorCF("mcp", "Failed to close server connection",
			map[string]any{
				"server": name,
				"error":  err.Error(),
			})
		return fmt.Errorf("failed to close server %s: %w", name, err)
	}

	return nil
}

// GetServers returns all connected servers
func (m *Manager) GetServers() map[string]*ServerConnection {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make(map[string]*ServerConnection, len(m.servers))
	for k, v := range m.servers {
		result[k] = v
	}
	return result
}

// GetServer returns a specific server connection
func (m *Manager) GetServer(name string) (*ServerConnection, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	conn, ok := m.servers[name]
	return conn, ok
}

// CallTool calls a tool on a specific server
func (m *Manager) CallTool(
	ctx context.Context,
	serverName, toolName string,
	arguments map[string]any,
) (*mcp.CallToolResult, error) {
	// Check if closed before acquiring lock (fast path)
	if m.closed.Load() {
		return nil, fmt.Errorf("manager is closed")
	}

	m.mu.RLock()
	// Double-check after acquiring lock to prevent TOCTOU race
	if m.closed.Load() {
		m.mu.RUnlock()
		return nil, fmt.Errorf("manager is closed")
	}
	conn, ok := m.servers[serverName]
	if ok {
		m.wg.Add(1) // Add to WaitGroup while holding the lock
	}
	m.mu.RUnlock()

	if !ok {
		return nil, fmt.Errorf("server %s not found", serverName)
	}
	defer m.wg.Done()

	// A nil arguments map would put JSON null on the wire ("arguments":null):
	// the SDK's Arguments field is an `any`, so a nil map marshals as null, and
	// strict servers reject null where their input schema requires an object
	// (#2339). An empty object is the MCP-correct "no arguments".
	if arguments == nil {
		arguments = map[string]any{}
	}
	params := &mcp.CallToolParams{
		Name:      toolName,
		Arguments: arguments,
	}

	result, err := conn.Session.CallTool(ctx, params)
	if err != nil {
		// ADR-066 D10: a transport abort surfaces from the SDK as a generic
		// closed-connection error; name the bound instead.
		if conn.ingest != nil && conn.ingest.exceeded.Load() {
			return nil, fmt.Errorf("failed to call tool: %w", conn.ingest.err())
		}
		return nil, fmt.Errorf("failed to call tool: %w", err)
	}

	return result, nil
}

// Close closes all server connections
func (m *Manager) Close() error {
	// Use Swap to atomically set closed=true and get the previous value
	// This prevents TOCTOU race with CallTool's closed check
	if m.closed.Swap(true) {
		return nil // already closed
	}

	// Wait for all in-flight CallTool calls to finish before closing sessions
	// After closed=true is set, no new CallTool can start (they check closed first)
	m.wg.Wait()

	m.mu.Lock()
	defer m.mu.Unlock()

	logger.InfoCF("mcp", "Closing all MCP server connections",
		map[string]any{
			"count": len(m.servers),
		})

	var errs []error
	for name, conn := range m.servers {
		if err := conn.Session.Close(); err != nil {
			logger.ErrorCF("mcp", "Failed to close server connection",
				map[string]any{
					"server": name,
					"error":  err.Error(),
				})
			errs = append(errs, fmt.Errorf("server %s: %w", name, err))
		}
	}

	m.servers = make(map[string]*ServerConnection)

	if len(errs) > 0 {
		return fmt.Errorf("failed to close %d server(s): %w", len(errs), errors.Join(errs...))
	}

	return nil
}

// GetAllTools returns all tools from all connected servers
func (m *Manager) GetAllTools() map[string][]*mcp.Tool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	result := make(map[string][]*mcp.Tool)
	for name, conn := range m.servers {
		if len(conn.Tools) > 0 {
			result[name] = conn.Tools
		}
	}
	return result
}

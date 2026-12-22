package testutil

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

// testMasterKey is the fixed AES key used by all test harnesses.
// It is a 32-byte value encoded as 64 hex characters.
const testMasterKey = "0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20"

// testBearerToken is the bearer token injected when WithBearerAuth() is used.
const testBearerToken = "test-bearer-token-for-harness"

// testCLIToken is the plaintext of the CLI bearer WithCLIToken seeds. Legacy
// shape ("omnipus_" + 64 hex, no embedded id), like every CLI token
// clitoken.EnsureCLIToken mints.
const testCLIToken = "omnipus_c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1c1"

// runContextFunc is set by RegisterGatewayRunner. It matches the signature of
// gateway.RunContext so the harness can call the real gateway without importing
// the gateway package (which would create an import cycle).
//
// Signature: func(ctx, debug, homePath, configPath, allowEmpty) error
var runContextFunc func(context.Context, bool, string, string, bool) error

// stderrSaver is saveProcessStderr unless a test replaces it to inject a failure.
var stderrSaver = saveProcessStderr

// runContextMu guards the registration variables so that tests running in
// parallel do not race on setup (registrations happen once, at test-init time).
var runContextMu sync.RWMutex

// RegisterGatewayRunner installs the gateway.RunContext function so that
// StartTestGateway can call it without importing pkg/gateway. Call this once
// from a TestMain or package-level init in the gateway's test package.
//
// Example (in pkg/gateway/gateway_test_init_test.go):
//
//	func TestMain(m *testing.M) {
//	    testutil.RegisterGatewayRunner(gateway.RunContext)
//	    os.Exit(m.Run())
//	}
//
// The provider-override hook (RegisterProviderOverrideFuncs) was removed
// 2026-05-10 along with the test_harness build tag. The harness now boots
// the gateway with the real provider config seeded by buildConfig +
// seedTestCredentials; tests that exercise LLM behavior hit real OpenRouter.
func RegisterGatewayRunner(fn func(context.Context, bool, string, string, bool) error) {
	runContextMu.Lock()
	defer runContextMu.Unlock()
	runContextFunc = fn
}

// TestGateway wraps a running gateway for integration tests.
// Cleanup runs automatically via t.Cleanup — callers do not need to call Close.
//
// Public API: URL, HTTPClient, Provider are exported fields. Use the getter
// methods HomeDir(), Token(), and ConfigPath() to read the private fields.
// Use SeedCLIToken() to provision a CLI bearer credential via the gateway's
// own locking mechanism.
type TestGateway struct {
	// URL is the base URL of the running gateway, e.g. "http://127.0.0.1:54321".
	URL string

	// HTTPClient is pre-configured with the correct Origin header.
	HTTPClient *http.Client

	// Provider is the ScenarioProvider wired into the gateway agent loop.
	// Tests can script it directly after StartTestGateway returns.
	Provider *ScenarioProvider

	// homeDir is the temp directory used as OMNIPUS_HOME. Cleaned up automatically.
	// Read via HomeDir().
	homeDir string

	// configPath is homeDir/config.json. Read via ConfigPath().
	configPath string

	// bearerToken is the token to use for authenticated requests. Empty unless
	// WithBearerAuth() was passed as an option. Read via Token().
	bearerToken string

	// cliToken is the plaintext CLI bearer seeded by WithCLIToken(). Empty
	// otherwise. Read via CLIToken().
	cliToken string

	// mu guards the closed flag so Close is idempotent.
	mu     sync.Mutex
	closed bool
	cancel context.CancelFunc
	done   chan struct{}

	// t is the test that owns this gateway. Used by Close to report errors.
	t *testing.T

	// bootErr captures any error returned by RunContext so Close can surface it.
	bootErr atomic.Pointer[error]
}

// HomeDir returns the temp directory used as OMNIPUS_HOME for this gateway.
func (g *TestGateway) HomeDir() string { return g.homeDir }

// ConfigPath returns the path to config.json inside HomeDir.
func (g *TestGateway) ConfigPath() string { return g.configPath }

// Token returns the bearer token in use for authenticated requests.
// Empty string means the gateway is running without token auth (DevModeBypass=true).
func (g *TestGateway) Token() string { return g.bearerToken }

// CLIToken returns the plaintext CLI bearer (gateway.cli_token) seeded by
// WithCLIToken(). Empty string when the option was not passed.
func (g *TestGateway) CLIToken() string { return g.cliToken }

// ─────────────────────────────────────────────────────────────────────────────
// Readiness polling — extracted so the decision logic is unit-testable without
// booting a real gateway. See gateway_harness_poll_test.go.
//
// Background: the previous design polled /health against a single wall-clock
// deadline (`if time.Now().After(deadline) { fail }`). That trusts elapsed
// wall-clock time as the failure signal, which breaks down under a host
// freeze (CI scheduling stall, IO stall): the ENTIRE deadline budget can be
// consumed while zero probes run, and then the very next probe — which may
// simply catch the gateway a few ms before its listener binds — is treated
// as terminal, even though measured gateway boot cost is 0.22s p50 and only
// 0.75s worst-case even at 8x CPU oversubscription (i.e. the gateway itself
// is nowhere near actually failing). The failure message in that case was
// also undiagnosable: "did not return 200 within 15000ms" looks identical
// whether the gateway genuinely never boots or the host merely froze once.
//
// The fix: require a run of consecutive FAILED probes, not elapsed wall
// time, as the primary failure signal. A freeze produces fewer probes, not
// failed ones, so it can no longer masquerade as a boot failure — whenever
// probing resumes and the gateway answers healthy, pollUntilReady succeeds
// regardless of how much wall-clock time the freeze consumed. A boot error
// captured from RunContext is checked every iteration (not only once the
// old deadline had already expired), so a genuinely fast boot failure is
// reported immediately with the real error instead of only after paying the
// full timeout. An absolute wall-clock backstop remains as a ceiling — not
// the primary signal — so a gateway that is truly wedged (e.g. accepting
// probes that hang or fail slowly enough that the consecutive-failure count
// would take unreasonably long to reach) still cannot hang CI forever.
// ─────────────────────────────────────────────────────────────────────────────

// probeOutcome is the result of a single readiness probe attempt.
// A nil err means the probe observed the gateway healthy.
type probeOutcome struct {
	err error
}

// pollOutcomeKind identifies why pollUntilReady stopped polling.
type pollOutcomeKind int

const (
	// pollReady means the probe succeeded — the gateway is healthy.
	pollReady pollOutcomeKind = iota
	// pollFatalBootError means RunContext (or equivalent) reported a boot
	// error before the gateway ever became healthy. Reported immediately,
	// regardless of how little wall-clock time or how few attempts have
	// elapsed — this is the fast-fail path.
	pollFatalBootError
	// pollConsecutiveFailures means consecutiveFailThreshold consecutive
	// failed probes were observed. This is the primary failure signal for a
	// genuinely-failed-to-become-healthy gateway.
	pollConsecutiveFailures
	// pollHardBackstop means the absolute wall-clock ceiling was hit before
	// either of the above could resolve — e.g. individual probes are slow
	// enough (a wedged gateway hanging on each request) that reaching
	// consecutiveFailThreshold would take far longer than is reasonable to
	// wait. This is a backstop, not the primary signal.
	pollHardBackstop
)

// pollResult carries the outcome plus enough diagnostics (attempts + elapsed)
// that a caller's failure message can distinguish "host froze" from "gateway
// genuinely failed to boot" from "gateway is wedged" without re-running
// anything.
type pollResult struct {
	kind             pollOutcomeKind
	attempts         int
	elapsed          time.Duration
	consecutiveFails int
	lastProbeErr     error
	bootErr          error
}

// pollConfig parameterizes pollUntilReady. now/sleep/probe/bootErr are all
// injectable so the decision logic can be unit-tested with a fake clock —
// no real gateway, no real network, no real sleeping required.
type pollConfig struct {
	probe                    func() probeOutcome
	bootErr                  func() error
	interval                 time.Duration
	consecutiveFailThreshold int
	hardBackstop             time.Duration
	now                      func() time.Time
	sleep                    func(time.Duration)
}

// pollUntilReady polls cfg.probe at cfg.interval until it reports healthy.
// See the package doc comment above for the rationale.
func pollUntilReady(cfg pollConfig) pollResult {
	start := cfg.now()
	var attempts, consecutiveFails int
	var lastErr error

	for {
		// Check every iteration — not only once a deadline has expired — so
		// a fast boot failure is reported immediately with the real error.
		if err := cfg.bootErr(); err != nil {
			return pollResult{
				kind:     pollFatalBootError,
				attempts: attempts,
				elapsed:  cfg.now().Sub(start),
				bootErr:  err,
			}
		}

		attempts++
		outcome := cfg.probe()
		if outcome.err == nil {
			return pollResult{kind: pollReady, attempts: attempts, elapsed: cfg.now().Sub(start)}
		}

		lastErr = outcome.err
		consecutiveFails++
		elapsed := cfg.now().Sub(start)

		// Backstop check first: it must fire regardless of how the failures
		// are patterned (e.g. very few, very slow failures), since it exists
		// purely to bound total wall-clock time.
		if elapsed >= cfg.hardBackstop {
			return pollResult{
				kind:             pollHardBackstop,
				attempts:         attempts,
				elapsed:          elapsed,
				consecutiveFails: consecutiveFails,
				lastProbeErr:     lastErr,
				bootErr:          cfg.bootErr(),
			}
		}
		if consecutiveFails >= cfg.consecutiveFailThreshold {
			return pollResult{
				kind:             pollConsecutiveFailures,
				attempts:         attempts,
				elapsed:          elapsed,
				consecutiveFails: consecutiveFails,
				lastProbeErr:     lastErr,
				bootErr:          cfg.bootErr(),
			}
		}

		cfg.sleep(cfg.interval)
	}
}

// ─────────────────────────────────────────────────────────────────────────────
// Port allocation — the harness's private below-ephemeral window.
//
// Every supported platform's kernel hands EPHEMERAL ports (outbound connects,
// listen(":0") draws) from a floor upward:
//
//	Linux    32768–60999 (net.ipv4.ip_local_port_range default)
//	macOS    49152–65535 (net.inet.ip.portrange)
//	Windows  49152–65535 (default dynamic port range)
//
// The old allocator drew via listen("127.0.0.1:0") — i.e. FROM that shared
// global range — and released the port before the gateway could bind it. The
// number was a hint, not a reservation, and every OTHER process drawing :0
// ports on the machine (all other test binaries in a parallel `go test` run,
// outbound connects) played in the same pool: the kernel re-hands just-freed
// ports aggressively, so two processes were regularly handed the SAME number.
// That produced CI 37943454247: our gateway lost the bind, a foreign server
// answered /health 200 on the port, the harness accepted the stranger as our
// readiness, and the test ran against the wrong server.
//
// The window below ends strictly beneath every platform's DEFAULT ephemeral
// floor, so the KERNEL can never assign a window port to anyone: no outbound
// connect and no other process's listen(":0") draw can ever land here. This
// assumes stock OS settings — a host whose dynamic-port floor has been LOWERED
// (Linux net.ipv4.ip_local_port_range tuned down, Windows dynamicport range
// resized via netsh) can overlap the window and hand window ports to other
// processes again; the squatter check in bootUntilReady, the EADDRINUSE retry
// and the gateway.port identity check are the backstops for that case. The
// remaining contenders on default settings are processes that deliberately
// bind a specific port in the window — another harness process drawing the
// same random number (1/12768 per overlapping boot) or an unrelated service
// squatting there. All handled: the draw skips occupied ports, bootUntilReady
// refuses to boot onto a port that already has a listener (the squatter
// check), and the EADDRINUSE retry is still the last resort. Random draw over
// the whole window (rather than per-process regions) keeps the code simple:
// with random draws, two processes share a region only in the probabilistic
// sense that matters, and region bookkeeping would add nothing a random draw
// does not already give.
// ─────────────────────────────────────────────────────────────────────────────

const (
	// portRangeLo/portRangeHi bound the harness's private port window:
	// [20000, 32768) — 12,768 ports, ending just below the LOWEST supported
	// platform's DEFAULT ephemeral floor (Linux 32768; the floor is a sysctl
	// on Linux and a netsh setting on Windows, so a tuned-down host can
	// overlap this window — see the block above for the backstops). These are
	// registered-range ports, so an unrelated service may legitimately squat
	// one (e.g. MongoDB on 27017); the draw, the squatter check and the
	// EADDRINUSE retry all tolerate that. CI runners are clean machines; dev
	// machines rarely run anything in this range.
	portRangeLo = 20000
	portRangeHi = 32768

	// portDrawAttempts bounds how many occupied ports the draw skips in a row
	// before giving up. With 12,768 window ports this is unreachable in
	// practice; it exists so a pathologically occupied window fails loudly
	// instead of spinning.
	portDrawAttempts = 64
)

// allocatePrivateWindowPort returns a random, currently-free port from the
// harness's private [portRangeLo, portRangeHi) window — verified bindable at
// draw time (listen/close on the SPECIFIC port, never ":0", so the kernel is
// never asked to pick for us).
//
// The number is still a HINT, not a reservation: the TOCTOU between this close
// and the gateway's bind can only be closed by binding for real. The squatter
// check in bootUntilReady and its EADDRINUSE retry cover what remains.
func allocatePrivateWindowPort(t *testing.T) int {
	t.Helper()

	for i := 0; i < portDrawAttempts; i++ {
		port := portRangeLo + rand.IntN(portRangeHi-portRangeLo)
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			continue // occupied — draw again
		}
		tcpAddr, ok := ln.Addr().(*net.TCPAddr)
		if !ok {
			_ = ln.Close()
			t.Fatalf("testutil.StartTestGateway: unexpected listener address type %T (want *net.TCPAddr)", ln.Addr())
		}
		if err = ln.Close(); err != nil {
			t.Fatalf("testutil.StartTestGateway: close probe listener: %v", err)
		}
		return tcpAddr.Port
	}
	t.Fatalf("testutil.StartTestGateway: no free port in the private window [%d, %d) after %d draws",
		portRangeLo, portRangeHi, portDrawAttempts)
	return -1 // unreachable; Fatalf exits the test
}

// portAlreadyListening reports whether ANYTHING is accepting TCP connections
// on 127.0.0.1:port right now — the squatter check. A port that already has a
// listener must never be booted onto: our bind would lose, and whatever the
// holder serves on /health would be indistinguishable from our gateway's own
// readiness signal (the exact stolen-readiness failure this harness had).
func portAlreadyListening(port int) bool {
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 250*time.Millisecond)
	if err != nil {
		return false // nothing accepted the connection — the port is free
	}
	_ = conn.Close()
	return true
}

// gatewayPortFileName must match the file gateway_boot.go::registerProcess
// writes into the agent home after the shared HTTP server's bind succeeds.
// The harness's readiness probe requires it as the identity proof that the
// /health responder is OUR gateway (see gatewayPortIdentityError). If the
// production file name ever changes, the probe degrades visibly: /health
// answers but readiness is never granted, and the failure message names the
// missing file.
const gatewayPortFileName = "gateway.port"

// gatewayPortIdentityError is the readiness probe's identity proof: the
// /health responder is accepted as OUR gateway only when homeDir's
// gateway.port file exists AND names exactly port — the file is written by
// the gateway itself (gateway_boot.go::registerProcess) only after ITS OWN
// bind succeeded, and it must name the port we asked this attempt to boot on.
// A 200 /health from a server that won the port behind our back (CI
// 37943454247) has written nothing into our home, and a stale file from an
// earlier attempt names a different port — both are rejected here, keeping
// the probe polling until bootErr lands and the EADDRINUSE retry takes over.
func gatewayPortIdentityError(homeDir string, port int) error {
	raw, err := os.ReadFile(filepath.Join(homeDir, gatewayPortFileName))
	if err != nil {
		return fmt.Errorf("health answered but %s is not readable yet "+
			"(our boot still completing, or a foreign server answering on this port): %w",
			gatewayPortFileName, err)
	}
	if strings.TrimSpace(string(raw)) != strconv.Itoa(port) {
		return fmt.Errorf("health answered but %s names port %q, want %d — "+
			"stale identity file from an earlier attempt, or a foreign server "+
			"answering on this port", gatewayPortFileName, strings.TrimSpace(string(raw)), port)
	}
	return nil
}

// portAllocator is the port-selection function bootUntilReady calls once per
// boot attempt. A package var only so tests can force a specific draw (the
// foreign-responder regression test pins the first draw to an already-bound
// port). Non-test code must never reassign it.
var portAllocator = allocatePrivateWindowPort

// startTestGateway carries the shared state of StartTestGateway across its stages.
type startTestGateway struct {
	t          *testing.T
	opts       []Option
	rcFn       func(context.Context, bool, string, string, bool) error
	hc         *harnessConfig
	homeDir    string
	configPath string
	gw         *TestGateway
}

// StartTestGateway boots a real gateway via the registered RunContextFunc on
// a port from the harness's private below-ephemeral window (see the port
// allocation block above allocatePrivateWindowPort) and returns a TestGateway
// once OUR gateway — not a stranger on the same port — answers /health 200:
// readiness additionally requires the gateway.port identity file naming this
// exact port, which the gateway writes into its home only after its own bind
// succeeded (gatewayPortIdentityError).
//
// It requires RegisterGatewayRunner to have been called first (typically from
// a TestMain in the test package that imports pkg/gateway). If it has not
// been called, StartTestGateway fails the test.
//
// It:
//   - Creates a temp dir for OMNIPUS_HOME via t.TempDir().
//   - Sets OMNIPUS_MASTER_KEY to a fixed test value via t.Setenv.
//   - Picks a free port by random draw from the harness's private
//     [portRangeLo, portRangeHi) window, which ends below every supported
//     platform's ephemeral floor, so the kernel can never hand the port to an
//     outbound connect or another process's listen(":0") draw. A port that
//     already has a listener is discarded before boot (the squatter check).
//   - Writes a config.json seeded with a real OpenRouter+glm provider entry.
//   - Seeds OPENROUTER_API_KEY (from env, or a stub if env is empty) into
//     credentials.json so credentials.InjectFromConfig succeeds at boot.
//   - Runs the gateway in a goroutine; captures boot errors.
//   - Polls GET /health until 200 AND the gateway.port identity file names
//     this port (budget: the health* constants in bootUntilReady), retrying
//     on a fresh port when the bind race is lost with EADDRINUSE.
//   - Registers t.Cleanup to call Close, which cancels ctx and waits up to 10 s.
//
// Tests that exercise LLM behavior require OPENROUTER_API_KEY in the env;
// the scripted-scenario override hook was removed 2026-05-10.
func StartTestGateway(t *testing.T, opts ...Option) *TestGateway {
	sg := &startTestGateway{t: t, opts: opts}

	sg.t.Helper()

	// Issue #2236: the real boot writes the process-wide sandbox turn-policy
	// base (pkg/gateway/sandbox_apply.go registers the operator's input when a
	// boot enforces and unregisters it on the permissive and degraded paths;
	// an off boot returns before touching it), and nothing restores it when
	// the test gateway stops. Save what was registered before the boot and
	// put it back when the test ends, so a test running after this one sees
	// the base it would have seen running alone. Registered FIRST, so LIFO
	// runs it LAST — after Close's gateway shutdown and after the stderr
	// restore below: the base goes back only once the gateway has fully
	// stopped and the process is otherwise back as the test found it.
	if prevBase, prevOK := sandbox.RegisteredTurnPolicyBase(); prevOK {
		prev := prevBase
		sg.t.Cleanup(func() {
			sandbox.RegisterTurnPolicyBase(&prev)
		})
	} else {
		sg.t.Cleanup(func() {
			sandbox.RegisterTurnPolicyBase(nil)
		})
	}

	// Issue #2236 (CA 15:17Z): an enforcing boot ALSO stores a process-wide
	// startup-grants record — pkg/gateway/sandbox_apply.go:835-837 stores
	// as.startupGrantRecord (built at :519-524 under the confined model) right
	// after the turn-policy base above — and it stays for the whole process
	// (pkg/preview/component/startup_grants.go:167): a later Office/PDF
	// preview test in the same process would be refused. No reader for the
	// previous record exists, so the only safe restore is back to nil: refuse
	// to run when a record is already active (a previous test leaked), and
	// clear at cleanup otherwise. Callers that boot with enforce exercise this
	// path; off and permissive boots never store a record.
	if component.StartupGrantsActive() {
		sg.t.Fatalf("#2236: component startup grants are already active before StartTestGateway — a previous test left its startup-grants record in this process and no reader exists to save it; refusing to boot on top (issue #2236)")
	}
	sg.t.Cleanup(func() {
		component.SetStartupGrants(nil)
	})

	// logger.InitPanic dup2s fd 2 onto the panic log for the rest of the
	// process. The cleanup RunContext defers does not put it back, so every
	// later test and TestMain would lose stderr. Save the harness fd now —
	// before boot — and restore it from cleanup. Registered before Close's
	// cleanup, so LIFO runs Close first and this second: the gateway has
	// already returned when fd 2 is put back. A boot failure before Close
	// is registered still runs this cleanup.
	// CI runs these packages with ordinary go test, not -json. JSON mode
	// aliases os.Stderr to os.Stdout, so the panic redirect would replace
	// fd 1 while the gateway is alive. Restoring after the gateway stops
	// puts that fd back; it does not replay output lost during the boot.
	saved, err := stderrSaver()
	if err != nil {
		sg.t.Fatalf("testutil.StartTestGateway: cannot preserve stderr; gateway was not started: %v", err)
	}
	sg.t.Cleanup(func() {
		if restoreErr := restoreProcessStderr(saved); restoreErr != nil {
			sg.t.Errorf("testutil.StartTestGateway: cannot restore stderr: %v", restoreErr)
		}
	})

	sg.prepare()

	sg.bootUntilReady()

	if err := joinTestAgentsToDefaultWorkspace(sg.homeDir, sg.hc.agents); err != nil {
		sg.gw.Close()
		sg.t.Fatalf("testutil.StartTestGateway: join agents to the default workspace: %v", err)
	}

	sg.t.Cleanup(func() {
		sg.gw.Close()
	})

	return sg.gw
}

// prepare validates the registered runner and prepares the isolated gateway configuration and credentials.
func (sg *startTestGateway) prepare() {
	runContextMu.RLock()
	sg.rcFn = runContextFunc
	runContextMu.RUnlock()

	if sg.rcFn == nil {
		sg.t.Fatal("testutil.StartTestGateway: gateway runner not registered — " +
			"call testutil.RegisterGatewayRunner(gateway.RunContext) from TestMain " +
			"before running tests that require the full gateway stack")
	}

	sg.hc = &harnessConfig{
		allowEmpty: true,
	}
	for _, o := range sg.opts {
		o(sg.hc)
	}

	if sg.hc.scenario == nil {
		sg.hc.scenario = NewScenario()
	}

	// Set the master key in the test environment so credentials unlock cleanly.
	sg.t.Setenv("OMNIPUS_MASTER_KEY", testMasterKey)

	// Wire bearer token into the environment so checkBearerAuth's legacy
	// OMNIPUS_BEARER_TOKEN path accepts requests from gw.NewRequest.
	if sg.hc.bearerAuth {
		sg.t.Setenv("OMNIPUS_BEARER_TOKEN", testBearerToken)
	}

	// WithSeededAdmin: pre-hash the admin account's bearer so buildConfig can
	// seed a real Gateway.Users entry into the boot config. The hash is over
	// TokenSecret (the same function VerifyTokenAgainst applies at verification
	// time), and MinCost keeps it fast for tests. Done here — where sg.t is in
	// scope — so a hashing failure Fatals with the test's name on it instead of
	// surfacing as a mysterious boot failure.
	if sg.hc.seededAdmin {
		hash, err := bcrypt.GenerateFromPassword(
			[]byte(config.TokenSecret(testBearerToken)), bcrypt.MinCost)
		if err != nil {
			sg.t.Fatalf("testutil.StartTestGateway: hash test admin bearer: %v", err)
		}
		sg.hc.adminTokenHash = config.BcryptHash(hash)
	}
	// WithCLIToken: bcrypt over the whole token, as clitoken.mintAndPersist
	// does in production (MinCost keeps it fast).
	if sg.hc.cliToken {
		hash, err := bcrypt.GenerateFromPassword([]byte(testCLIToken), bcrypt.MinCost)
		if err != nil {
			sg.t.Fatalf("testutil.StartTestGateway: hash test CLI bearer: %v", err)
		}
		sg.hc.cliTokenHash = config.BcryptHash(hash)
	}

	sg.homeDir = sg.t.TempDir()
	sg.configPath = filepath.Join(sg.homeDir, "config.json")

	// Pin OMNIPUS_HOME to this gateway's private temp home.
	//
	// The gateway is given homeDir as its HomePath argument, but the agent layer
	// resolves its data root (memory rooms, sessions, agents dir) independently
	// via omnipusHome() / getGlobalConfigDir(), which read the OMNIPUS_HOME env
	// var (falling back to ~/.omnipus when unset). In PRODUCTION the gateway's
	// HomePath and OMNIPUS_HOME are the same value, so the two agree. In tests
	// the harness previously set HomePath but left OMNIPUS_HOME unset, so EVERY
	// test gateway's MemoryStore resolved to the SHARED ~/.omnipus workspace-room
	// path. When multiple gateways boot in one process (the integration suite),
	// the first gateway's MemoryStore opens the bleve/bbolt index there and holds
	// its exclusive (timeout-less) file lock; the SECOND gateway's first turn then
	// blocks forever inside roomIndexLocked → bleve.Open while building the system
	// prompt — its turn worker never makes an LLM call. Setting OMNIPUS_HOME here
	// gives each test gateway its own isolated data root, exactly as production
	// has it, so the lock contention disappears. t.Setenv is safe because these
	// integration tests do not run in parallel (no t.Parallel()).
	sg.t.Setenv("OMNIPUS_HOME", sg.homeDir)

	// Seed the OPENROUTER_API_KEY credential so the gateway's
	// credentials.InjectFromConfig step succeeds at boot. The seeded provider
	// entry in buildConfig references this name; without the credential, boot
	// fails with "fatal: provider credential injection failed". The real key
	// MUST be in env (OPENROUTER_API_KEY) — there is no scripted-scenario
	// fallback (the test_harness override hook was removed 2026-05-10). Tests
	// that exercise LLM behavior hit real OpenRouter.
	//
	// Done ONCE, before the bind-retry loop below: it writes credentials.json
	// into homeDir and has nothing to do with which port we end up on, so
	// re-running it per attempt would be pure waste.
	if err := seedTestCredentials(sg.homeDir, sg.hc.credentials); err != nil {
		sg.t.Fatalf("testutil.StartTestGateway: seed credentials: %v", err)
	}
	if err := seedTestAgents(sg.homeDir, sg.hc.agents); err != nil {
		sg.t.Fatalf("testutil.StartTestGateway: seed agents: %v", err)
	}
}

// bootUntilReady boots and probes the gateway, retrying only when port allocation loses its bind race.
func (sg *startTestGateway) bootUntilReady() {
	// BOOT, RETRYING WHEN THE PORT RACE IS LOST.
	//
	// The port comes from the listen/close/reuse idiom: bind :0, read the
	// port the kernel picked, close, hand the number to the gateway. The
	// comment that used to sit here claimed "the OS will not reuse the port
	// immediately, giving RunContext time to bind". That is an assumption,
	// not a guarantee, and it is exactly the TOCTOU window it sounds like:
	// between our close and the gateway's bind, any other process — or
	// another test binary in the same `go test ./...` run — can be handed the
	// same number.
	//
	// Losing that race produced a REAL RED that named an innocent test:
	//
	//   a gateway-booting integration test
	//   StartTestGateway: gateway at http://127.0.0.1:41301 failed to boot:
	//   bind shared HTTP server at 127.0.0.1:41301: bind: address already in use
	//
	// It fails where the machine is busy and passes where it is not: on the
	// same commit, GitHub's hosted runner failed it while the dedicated Fly
	// worker ran tests/integration twice, green both times (38.8s and 61.4s).
	// A test whose verdict tracks host load teaches people to re-run reds,
	// which is how a genuine regression eventually gets waved through.
	//
	// So retry the WHOLE allocate -> configure -> boot -> probe cycle with a
	// freshly allocated port. Deliberately narrow: only a boot error that is
	// EADDRINUSE retries. Any other boot failure, and every readiness
	// failure, still fails the test on the first attempt with its original
	// message — this must not become a blanket "try again" that masks a real
	// boot bug.
	const maxBindAttempts = 5

	var baseURL string
	var cancel context.CancelFunc
	var done chan struct{}

	for attempt := 1; ; attempt++ {
		port := portAllocator(sg.t)

		// SQUATTER CHECK — never boot onto a port someone already listens on.
		// A pre-existing listener would win the bind race, and any 200 /health
		// it serves would be indistinguishable from our gateway's readiness:
		// that is how CI 37943454247 got its readiness stolen. Refuse the port
		// up front instead; the draw below returns a different number.
		if portAlreadyListening(port) {
			if attempt >= maxBindAttempts {
				sg.t.Fatalf("testutil.StartTestGateway: %d consecutive port draws in the private window "+
					"[%d, %d) were already occupied — the window is pathologically busy, refusing to continue",
					maxBindAttempts, portRangeLo, portRangeHi)
			}
			sg.t.Logf("testutil.StartTestGateway: port %d already has a listener before boot "+
				"(attempt %d/%d) — discarding it and drawing a fresh port", port, attempt, maxBindAttempts)
			continue
		}

		cfg := buildConfig(sg.hc, sg.homeDir, port)

		rawCfg, marshalErr := json.Marshal(cfg)
		if marshalErr != nil {
			sg.t.Fatalf("testutil.StartTestGateway: marshal config: %v", marshalErr)
		}
		if writeErr := os.WriteFile(sg.configPath, rawCfg, 0o600); writeErr != nil {
			sg.t.Fatalf("testutil.StartTestGateway: write config: %v", writeErr)
		}

		baseURL = fmt.Sprintf("http://127.0.0.1:%d", port)

		ctx, ctxCancel := context.WithCancel(context.Background())
		cancel = ctxCancel
		done = make(chan struct{})

		sg.gw = &TestGateway{
			URL:        baseURL,
			HTTPClient: &http.Client{Timeout: 10 * time.Second},
			Provider:   sg.hc.scenario,
			homeDir:    sg.homeDir,
			configPath: sg.configPath,
			cancel:     cancel,
			done:       done,
			t:          sg.t,
		}

		if sg.hc.bearerAuth {
			sg.gw.bearerToken = testBearerToken
		}
		if sg.hc.cliToken {
			sg.gw.cliToken = testCLIToken
		}

		bootGW := sg.gw
		go func() {
			defer close(done)
			runErr := sg.rcFn(ctx, false, sg.homeDir, sg.configPath, sg.hc.allowEmpty)
			if runErr != nil {
				bootGW.bootErr.Store(&runErr)
			}
		}()

		// Poll until /health returns 200. See the pollUntilReady doc comment
		// above (near the getter methods) for the full rationale. Summary of
		// the constants below:
		//
		//   - healthProbeInterval (50ms): unchanged from the previous design.
		//   - healthConsecutiveFailThreshold (300): 300 * 50ms == 15s of
		//     CONTINUOUSLY failing probes — the same real-time budget the old
		//     wall-clock deadline granted, except it can now only be consumed
		//     by actual failed attempts, never by a frozen/stalled host doing
		//     nothing. Measured gateway boot cost is 0.22s p50 and 0.75s
		//     worst-case even at 8x CPU oversubscription (~15 failed attempts
		//     at this interval); the previous deadline comment also recorded
		//     busy GitHub-hosted runners taking up to 3-8s (~60-160 attempts)
		//     under load. 300 leaves roughly 2x margin over that documented
		//     worst case.
		//   - healthHardBackstop (30s): an absolute ceiling, not the primary
		//     signal — protects against a gateway that is genuinely wedged
		//     (e.g. accepting TCP connections but hanging on every request),
		//     where each failed probe could itself take seconds, making
		//     healthConsecutiveFailThreshold consecutive fails take far longer
		//     than is reasonable to wait.
		//   - healthProbeTimeout (2s): bounds a single health GET so one hung
		//     request cannot silently eat most of healthHardBackstop by itself.
		const (
			healthProbeInterval            = 50 * time.Millisecond
			healthConsecutiveFailThreshold = 300
			healthHardBackstop             = 30 * time.Second
			healthProbeTimeout             = 2 * time.Second
		)

		probeClient := &http.Client{Timeout: healthProbeTimeout}
		result := pollUntilReady(pollConfig{
			probe: func() probeOutcome {
				resp, httpErr := probeClient.Get(baseURL + "/health")
				if httpErr != nil {
					return probeOutcome{err: httpErr}
				}
				defer func() { _ = resp.Body.Close() }()
				if resp.StatusCode != http.StatusOK {
					return probeOutcome{err: fmt.Errorf("health endpoint returned status %d", resp.StatusCode)}
				}
				// IDENTITY CHECK — a 200 /health on this port is necessary but
				// not sufficient. Only our gateway's own successful bind leads
				// to a gateway.port file in OUR home naming THIS port; see
				// gatewayPortIdentityError. While it says otherwise, a 200 may
				// be a foreign server that won the port behind our back —
				// accepting it stole readiness in CI 37943454247. Keep polling:
				// if our bind genuinely failed, bootErr lands within the
				// manager's bind-retry window and the EADDRINUSE retry below
				// takes over with a fresh port.
				if identErr := gatewayPortIdentityError(sg.homeDir, port); identErr != nil {
					return probeOutcome{err: identErr}
				}
				return probeOutcome{}
			},
			bootErr: func() error {
				if p := bootGW.bootErr.Load(); p != nil {
					return *p
				}
				return nil
			},
			interval:                 healthProbeInterval,
			consecutiveFailThreshold: healthConsecutiveFailThreshold,
			hardBackstop:             healthHardBackstop,
			now:                      time.Now,
			sleep:                    time.Sleep,
		})

		if result.kind == pollReady {
			break
		}

		cancel()
		<-done

		// The ONLY retryable shape: the gateway reported a boot error and
		// that error is "address already in use". Everything else falls
		// through to the original diagnostics below, on the first attempt.
		if attempt < maxBindAttempts &&
			result.kind == pollFatalBootError &&
			errors.Is(result.bootErr, syscall.EADDRINUSE) {
			sg.t.Logf("testutil.StartTestGateway: port %d was taken between allocation and bind "+
				"(attempt %d/%d) — retrying with a fresh port. This is the known listen/close/reuse "+
				"race, not a gateway defect: %v", port, attempt, maxBindAttempts, result.bootErr)
			continue
		}

		switch result.kind {
		case pollFatalBootError:
			sg.t.Fatalf(
				"testutil.StartTestGateway: gateway at %s failed to boot: %v "+
					"(fast-fail: %d probe attempt(s), %s elapsed — this is a genuine boot "+
					"error surfaced immediately, not a timeout)%s",
				baseURL, result.bootErr, result.attempts, result.elapsed,
				portRaceHint(port, result.bootErr),
			)
		case pollConsecutiveFailures:
			var bootErrMsg string
			if result.bootErr != nil {
				bootErrMsg = fmt.Sprintf("; boot error: %v", result.bootErr)
			}
			sg.t.Fatalf(
				"testutil.StartTestGateway: gateway at %s never became healthy after "+
					"%d consecutive failed health probes (%s elapsed) — this indicates a "+
					"genuine boot failure, not a scheduling stall (a frozen host would "+
					"produce FEW probes, not failed ones); last probe error: %v%s%s",
				baseURL, result.consecutiveFails, result.elapsed, result.lastProbeErr, bootErrMsg,
				portRaceHint(port, result.bootErr),
			)
		case pollHardBackstop:
			var bootErrMsg string
			if result.bootErr != nil {
				bootErrMsg = fmt.Sprintf("; boot error: %v", result.bootErr)
			}
			sg.t.Fatalf(
				"testutil.StartTestGateway: gateway at %s hit the %s hard backstop after "+
					"only %d probe attempt(s) (%s elapsed) without becoming healthy — this is "+
					"the absolute ceiling, not the primary failure signal; probes are likely "+
					"hanging (gateway wedged/hung, not merely slow to boot); last probe error: %v%s%s",
				baseURL, healthHardBackstop, result.attempts, result.elapsed, result.lastProbeErr, bootErrMsg,
				portRaceHint(port, result.bootErr),
			)
		}
	}
}

// Close stops the gateway. Normally you rely on t.Cleanup; call Close only when
// you need to stop the gateway before the test ends (e.g. restart tests).
// Close is idempotent — calling it multiple times is safe.
//
// Close reports a test failure via t.Errorf if:
//   - RunContext returned a non-nil error after the gateway was considered ready.
//   - The gateway goroutine did not stop within 10 s (goroutine leak).
func (g *TestGateway) Close() {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return
	}
	g.closed = true
	g.mu.Unlock()

	g.cancel()

	// Wait up to 10 s for RunContext to return. The graceful shutdown sequence
	// in pkg/gateway/shutdown.go has its own 70 s budget, but tests cancel
	// cleanly after in-flight requests drain (which is near-instant in tests).
	select {
	case <-g.done:
	case <-time.After(10 * time.Second):
		if g.t != nil {
			g.t.Errorf("testutil.TestGateway.Close: gateway goroutine did not stop within 10s — goroutine leaked")
		}
		return
	}

	// #265: deterministic cleanup-race safety net. The shutdown fixes (recap
	// drain + tracking the system/unroutable turn goroutines + stopping
	// heartbeat/cron before the drain) drain the writers, but a straggler write
	// can still land just after RunContext returns and race t.TempDir's
	// RemoveAll ("directory not empty"). Wait until the home dir is stable for a
	// short settle window before yielding to the test's RemoveAll. Bounded, and
	// where nothing is in flight it returns on the first stable scan.
	//
	// Scans the WHOLE home dir, not just sessions/. It used to watch only the
	// sessions subtree, which left every other late writer uncovered — logs,
	// memory, tasks, config — and that is exactly how it still failed: CI run 2
	// hit "unlinkat /tmp/TestSinceCursor_.../001: directory not empty" on the
	// HOME dir while sessions/ itself had long since settled. Earlier
	// fixed-sleep attempts failed for a different reason (they ran WITHOUT the
	// shutdown drains, so writers never stopped at all).
	waitForHomeQuiescent(g.homeDir, 150*time.Millisecond, 3*time.Second)

	// THEN REMOVE THE TREE OURSELVES, WITH RETRIES.
	//
	// Quiescence alone was not enough, and could not be: it is a TOCTOU check.
	// It proves the tree looked still a moment ago, not that every writer has
	// stopped, so a straggler landing between the last scan and t.TempDir's
	// RemoveAll still fails the test — and fails it with a message that names
	// the TEST rather than the writer:
	//
	//   --- FAIL: TestCSRFCORSReflectionGate (0.34s)
	//   TempDir RemoveAll cleanup: unlinkat /var/folders/.../001: directory not empty
	//
	// Observed on macos-latest/arm64 while every Linux runner passed the same
	// commit, which is the signature of a timing race rather than a defect in
	// the test that gets blamed.
	//
	// t.Cleanup is LIFO and t.TempDir registered its removal when homeDir was
	// created — before StartTestGateway registered this Close — so Close runs
	// FIRST. That ordering is what makes this work: remove the tree here, with
	// retries, and t.TempDir's own RemoveAll afterwards finds nothing to race
	// on (RemoveAll on a missing path is a no-op, not an error). A straggler
	// write between attempts is simply deleted by the next one.
	removeHomeWithRetry(g.t, g.homeDir)

	// Surface any boot error that occurred after the gateway became ready.
	if p := g.bootErr.Load(); p != nil && *p != nil {
		if g.t != nil {
			g.t.Errorf("testutil.TestGateway.Close: gateway exited with error: %v", *p)
		}
	}
}

// waitForHomeQuiescent blocks until the ENTIRE homeDir tree produces two
// consecutive identical (path,size,mtime) snapshots `settle` apart, or `budget`
// elapses. Pure read-only; never errors. Used by Close to avoid the
// RemoveAll-vs-late-write race (#265) that surfaces as t.TempDir cleanup
// failing with "directory not empty". Returns after the first settle window
// when nothing is in flight.
func waitForHomeQuiescent(homeDir string, settle, budget time.Duration) {
	if homeDir == "" {
		return
	}
	deadline := time.Now().Add(budget)
	prev := ""
	stableSince := time.Time{}
	for time.Now().Before(deadline) {
		var sb strings.Builder
		_ = filepath.WalkDir(homeDir, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return nil //nolint:nilerr // best-effort read-only scan; ignore transient walk errors
			}
			if d.IsDir() {
				return nil
			}
			if fi, e := d.Info(); e == nil {
				fmt.Fprintf(&sb, "%s:%d:%d;", p, fi.Size(), fi.ModTime().UnixNano())
			}
			return nil
		})
		sig := sb.String()
		if sig == prev {
			if stableSince.IsZero() {
				stableSince = time.Now()
			}
			if time.Since(stableSince) >= settle {
				return
			}
		} else {
			prev = sig
			stableSince = time.Time{}
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// removeHomeWithRetry deletes homeDir, retrying while a late writer keeps
// re-creating entries under it.
//
// It exists because waitForHomeQuiescent cannot close the window it was built
// to close (see Close's comment). Retrying is the honest response: if the tree
// is genuinely quiet the first attempt succeeds and this costs nothing, and if
// a straggler write lands between attempts the next attempt removes it too.
//
// If it still cannot clear the tree it reports the failure LOUDLY, naming the
// paths that survived. The previous safety net gave up SILENTLY on budget
// exhaustion, which is how this surfaced as an unexplained "directory not
// empty" against an innocent test instead of "this writer never stopped".
func removeHomeWithRetry(t *testing.T, homeDir string) {
	if homeDir == "" {
		return
	}
	if t != nil {
		t.Helper()
	}

	const (
		attempts = 10
		pause    = 100 * time.Millisecond
	)

	var lastErr error
	for i := 0; i < attempts; i++ {
		if lastErr = os.RemoveAll(homeDir); lastErr == nil {
			return
		}
		time.Sleep(pause)
	}

	// Still there. Name what survived — that is the writer worth chasing.
	var survivors []string
	_ = filepath.WalkDir(homeDir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // best-effort diagnostic scan
		}
		if !d.IsDir() && len(survivors) < 20 {
			survivors = append(survivors, p)
		}
		return nil
	})
	if t != nil {
		t.Errorf("testutil.TestGateway.Close: could not remove the test home after %d attempts "+
			"(%s): %v\nA writer is still active after RunContext returned — this is a real "+
			"shutdown leak, not a cleanup nuisance. Surviving files: %v",
			attempts, time.Duration(attempts)*pause, lastErr, survivors)
	}
}

// NewRequest builds an *http.Request with the path prefixed to g.URL,
// the Origin header set to g.URL, and (if BearerToken is non-empty) the
// Authorization header set.
func (g *TestGateway) NewRequest(method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequest(method, g.URL+path, body)
	if err != nil {
		return nil, fmt.Errorf("testutil.TestGateway.NewRequest: %w", err)
	}
	req.Header.Set("Origin", g.URL)
	if g.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+g.bearerToken)
	}
	return req, nil
}

// Do sends req via g.HTTPClient. Returns (nil, err) on network error.
func (g *TestGateway) Do(req *http.Request) (*http.Response, error) {
	return g.HTTPClient.Do(req)
}

// SeedCLIToken writes tok to gateway.cli_token in config.json on disk, then
// POSTs /reload and polls until the gateway recognizes the new token.
//
// The POST /reload call is authenticated with the gateway's own bearer
// (Token()) — issues #276/#640 require a Gateway.Users or Gateway.CLIToken
// credential for it, and the token being seeded cannot authorize its own
// installation reload. Boot the gateway with WithSeededAdmin so Token()'s
// bearer is backed by a real gateway.users account; without it (and without
// any other account credential) the reload is refused 401.
//
// Uses the same raw JSON read-modify-write cycle as the gateway's
// safeUpdateConfigJSON (preserves SecureString
// values) but targets the dedicated Gateway.CLIToken slot instead of the
// human-account Gateway.Users list — the CLI's machine-only bearer credential
// is checked as a distinct principal from the human account (see
// pkg/config/cli_token_migration.go).
//
// ctx controls the maximum wait for reload propagation; use a context with a
// reasonable deadline (5–10 s is typical for CI).
func (g *TestGateway) SeedCLIToken(ctx context.Context, tok config.TokenEntry) error {
	cfgPath := g.configPath
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return fmt.Errorf("SeedCLIToken: read config: %w", err)
	}
	var m map[string]any
	if err = json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("SeedCLIToken: unmarshal config: %w", err)
	}

	gwSection, _ := m["gateway"].(map[string]any)
	if gwSection == nil {
		gwSection = map[string]any{}
	}

	tokBytes, err := json.Marshal(tok)
	if err != nil {
		return fmt.Errorf("SeedCLIToken: marshal token: %w", err)
	}
	var tokMap map[string]any
	if err = json.Unmarshal(tokBytes, &tokMap); err != nil {
		return fmt.Errorf("SeedCLIToken: re-unmarshal token: %w", err)
	}
	gwSection["cli_token"] = tokMap
	m["gateway"] = gwSection

	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("SeedCLIToken: marshal config: %w", err)
	}

	tmpPath := cfgPath + ".seedclitoken.tmp"
	if err = os.WriteFile(tmpPath, out, 0o600); err != nil {
		return fmt.Errorf("SeedCLIToken: write tmp config: %w", err)
	}
	if err = os.Rename(tmpPath, cfgPath); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("SeedCLIToken: rename config: %w", err)
	}

	reloadDeadline := time.Now().Add(2 * time.Second)
	var lastStatus int
	for {
		reloadReq, err := http.NewRequestWithContext(ctx, http.MethodPost, g.URL+"/reload", nil)
		if err != nil {
			return fmt.Errorf("SeedCLIToken: build reload request: %w", err)
		}
		reloadReq.Header.Set("Origin", g.URL)
		// Issues #276/#640: /reload requires a bearer the reload authorizer
		// accepts (a Gateway.Users or Gateway.CLIToken credential — not the
		// env fallback, not a session cookie). The CLI token being seeded
		// cannot authenticate its own installation reload (it is not in the
		// in-memory config until this very reload applies), so authenticate
		// with the harness's own bearer, which WithSeededAdmin has backed
		// with a real gateway.users account. Mirrors gw.NewRequest's header
		// behavior for every other authenticated harness request.
		if g.bearerToken != "" {
			reloadReq.Header.Set("Authorization", "Bearer "+g.bearerToken)
		}
		reloadResp, err := g.HTTPClient.Do(reloadReq)
		if err != nil {
			return fmt.Errorf("SeedCLIToken: POST /reload: %w", err)
		}
		_ = reloadResp.Body.Close()
		lastStatus = reloadResp.StatusCode
		if reloadResp.StatusCode == http.StatusOK {
			break
		}
		if reloadResp.StatusCode != http.StatusInternalServerError || time.Now().After(reloadDeadline) {
			return fmt.Errorf("SeedCLIToken: POST /reload returned %d", reloadResp.StatusCode)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf(
				"SeedCLIToken: context canceled during reload retry (last status %d): %w",
				lastStatus, ctx.Err(),
			)
		case <-time.After(50 * time.Millisecond):
		}
	}

	if tok.Hash.IsZero() {
		return nil
	}

	select {
	case <-ctx.Done():
		return fmt.Errorf("SeedCLIToken: context canceled before reload propagated: %w", ctx.Err())
	case <-time.After(300 * time.Millisecond):
	}

	return nil
}

// buildConfig assembles a minimal config.Config from the harness options.
//
// The Providers list is seeded with a single OpenRouter+glm-5v-turbo entry that
// matches the e2e Playwright setup in .github/workflows/pr.yml. The gateway's
// boot path validates `len(cfg.Providers) > 0` (pkg/providers/legacy_provider.go);
// without an entry every test using StartTestGateway fails to boot. Tests that
// make LLM calls hit real OpenRouter (api_key_ref is resolved from the credential
// store / env at boot via credentials.InjectFromConfig).
func buildConfig(hc *harnessConfig, homeDir string, port int) *config.Config {
	cfg := &config.Config{
		Version: 1,
		Gateway: config.GatewayConfig{
			Host:      "127.0.0.1",
			Port:      port,
			HotReload: false,
		},
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:         homeDir,
				DefaultModel: config.DefaultModel{Provider: "openrouter", Model: "z-ai/glm-5v-turbo"},
				MaxTokens:    4096,
			},
		},
		Providers: []*config.ModelConfig{
			{
				Model:     "z-ai/glm-5v-turbo",
				Provider:  "openrouter",
				APIBase:   "https://openrouter.ai/api/v1",
				APIKeyRef: "OPENROUTER_API_KEY",
			},
		},
	}

	// Pin the browser exec path to a nonexistent binary so the gateway's
	// boot-time Preprovision goroutine fails instantly and locally. Without
	// this, every test gateway kicks off a real ~130 MB Chrome-for-Testing
	// download into its t.TempDir() home — and since gateway shutdown does
	// not wait for that detached goroutine, the extraction races TempDir
	// RemoveAll cleanup ("unlinkat ...: directory not empty" — TestIdleHeartbeat
	// on the ci-omnipus worker). ExecPath is an operator override honored
	// as-is (no download fallback), so resolution fails with a stat error:
	// no network, no disk writes, no race. No harness consumer drives real
	// browser tools; a future test that needs them should override this via
	// its own Option.
	cfg.Tools.Browser.ExecPath = filepath.Join(homeDir, "nonexistent-test-chromium")

	// Optional multi-row override (WithProviderRows): the rows replace the
	// default row and the first one becomes the default model.
	if len(hc.providerRows) > 0 {
		cfg.Providers = make([]*config.ModelConfig, 0, len(hc.providerRows))
		for _, r := range hc.providerRows {
			cp := *r
			cfg.Providers = append(cfg.Providers, &cp)
		}
		cfg.Agents.Defaults.DefaultModel = config.DefaultModel{
			Provider: cfg.Providers[0].Provider,
			Model:    cfg.Providers[0].Model,
		}
	}

	// Optional APIBase override (perf tests redirect LLM traffic to a local
	// mock server — see tests/perf/mock_openrouter_test.go).
	if hc.apiBase != "" {
		cfg.Providers[0].APIBase = hc.apiBase
	}
	if hc.apiBase != "" || anyLoopbackAPIBase(cfg.Providers) {
		// ADR-066 D2/D3: the redirected row now points at a loopback
		// httptest server. Until the gateway installs the served catalog
		// (ADR-067 T067-07) the resolver classifies it as a custom row at a
		// local host — `locality: local` — and a local endpoint that
		// reports no context window is REFUSED at turn start
		// (context_window_unknown), never floored. Pin the window the way
		// an operator would for such an endpoint (D2 rung 3, the global
		// default; B-10) so the harness turns run. 128000 mirrors the cloud
		// floor these mocks stood in for before the ladder landed.
		if cfg.Context.DefaultContextWindow == nil {
			pinned := 128000
			cfg.Context.DefaultContextWindow = &pinned
		}
	}

	if len(hc.agents) > 0 {
		cfg.Agents.List = hc.agents
	}

	if hc.sandbox != nil {
		cfg.Sandbox = *hc.sandbox
	} else {
		// Sprint J: default tests to sandbox=off so the harness can boot
		// on kernels where Landlock Apply would otherwise fail closed
		// (FR-J-004) and abort the gateway. Tests that specifically
		// exercise enforce/permissive mode can opt in via an Option that
		// sets hc.sandbox explicitly. Production defaults are unaffected
		// — the CLI defaults to enforce when no config is written.
		cfg.Sandbox.Mode = "off"
	}

	if hc.bearerAuth {
		// Store the raw token so the withAuth middleware accepts it via the
		// Authorization: Bearer header. Dev mode bypass is left false so that
		// auth is actually enforced.
		cfg.Gateway.Token = testBearerToken

		// WithSeededAdmin: write the real gateway.users admin account into the
		// boot config. This is the credential shape the /reload authorizer
		// (issues #276/#640) accepts — a Gateway.Users bearer — so tests that
		// must drive /reload (SeedCLIToken) authenticate that call with it.
		// No password hash: bearer-only account, login is impossible by
		// construction.
		if hc.seededAdmin {
			cfg.Gateway.Users = []config.UserConfig{{
				Username: "admin",
				Tokens: []config.TokenEntry{{
					Hash: hc.adminTokenHash,
				}},
			}}
		}
	} else {
		// Allow unauthenticated access for tests that do not need auth.
		cfg.Gateway.DevModeBypass = true
	}

	// WithCLIToken: the machine-only CLI bearer slot, independent of the
	// auth mode above.
	if hc.cliToken {
		cfg.Gateway.CLIToken = &config.TokenEntry{Hash: hc.cliTokenHash}
	}

	return cfg
}

// anyLoopbackAPIBase reports whether any provider row points at a loopback
// host (a local httptest stub).
func anyLoopbackAPIBase(rows []*config.ModelConfig) bool {
	for _, r := range rows {
		if r == nil || r.APIBase == "" {
			continue
		}
		u, err := url.Parse(r.APIBase)
		if err != nil {
			continue
		}
		host := u.Hostname()
		if host == "localhost" {
			return true
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return true
		}
	}
	return false
}

// seedTestCredentials writes credentials.json into homeDir with an
// OPENROUTER_API_KEY entry encrypted under testMasterKey. The real OpenRouter
// key is taken from env var OPENROUTER_API_KEY when set (dev/CI exercising real
// LLM calls); otherwise a placeholder is stored. Tests that drive an LLM path
// will fail at the OpenRouter API boundary if env was not provided. extra
// entries (WithCredentials) are written afterwards and overwrite a seeded
// name; they never come from the environment.
func seedTestCredentials(homeDir string, extra map[string]string) error {
	masterKey, err := hex.DecodeString(testMasterKey)
	if err != nil {
		return fmt.Errorf("decode testMasterKey: %w", err)
	}

	store := credentials.NewStore(filepath.Join(homeDir, "credentials.json"))
	if err := store.UnlockWithKey(masterKey); err != nil {
		return fmt.Errorf("unlock store: %w", err)
	}
	// Seeding is this helper's whole job; overwrite the key it held for it.
	defer store.Close()

	apiKey := os.Getenv("OPENROUTER_API_KEY")
	if apiKey == "" {
		apiKey = "test-stub-openrouter-key-not-for-real-calls"
	}
	if err := store.Set("OPENROUTER_API_KEY", apiKey); err != nil {
		return fmt.Errorf("set OPENROUTER_API_KEY: %w", err)
	}
	for name, value := range extra {
		if err := store.Set(name, value); err != nil {
			return fmt.Errorf("set %s: %w", name, err)
		}
	}
	return nil
}

// portRaceHint returns a sentence naming the port race when bootErr looks like
// a failed bind, and "" otherwise. Without it a lost-port boot failure reads as
// a generic "gateway failed to boot", which is how this defect stayed
// mis-diagnosed as flakiness: the real cause is that the port written into
// config.json was taken between allocation and bind.
func portRaceHint(port int, bootErr error) string {
	if bootErr == nil {
		return ""
	}
	msg := bootErr.Error()
	if !strings.Contains(msg, "address already in use") &&
		!strings.Contains(msg, "bind") &&
		!strings.Contains(msg, "Only one usage of each socket address") {
		return ""
	}
	return fmt.Sprintf(
		" — THIS IS THE PORT RACE, not a gateway defect: port %d was free when the harness "+
			"drew it from its private window [%d, %d) (verified bindable, listener closed again) "+
			"but something else held it by the time RunContext bound it. Look for a process that "+
			"deliberately bound %d in that window — the kernel never allocates below its ephemeral "+
			"floor, so it cannot be a listen(\":0\") draw or an outbound connection; suspect another "+
			"harness process or a service squatting in the window",
		port, portRangeLo, portRangeHi, port,
	)
}

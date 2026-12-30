package clicredentialss1_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/programs"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
	"github.com/elicify-ai/omnipus/tests/testutil/programstore"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

func buildActualCLI(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	bin := filepath.Join(t.TempDir(), "omnipus-s1-cli")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	args := []string{"build", "-tags", "goolm,stdjson", "-o", bin, "./tests/fixtures/cli-credentials-s1/cligateway"}
	var cmd *exec.Cmd
	if _, err := exec.LookPath("heavy"); err == nil {
		cmd = exec.Command("heavy", append([]string{"--local", "go"}, args...)...)
	} else if os.Getenv("CI") == "true" {
		cmd = exec.Command("go", args...)
	} else {
		t.Fatal("local actual-CLI fixture build requires the shared heavy runner")
	}
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	t.Logf("actual app.Main test build (no production overlay): %q", cmd.Args)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "fixture compiler failure is not behavior RED: %s", output)
	return bin
}

// cliRun owns a real process and caches its wait result. Cleanup may join again
// without consuming a one-shot result channel or racing an output buffer.
type cliRun struct {
	cmd    *exec.Cmd
	output bytes.Buffer
	done   chan struct{}
	err    error
}

func startActualCLI(t *testing.T, bin string, env []string, args ...string) *cliRun {
	t.Helper()
	r := &cliRun{cmd: exec.Command(bin, args...), done: make(chan struct{})}
	r.cmd.Env = env
	r.cmd.Stdout, r.cmd.Stderr = &r.output, &r.output
	require.NoError(t, r.cmd.Start())
	go func() { r.err = r.cmd.Wait(); close(r.done) }()
	t.Cleanup(func() {
		select {
		case <-r.done:
			return
		default:
		}
		_ = r.cmd.Process.Signal(os.Interrupt)
		select {
		case <-r.done:
		case <-time.After(15 * time.Second):
			_ = r.cmd.Process.Kill()
			select {
			case <-r.done:
			case <-time.After(5 * time.Second):
				t.Error("actual CLI/gateway child did not join after kill")
			}
		}
	})
	return r
}

func (r *cliRun) wait(t *testing.T) error {
	t.Helper()
	select {
	case <-r.done:
		t.Logf("actual CLI exit=%d", r.cmd.ProcessState.ExitCode())
		return r.err
	case <-time.After(12 * time.Second):
		t.Fatal("actual CLI did not return within the fixture join budget")
		return nil
	}
}

type realGatewayFixture struct {
	home, bin, base, starts string
	observe                 string
	env                     []string
	client                  *http.Client
	store                   *credentials.Store
	canary                  string
}

func isolatedCLIEnv(home, bin, toolDir, scratch string) []string {
	var env []string
	for _, name := range []string{"PATH", "SYSTEMROOT", "WINDIR", "PATHEXT", "COMSPEC", "GOMAXPROCS", "GOMEMLIMIT"} {
		if value, exists := os.LookupEnv(name); exists && name != "PATH" {
			env = append(env, name+"="+value)
		}
	}
	// No real provider key, one-shot master-key source, or real user home is
	// inherited by the actual CLI/gateway process. Its temporary folder is the
	// scratch folder inside the data folder, never the host's (see the fake gh
	// note in newRealGatewayFixture).
	return append(env, "HOME="+home, "USERPROFILE="+home, config.EnvHome+"="+home,
		"TMPDIR="+scratch, "TMP="+scratch, "TEMP="+scratch,
		"PATH="+toolDir+string(os.PathListSeparator)+filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"),
		credentials.EnvMasterKey+"="+hex.EncodeToString(bytes.Repeat([]byte{0x52}, 32)), "OMNIPUS_BEARER_TOKEN=")
}

// realGatewayPortDraw picks a currently-free loopback port the way the fixture
// always did: bind :0, read the kernel's choice, close. The number is a hint,
// never a reservation — between this close and the gateway's own bind another
// server can take the port, which is exactly the race the ready proof and the
// retry in newRealGatewayFixture exist for. A package var only so the
// foreign-server row can pin the first draw to an occupied port; nothing else
// may reassign it.
var realGatewayPortDraw = func(t *testing.T) int {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	tcpAddr, isTCP := listener.Addr().(*net.TCPAddr)
	require.True(t, isTCP, "the loopback listener reports a TCP address")
	port := tcpAddr.Port
	require.NoError(t, listener.Close())
	return port
}

// realGatewayMaxPorts bounds how many fresh ports one fixture tries. Only a
// lost bind earns a new port; anything else is red on the first attempt.
const realGatewayMaxPorts = 3

func newRealGatewayFixture(t *testing.T, bin string) *realGatewayFixture {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("s1-real-person-password"), bcrypt.DefaultCost)
	require.NoError(t, err)
	body, err := os.ReadFile(bin)
	require.NoError(t, err)
	// S-08 / FR-005: the account check does not run a program that lies in a
	// folder agents can write to. That covers the Omnipus data folder (home) and
	// the per-user temporary folder, which the product treats as agent-writable
	// on every host where it is not the shared /tmp
	// (pkg/thirdpartycli/executor_settings.go::runtimeTempRoots). The fake gh
	// therefore lives in its own folder outside the data folder, made here, and
	// the gateway's temporary folder is moved inside the data folder
	// (isolatedCLIEnv): the fake is outside both on any host. The fake writes its
	// gh-starts record next to itself (cligateway/main.go), so that record lives
	// in the same folder.
	toolDir := t.TempDir()
	fake := filepath.Join(toolDir, "gh")
	if runtime.GOOS == "windows" {
		fake += ".exe"
	}
	require.NoError(t, os.WriteFile(fake, body, 0700))
	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	f := &realGatewayFixture{starts: filepath.Join(toolDir, "gh-starts")}
	f.client = &http.Client{Jar: jar, Timeout: 10 * time.Second}
	f.observe = t.TempDir()
	for attempt := 1; ; attempt++ {
		port := realGatewayPortDraw(t)
		f.home, f.bin, f.env = realGatewayAttemptHome(t, bin, body, hash, toolDir, port)
		f.base = fmt.Sprintf("http://127.0.0.1:%d", port)
		gatewayEnv := append(append([]string(nil), f.env...), "S1_CLI_OBSERVE_DIR="+f.observe)
		gateway := startActualCLI(t, f.bin, gatewayEnv, "gateway", "--allow-empty", "--sandbox", "off")
		started := time.Now()
		if f.awaitOwnGateway(t, gateway) {
			break
		}
		// The gateway ended by itself on a lost bind: the port was taken. Only
		// that earns a fresh port with a fresh home — the old process has
		// already ended, so nothing of the attempt is still running.
		if attempt == realGatewayMaxPorts {
			t.Fatalf("actual gateway lost its port %d times in a row (last port %d): the test gateway must hold its own port, refusing another draw", realGatewayMaxPorts, port)
		}
		t.Logf("actual gateway port %d was taken (attempt %d/%d, %s from start to bind loss) — retrying with a fresh port and a fresh home",
			port, attempt, realGatewayMaxPorts, time.Since(started).Round(time.Millisecond))
	}
	w := f.call(t, http.MethodPost, "/api/v1/auth/login", gen.LoginRequest{Username: "s1-real-person", Password: "s1-real-person-password"})
	require.Equal(t, http.StatusOK, w.status, "%s", w.body)
	w = f.call(t, http.MethodPut, "/api/v1/programs/github/credential", gen.ProgramCredentialRequest{Value: "tok_valid_12345"})
	require.Equal(t, http.StatusOK, w.status, "%s", w.body)
	f.awaitConnected(t, 1, "octocat")
	f.store = credentials.NewStore(filepath.Join(f.home, "credentials.json"))
	require.NoError(t, f.store.UnlockWithKey(bytes.Repeat([]byte{0x52}, 32)))
	t.Cleanup(f.store.Close)
	f.canary = programstore.SeedCanary(t, f.store)
	// Preserve a real historical program-card receipt through both writers,
	// not just an empty receipt map. A second program entry supplies that
	// receipt so the spec's GitHub Given remains connected at generation 1.
	// Commit through the program boundary before contention, never via Set.
	receipt := &credentials.CardReceipt{RequestID: "s136-program-receipt", SessionID: "s136-program-session", References: []string{programs.TokenReference("fly")}, SubmittedAt: time.Now().UTC()}
	_, err = programs.CommitCardToken(f.store, "fly", "fly_fixture_token_123", receipt)
	require.NoError(t, err)
	require.Positive(t, f.checkStarts(t), "actual gh-start instrument must first observe a real connected check")
	return f
}

// realGatewayAttemptHome prepares one fresh data folder for one gateway
// attempt: the config naming this attempt's port, the isolated binary copy
// and the scratch folder inside the home. Every attempt starts from a fresh
// home, so nothing a failed attempt wrote can leak into the next one.
func realGatewayAttemptHome(t *testing.T, bin string, body, hash []byte, toolDir string, port int) (string, string, []string) {
	t.Helper()
	home := t.TempDir()
	cfg := &config.Config{Version: 1, Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: port,
		Users: []config.UserConfig{{Username: "s1-real-person", PasswordHash: string(hash)}}}}
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Sandbox.Mode = "off"
	require.NoError(t, cfgfile.Save(filepath.Join(home, "config.json"), cfg))
	localBinDir := filepath.Join(home, "bin")
	require.NoError(t, os.MkdirAll(localBinDir, 0700))
	localBin := filepath.Join(localBinDir, filepath.Base(bin))
	require.NoError(t, os.WriteFile(localBin, body, 0700))
	scratch := filepath.Join(home, "tmp")
	require.NoError(t, os.MkdirAll(scratch, 0700))
	return home, localBin, isolatedCLIEnv(home, localBin, toolDir, scratch)
}

// awaitOwnGateway polls /health until the answer provably comes from the
// process just started: status 200 AND the JSON pid field equal to the
// child's process number. Any other 200 — another pid, no pid, no JSON — is a
// foreign server holding the port and is never accepted as ready: no login
// and no key may leave the fixture before this proof. Returns false only when
// the gateway ended by itself on a lost bind, the one outcome that earns a
// fresh port; every other early end is red at once with the gateway's output.
func (f *realGatewayFixture) awaitOwnGateway(t *testing.T, gateway *cliRun) bool {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		pid, answered := realGatewayHealthPid(f.client, f.base)
		if answered && pid == gateway.cmd.Process.Pid {
			return true
		}
		select {
		case <-gateway.done:
			output := gateway.output.String()
			if realGatewayBindLoss(f.home, output) {
				return false
			}
			t.Fatalf("actual gateway boot ended (setup, not behavior RED): %v\n%s", gateway.err, output)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("actual gateway did not accept HTTP within the fixture startup budget")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// realGatewayHealthPid GETs base+/health once and returns the pid field of a
// 200 JSON answer. answered=false covers every other shape — no connection, a
// non-200 status, no JSON, no pid — each means "not proven ours", so the
// caller keeps polling. pkg/health/server.go::healthHandler answers
// os.Getpid() of the answering process, in the degraded answer too.
func realGatewayHealthPid(client *http.Client, base string) (pid int, answered bool) {
	response, err := client.Get(base + "/health")
	if err != nil {
		return 0, false
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return 0, false
	}
	var body struct {
		Pid int `json:"pid"`
	}
	if decodeErr := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&body); decodeErr != nil {
		return 0, false
	}
	return body.Pid, true
}

// realGatewayBindLoss reports whether the ended gateway lost its listener
// bind — the one boot end that earns a fresh port. The proof is the bind
// failure chain "bind shared HTTP server at ..."
// (pkg/channels/manager.go): runMain prints it to os.Stderr, which
// logger.InitPanic has already moved into the home's panic log, so the panic
// log is read beside the captured output. Anything else is not a lost port.
func realGatewayBindLoss(home, output string) bool {
	evidence := output
	if raw, err := os.ReadFile(filepath.Join(home, "logs", "gateway_panic.log")); err == nil {
		evidence += "\n" + string(raw)
	}
	return strings.Contains(evidence, "bind shared HTTP server")
}

// Test transport result, not a parallel gateway wire carrier.
type actualHTTPResult struct {
	status int
	body   []byte
}

func (f *realGatewayFixture) call(t *testing.T, method, path string, payload any) actualHTTPResult {
	t.Helper()
	result, err := f.do(method, path, payload)
	require.NoError(t, err)
	return result
}

func (f *realGatewayFixture) do(method, path string, payload any) (actualHTTPResult, error) {
	var body []byte
	var err error
	if payload != nil {
		body, err = json.Marshal(payload)
		if err != nil {
			return actualHTTPResult{}, err
		}
	}
	request, err := http.NewRequest(method, f.base+path, bytes.NewReader(body))
	if err != nil {
		return actualHTTPResult{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", f.base)
	base, err := url.Parse(f.base)
	if err != nil {
		return actualHTTPResult{}, err
	}
	for _, cookie := range f.client.Jar.Cookies(base) {
		if cookie.Name == middleware.CSRFCookieName || cookie.Name == middleware.CSRFCookieNameHTTP {
			request.Header.Set(middleware.CSRFHeaderName, cookie.Value)
		}
	}
	response, err := f.client.Do(request)
	if err != nil {
		return actualHTTPResult{}, err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	return actualHTTPResult{status: response.StatusCode, body: raw}, err
}

func (f *realGatewayFixture) entry(t *testing.T) gen.ProgramEntry {
	t.Helper()
	w := f.call(t, http.MethodGet, "/api/v1/programs", nil)
	require.Equal(t, http.StatusOK, w.status, "%s", w.body)
	var list gen.ProgramList
	require.NoError(t, json.Unmarshal(w.body, &list))
	for _, entry := range list.Entries {
		if entry.Id == "github" {
			// The generated collection member is anonymous. Decode it into
			// the generated entry carrier, never a handwritten wire type.
			raw, err := json.Marshal(entry)
			require.NoError(t, err)
			var out gen.ProgramEntry
			require.NoError(t, json.Unmarshal(raw, &out))
			return out
		}
	}
	t.Fatal("actual Programs collection omitted the shipped GitHub preset")
	return gen.ProgramEntry{}
}

func (f *realGatewayFixture) awaitConnected(t *testing.T, generation int64, label string) {
	t.Helper()
	require.Eventually(t, func() bool { return f.entry(t).Connection.State != "checking" }, 25*time.Second, 20*time.Millisecond)
	entry := f.entry(t)
	require.Equal(t, "connected", string(entry.Connection.State))
	require.EqualValues(t, generation, entry.Connection.Generation)
	require.NotNil(t, entry.Connection.AccountLabel)
	require.Equal(t, label, *entry.Connection.AccountLabel)
}

func (f *realGatewayFixture) checkStarts(t *testing.T) int {
	t.Helper()
	raw, err := os.ReadFile(f.starts)
	require.NoError(t, err, "a missing check-start file is not zero observed starts")
	return len(strings.Fields(string(raw)))
}

func (f *realGatewayFixture) clearAdmission(t *testing.T) {
	t.Helper()
	for _, stage := range []string{"admission", "after-read"} {
		err := os.Remove(filepath.Join(f.observe, stage))
		if !os.IsNotExist(err) {
			require.NoError(t, err)
		}
	}
}

func (f *realGatewayFixture) awaitAdmission(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { _, err := os.Stat(filepath.Join(f.observe, "admission")); return err == nil }, 5*time.Second, 5*time.Millisecond,
		"the actual gateway request must reach store admission before timing a held request; a merely scheduled goroutine is not evidence")
}

func startHeldCLI(t *testing.T, f *realGatewayFixture) (*cliRun, func()) {
	t.Helper()
	dir := t.TempDir()
	env := append(append([]string(nil), f.env...), "S1_CLI_OBSERVE_DIR="+dir, "S1_CLI_HOLD=true")
	cli := startActualCLI(t, f.bin, env, "credentials", "set", "OTHER", "y")
	require.Eventually(t, func() bool { _, err := os.Stat(filepath.Join(dir, "after-read")); return err == nil }, 5*time.Second, 5*time.Millisecond,
		"the ACTUAL CLI must reach the inside-read transaction barrier")
	return cli, func() { require.NoError(t, os.WriteFile(filepath.Join(dir, "release"), []byte("release"), 0600)) }
}

// TestRealGatewayFixtureMovesOffAForeignHeldPort pins the port-race defence of
// newRealGatewayFixture: the first drawn port is already held by a foreign
// server that answers 200 with its own pid on every path — the shape of the
// three lost-port reds of 27, 28 and 30 Dec, where another test server won
// the port between the fixture's probe close and the gateway's bind and the
// fixture signed in at the stranger. The fixture must not accept that 200 (a
// bare status is not proof), must start its gateway on a fresh port with a
// fresh home, and must work there; the foreign server may see /health probes
// and nothing else — no login, no key.
func TestRealGatewayFixtureMovesOffAForeignHeldPort(t *testing.T) {
	foreign := newForeignHealthServer(t)
	realDraw := realGatewayPortDraw
	draws := 0
	realGatewayPortDraw = func(tb *testing.T) int {
		draws++
		if draws == 1 {
			return foreign.port
		}
		return realDraw(tb)
	}
	t.Cleanup(func() { realGatewayPortDraw = realDraw })

	f := newRealGatewayFixture(t, buildActualCLI(t))

	require.NotEqual(t, foreign.base, f.base, "the fixture must leave the foreign-held port")
	require.GreaterOrEqual(t, draws, 2, "the fixture must have drawn a fresh port after the occupied one")
	requests := foreign.requests()
	require.NotEmpty(t, requests, "instrument: the fixture must have probed the foreign server before moving on")
	for _, request := range requests {
		require.Equal(t, "GET /health", request, "only /health probes may reach the foreign server — no login, no key")
	}
}

// foreignHealthServer is a real second HTTP server that answers every request
// 200 with the test process's pid in the JSON shape /health uses —
// indistinguishable from a healthy gateway for a probe that checks only the
// status, but never the pid of the gateway the fixture started. It records
// every request line so the row can prove that nothing but /health arrived.
type foreignHealthServer struct {
	base string
	port int
	mu   sync.Mutex
	seen []string
}

func newForeignHealthServer(t *testing.T) *foreignHealthServer {
	t.Helper()
	server := &foreignHealthServer{}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	tcpAddr, isTCP := listener.Addr().(*net.TCPAddr)
	require.True(t, isTCP, "the loopback listener reports a TCP address")
	server.port = tcpAddr.Port
	server.base = fmt.Sprintf("http://127.0.0.1:%d", server.port)
	answer := []byte(fmt.Sprintf(`{"status":"ok","pid":%d}`, os.Getpid()))
	httpServer := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.mu.Lock()
		server.seen = append(server.seen, r.Method+" "+r.URL.Path)
		server.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(answer)
	})}
	go func() { _ = httpServer.Serve(listener) }()
	t.Cleanup(func() {
		_ = httpServer.Close()
		for _, request := range server.requests() {
			t.Logf("foreign server saw: %s", request)
		}
	})
	return server
}

func (s *foreignHealthServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

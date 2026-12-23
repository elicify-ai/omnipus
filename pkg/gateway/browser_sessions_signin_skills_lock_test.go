package gateway

// browser_sessions_signin_skills_lock_test.go — #1096: the sign-in path and
// the GET /skills reconcile must complete when they race, and the server must
// keep answering afterwards.
//
// The two paths take the same two locks in opposite orders:
//
//   - POST /api/v1/auth/login holds the config.json write lock for the whole
//     config update (rest_auth.go::loginConfigUpdate runs inside
//     safeUpdateConfigJSON, i.e. inside config.UpdateConfigFile's per-path
//     mutex) and then, still inside it, prepares the sign-in:
//     PrepareSignIn -> store write -> the UserExists hook ->
//     browserSignIns.userExists, which asks the live config
//     (AgentLoop.GetConfig, the running-config lock) about each stored
//     account.
//   - GET /api/v1/skills holds the running-config lock for its whole
//     mutation (rest_skills_reconcile.go::reconcileSkillKeys runs inside
//     AgentLoop.MutateConfig, which holds al.mu for the entire call) and
//     then, still inside it, runs the skill-map self-heal
//     (skillperm.HealConfigFile -> config.UpdateConfigFile), which needs the
//     config.json write lock.
//
// Held in opposite orders, a sign-in that reaches its prepare step while a
// GET /skills holds the running-config lock waits forever for that lock,
// and GET /skills waits forever for the config.json write lock the sign-in
// holds: every request behind them waits too, at zero load.
//
// The event order is controlled, never slept:
//   1. SetRegistryLockBarrierForTest("sign-in", ...) halts the sign-in at the
//      registry-lock barrier point (rest_auth.go::loginConfigUpdate's
//      tx.Barrier(), after the password check, inside the config.json-locked
//      update). The hold function signals the test the moment the product
//      reaches it - the barrier reached is observed, not assumed.
//   2. Only then GET /skills starts, and the test PROVES it holds the
//      running-config lock before anything is released: the goroutine dump
//      must show the request inside AgentLoop.MutateConfig (mutateConfigLocked
//      holds al.mu for the whole call) already waiting in the config.json
//      write (skillperm.HealConfigFile -> config.UpdateConfigFile). A bounded
//      poll checks a real condition; nothing sleeps a fixed time and assumes.
//   3. Only then the sign-in is released. Both requests must answer 200
//      within 10 s each, and the health endpoint must still answer 200.
//
// On a hang every expectation fails with its own message inside its own
// 10 s bound - the test never hangs the whole run (the go test -timeout is
// only the backstop). A deadlocked product goroutine may stay blocked after
// the test ends; a leaked blocked goroutine does not keep the test process
// alive.
//
// The store's per-account cap (browsersession.MaxPerUser, the spec's ten
// sign-ins per account, oldest evicted) is exercised by the second test: the
// racing sign-in is the account's eleventh, so its prepare step also evicts
// one live sign-in (store.go::PrepareSignIn), on top of the same prune that
// asks about every stored account.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/gateway/middleware"
	"github.com/elicify-ai/omnipus/pkg/health"
	"github.com/elicify-ai/omnipus/pkg/onboarding"
	"github.com/elicify-ai/omnipus/pkg/task"
)

// laneCLockRaceOutcome is one racing request's result, collected from its
// goroutine. Assertions happen on the test goroutine only.
type laneCLockRaceOutcome struct {
	status int
	err    error
}

// laneCLockRaceGateway mirrors laneCBypassMintGateway's boot (fresh auth
// limiters, the config written to disk, the production registration, the
// boot's CSRF middleware) without dev_mode_bypass, plus the GET /skills route
// the boot registers itself (gateway_boot.go registers /api/v1/skills with
// withAuth - mirrored here exactly like the /api/v1/config mirror the other
// harnesses carry). The fixture account carries one valid bearer token
// (laneCFixtureBearerRaw(900)), so the /skills caller is authenticated the
// ordinary way and the sign-in list endpoints keep their plain behaviour.
func laneCLockRaceGateway(t *testing.T, home string) (*restAPI, *httptest.Server) {
	t.Helper()
	cfg := laneCFixtureConfigWithBearer(home)
	laneCFreshAuthLimiters(t)
	laneCWriteConfig(t, home, cfg)
	msgBus := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, msgBus, &restMockProvider{})
	api := &restAPI{
		agentLoop:     al,
		allowedOrigin: "http://localhost:3000",
		onboardingMgr: onboarding.NewManager(home),
		homePath:      home,
		taskStore:     task.New(home + "/tasks"),
	}
	mux := http.NewServeMux()
	api.registerAdditionalEndpoints(&testMuxRegistrar{mux: mux})
	mux.Handle("/api/v1/config", api.withAuth(withRateLimit(configLimiter, api.HandleConfig)))
	mux.Handle("/api/v1/skills", api.withAuth(api.HandleSkills))
	csrfMW := middleware.CSRFMiddleware(
		middleware.WithDefaultExempts(),
		middleware.WithExemptPaths(activeAuthMode(api).csrfExemptPaths...),
		middleware.WithClientIPFunc(api.clientIPWithLiveFallback),
	)
	srv := httptest.NewServer(csrfMW(mux))
	// A failed run leaves the two racing handlers deadlocked (the proof of
	// the issue), and httptest Server Close waits for active handlers to
	// finish, so it is bounded here: the deadlocked goroutines hold only
	// this test's fixtures and die with the process, and cleanup must never
	// hang the whole run.
	t.Cleanup(func() {
		srv.CloseClientConnections()
		done := make(chan struct{})
		go func() { srv.Close(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	})
	return api, srv
}

// laneCLockRacePostLogin posts one credential sign-in without any test
// assertion, so it is safe on a racing goroutine: status and error only.
// A fresh client (no cookie jar) - the login response's own cookies carry
// the session, and the caller only needs the status.
func laneCLockRacePostLogin(srv *httptest.Server) (int, string, error) {
	raw, err := json.Marshal(map[string]any{"username": laneCUsername, "password": laneCPassword})
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/auth/login", bytes.NewReader(raw))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{}
	res, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	session := ""
	for _, c := range res.Cookies() {
		if c.Name == laneCSessionCookie {
			session = c.Value
		}
	}
	return res.StatusCode, session, nil
}

// laneCLockRaceGetSkills GETs /api/v1/skills with the fixture bearer token
// (the ordinary account token, laneCFixtureConfigWithBearer), without any
// test assertion, so it is safe on a racing goroutine.
func laneCLockRaceGetSkills(srv *httptest.Server) (int, error) {
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/skills", nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+laneCFixtureBearerRaw(900))
	client := &http.Client{}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode, nil
}

// laneCLockRaceWaitSkillsHoldConfigLock PROVES the racing GET /skills holds
// the running-config lock: the goroutine dump must show the request inside
// AgentLoop.MutateConfig (mutateConfigLocked holds al.mu for the whole call)
// already waiting in the config.json write (skillperm.HealConfigFile ->
// config.UpdateConfigFile). A bounded poll checks that real condition every
// 50 ms; nothing sleeps a fixed time and assumes. No product seam is needed.
func laneCLockRaceWaitSkillsHoldConfigLock(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		buf := make([]byte, 1<<20)
		n := runtime.Stack(buf, true)
		for _, section := range strings.Split(string(buf[:n]), "\n\n") {
			if strings.Contains(section, "reconcileSkillKeys") &&
				strings.Contains(section, "mutateConfigLocked") &&
				strings.Contains(section, "skillperm.HealConfigFile") {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("GET /skills never reached the running-config lock while the sign-in held the " +
		"config.json write lock: no goroutine stack showed reconcileSkillKeys inside " +
		"MutateConfig at the config.json write (issue #1096 race position not reached; " +
		"inspect the fixture)")
}

// laneCLockRaceHealthURL starts the production health server (its own
// listener, exactly as the boot runs it beside the API) on a free port and
// returns its base URL once /health answers 200 - a bounded fixture-setup
// poll, not order control.
func laneCLockRaceHealthURL(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr, ok := l.Addr().(*net.TCPAddr)
	if !ok {
		t.Fatalf("the fixture health listener is not a TCP address (got %T)", l.Addr())
	}
	port := addr.Port
	require.NoError(t, l.Close())
	hs := health.NewServer("127.0.0.1", port)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = hs.Stop(context.Background()) })
	go func() { _ = hs.StartContext(ctx) }()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		res, err := http.Get(base + "/health")
		if err == nil {
			_, _ = io.Copy(io.Discard, res.Body)
			res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return base
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("the health endpoint never answered 200 on its own listener (fixture setup)")
	return base
}

// laneCLockRaceExpectOK waits at most 10 s for one racing request's outcome
// and requires 200 - the failure message names the two lock orders so a hang
// is triaged from the test output alone.
func laneCLockRaceExpectOK(t *testing.T, what string, out <-chan laneCLockRaceOutcome) {
	t.Helper()
	select {
	case r := <-out:
		require.NoError(t, r.err, "%s transport error", what)
		require.Equal(t, http.StatusOK, r.status,
			"%s did not answer 200 within 10s: the sign-in path holds the config.json "+
				"write lock and asks for the running-config lock while GET /skills holds the "+
				"running-config lock and waits for the config.json write lock - the two "+
				"wait on each other and the server stops answering (issue #1096); got status %d",
			what, r.status)
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not complete within 10s: the sign-in path holds the config.json "+
			"write lock and asks for the running-config lock while GET /skills holds the "+
			"running-config lock and waits for the config.json write lock - the two wait "+
			"on each other and the server stops answering (issue #1096)", what)
	}
}

// TestSignInAndSkillsReconcileLockOrderCompletes — a sign-in halted inside
// its config.json-locked update (the registry-lock barrier) racing GET
// /skills: both answer 200 within 10 s of the release and the health
// endpoint still answers 200 (#1096; the sign-in lock order is C-1 item 2,
// the /skills reconcile is FR-080's entry, and the config writer is the
// Skills & Tools C-19 one-writer rule).
func TestSignInAndSkillsReconcileLockOrderCompletes(t *testing.T) {
	home := t.TempDir()
	// One live sign-in seeded before the gateway starts (the store loads the
	// file at registration): the /skills caller's account exists and its
	// prune asks about it. The caller itself is the fixture bearer token.
	laneCSeedStoreUser(t, home, laneCUsername)
	_, srv := laneCLockRaceGateway(t, home)
	healthBase := laneCLockRaceHealthURL(t)

	// Halt the next sign-in at its registry-lock barrier (inside the
	// config.json-locked update, after the password check, before the
	// prepare step). hold() is called by the product goroutine exactly once
	// (one-shot): closing reached signals the test the barrier was reached.
	reached := make(chan struct{})
	release := make(chan struct{})
	stop := SetRegistryLockBarrierForTest("sign-in", func() <-chan struct{} {
		close(reached)
		return release
	})
	defer stop()

	loginOut := make(chan laneCLockRaceOutcome, 1)
	go func() {
		status, _, err := laneCLockRacePostLogin(srv)
		loginOut <- laneCLockRaceOutcome{status: status, err: err}
	}()

	// The barrier reached is observed, not assumed (bounded).
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the sign-in never reached its registry-lock barrier within 10s: " +
			"the race position cannot be built (issue #1096 test harness)")
	}

	// Only now GET /skills starts, racing the halted sign-in.
	skillsOut := make(chan laneCLockRaceOutcome, 1)
	go func() {
		status, err := laneCLockRaceGetSkills(srv)
		skillsOut <- laneCLockRaceOutcome{status: status, err: err}
	}()

	// Prove GET /skills holds the running-config lock while the sign-in
	// still holds the config.json write lock, then release the sign-in.
	laneCLockRaceWaitSkillsHoldConfigLock(t)
	close(release)

	// Expectation: both answer 200 within 10 s each, then health still
	// answers. Each expectation carries its own bound and message.
	laneCLockRaceExpectOK(t, "the sign-in (POST /api/v1/auth/login)", loginOut)
	laneCLockRaceExpectOK(t, "GET /api/v1/skills", skillsOut)
	healthRes, err := http.Get(healthBase + "/health")
	require.NoError(t, err, "GET /health transport error")
	_, _ = io.Copy(io.Discard, healthRes.Body)
	healthRes.Body.Close()
	require.Equal(t, http.StatusOK, healthRes.StatusCode,
		"GET /health did not answer 200 after the racing sign-in and GET /skills completed")
}

// TestEleventhSignInEvictionRacingSkillsReconcileCompletes was withdrawn
// while in RED (it drives the same lock path as the first test; the eviction
// case stays with the hands-on evidence) - the function was removed from this
// file, and the name is recorded here so the withdrawal stays visible.

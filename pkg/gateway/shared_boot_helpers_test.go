package gateway

// Start and REST-call helpers shared by kept tests of the Skills & Tools redesign
// (#1963).
//
// They used to be defined at the head of test 68's file (upgrade_no_state_red_test.go),
// which went away with the built start-up upgrade path (founder decision Q39 A,
// 2026-11-30, the greenfield rule: no install has an old-shape file any more, so
// nothing converts it, and test 68 is withdrawn in the frozen spec). The bodies
// are unchanged and so are the names; only the file moved, so the kept callers
// read as before:
//
//	nsServer, nsServerCommand      the MCP server name and the command no start can spawn
//	nsAlphaID, nsBetaID            the ids of the two installed skills of the user content
//	nsSeedUserContent              a data folder holding only user content
//	nsStart, nsLogs, nsBoot,       one real start of a data folder up to the agent loop,
//	nsBootWith, nsGuardProcess     its log, and the process-wide guards a start needs
//	nsCall, nsPatch, nsGet         a request through a real handler, PATCH and GET of
//	                               /security/permissions
//
// Two helpers of that file are not moved because no kept test uses them any
// more: nsProjectKey and nsAddServer.
//
// Nothing here computes an expected product value; each helper only starts,
// calls or reads.

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/gateway/ctxkey"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

const (
	nsServer = "github"
	// nsServerCommand is installed nowhere, so no start can spawn a child.
	nsServerCommand = "omnipus-nostate-no-such-server"
	nsAlphaID       = "aaaaaaaa-0000-4000-8000-00000000000a"
	nsBetaID        = "bbbbbbbb-0000-4000-8000-00000000000b"
)

// nsSeedUserContent creates a data folder holding only user content: the
// installed skills alpha and beta and workspace W1 with a mounted project
// folder holding the project skill notes (Mia in its core team). The names
// are not built-in skill names.
func nsSeedUserContent(t *testing.T) *upgradefix.Home {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(config.EnvHome, dir)
	h := &upgradefix.Home{Dir: dir}
	h.InstallSkill(t, "alpha", nsAlphaID)
	h.InstallSkill(t, "beta", nsBetaID)
	h.SeedWorkspaceW1(t)
	return h
}

// nsLogs collects a start's log lines. The boot writers log while the test
// runs, so reads and writes are serialized.
type nsLogs struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *nsLogs) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *nsLogs) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// nsStart is one real start of a data folder: the run context the gateway
// builds up to the agent loop, the REST view of it and the start's log.
type nsStart struct {
	rc   *runContextWithOptions
	api  *restAPI // the real handlers on the real agent loop (a partial gateway: no reload pipeline)
	logs *nsLogs
	stop func() // ends the start the way a process exit would; runs once, and again at cleanup
}

// nsBoot runs the real start of a data folder up to the agent loop, like the
// gateway does (logging and data model, then config, credentials, roster and
// skill permissions, then the agent loop), with a mock model transport.
func nsBoot(t *testing.T, home string) *nsStart {
	t.Helper()
	return nsBootWith(t, home, &restMockProvider{})
}

// nsBootWith is nsBoot with the model transport chosen by the caller.
func nsBootWith(t *testing.T, home string, model providers.LLMProvider) *nsStart {
	t.Helper()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	t.Setenv("OMNIPUS_MASTER_KEY", strings.Repeat("0", 64)) // synthetic fixture only
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // no HTTP server; optional provisioning gets the cancellation (as crashBoot does)
	rc := &runContextWithOptions{ctx: ctx, homePath: home, configPath: filepath.Join(home, "config.json"), allowEmptyStartup: true}
	st := &nsStart{rc: rc, logs: &nsLogs{}}
	var once sync.Once
	st.stop = func() {
		once.Do(func() {
			stopCtx, stopCancel := context.WithTimeout(context.Background(), bootBackgroundStopTimeout)
			defer stopCancel()
			rc.stopBootBackgroundWriters(stopCtx)
			requireBootWritersJoined(t, rc.bootBackgroundDone)
			if rc.liveLimits != nil {
				agent.SetLiveWindowLookup(nil)
				rc.liveLimits.Close()
			}
			if rc.agentLoop != nil {
				rc.agentLoop.Close()
			}
			if rc.credStore != nil {
				rc.credStore.Close()
			}
			logger.DisableFileLogging()
		})
	}
	t.Cleanup(st.stop)
	if err := bootLoggingAndDataModel(home); err != nil {
		t.Fatalf("the start: logging and data model failed: %v", err)
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(st.logs, nil)))
	if err, stopped := rc.loadConfigAndProvider(); err != nil || stopped {
		t.Fatalf("the start: config, credentials, roster and skill permissions failed (stopped=%v): %v\nstart log:\n%s", stopped, err, st.logs)
	}
	rc.cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: "test-model"} // in memory only
	rc.provider = model
	if err, stopped := rc.initializeAgentLoop(); err != nil || stopped {
		t.Fatalf("the start: agent loop failed (stopped=%v): %v\nstart log:\n%s", stopped, err, st.logs)
	}
	st.api = &restAPI{agentLoop: rc.agentLoop, homePath: home}
	return st
}

// nsGuardProcess forbids the network and restores the log default at the end
// of the test; both are process-wide.
func nsGuardProcess(t *testing.T) {
	t.Helper()
	oldTransport := http.DefaultTransport
	http.DefaultTransport = bootDownloadTransport(func(r *http.Request) (*http.Response, error) {
		return nil, errors.New("a start instrument forbids network: " + r.URL.Host)
	})
	t.Cleanup(func() { http.DefaultTransport = oldTransport })
	oldLogger := slog.Default()
	t.Cleanup(func() { slog.SetDefault(oldLogger) })
}

func nsCall(handler func(http.ResponseWriter, *http.Request), method, target, body string, snapshots ...*config.Config) *httptest.ResponseRecorder {
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, target, nil)
	} else {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
	}
	if len(snapshots) > 0 {
		r = r.WithContext(context.WithValue(r.Context(), ctxkey.ConfigContextKey{}, snapshots[0]))
	}
	w := httptest.NewRecorder()
	handler(w, withAdminRole(r))
	return w
}

func nsPatch(api *restAPI, body string) *httptest.ResponseRecorder {
	return nsCall(api.HandlePermissionSettings, http.MethodPatch, "/api/v1/security/permissions", body)
}

func nsGet(api *restAPI) *httptest.ResponseRecorder {
	return nsCall(api.HandlePermissionSettings, http.MethodGet, "/api/v1/security/permissions", "")
}

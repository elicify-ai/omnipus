// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// Round 5 (REVIEW-mainfix-r5): every client-visible failure text - an HTTP error
// body, an HTTP 200 diagnostic field, a WebSocket error frame - is fixed text.
// The underlying cause (absolute paths, file names, session ids, OS errors)
// goes to the server log only. An agent's own id or name may appear (founder
// ruling); a session id or a storage file name may not.

// r5Leaks are the fragments no client body may contain.
var r5OSFragments = []string{
	"permission denied", "no such file", "not a directory", "read-only file system",
	"operation not permitted", "is a directory", "no space left", "input/output error",
	"/Users/", "/var/", "/tmp", "/private/", "meta.json", ".jsonl", "manifest.json",
	"USER.md", "config.json", "agent.json", "goals/", "OMNIPUS_HOME",
}

func r5AssertClean(t *testing.T, body string, extra ...string) {
	t.Helper()
	lower := strings.ToLower(body)
	for _, f := range append(append([]string{}, r5OSFragments...), extra...) {
		if f == "" {
			continue
		}
		assert.NotContains(t, lower, strings.ToLower(f), "the client body must not carry %q: %s", f, body)
	}
}

// r5Block chmods path for the test and restores it on cleanup.
// r5Block makes path unusable in a way that holds for EVERY caller: a regular
// FILE where a directory is needed (ENOTDIR), or a DIRECTORY where a file is
// needed (EISDIR). The earlier form — chmod 0o000 — does not bind a root
// runner and is ignored on Windows, so the arrange could silently become a
// no-op and the test would then pass for the wrong reason; it also only checked
// that the path existed, so it could not prove the failure had been injected.
// This form does, by construction.
func r5Block(t *testing.T, path string) {
	t.Helper()
	blockPathForEveryCaller(t, path)
}

// blockPathForEveryCaller makes path unusable in a way the KERNEL enforces for
// every caller: a regular FILE where a directory is needed (ENOTDIR), or a
// DIRECTORY where a file is needed (EISDIR). Neither depends on a permission
// bit, so both bind a root runner and both work on Windows — unlike
// chmod 0o000, which root ignores and Windows does not honour for reads. The
// arrange also PROVES itself: the returned restore puts the original bytes or
// directory back, and the injection is a real, different filesystem object.
func blockPathForEveryCaller(t *testing.T, path string) func() {
	t.Helper()
	info, err := os.Stat(path)
	require.NoError(t, err, "instrument check: %s must exist before it is blocked", path)
	if info.IsDir() {
		moved := path + ".blocked"
		require.NoError(t, os.RemoveAll(moved))
		require.NoError(t, os.Rename(path, moved), "instrument: move the directory aside")
		require.NoError(t, os.WriteFile(path, []byte("blocked"), 0o600))
		restore := func() {
			_ = os.Remove(path)
			_ = os.Rename(moved, path)
		}
		t.Cleanup(restore)
		// Prove the arrange BITES: the directory can no longer be listed.
		_, listErr := os.ReadDir(path)
		require.Error(t, listErr, "instrument: the blocked directory must not be listable")
		return restore
	}
	saved, err := os.ReadFile(path)
	require.NoError(t, err, "instrument: read the file before blocking it")
	require.NoError(t, os.Remove(path))
	require.NoError(t, os.Mkdir(path, 0o700))
	restore := func() {
		_ = os.RemoveAll(path)
		_ = os.WriteFile(path, saved, 0o600)
	}
	t.Cleanup(restore)
	// Prove the arrange BITES: the file can no longer be read.
	_, readErr := os.ReadFile(path)
	require.Error(t, readErr, "instrument: the blocked file must not be readable")
	return restore
}

// hostileLimitStore fails MutateState with an error that carries an agent id,
// an absolute path and an OS cause - the shape the real agent store produces.
type hostileLimitStore struct {
	*agentstore.Store
	failOn map[string][]bool
	calls  map[string]int
	cause  error
}

func (f *hostileLimitStore) MutateState(id, rev string, mutate func(*config.AgentConfig) error, soul *string) (agentstore.MutationResult, error) {
	n := f.calls[id]
	f.calls[id] = n + 1
	if plan := f.failOn[id]; n < len(plan) && plan[n] {
		return agentstore.MutationResult{}, f.cause
	}
	return f.Store.MutateState(id, rev, mutate, soul)
}

// F2: a failed rollback keeps its signal (code, the unrestored agent, the
// recovery instruction, a details.cause field) but the cause is fixed text.
func TestR5_F2_RollbackIncompleteCauseIsFixedText(t *testing.T) {
	api := newLimitAPI(t, 300,
		config.AgentConfig{ID: "agent-a", Name: "A", MaxToolIterations: 250},
		config.AgentConfig{ID: "agent-b", Name: "B", MaxToolIterations: 280})
	hostile := errors.New("agent-b: replace /secret/home/agents/agent-b/agent.json: permission denied")
	api.limitAgentStore = &hostileLimitStore{Store: agentstore.New(api.homePath),
		failOn: map[string][]bool{"agent-b": {true}, "agent-a": {false, true}}, calls: map[string]int{}, cause: hostile}

	w := putPerformanceJSON(t, api, `{"max_tool_iterations":200,"confirmed_lowering":`+
		`[{"agent_id":"agent-a","old_value":250},{"agent_id":"agent-b","old_value":280}]}`, true)

	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	e := gateFixErr(t, w)
	require.NotNil(t, e.Code)
	assert.Equal(t, "max_tool_iterations_rollback_incomplete", *e.Code, "the rollback-failure signal stays")
	assert.Contains(t, e.Error, "could not restore A (now 200, was 250)", "the unrestored agent and the recovery stay")
	require.NotNil(t, e.Details)
	cause, ok := (*e.Details)["cause"].(string)
	require.True(t, ok, "details.cause stays present as text: %v", *e.Details)
	assert.NotEmpty(t, cause)
	r5AssertClean(t, w.Body.String(), "secret", "replace ")
	assert.NotContains(t, w.Body.String(), hostile.Error())
}

// F4: a failed config write names no file.
func TestR5_F4_PerformanceConfigWriteFailureNamesNoFile(t *testing.T) {
	api := newLimitAPI(t, 300)
	r5Block(t, filepath.Join(api.homePath, "config.json"))

	w := putPerformanceJSON(t, api, `{"max_tool_iterations":400}`, true)

	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	r5AssertClean(t, w.Body.String())
}

func r5Upload(t *testing.T, api *restAPI, workspaceID string) *httptest.ResponseRecorder {
	t.Helper()
	body := &bytes.Buffer{}
	mw := multipart.NewWriter(body)
	require.NoError(t, mw.WriteField("workspace_id", workspaceID))
	fw, err := mw.CreateFormFile("file", "doc.txt")
	require.NoError(t, err)
	_, _ = io.WriteString(fw, "hello")
	require.NoError(t, mw.Close())
	req := httptest.NewRequest(http.MethodPost, "/api/v1/upload", body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rr := httptest.NewRecorder()
	api.HandleUpload(rr, req)
	return rr
}

// F1: the three workspace-upload storage failures answer fixed text.
func TestR5_F1_WorkspaceUploadStorageFailuresAreFixedText(t *testing.T) {
	t.Run("library cannot load", func(t *testing.T) {
		api := newWorkspaceLibraryTestAPI(t)
		mediaDir := filepath.Join(api.homePath, "workspaces", "ws-r5", "media")
		require.NoError(t, os.MkdirAll(mediaDir, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(mediaDir, "manifest.json"), []byte("{not valid json"), 0o600))
		rr := r5Upload(t, api, "ws-r5")
		// #1449 FR-017 / 89520c35c: unavailable library is explicitly 503,
		// never a successful fallback or an undifferentiated storage-write 500.
		require.Equal(t, http.StatusServiceUnavailable, rr.Code, rr.Body.String())
		r5AssertClean(t, rr.Body.String(), "ws-r5")
	})
	t.Run("media store write fails", func(t *testing.T) {
		api := newWorkspaceLibraryTestAPI(t)
		mediaDir := filepath.Join(api.homePath, "workspaces", "ws-r5b", "media")
		require.NoError(t, os.MkdirAll(mediaDir, 0o700))
		// Arrange an already-loaded real library before breaking the write
		// path. Otherwise the fixture hits FR-017's load failure (503), not
		// the media-store write failure whose 500 and redaction it asserts.
		lib := api.agentLoop.GetWorkspaceLibrary("ws-r5b")
		require.NotNil(t, lib, "instrument: the library must load before its write path is blocked")
		r5Block(t, mediaDir)
		require.Same(t, lib, api.agentLoop.GetWorkspaceLibrary("ws-r5b"), "instrument: upload must use the loaded library, not retry construction")
		rr := r5Upload(t, api, "ws-r5b")
		require.Equal(t, http.StatusInternalServerError, rr.Code, rr.Body.String())
		r5AssertClean(t, rr.Body.String(), "ws-r5b")
	})
	t.Run("staging the agent-visible copy fails", func(t *testing.T) {
		api := newWorkspaceLibraryTestAPI(t)
		wsDir := filepath.Join(api.homePath, "workspaces", "ws-r5c")
		workDir := filepath.Join(wsDir, "work")
		require.NoError(t, os.MkdirAll(workDir, 0o700))
		r5Block(t, workDir)
		rr := r5Upload(t, api, "ws-r5c")
		require.Equal(t, http.StatusInternalServerError, rr.Code, rr.Body.String())
		r5AssertClean(t, rr.Body.String(), "ws-r5c")
	})
}

// F1: a default-model save that cannot write the config answers fixed text.
func TestR5_F1_DefaultModelSaveFailureIsFixedText(t *testing.T) {
	rows := []*config.ModelConfig{
		{Name: "before", Provider: "provider-a", Model: "model-before", APIBase: "https://a.example/v1", Protocol: "openai-compatible"},
		{Name: "after", Provider: "provider-b", Model: "model-after", APIBase: "https://b.example/v1", Protocol: "openai-compatible"},
	}
	api, tmpDir, _ := newDefaultModelAPI(t, config.DefaultModel{Provider: "provider-a", Model: "model-before"}, rows, &restMockProvider{})
	r5Block(t, filepath.Join(tmpDir, "config.json"))
	w := doDefaultModel(api, http.MethodPut, `{"provider":"provider-b","model":"model-after"}`)
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	r5AssertClean(t, w.Body.String(), tmpDir)
}

// r5NewWSHandler builds a WSHandler over a real agent loop.
func r5NewWSHandler(t *testing.T) *WSHandler {
	t.Helper()
	env := u1NewEnv(t, false)
	h := newWSHandler(bus.NewMessageBus(), env.api.agentLoop, "")
	t.Cleanup(h.Wait)
	return h
}

// drainConnFrames returns every queued server->client frame of wc as text.
func drainConnFrames(wc *wsConn) string {
	var sb strings.Builder
	for {
		select {
		case b := <-wc.sendCh:
			sb.Write(b)
			sb.WriteByte('\n')
		default:
			return sb.String()
		}
	}
}

// r5ConnectStopNotices wires the real notification serializer to a named
// recipient. Only the socket queue replaces a network edge.
func r5ConnectStopNotices(t *testing.T, h *WSHandler, wc *wsConn) {
	t.Helper()
	wc.userID = "r5-stop-owner"
	h.notifStore = notifications.NewStore(t.TempDir())
	h.agentLoop.SetEventSyncTap(func(event agent.Event) { forwardStopTestEvent(h, wc, event) })
}

// r5SystemLineTexts decodes every system_line frame in a drained frame dump
// and returns its line texts in order — the D68 Stop-outcome carrier (§11.2).
func r5SystemLineTexts(t *testing.T, frames string) []string {
	t.Helper()
	var texts []string
	for _, raw := range strings.Split(frames, "\n") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		var frame struct {
			Type string `json:"type"`
			Line *struct {
				Text string `json:"text"`
			} `json:"line"`
		}
		if json.Unmarshal([]byte(raw), &frame) != nil || frame.Type != "system_line" || frame.Line == nil {
			continue
		}
		texts = append(texts, frame.Line.Text)
	}
	return texts
}

// F1 (landing 2): a WebSocket Stop whose lifecycle journal cannot be opened
// still reports its outcome to its chat — as the §11.2 system line(s) with
// the frozen §13.2 sentences (D68) — and no session id, path or OS error
// appears anywhere on the wire. The frozen sentence is fixed text by
// construction; r5AssertClean is the belt over the whole drain.
func TestR5_F1_WebSocketStopFailureIsFixedText(t *testing.T) {
	h := r5NewWSHandler(t)
	lc := session.NewLifecycleStore(t.TempDir())
	h.agentLoop.SetSessionMessagingStores(session.NewMessageInboxStore(t.TempDir()), lc)
	const sid = "session_r5stopleak0001"
	require.NoError(t, lc.Persist(&session.LifecycleRecord{
		SessionID: sid, Generation: 1, State: session.LifecycleRunning, OwnerScopeKind: session.OwnerScopeHuman,
		WorkspaceID: "ws-1", AgentID: "ann",
	}))
	r5Block(t, filepath.Join(lc.Dir(), sid+".jsonl"))
	wc := makeTestConn()
	r5ConnectStopNotices(t, h, wc)
	// I-b ruling (brief 12 W9): hub-only delivery — the fixture's connection
	// must open the chat to receive the live Stop line.
	bindTestConnToSession(h, sid, sid, wc)

	h.handleCancelWithScope(wc, sid, false)

	frames := drainConnFrames(wc)
	lines := r5SystemLineTexts(t, frames)
	require.NotEmpty(t, lines, "the Stop failure must still be reported to its chat (D68 carrier), got: %s", frames)
	frozen := []string{stopLinePartial, stopLineSettled, stopLineLatch, stopLineFailed, stopLineApproved}
	for i, text := range lines {
		assert.Contains(t, frozen, text,
			"line %d: the Stop-outcome prose is one of the frozen §13.2 sentences — fixed text, got %q", i, text)
		// The PROSE names no session id, path or OS error — the frame's own
		// session_id correlation field is the documented contract carrier and
		// stays (as in the landing-1 shape of this test).
		r5AssertClean(t, text, sid, lc.Dir())
	}
	assert.NotContains(t, frames, `"stop_notice"`, "D68: a Stop outcome rides no centre carrier")
	r5AssertClean(t, frames, lc.Dir())
}

// F4 (landing 2): the settled-Stop failure names no session id — its line is
// the frozen §13.2 settled sentence (D68 carrier).
func TestR5_F4_StopSettledFailureNoticeNamesNoSession(t *testing.T) {
	h := r5NewWSHandler(t)
	wc := makeTestConn()
	r5ConnectStopNotices(t, h, wc)
	// I-b ruling (brief 12 W9): hub-only delivery — open the settled chat on
	// this connection so its Stop line has a recipient.
	bindTestConnToSession(h, "session_r5settled0001", "session_r5settled0001", wc)
	hooks := h.buildCancelHooks(wc)
	require.NotNil(t, hooks.OnStopSettled)
	hooks.OnStopSettled("session_r5settled0001", errors.New("boom"))
	frames := drainConnFrames(wc)
	lines := r5SystemLineTexts(t, frames)
	require.Len(t, lines, 1, "the settled failure is one system line (§11.2), got: %s", frames)
	// The frozen sentence carries no session id — fixed text by construction;
	// the frame's own session_id correlation field stays (documented carrier).
	assert.Equal(t, stopLineSettled, lines[0], "§13.2: the settled line is the frozen sentence")
	r5AssertClean(t, lines[0], "session_r5settled0001")
	assert.NotContains(t, frames, `"stop_notice"`, "D68: a Stop outcome rides no centre carrier")
	r5AssertClean(t, frames)
}

// F1: the knowledge-base detection diagnostic travels inside an HTTP 200; its
// message is fixed text too.
func TestR5_F1_KnowledgeDetectionDiagnosticIsFixedText(t *testing.T) {
	api, ws := buildLibraryTestAPI(t)
	vault := filepath.Join(workDir(api, ws), "vault")
	makeKnowledgeBase(t, vault, "Vault")
	r5Block(t, vault)

	w := knowledgeGet(t, api, "/api/v1/library/"+ws+"/knowledge?path=vault")

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "detection_error", "the diagnostic itself stays: %s", w.Body.String())
	r5AssertClean(t, w.Body.String(), vault, api.homePath)
}

// F1: the MCP connection test is an HTTP 200 with a message; the message does
// not carry the OS error or the configured command path.
func TestR5_F1_MCPConnectionTestMessageIsFixedText(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	cmd := "/nonexistent-binary-for-r5-leak"
	bodyBytes, err := json.Marshal(gen.McpServerCreate{Name: "r5-srv", Transport: gen.McpServerCreateTransportStdio, Command: &cmd})
	require.NoError(t, err)
	wPost := httptest.NewRecorder()
	rPost := httptest.NewRequest(http.MethodPost, "/api/v1/mcp-servers", bytes.NewReader(bodyBytes))
	rPost.Header.Set("Content-Type", "application/json")
	api.HandleMCPServers(wPost, rPost)
	require.Equal(t, http.StatusCreated, wPost.Code)

	w := httptest.NewRecorder()
	api.HandleMCPServers(w, httptest.NewRequest(http.MethodPost, "/api/v1/mcp-servers/r5-srv/test", nil))

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp gen.McpServerTestResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	assert.False(t, resp.Success)
	assert.NotEmpty(t, resp.Message, "the failure is still reported")
	r5AssertClean(t, w.Body.String(), "nonexistent-binary", api.homePath)
}

// F1: the executor smoke test answers a result with ok=false and an error
// field inside an HTTP 200; the early preparation failures carry fixed text.
func TestR5_F1_ExecutorSmokeTestPreparationFailureIsFixedText(t *testing.T) {
	api, cleanup := newTestRestAPI(t)
	defer cleanup()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	program := t11bSavedProgram(t, api, "claude-code")
	_, resolved, refusal := api.executorProgram("claude-code")
	require.Empty(t, refusal, "instrument: the program check succeeds before scratch preparation")
	require.NotEmpty(t, resolved, "instrument: the saved program has a checked launch identity")
	require.FileExists(t, program)
	// Block only scratch creation; blocking the whole home now prevents the
	// preceding writable-root discovery from reaching this preparation branch.
	scratchRoot := filepath.Join(home, "executor-smoke-test-runs")
	require.NoError(t, os.WriteFile(scratchRoot, []byte("scratch directory blocker"), 0o600))

	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPost, "/api/v1/agents/executor-smoke-test",
		strings.NewReader(`{"cli":"claude-code"}`))
	r.Header.Set("Content-Type", "application/json")
	r.RemoteAddr = t.Name() + ":0"
	api.HandleAgents(w, r)

	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var resp gen.ExecutorSmokeTestResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
	require.False(t, resp.Ok)
	require.NotNil(t, resp.Error, "the failure is still reported")
	// Characterization pin for WHICH preparation branch ran; the independent
	// R5 oracle remains ok:false plus no path/OS-detail leakage below. No spec
	// supplies this branch's exact prose, so this is not copy verification.
	assert.Equal(t, "could not prepare scratch workspace. Check disk space, permissions and the CLI installation; details are in the server log.", *resp.Error,
		"must reach scratch preparation, not FR-9 or the removed cli_path request")
	r5AssertClean(t, w.Body.String(), home)
}

// F1: a task whose Definition of Done cannot be stored answers fixed text and
// keeps saying what was lost.
func TestR5_F1_TaskGoalRecordFailureIsFixedText(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	wsID := ensureTestWorkspace(t, api)
	id := createTaskWithGoal(t, api, wsID, "r5 goal write fails")
	duplicateGoalRecordForOwner(t, api, id)
	newCriteria := `[{"text":"an edited criterion","author":{"kind":"user","id":"tester"},"status":"pending"}]`

	w := patchTaskJSON(t, api, id, `{"criteria":`+newCriteria+`,"dod":`+validDoDJSON+`}`)

	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "Definition of Done could not be persisted")
	r5AssertClean(t, w.Body.String(), "goal", api.homePath)
}

// F1: a channel toggle whose reload fails says so without the reload cause.
func TestR5_F1_ChannelToggleReloadFailureIsFixedText(t *testing.T) {
	api := newChannelTestAPI(t,
		`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[],"channels":{"telegram":{"enabled":true}}}`)
	api.agentLoop.SetReloadFunc(func() error {
		return errors.New("reload: open /secret/home/channels/telegram.json: permission denied")
	})
	w := httptest.NewRecorder()
	api.setChannelEnabled(w, "telegram", false)
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	assert.Contains(t, w.Body.String(), "saved")
	r5AssertClean(t, w.Body.String(), "secret", "reload:")
}

// F4: the user profile errors do not name the file.
func TestR5_F4_UserProfileFailureNamesNoFile(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	r5Block(t, home)
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodPut, "/api/v1/user-context", strings.NewReader(`{"content":"hello"}`))
	r.Header.Set("Content-Type", "application/json")
	api.HandleUserContext(w, withAdminRole(r))
	require.Equal(t, http.StatusInternalServerError, w.Code, w.Body.String())
	r5AssertClean(t, w.Body.String(), home)
}

// F3: a mount target inside the server's data directory is refused with a fixed
// reason - the resolved server home and its stored file names are not echoed.
func TestR5_F3_MountRefusalDoesNotEchoServerHome(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	t.Setenv("OMNIPUS_HOME", api.homePath)
	id := createTestWorkspace(t, api, "r5 mounts")
	inside := filepath.Join(api.homePath, "workspaces")
	require.NoError(t, os.MkdirAll(inside, 0o700))
	body := `{"name":"inside","host_path":` + strconvQuote(inside) + `}`
	r := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+id+"/mounts", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.handleWorkspaceMountCreate(w, r, id)
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	r5AssertClean(t, w.Body.String(), api.homePath, "master.key", "Omnipus data directory (\"")
}

// F3: a mount target that cannot be inspected is answered with fixed text, not
// the wrapped OS error.
func TestR5_F3_MountTargetStatFailureDoesNotEchoTheOSError(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	id := createTestWorkspace(t, api, "r5 mounts stat")
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	body := `{"name":"gone","host_path":` + strconvQuote(missing) + `}`
	r := httptest.NewRequest(http.MethodPost, "/api/v1/workspaces/"+id+"/mounts", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.handleWorkspaceMountCreate(w, r, id)
	require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
	r5AssertClean(t, w.Body.String(), missing)
}

// F3: a stored config whose agents section no longer decodes is a server-state
// failure (not the caller's 400) and does not name the file.
func TestR5_F3_StoredConfigDecodeFailureIsAServerFailure(t *testing.T) {
	api := newTestRestAPIWithHome(t)
	require.NoError(t, os.WriteFile(filepath.Join(api.homePath, "config.json"),
		[]byte(`{"version":1,"agents":"not-an-object"}`), 0o600))
	r := httptest.NewRequest(http.MethodPut, "/api/v1/config", strings.NewReader(`{"gateway":{"log_level":"info"}}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	api.updateConfig(w, r)
	assert.Equal(t, http.StatusInternalServerError, w.Code, "a stored-state failure is not a 400: %s", w.Body.String())
	r5AssertClean(t, w.Body.String())
}

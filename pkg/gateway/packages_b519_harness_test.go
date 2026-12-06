package gateway

// B5-19 gateway half. Oracles: spec-b5-memory.md B5-09, B5-11,
// B5-19, B5-S-20 and DB5-3, plus spec-base.md BASE-20. The independent
// CHECK owns production mutation probes; these fixtures never sanitize output.

import (
	"bytes"
	"encoding/json"
	"log"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/stretchr/testify/require"
)

const b519Writer = "b519-writer"

var b519Canaries = []string{
	"CANARY_NOTE_TITLE", "CANARY_NOTE_BODY", "CANARY_CONF", "CANARY_RETRO",
	"CANARY_SUMMARY", "CANARY_EXTRA_FIELD", "CANARY_INVALID_ID",
}

func b519Leaks(raw []byte) []string {
	out := make([]string, 0, len(b519Canaries))
	for _, canary := range b519Canaries {
		if bytes.Contains(raw, []byte(canary)) {
			out = append(out, canary)
		}
	}
	return out
}

func b519Clean(t *testing.T, channel string, raw []byte) {
	t.Helper()
	require.Equal(t, []string{}, b519Leaks(raw), "B5-19: free-text canary in %s", channel)
}

func b519JSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	require.NoError(t, err)
	return raw
}

func b519Put(t *testing.T, path string, raw []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, raw, 0o600))
}

func b519Read(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err, "read retained evidence %s", path)
	return raw
}

func b519Note(id, author, born string) []byte {
	return []byte("---\nid: " + id + "\ntitle: CANARY_NOTE_TITLE\ntype: fact\n" +
		"confidence: CANARY_CONF\nstatus: active\nopaque: CANARY_EXTRA_FIELD\n" +
		"author: " + author + "\nborn_in: " + born + "\n---\nPrivate CANARY_NOTE_BODY")
}

// Retained-home version of packageAPI/newTestRestAPIWithHome: it reuses
// mustAgentLoop, the reconciled ceiling and wirePackageAuditLogger, but does
// not arrange TempDir/RemoveAll cleanup of the evidence (NO-DELETE brief).
func b519API(t *testing.T, home string) *restAPI {
	t.Helper()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", packageTestBearer)
	b519Put(t, filepath.Join(home, "config.json"), []byte(`{"version":1,"agents":{"defaults":{},"list":[]},"providers":[]}`))
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: 8080},
		Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
			Home: filepath.Join(home, "workspace"), DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096,
		}},
	}
	api := &restAPI{homePath: home, allowedOrigin: "http://localhost:3000",
		agentLoop: mustAgentLoop(t, cfg, bus.NewMessageBus(), &restMockProvider{})}
	require.Empty(t, repairAndValidateToolPolicyCoverage(cfg), "fixture uses the real reconciled ceiling")
	wirePackageAuditLogger(t, api)
	return api
}

// The exact native file sink and slog bridge used by the app. A separate
// control sink receives deliberate leaks; no operation log is filtered.
func b519Logs(t *testing.T, dir string) func(string) {
	t.Helper()
	oldLevel, oldSlog := logger.GetLevel(), slog.Default()
	oldWriter, oldFlags, oldPrefix := log.Writer(), log.Flags(), log.Prefix()
	logger.SetLevel(logger.DEBUG)
	slog.SetDefault(slog.New(logger.NewSlogHandler()))
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(oldLevel)
		slog.SetDefault(oldSlog)
		log.SetOutput(oldWriter)
		log.SetFlags(oldFlags)
		log.SetPrefix(oldPrefix)
	})
	control := filepath.Join(dir, "logs", "planted-leak-control.log")
	require.NoError(t, logger.EnableFileLogging(control))
	for _, canary := range b519Canaries {
		logger.WarnCF("b519-instrument", "native planted leak", map[string]any{"value": canary})
		slog.Warn("slog planted leak", "value", canary)
	}
	raw := b519Read(t, control)
	require.Equal(t, b519Canaries, b519Leaks(raw), "same scanner detects every planted leak")
	for _, canary := range b519Canaries {
		require.Equal(t, 2, bytes.Count(raw, []byte(canary)), "both real log entry paths capture %s", canary)
	}
	path := filepath.Join(dir, "logs", "gateway.log")
	require.NoError(t, logger.EnableFileLogging(path))
	check := func(phase string) {
		logger.DebugCF("b519-instrument", "capture alive", map[string]any{"phase": phase})
		captured := b519Read(t, path)
		require.Contains(t, string(captured), `"phase":"`+phase+`"`, "log sink alive at %s", phase)
		b519Clean(t, phase+" complete gateway log", captured)
	}
	t.Cleanup(func() { check("final") })
	return check
}

type b519Flow struct {
	dir       string
	source    *restAPI
	target    *restAPI
	workspace string
	payload   map[string][]byte
	parts     []tarPart
	manifest  map[string]any
	bundle    []byte
	preview   gen.PackageImportPreview
	logs      func(string)
}

func b519Fixture(t *testing.T) *b519Flow {
	t.Helper()
	dir, err := os.MkdirTemp(".", "b519-evidence-")
	require.NoError(t, err)
	dir, err = filepath.Abs(dir)
	require.NoError(t, err)
	t.Logf("B5-19 retained evidence: %s", dir)
	f := &b519Flow{dir: dir, logs: b519Logs(t, dir)}
	f.source = b519API(t, filepath.Join(dir, "source"))
	seedListedAgent(t, f.source, config.AgentConfig{ID: b519Writer, Name: "Writer", Type: "custom"})
	f.workspace = createWorkspaceViaAPI(t, f.source, "Studio", "Shared memory fixture")
	agentPrefix := "omnipus/memory/agent/" + b519Writer + "/"
	workspacePrefix := "omnipus/memory/workspace/" + f.workspace + "/"
	f.payload = map[string][]byte{
		agentPrefix + "memories/n1.md":                          b519Note("n1", b519Writer, "source-turn"),
		agentPrefix + "retros/2026-12-01/session_retro.md":      []byte("Private retrospective CANARY_RETRO\n"),
		workspacePrefix + "memories/s1.md":                      b519Note("s1", b519Writer, "source-turn"),
		workspacePrefix + "carry-forward/" + b519Writer + ".md": []byte("Private wrap-up CANARY_SUMMARY\n"),
	}
	for path, raw := range f.payload {
		var room, rel string
		if strings.HasPrefix(path, agentPrefix) {
			room, rel = filepath.Join(f.source.homePath, "agents", b519Writer, ".omnipus"), strings.TrimPrefix(path, agentPrefix)
		} else {
			room, rel = filepath.Join(f.source.homePath, "workspaces", f.workspace, ".omnipus"), strings.TrimPrefix(path, workspacePrefix)
		}
		b519Put(t, filepath.Join(room, filepath.FromSlash(rel)), raw)
	}
	return f
}

func (f *b519Flow) payloadSize() int {
	size := 0
	for _, raw := range f.payload {
		size += len(raw)
	}
	return size
}

func (f *b519Flow) refs() []string {
	return []string{"agent_memory:agent:" + b519Writer, "agent_memory:workspace:" + f.workspace}
}

func (f *b519Flow) sample(t *testing.T, name string, raw []byte) {
	t.Helper()
	b519Put(t, filepath.Join(f.dir, "channels", name), raw)
	b519Clean(t, name, raw)
}

func (f *b519Flow) response(t *testing.T, name string, got packageHTTP) {
	t.Helper()
	f.sample(t, name+"-body.json", got.Body)
	// Scan the parsed body as well: JSON escaping must not hide a canary.
	f.sample(t, name+"-decoded.json", b519JSON(t, b2JSON(t, got.Body)))
	f.sample(t, name+"-headers.json", b519JSON(t, got.Hdr))
	f.logs(name)
}

func b519Call(t *testing.T, api *restAPI, method, path string, body []byte) packageHTTP {
	t.Helper()
	req := packageAuthRequest(t, method, path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return serveRegisteredPackage(t, api, req)
}

func (f *b519Flow) upload(t *testing.T) {
	t.Helper()
	f.target = b519API(t, filepath.Join(f.dir, "target"))
	got := callPackageImport(t, f.target, f.bundle)
	f.response(t, "upload", got)
	require.Equal(t, http.StatusCreated, got.Code, "B5-11/DB5-2 row 9: malformed confidence still travels; body=%s", got.Body)
	require.NoError(t, json.Unmarshal(got.Body, &f.preview))
	require.NotEmpty(t, f.preview.StagingId, "real upload reserves a staging id")
	b519Rows(t, "upload preview", f.preview.Items, f, "add")
}

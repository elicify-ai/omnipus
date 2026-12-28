//go:build linux

package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/health"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/require"
)

const (
	folderCheckBootCase = "OMNIPUS_TEST_FOLDER_CHECK_BOOT_CASE"
	folderRefusedReason = "data_folder_not_supported"
)

type folderCheckCall struct {
	operation string
	dir       string
	mode      sandbox.Mode
}

type folderCheckRecordingBackend struct {
	linuxBackendRejectingApply
	checkErr error
	calls    []folderCheckCall
	applied  bool
}

func (b *folderCheckRecordingBackend) CheckFolderUsable(dir string) error {
	b.calls = append(b.calls, folderCheckCall{operation: "check", dir: dir})
	return b.checkErr
}

func (b *folderCheckRecordingBackend) Apply(_ sandbox.SandboxPolicy) error {
	b.calls = append(b.calls, folderCheckCall{operation: "apply"})
	return errors.New("test backend unexpectedly used Apply instead of ApplyWithMode")
}

func (b *folderCheckRecordingBackend) ApplyWithMode(_ sandbox.SandboxPolicy, mode sandbox.Mode) error {
	b.calls = append(b.calls, folderCheckCall{operation: "apply_with_mode", mode: mode})
	b.applied = true
	return nil
}

func (b *folderCheckRecordingBackend) PolicyApplied() bool { return b.applied }

func newFolderCheckRecordingBackend(err error) *folderCheckRecordingBackend {
	return &folderCheckRecordingBackend{
		linuxBackendRejectingApply: linuxBackendRejectingApply{name: "landlock-v1", abiVersion: 1},
		checkErr:                   err,
	}
}

func TestSandboxFolderRefusalDegradesBeforeApplyAndReportsInactive(t *testing.T) {
	if os.Getenv(folderCheckBootCase) != "refused" {
		code, out := omni2357RunChild(t, folderCheckBootCase, "refused")
		omni2357ParentVerdict(t, code, out)
		return
	}

	api := newTestRestAPIWithHome(t)
	backend := newFolderCheckRecordingBackend(fmt.Errorf("test folder rejected: %w", sandbox.ErrLandlockFolderRefused))
	api.agentLoop.SetSandboxBackend(backend)
	require.Equal(t, true, doSandboxStatus(t, api)["kernel_level"], "status precondition: a Linux backend is selected")
	// Seed stale state so a no-op cannot satisfy the 'no turn policy' assertion.
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: t.TempDir(), Model: sandbox.FilesystemModelConfined})
	require.True(t, sandbox.TurnPolicyBaseInstalled())
	home := t.TempDir()
	logs := folderCheckCaptureLogs(t)
	result, err := applySandbox(folderCheckOptions(home, sandbox.ModeEnforce, backend))
	require.NoError(t, err, "refusal must keep booting on application-level checks")
	require.NotNil(t, result)
	require.Equal(t, []folderCheckCall{{operation: "check", dir: home}}, backend.calls, "fallback must happen before ApplyWithMode")
	require.Equal(t, "fallback", result.BackendName)
	require.IsType(t, sandbox.NewFallbackBackend(), result.Backend)
	require.Equal(t, sandbox.ModeEnforce, result.Mode, "the requested mode survives fallback")
	require.False(t, result.ApplyState.LandlockEnforced, "boot state must not claim Landlock enforcement")
	require.False(t, result.ApplyState.SeccompEnforced, "boot state must not claim seccomp enforcement")
	require.False(t, sandbox.TurnPolicyBaseInstalled(), "fallback must clear the registered per-turn policy")

	healthBody := folderCheckHealth(t, result)
	require.Equal(t, "fallback", healthBody["backend"])
	require.Equal(t, false, healthBody["applied"], "/health must report no applied kernel sandbox")
	require.NotContains(t, healthBody, "landlock_enforced")
	require.NotContains(t, healthBody, "seccomp_enforced")

	api.agentLoop.SetAppliedSandboxMode(result.Mode)
	api.agentLoop.SetSandboxBackend(result.Backend)
	api.sandboxResult = result
	status := doSandboxStatus(t, api)
	require.Equal(t, "fallback", status["backend"])
	for _, key := range []string{"kernel_level", "policy_applied", "kernel_sandbox_active", "seccomp_enabled"} {
		require.Equal(t, false, status[key], "sandbox status must report %s=false", key)
	}
	notes, ok := status["notes"].([]any)
	require.True(t, ok, "sandbox status must expose notes, got %v", status["notes"])
	var noteText []string
	for _, note := range notes {
		text, ok := note.(string)
		require.True(t, ok, "note must be text: %v", note)
		noteText = append(noteText, text)
	}
	note := strings.Join(noteText, "\n")
	folderCheckAssertOperatorMessage(t, note)
	require.Contains(t, note, "a program an agent starts can read Omnipus's secret files",
		"sandbox status must tell the operator which secret protection was lost")

	var matched []string
	var unprotected int
	for _, record := range folderCheckLogRecords(t, logs) {
		if record["msg"] == "sandbox.secret_set.UNPROTECTED" {
			require.Equal(t, "WARN", record["level"], "loss of secret protection must be a warning")
			require.Equal(t, "fallback", record["backend"], "the warning must name the backend actually in use")
			unprotected++
		}
		if record["reason"] == folderRefusedReason {
			require.Equal(t, "WARN", record["level"], "fallback must be logged as a warning")
			encoded, err := json.Marshal(record)
			require.NoError(t, err)
			matched = append(matched, string(encoded))
		}
	}
	require.Equal(t, 1, unprotected, "fallback must emit one sandbox.secret_set.UNPROTECTED warning")
	require.Len(t, matched, 1, "expected one warning with reason=%s", folderRefusedReason)
	folderCheckAssertOperatorMessage(t, matched[0])
}

const folderCheckOrdinaryCause = "fixture folder probe could not finish"

type folderCheckOrdinaryRealBackend struct{ *sandbox.LinuxBackend }

func (*folderCheckOrdinaryRealBackend) CheckFolderUsable(string) error {
	return errors.New(folderCheckOrdinaryCause)
}

func TestSandboxFolderCheckEnforcePreservesApply(t *testing.T) {
	switch kind := os.Getenv(folderCheckBootCase); kind {
	case "usable", "other_error":
		var checkErr error
		if kind == "other_error" {
			checkErr = errors.New(folderCheckOrdinaryCause)
		}
		backend := newFolderCheckRecordingBackend(checkErr)
		logs := folderCheckCaptureLogs(t)
		home := t.TempDir()
		result, err := applySandbox(folderCheckOptions(home, sandbox.ModeEnforce, backend))
		require.NoError(t, err, "a usable folder or an unrelated probe error must allow startup")
		require.NotNil(t, result)
		require.Equal(t, []folderCheckCall{
			{operation: "check", dir: home},
			{operation: "apply_with_mode", mode: sandbox.ModeEnforce},
		}, backend.calls, "check must precede ApplyWithMode")
		require.Equal(t, "landlock-v1", result.BackendName)
		require.Same(t, backend, result.Backend)
		require.Equal(t, sandbox.ModeEnforce, result.Mode)
		require.True(t, result.ApplyState.LandlockEnforced)
		require.True(t, result.ApplyState.SeccompEnforced)
		base, ok := sandbox.RegisteredTurnPolicyBase()
		require.True(t, ok, "an enforcing boot must register the per-turn policy")
		require.Equal(t, home, base.HomePath)
		folderCheckAssertOrdinaryLogs(t, logs, checkErr != nil)
	case "other_error_real":
		linux, ok := sandbox.NewLinuxBackend()
		require.True(t, ok, "parent detected Landlock but startup process could not select it")
		backend := &folderCheckOrdinaryRealBackend{linux}
		logs := folderCheckCaptureLogs(t)
		result, err := applySandbox(folderCheckOptions(t.TempDir(), sandbox.ModeEnforce, backend))
		require.NoError(t, err, "an ordinary folder check error must not stop startup on real Linux")
		require.NotNil(t, result)
		require.Same(t, backend, result.Backend)
		require.Equal(t, fmt.Sprintf("landlock-v%d", linux.ABIVersion()), result.BackendName)
		require.True(t, result.ApplyState.LandlockEnforced)
		require.Same(t, linux, sandbox.CurrentLinuxBackend(), "the real enclosing boot policy must have been installed")
		folderCheckAssertOrdinaryLogs(t, logs, true)
	default:
		for _, kind := range []string{"usable", "other_error", "other_error_real"} {
			t.Run(kind, func(st *testing.T) {
				if kind == "other_error_real" && sandbox.ProbeLandlockABI() <= 0 {
					st.Skip("Landlock is missing on this kernel")
				}
				code, out := omni2357RunChild(t, folderCheckBootCase, kind)
				omni2357ParentVerdict(st, code, out)
			})
		}
	}
}

func folderCheckAssertOrdinaryLogs(t *testing.T, logs *bytes.Buffer, sawError bool) {
	t.Helper()
	warnings := 0
	for _, record := range folderCheckLogRecords(t, logs) {
		require.NotEqual(t, folderRefusedReason, record["reason"], "ordinary probe errors must not be reported as folder refusal")
		require.NotEqual(t, "sandbox.degraded", record["msg"], "an ordinary check error must not log a degradation")
		if record["msg"] == "sandbox.data_folder_check_failed" {
			require.Equal(t, "WARN", record["level"], "an ordinary check error must be logged as a warning")
			require.Equal(t, folderCheckOrdinaryCause, record["reason"], "the warning must preserve the cause of the check error")
			warnings++
		}
	}
	wantWarnings := 0
	if sawError {
		wantWarnings = 1
	}
	require.Equal(t, wantWarnings, warnings, "expected exactly one diagnostic for an unrelated error, none on success")
}

func TestSandboxFolderCheckNotCalledOutsideEnforce(t *testing.T) {
	switch kind := os.Getenv(folderCheckBootCase); kind {
	case "permissive", "off":
		mode := sandbox.Mode(kind)
		backend := newFolderCheckRecordingBackend(sandbox.ErrLandlockFolderRefused)
		result, err := applySandbox(folderCheckOptions(t.TempDir(), mode, backend))
		require.NoError(t, err)
		require.NotNil(t, result)
		require.Equal(t, mode, result.Mode)
		if mode == sandbox.ModeOff {
			require.Empty(t, backend.calls, "Off must neither check nor apply")
		} else {
			require.Equal(t, []folderCheckCall{{operation: "apply_with_mode", mode: sandbox.ModePermissive}}, backend.calls,
				"Permissive must call ApplyWithMode without checking the folder")
			require.True(t, result.ApplyState.AuditOnly)
		}
	default:
		for _, kind := range []string{"permissive", "off"} {
			t.Run(kind, func(st *testing.T) {
				code, out := omni2357RunChild(t, folderCheckBootCase, kind)
				omni2357ParentVerdict(st, code, out)
			})
		}
	}
}

func folderCheckOptions(home string, mode sandbox.Mode, backend sandbox.SandboxBackend) SandboxApplyOptions {
	return SandboxApplyOptions{
		Cfg: omni2357ChildConfig(string(mode)), HomePath: home, Backend: backend,
		Stderr: os.Stderr, GetEnv: func(string) string { return "" },
	}
}

func folderCheckHealth(t *testing.T, result *SandboxApplyResult) map[string]any {
	t.Helper()
	server := health.NewServer("127.0.0.1", 0)
	registerSandboxHealthCheck(server, result)
	mux := http.NewServeMux()
	server.RegisterOnMux(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/health", nil))
	require.Equal(t, http.StatusOK, w.Code)
	var body struct {
		Sandbox map[string]any `json:"sandbox"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.NotEmpty(t, body.Sandbox, "/health must include sandbox state")
	return body.Sandbox
}

func folderCheckCaptureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo})))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

func folderCheckLogRecords(t *testing.T, logs *bytes.Buffer) []map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(logs.Bytes()))
	var records []map[string]any
	for {
		var rec map[string]any
		err := dec.Decode(&rec)
		if errors.Is(err, io.EOF) {
			return records
		}
		require.NoError(t, err, "boot logs must decode as structured records")
		records = append(records, rec)
	}
}

func folderCheckAssertOperatorMessage(t *testing.T, message string) {
	t.Helper()
	text := strings.ToLower(message)
	require.Contains(t, text, "data folder", "name the affected folder")
	require.Regexp(t, `open|access|usable`, text, "explain the folder problem")
	require.Regexp(t, `not active|no kernel|not running|inactive|protection is off`, text, "say kernel protection is off")
	require.Regexp(t, `own checks|application.level`, text, "say which checks still apply")
	require.Contains(t, text, "docker volume", "name the remedy")
	require.Contains(t, text, "shared", "distinguish a Docker volume from a folder shared from the host")
}

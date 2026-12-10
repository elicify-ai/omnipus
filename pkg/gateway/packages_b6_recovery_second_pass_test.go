package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const b6RecoveryProbeType = "b6-startup-recovery-probe"

// oracle: CA119/RQ2/J3. This immutable test-only dependency kind exposes no
// catalog rows and changes no production kind or registry entry. Its inverse
// calls the REAL Host.TeamMemberCheck for a service-gated failure, or supplies
// a persistent dependency error. Recovery, Hosts, journals, startup and listener
// are real. No process-global mutable callback, synthetic Host or retry loop.
func init() { omnpkg.RegisterKind(b6RecoveryProbeKind{}) }

type b6RecoveryProbeKind struct{}

func (b6RecoveryProbeKind) Info() omnpkg.KindInfo {
	return omnpkg.KindInfo{Type: b6RecoveryProbeType, Schema: 1, Order: 70,
		WritePhase: omnpkg.PhaseBeforeAgents, PublishPhase: omnpkg.PhaseBeforeAgents}
}

func (b6RecoveryProbeKind) Catalog(omnpkg.Host) ([]omnpkg.CatalogItem, error) {
	return []omnpkg.CatalogItem{}, nil
}

func (b6RecoveryProbeKind) Dependencies(omnpkg.Host, []omnpkg.ElementRef) ([]omnpkg.ElementRef, error) {
	return []omnpkg.ElementRef{}, nil
}

func (b6RecoveryProbeKind) Owned(omnpkg.Host, omnpkg.ElementRef, []string) ([]omnpkg.ElementRef, error) {
	return []omnpkg.ElementRef{}, nil
}

func (b6RecoveryProbeKind) Collect(context.Context, omnpkg.Host, []omnpkg.ElementRef) (omnpkg.KindCapture, error) {
	return omnpkg.KindCapture{}, nil
}

func (b6RecoveryProbeKind) Check(omnpkg.ManifestElement, *omnpkg.Manifest, omnpkg.PayloadSource) error {
	return errors.New("b6 recovery probe is not an upload kind")
}

func (b6RecoveryProbeKind) Plan(context.Context, omnpkg.Host, []omnpkg.ManifestElement, omnpkg.PayloadSource, bool) (omnpkg.KindPlan, error) {
	return omnpkg.KindPlan{}, nil
}

func (b6RecoveryProbeKind) Write(context.Context, omnpkg.Host, *omnpkg.JournalItem, omnpkg.PayloadSource) error {
	return errors.New("b6 recovery probe must not write an import")
}

func (b6RecoveryProbeKind) Publish(context.Context, omnpkg.Host, *omnpkg.JournalItem) error {
	return errors.New("b6 recovery probe must not publish an import")
}

func (b6RecoveryProbeKind) Present(context.Context, omnpkg.Host, omnpkg.JournalItem) (bool, error) {
	return false, nil
}

func (b6RecoveryProbeKind) Undo(_ context.Context, h omnpkg.Host, it omnpkg.JournalItem) error {
	var stepErr error
	result := "recovered"
	switch it.Target {
	case "needs-services":
		stepErr = h.Workspaces().TeamMemberCheck("b6-recovery-agent")
		if errors.Is(stepErr, omnpkg.ErrNeedsRunningGateway) {
			result = "needs_running_gateway"
		} else if stepErr != nil {
			result = stepErr.Error()
		}
	case "other-error":
		stepErr = errors.New("b6 persistent inverse failure")
		result = stepErr.Error()
	case "first-pass-terminal":
		// CA119.1 control: settled in pass 1, so pass 2 must not retry it.
	default:
		return fmt.Errorf("unexpected b6 recovery target %q", it.Target)
	}
	// Independent call receipt outside staging, so real recovery's retirement
	// cannot erase the evidence. Recording never replaces the inverse outcome.
	f, err := os.OpenFile(filepath.Join(h.Home(), "b6-recovery-"+it.Target+".calls"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return errors.Join(stepErr, err)
	}
	writeErr := json.NewEncoder(f).Encode(map[string]string{"op": h.Run().Op, "result": result})
	return errors.Join(stepErr, writeErr, f.Close())
}

// not-wire-format: actual startup observations, never a response substitute.
type b6RecoveryObservation struct {
	home, operatorLog string
}

// oracle: CA119 (including its accepted audit-entry cost for still-failing
// journals), amended B6 RQ2/B6T-12 and BASE J3. The second pass is invoked ONLY
// by setupAndStartServices, not manually by this test. The occupied listener
// fails prepareListener: moving recovery below it loses the second attempts.
func b6ObserveRecoveryBeforeListener(t *testing.T) b6RecoveryObservation {
	t.Helper()
	usePackageSeams(t)
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	store := newUnlockedStore(t, home) // New synthetic key; never an operator credential.
	t.Cleanup(store.Close)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "instrument: occupy the actual gateway listen port")
	t.Cleanup(func() { require.NoError(t, occupied.Close()) })
	address, ok := occupied.Addr().(*net.TCPAddr)
	require.True(t, ok, "instrument: actual TCP address, not a guessed port")
	cfg := &config.Config{
		Gateway: config.GatewayConfig{Host: "127.0.0.1", Port: address.Port},
		Sandbox: config.OmnipusSandboxConfig{AuditLog: true}, // oracle: CA119 real-audit prerequisite; type-name-only repair.
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{Home: filepath.Join(home, "workspace"), DefaultModel: config.DefaultModel{Model: "test-model"}, MaxTokens: 4096},
			List:     []config.AgentConfig{{ID: "b6-recovery-agent", Name: "Recovery control", Type: "custom"}},
		},
	}
	require.NoError(t, os.MkdirAll(cfg.Agents.Defaults.Home, 0o700), "instrument: production-shaped workspace home for the shared auditor")
	seedAgentEntities(t, home, cfg.Agents.List)
	b6SeedRecoveryPassJournals(t, home)
	capture := b6CaptureRecoveryLog(t)
	bootRecoverImports(context.Background(), home, cfg, nil, withBootCredentials(store))
	for _, target := range []string{"needs-services", "other-error"} {
		j, readErr := omnpkg.ReadJournal(filepath.Join(home, "backups", ".staging", "b6-"+target))
		require.NoError(t, readErr, "CA119: first pass retains unfinished %s journal", target)
		require.Equal(t, omnpkg.JournalRollbackIncomplete, j.State, "CA119: first failed inverse is not a settled import")
	}
	require.Equal(t, []map[string]string{{"op": omnpkg.RunOpRecover, "result": "needs_running_gateway"}}, b6RecoveryCalls(t, home, "needs-services"), "instrument: genuine running-gateway error from the real API-nil Host on pass 1")
	require.Equal(t, []map[string]string{{"op": omnpkg.RunOpRecover, "result": "b6 persistent inverse failure"}}, b6RecoveryCalls(t, home, "other-error"), "instrument: a different, persistent error, exactly one initial attempt")
	require.Equal(t, []map[string]string{{"op": omnpkg.RunOpRecover, "result": "recovered"}}, b6RecoveryCalls(t, home, "first-pass-terminal"), "instrument: terminal control really completed in pass 1")
	require.NoDirExists(t, filepath.Join(home, "backups", ".staging", "b6-first-pass-terminal"), "instrument: pass-1 terminal control was retired by real recovery")
	messageBus := bus.NewMessageBus()
	loop := mustAgentLoop(t, cfg, messageBus, &restMockProvider{}) // Fake paid transport, never called.
	require.NotNil(t, loop.AuditLogger(), "instrument: runtime recovery must have the real audit sink enabled")
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	rs, bootErr := setupAndStartServices(ctx, cfg, credentials.SecretBundle{}, loop, messageBus, home,
		store, &SandboxApplyResult{}, tools.NewBuiltinRegistry(), tools.NewMCPRegistry(), false)
	if engine := agent.GetPlanEngine(loop); engine != nil {
		t.Cleanup(engine.Stop)
	}
	if bootErr == nil {
		stopAndCleanupServices(rs, 5*time.Second, false)
		t.Fatal("instrument: occupied listener must fail the real startup before it accepts requests")
	}
	require.ErrorContains(t, bootErr, "bind shared HTTP server", "instrument: reached prepareListener, not an earlier unrelated boot error")
	// wireInteractiveServices opened this home's shared mail pool before
	// the deliberate bind failure. The failed boot returns no services
	// handle; this pool's existing home-keyed accessor retains its owner.
	sessions := gatewayMailSessionsFor(home)
	t.Cleanup(sessions.Close)
	assert.Equal(t, []map[string]string{{"op": omnpkg.RunOpRecover, "result": "needs_running_gateway"}, {"op": omnpkg.RunOpRecover, "result": "recovered"}}, b6RecoveryCalls(t, home, "needs-services"), "CA119: one service-gated failure then one successful retry before the listener; exactly two attempts")
	assert.Equal(t, []map[string]string{{"op": omnpkg.RunOpRecover, "result": "b6 persistent inverse failure"}, {"op": omnpkg.RunOpRecover, "result": "b6 persistent inverse failure"}}, b6RecoveryCalls(t, home, "other-error"), "CA119: pass 2 retries ALL unfinished journals once, not only running-gateway errors and never a third pass")
	assert.NoDirExists(t, filepath.Join(home, "backups", ".staging", "b6-needs-services"), "J3: real recovery retires the rolled-back import")
	j, readErr := omnpkg.ReadJournal(filepath.Join(home, "backups", ".staging", "b6-other-error"))
	require.NoError(t, readErr, "CA119: persistent failure's journal remains available")
	assert.Equal(t, omnpkg.JournalRollbackIncomplete, j.State, "CA119: persistent failure remains unfinished after exactly two attempts")
	assert.Equal(t, omnpkg.ItemStateWritten, j.Items[0].State, "J3: failed inverse is not falsely checkpointed undone")
	b6RequirePassTwoLog(t, capture())
	b6RequirePassTwoAudit(t, home)
	return b6RecoveryObservation{home: home, operatorLog: capture()}
}

// oracle: immutable input journals from CA119's two error classes; only actual
// recovery/ImportLoop may change state or retire either import.
func b6SeedRecoveryPassJournals(t *testing.T, home string) {
	t.Helper()
	for _, target := range []string{"needs-services", "other-error", "first-pass-terminal"} {
		dir := filepath.Join(home, "backups", ".staging", "b6-"+target)
		require.NoError(t, omnpkg.WriteJournal(dir, omnpkg.JournalFile{
			Version: omnpkg.JournalVersionItems, State: omnpkg.JournalStarted,
			StagingID: "b6-" + target, Mode: "new", UndoPolicy: omnpkg.UndoAutomatic,
			Items: []omnpkg.JournalItem{{Ref: b6RecoveryProbeType + ":" + target, Kind: b6RecoveryProbeType,
				Target: target, Action: omnpkg.ItemActionAdd, State: omnpkg.ItemStateWritten, Phase: omnpkg.PhaseBeforeAgents}},
		}), "instrument: seed a durable unfinished import")
	}
}

func b6RecoveryCalls(t *testing.T, home, target string) []map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(home, "b6-recovery-"+target+".calls"))
	require.NoError(t, err, "instrument: recovery actually invoked %s inverse", target)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	calls := make([]map[string]string, 0, len(lines))
	for _, line := range lines {
		var call map[string]string
		require.NoError(t, json.Unmarshal([]byte(line), &call), "instrument: decode actual inverse receipt")
		calls = append(calls, call)
	}
	return calls
}

// oracle: CA119 requires the real diagnostic records to identify pass 2.
func b6CaptureRecoveryLog(t *testing.T) func() string {
	t.Helper()
	var mu sync.Mutex
	var buffer bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&sf1LockedWriter{mu: &mu, w: &buffer}, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	slog.Info("b6 log instrument control", "pass", -1)
	return func() string {
		mu.Lock()
		defer mu.Unlock()
		return buffer.String()
	}
}

func b6RequirePassTwoLog(t *testing.T, raw string) {
	t.Helper()
	control, summary, persistentError := false, false, false
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry), "instrument: actual slog JSON decodes")
		if entry["msg"] == "b6 log instrument control" {
			control = entry["pass"] == float64(-1)
		}
		if entry["pass"] != float64(2) {
			continue
		}
		if entry["msg"] == "packages: start-up recovery" {
			summary = true
			assert.Equal(t, []any{"b6-needs-services"}, entry["rolled_back"], "CA119: pass-2 log names the settled import")
			assert.Equal(t, []any{"b6-other-error"}, entry["failed"], "CA119: pass-2 log names the still-failing import")
		}
		if message, ok := entry["error"].(string); ok && strings.Contains(message, "b6 persistent inverse failure") {
			persistentError = true
		}
	}
	assert.True(t, control, "instrument: capture could observe numeric pass values including the negative control")
	assert.True(t, summary, "CA119: the actual recovery summary identifies pass 2")
	assert.True(t, persistentError, "CA119: still-failing recovery's diagnostic identifies pass 2")
}

func b6RequirePassTwoAudit(t *testing.T, home string) {
	t.Helper()
	outcomes := map[string]string{}
	for _, entry := range b2RecoveryAudit(t, home) {
		if entry.Details["pass"] != float64(2) {
			continue
		}
		stagingID, ok := entry.Details["staging_id"].(string)
		require.True(t, ok, "CA119: pass-2 audit identifies the actual staging import")
		outcome, ok := entry.Details["outcome"].(string)
		require.True(t, ok, "CA119: pass-2 recovery outcome is explicit")
		assert.NotContains(t, outcomes, stagingID, "CA119: no duplicate pass-2 audit for an import")
		outcomes[stagingID] = outcome
	}
	assert.Equal(t, map[string]string{"b6-needs-services": string(omnpkg.JournalRolledBack), "b6-other-error": string(omnpkg.JournalRollbackIncomplete)}, outcomes,
		"CA119: real audit details.pass=2 identifies both the recovered import and the accepted still-failing-journal audit; absent/string-valued pass cannot count")
}

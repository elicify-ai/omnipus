package browser

// parity_helpers_test.go — shared wiring for the TestParity_* acceptance
// tests (spec §Test-Driven Development Plan: `pkg/tools/browser/parity_*_test.go`,
// one file per requirement area, names TestParity_S<nnn>_<n>_…).
//
// Two rules from the spec govern everything here:
//
//   - "No silent skipping": the parity tests run in the job where a missing
//     Chrome is a FAILURE, not a skip. They deliberately call neither
//     skipIfNoBrowser nor any other skip gate — requireBrowserOrFail fails
//     the test when no usable Chrome exists.
//
//   - The tests drive the REGISTERED TOOLS by name and their JSON
//     arguments/results only — never production internals. Every call goes
//     the way an agent's call arrives: parityExec → registry
//     .ExecuteWithContext with a session key, an owner and the turn's id.
//     Only that path refuses unknown options (M-65) centrally and carries
//     result notes; a direct tool.Execute bypasses both, so a parity row
//     driven that way would say nothing about what an agent sees. A direct
//     tool.Execute is left only where a row deliberately tests the tool
//     OBJECT itself, and the row says why in a comment.
//
// Expected values come from the spec
// (docs/internal/specs/browser-agent-parity-spec.md), never from today's
// behaviour. Where a scenario needs an argument or tool that does not exist
// yet, the test dies LOUDLY with "BLOCKED: …" naming the spec reference —
// a skipped or silently-absent requirement is invisible; a BLOCKED fatal is
// not.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// parityPages starts the spec's shared test pages (three sites on one
// listener) for a parity test.
func parityPages(t *testing.T) *browserpages.Server {
	t.Helper()
	return browserpages.Start(t)
}

// parityTurnID is the turn id every parity call carries. The turn scope —
// the call's own tab set, the control gate's per-turn deferral ledger — is
// per-TURN (ADR-085), so a call without a turn id would exercise a state no
// real call can be in: nothing could ever close the set or count its
// refusals.
const parityTurnID = "parity-turn-2306"

// paritySessionKey is the chat session key the parity calls arrive under;
// parityOwner is the authenticated owner stamped for them (a chat session an
// agent created has none — empty means unowned, pkg/tools/base.go).
const (
	paritySessionKey = "webchat:parity-2306"
	parityOwner      = ""
)

// parityAgentCtx is the context an agent's browser call arrives with: the
// chat session key, its owner and the turn's id.
func parityAgentCtx(ctx context.Context, sessionKey, owner, turnID string) context.Context {
	ctx = tools.WithSessionKey(ctx, sessionKey)
	ctx = tools.WithSessionOwner(ctx, owner)
	return tools.WithTurnID(ctx, turnID)
}

// parityArgs sends every argument map through JSON once, so a test can no
// longer pass a Go-only type a real call never has ([]map, []string, int —
// a real call's arguments arrive as decoded JSON): Marshal, then Unmarshal
// into map[string]any, and hand THAT to the tool. A failed Marshal is a
// test error, never a quietly-stripped field (it repairs many
// rows at once).
func parityArgs(t *testing.T, args map[string]any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(args)
	require.NoError(t, err, "the test's own arguments must marshal (a Go-only type leaked into a parity call): %v", args)
	var through map[string]any
	require.NoError(t, json.Unmarshal(raw, &through), "the marshalled arguments must unmarshal")
	return through
}

// parityExec runs a tool BY NAME the way an agent's call arrives — through
// registry.ExecuteWithContext. This is the parity suite's ONE call path:
// unknown options are refused centrally (M-65) exactly where an agent's call
// is refused, and result notes ride on the result exactly where an agent
// sees them. The argument map goes through JSON once first (parityArgs).
func parityExec(t *testing.T, reg *tools.ToolRegistry, name string, args map[string]any) *tools.ToolResult {
	t.Helper()
	return reg.ExecuteWithContext(
		parityAgentCtx(context.Background(), paritySessionKey, parityOwner, parityTurnID),
		name, parityArgs(t, args), "", "", nil)
}

// parityExecCtx is parityExec with a caller-supplied base context — for the
// rare row that needs its own deadline or cancellation (S-002.8's turn-end
// cancellation). The session key, owner and turn id are stamped the same way,
// and the argument map goes through JSON once first (parityArgs).
func parityExecCtx(t *testing.T, reg *tools.ToolRegistry, name string, ctx context.Context, args map[string]any) *tools.ToolResult {
	t.Helper()
	return reg.ExecuteWithContext(
		parityAgentCtx(ctx, paritySessionKey, parityOwner, parityTurnID),
		name, parityArgs(t, args), "", "", nil)
}

// parityCfg is the browser config for the parity tests: headless, real
// Chrome found by requireBrowserOrFail (fail, never skip), the spec's page
// timeout, a fresh profile.
func parityCfg(t *testing.T) BrowserConfig {
	t.Helper()
	return parityCfgProfile(t, t.TempDir())
}

// parityCfgProfile is parityCfg with a caller-chosen profile dir (S-014.13
// must find the Chrome process by its --user-data-dir).
func parityCfgProfile(t *testing.T, profileDir string) BrowserConfig {
	t.Helper()
	skipBrowserInCI(t)
	return BrowserConfig{
		Enabled:         true,
		Headless:        true,
		PageTimeout:     15 * time.Second,
		ProfileDir:      profileDir,
		TrustPathChrome: true,
		ExecPath:        requireBrowserOrFail(t),
	}
}

// parityRegistry boots a real browser on the parity config and registers the
// shipped tools against it. The SSRF allowlist admits exactly the three
// hostnames the test pages answer on (127.0.0.1, localhost, c.localhost —
// the spec's "three sites" of the test pages table).
func parityRegistry(t *testing.T) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	return parityRegistryProfile(t, t.TempDir())
}

// parityRegistryProfile is parityRegistry with a caller-chosen profile dir.
func parityRegistryProfile(t *testing.T, profileDir string) (*tools.ToolRegistry, *BrowserManager) {
	t.Helper()
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	registry := tools.NewToolRegistry()
	mgr, err := registerToolsForTest(t, registry, parityCfgProfile(t, profileDir), ssrf, true /* evaluateEnabled */, t.TempDir(), true)
	require.NoError(t, err)
	t.Cleanup(mgr.Shutdown)
	return registry, mgr
}

// parityNavigate drives browser_navigate BY NAME through the registry — the
// same one call path as parityExec — and fails the test when it does not
// succeed. Most scenarios start from a loaded page. (The
// old body called Execute directly, past the registry, so recording and
// result notes missed every setup navigate.)
func parityNavigate(t *testing.T, registry *tools.ToolRegistry, url string) {
	t.Helper()
	res := parityExec(t, registry, "browser_navigate", map[string]any{"url": url})
	require.NotNil(t, res)
	require.False(t, res.IsError, "navigate to %s must succeed; got: %s", url, res.ForLLM)
}

// needTool fails the test with BLOCKED when a spec-required tool is not
// registered. Never a skip: the missing registration is the finding.
func needTool(t *testing.T, registry *tools.ToolRegistry, name, specRef string) {
	t.Helper()
	if _, ok := registry.Get(name); !ok {
		t.Fatalf("BLOCKED: %s is not registered — required by %s", name, specRef)
	}
}

// needParam fails the test with BLOCKED when a spec-required argument is
// missing from the tool's declared parameters.
func needParam(t *testing.T, registry *tools.ToolRegistry, toolName, key, specRef string) {
	t.Helper()
	if !toolHasParam(t, registry, toolName, key) {
		t.Fatalf("BLOCKED: %s has no %q argument — required by %s", toolName, key, specRef)
	}
}

// toolHasParam reports whether the named tool declares the argument key in
// its parameter schema.
func toolHasParam(t *testing.T, registry *tools.ToolRegistry, toolName, key string) bool {
	t.Helper()
	tool, ok := registry.Get(toolName)
	if !ok {
		return false
	}
	props, _ := tool.Parameters()["properties"].(map[string]any)
	_, found := props[key]
	return found
}

// refusalOf returns the raw refusal text of an expected-error result,
// failing the test when the call unexpectedly SUCCEEDED (a refusal that
// became a success is the worst kind of drift).
func refusalOf(t *testing.T, res *tools.ToolResult) string {
	t.Helper()
	require.NotNil(t, res, "the call must return a result")
	require.True(t, res.IsError, "the call must be refused; got success: %s", res.ForLLM)
	return res.ForLLM
}

// wantRefusal asserts an error result whose text starts with the tool's own
// name and a colon (spec §Messages: "All start with the tool's name and a
// colon") and contains every fixed part of the message. <…> fill-ins are
// matched by their stable surrounding text, never by exact rendering.
func wantRefusal(t *testing.T, res *tools.ToolResult, toolName string, fixedParts ...string) {
	t.Helper()
	text := refusalOf(t, res)
	require.True(t, len(text) >= len(toolName)+2 && text[:len(toolName)] == toolName && text[len(toolName)] == ':',
		"the refusal must start with %q and a colon (spec §Messages); got: %s", toolName, text)
	for _, part := range fixedParts {
		require.Contains(t, text, part, "the refusal must name %q; got: %s", part, text)
	}
}

// wantDeferred asserts a control-gate DEFERRAL (ADR-085 D2): while a person
// drives, a gated call did not run — but the result is NOT an error. IsError
// stays false and the structural signal result.Deferred is set (gate
// "browser_control"), with M-67's person-driving explanation in the
// model-facing text. The prose check alone would let a wording change be the
// only way to notice the gate died, so the structural field is asserted
// first; it is what the turn engine's ledger reads (FR-013).
func wantDeferred(t *testing.T, res *tools.ToolResult, toolName string, fixedParts ...string) {
	t.Helper()
	require.NotNil(t, res, "the call must return a result")
	require.False(t, res.IsError,
		"a deferral is not an error (ADR-085 D2); got: %s", res.ForLLM)
	require.NotNil(t, res.Deferred,
		"the result must carry the structural deferral signal (result.Deferred), not prose only; got: %s", res.ForLLM)
	require.Equal(t, "browser_control", res.Deferred.Gate,
		"the deferral names its gate")
	require.True(t, len(res.ForLLM) > len(toolName) && res.ForLLM[:len(toolName)] == toolName && res.ForLLM[len(toolName)] == ':',
		"the deferral starts with %q and a colon (spec §Messages); got: %s", toolName, res.ForLLM)
	for _, part := range fixedParts {
		require.Contains(t, res.ForLLM, part, "the deferral must name %q; got: %s", part, res.ForLLM)
	}
}

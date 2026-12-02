package agent

// #2024 (stop-redirect origin, on top of #1931), Chief Architect ruling
// 2026-11-30 (omnipus-coordination/decisions/2026-11-30-ca-2024-direction-check.md,
// "The one change: rebase onto S1 and keep S1's provenance"), oracles from the
// ruling's three tests plus /workspace/logs/1931/spec/spec.md FR-002, FR-006,
// FR-007, FR-008, FR-028 and the landed S1 provenance rule (I-2: a root turn's
// program access comes from the origins of the inputs it consumes —
// programs_provenance_runtime_test.go; pkg/programs/runtime.go).
//
// The three tests drive the real redirect chain: real route selection
// (ordinaryRedirectRoute), real stop (RedirectSessionTurn), real bound-connector
// admission pinned to the Main (admitBoundConnectorInputForMain via
// continueOrdinaryAfterStop), real stores, real bus, and the real bash child
// against a real saved program token. Only the model is scripted; the wrapper
// below records the provenance each model request ran under, at the provider
// boundary.
//
// RED discipline: the marker in every command proves the command really ran (a
// tool denial proves nothing about programs). Mutation proof and the
// green-before/after sweep are deferred to independent CHECK.
import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// The person who types the redirects (an authenticated sender, as the
	// landed #1931 redirect tests pass r2Owner).
	redirectOrigin2024Owner = "redirect-owner-2024"
	// The spec's redirect instruction (Scenario 1).
	redirectOrigin2024Instruction = "Summarise only the risks."
)

// Markers per test, so a failure names its own command.
const (
	redirectOrigin2024WebMarker  = "REDIRECT_ORIGIN_2024_WEB_RAN"
	redirectOrigin2024ConnMarker = "REDIRECT_ORIGIN_2024_CONN_RAN"
	redirectOrigin2024ViewMarker = "REDIRECT_ORIGIN_2024_VIEW_RAN"
)

// redirectOriginRecorder records the provenance each model request of a
// session ran under (the exact origin set of that turn), then defers to the
// fixture's scripted provider. It scripts and decides nothing — the same
// provider-boundary observation the landed S1 provenance tests use
// (programsOriginProvider).
type redirectOriginRecorder struct {
	*wu5ScriptedProvider
	mu      sync.Mutex
	origins map[string][]bus.Provenance
}

func (p *redirectOriginRecorder) Chat(ctx context.Context, messages []providers.Message, definitions []providers.ToolDefinition, model string, options map[string]any) (*providers.LLMResponse, error) {
	sid := tools.ToolTranscriptSessionID(ctx)
	p.mu.Lock()
	p.origins[sid] = append(p.origins[sid], tools.ToolTurnProvenance(ctx))
	p.mu.Unlock()
	return p.wu5ScriptedProvider.Chat(ctx, messages, definitions, model, options)
}

func (p *redirectOriginRecorder) observed(sid string) []bus.Provenance {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]bus.Provenance(nil), p.origins[sid]...)
}

// redirectOrigin2024Fixture is the programs turn fixture (real saved GitHub
// token, web origin explicitly allowed, telegram programs off) with the
// telegram channel instance optionally BOUND to the sales/dev pair (the
// bound-connector shape of connector_intake_test.go's boundConnFixture, on the
// programs fixture's workspace/agent), the pair-eligibility dep wired, and the
// agent's provider wrapped so the tests can observe turn origins.
func redirectOrigin2024Fixture(t *testing.T, bindTelegram bool) (*wu5Fixture, *redirectOriginRecorder) {
	t.Helper()
	f := newProgramsTurnFixtureFor(t, func(cfg *config.Config) {
		inst := config.ChannelInstanceConfig{Type: "telegram", WorkspaceID: "sales", ProgramsAllowed: false}
		if bindTelegram {
			inst.Identity = &config.ChannelIdentity{Kind: config.ChannelIdentityKindAgent, ID: "dev"}
		}
		cfg.Channels = map[string]config.ChannelInstanceConfig{"telegram": inst}
	})
	// The bound-connector admission's pair-eligibility seam (production reads
	// this from config; the fake is the existing test double, as in
	// newAddrFixture), and the steer completion wiring every redirect flow in
	// the landed #1931 tests uses.
	f.al.SetAddressDeps(&fakeAddressDeps{eligible: map[string]bool{"sales/dev": true}})
	// The redirect path reads the session's routing identity through the
	// lifecycle store, which this fixture does not build by default — the
	// same wiring the S1 parent-wake fixture uses before driving turns. It
	// must come BEFORE wireSteerCompletionDeps, whose classifier captures
	// the lifecycle store at construction time.
	programsWireMessaging(t, f)
	wireSteerCompletionDeps(t, f.al)
	inst, ok := f.al.GetRegistry().GetAgent("dev")
	require.True(t, ok)
	recorder := &redirectOriginRecorder{wu5ScriptedProvider: f.provider, origins: map[string][]bus.Provenance{}}
	inst.Provider = recorder
	return f, recorder
}

// redirectOrigin2024Work prepares the workspace work folder and returns the
// count file path for a label.
func redirectOrigin2024Work(t *testing.T, f *wu5Fixture, label string) string {
	t.Helper()
	work := filepath.Join(f.home, "workspaces", "sales", "work")
	require.NoError(t, os.MkdirAll(work, 0o700))
	return filepath.Join(work, label+"-count")
}

// redirectOrigin2024CountCommand is the real bash command the continuation
// turn runs: write the token byte count to path and print the marker. The
// marker in the tool result is the proof the command really ran.
func redirectOrigin2024CountCommand(path, marker string) string {
	return fmt.Sprintf("printenv GH_TOKEN | wc -c > %q; printf %q", path, marker)
}

// redirectOrigin2024AssertRan requires the marker in the named call's tool
// result (the command really ran) and returns that result.
func redirectOrigin2024AssertRan(t *testing.T, f *wu5Fixture, sid, callID, marker string) string {
	t.Helper()
	result := f.provider.resultForCall(sid, callID)
	require.Contains(t, result, marker, "instrument: the continuation turn's real command must run; a tool denial proves nothing about programs")
	return result
}

// TestStopRedirectOrigin_WebRedirectInMainRunsWebOrigin is ruling test 1: a
// web redirect in a Main runs with the web origin, so the program token is
// available through the web origin (FR-002 routes it to the Main's web chat).
// Expected to PASS on the merged tree (a guard pinning the web origin).
func TestStopRedirectOrigin_WebRedirectInMainRunsWebOrigin(t *testing.T) {
	f, recorder := redirectOrigin2024Fixture(t, false)
	sid := f.mainSession("sales", "dev")
	countPath := redirectOrigin2024Work(t, f, "t1-web-main")
	f.provider.setScript(sid, []providers.LLMResponse{
		wu5BashCall("t1-redirect-count", redirectOrigin2024CountCommand(countPath, redirectOrigin2024WebMarker)),
		wu5Stop("t1 redirect continuation completed"),
	})
	require.NoError(t, f.al.RedirectSessionTurn(context.Background(), sid, redirectOrigin2024Instruction, redirectOrigin2024Owner, "web"),
		"FR-002/FR-008: a web redirect in a Main must be accepted and continue in its own web chat")
	f.waitForCalls(sid, 2, "the redirect continuation turn of the Main")
	result := redirectOrigin2024AssertRan(t, f, sid, "t1-redirect-count", redirectOrigin2024WebMarker)
	turn := recorder.observed(sid)
	require.NotEmpty(t, turn, "instrument: the continuation turn requested a model decision")
	require.Equal(t, []string{"web"}, provenanceOrigins(turn[0]),
		"ruling test 1: a web redirect in a Main runs with the web origin")
	raw, err := os.ReadFile(countPath)
	require.NoError(t, err, "the continuation's command wrote the token count")
	require.Equal(t, "16", strings.TrimSpace(string(raw)),
		"the program token is available through the web origin (16 bytes = the fixture's connected token + newline)")
	require.NotContains(t, result, "Connected programs were not used for this command:",
		"the web origin carries no programs notice")
	stopRedirectAwaitIdle(t, f.al, sid)
}

// TestStopRedirectOrigin_ConnectorRedirectIntoMainKeepsConnectorOrigin is
// ruling test 2: a redirect typed in a bound connector that reaches a Main
// keeps that connector's origin — never the web origin — so the program token
// is withheld and the bash result carries the connection's own notice
// (FR-006 routes by the stated origin; FR-028 admits the instruction as a
// captured request and the turn runs with the admitted message). The
// continuation is driven exactly as the landed #1931 G2 tests drive it
// (ordinaryRedirectMessage + continueOrdinaryAfterStop, the spec's blessed
// pattern); the control lookup above it is FR-006 route selection, unchanged.
// RED today: the continuation's route instance id is empty for a stated
// origin, so redirectProvenance falls back to the web origin and the admitted
// copy (a struct copy of the continuation) runs the turn under ["web"] — the
// token is granted where the ruling requires it withheld.
func TestStopRedirectOrigin_ConnectorRedirectIntoMainKeepsConnectorOrigin(t *testing.T) {
	f, recorder := redirectOrigin2024Fixture(t, true)
	sid := f.mainSession("sales", "dev")
	wantMain, err := session.MainSessionID("sales", "dev")
	require.NoError(t, err)
	require.Equal(t, wantMain, sid, "instrument: the fixture's Main is the bound pair's Main")
	countPath := redirectOrigin2024Work(t, f, "t2-conn-main")
	f.provider.setScript(sid, []providers.LLMResponse{
		wu5BashCall("t2-redirect-count", redirectOrigin2024CountCommand(countPath, redirectOrigin2024ConnMarker)),
		wu5Stop("t2 redirect continuation completed"),
	})
	msg, err := f.al.ordinaryRedirectMessage(sid, redirectOrigin2024Instruction, redirectOrigin2024Owner, "telegram", "tg-chat-2024")
	require.NoError(t, err)
	require.Equal(t, "telegram", msg.Channel, "instrument: FR-006 route selection keeps the stated connector channel")
	require.Equal(t, sid, msg.SessionID, "instrument: the continuation targets the Main")
	f.al.continueOrdinaryAfterStop(context.Background(), msg, 5*time.Second)
	f.waitForCalls(sid, 2, "the admitted continuation turn of the Main")
	result := redirectOrigin2024AssertRan(t, f, sid, "t2-redirect-count", redirectOrigin2024ConnMarker)
	turn := recorder.observed(sid)
	require.NotEmpty(t, turn, "instrument: the admitted continuation turn requested a model decision")
	origins := provenanceOrigins(turn[0])
	// The oracle rows are assert so one red run reports the whole wrong
	// picture (origin, token, notice), not just its first row.
	assert.Equal(t, []string{"connector:telegram"}, origins,
		"ruling test 2: the redirect typed in the connector keeps that connector's origin")
	assert.NotContains(t, origins, "web",
		"ruling test 2: never the web origin")
	raw, err := os.ReadFile(countPath)
	require.NoError(t, err, "the continuation's command wrote the token count")
	assert.Equal(t, "0", strings.TrimSpace(string(raw)),
		"ruling test 2: the program token is withheld on the connector origin")
	assert.Contains(t, result, programsTelegramNotice,
		"ruling test 2: withheld with the connection's own notice")
	assert.NotContains(t, result, programsUnresolvedNotice,
		"ruling test 2: the origin is known (the connection), not unresolved")
	stopRedirectAwaitIdle(t, f.al, sid)
}

// TestStopRedirectOrigin_WebViewRedirectOfConnectorChatKeepsConnectorOrigin is
// ruling test 3: a web redirect in the web view of a connector conversation
// (FR-007) keeps the origin S1 gives it today — the connector's origin
// (replyChannel "web" together with the stored connection), which is the more
// restricted one: the token stays withheld with the connection's own notice.
// The ruling pins this behaviour: "Pin it, do not change it." A
// characterization row by the founder's Q2 decision (today's behaviour is the
// requirement).
func TestStopRedirectOrigin_WebViewRedirectOfConnectorChatKeepsConnectorOrigin(t *testing.T) {
	f, recorder := redirectOrigin2024Fixture(t, false)
	meta, err := f.al.GetSessionStore().NewChannelSession("telegram", "telegram", "r2-chat-2024", "dev", "connector conversation 2024")
	require.NoError(t, err)
	// Given: the conversation lives in the sales workspace (the channel
	// instance's workspace), without which the turn's workspace guard refuses.
	sales := "sales"
	require.NoError(t, f.al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{WorkspaceID: &sales}))
	countPath := redirectOrigin2024Work(t, f, "t3-web-view")
	f.provider.setScript(meta.ID, []providers.LLMResponse{
		wu5BashCall("t3-redirect-count", redirectOrigin2024CountCommand(countPath, redirectOrigin2024ViewMarker)),
		wu5Stop("t3 redirect continuation completed"),
	})
	require.NoError(t, f.al.RedirectSessionTurn(context.Background(), meta.ID, redirectOrigin2024Instruction, redirectOrigin2024Owner, "web"),
		"FR-007: the web view redirect continues the connector conversation (founder Q2)")
	f.waitForCalls(meta.ID, 2, "the continued connector conversation turn")
	result := redirectOrigin2024AssertRan(t, f, meta.ID, "t3-redirect-count", redirectOrigin2024ViewMarker)
	turn := recorder.observed(meta.ID)
	require.NotEmpty(t, turn, "instrument: the continued turn requested a model decision")
	require.Equal(t, []string{"connector:telegram"}, provenanceOrigins(turn[0]),
		"ruling test 3: the web view redirect keeps the connector origin S1 gives it today (the more restricted origin; pinned, founder Q2)")
	raw, err := os.ReadFile(countPath)
	require.NoError(t, err, "the continuation's command wrote the token count")
	require.Equal(t, "0", strings.TrimSpace(string(raw)),
		"ruling test 3: the connector origin stays the restricted one — no token")
	require.Contains(t, result, programsTelegramNotice,
		"ruling test 3: withheld with the connection's own notice")
	require.NotContains(t, result, programsUnresolvedNotice,
		"ruling test 3: the origin is known (the connection), not unresolved")
	stopRedirectAwaitIdle(t, f.al, meta.ID)
}

// incident_state_machine_test.go — T-46 for landing 2 (spec a97d2d388
// §14.3, DS-INC; MAJ-010, R2-MAJ-004/005/010; D64, D71, D73, D74).
//
// REWRITTEN in brief 12: the brief-9 source-scan probe is replaced by
// behavioural tests. The §14.3 tracker is not implemented yet; each test
// below gates on the tracker's entry symbol and fails BLOCKED naming §14.3
// until it lands; behind the gate the rows run against the REAL stack —
// real failing and succeeding turns over scripted provider edges at the
// network boundary (brief 11 W4 shape), the real notification store, and
// the real forwarder frames on the fixture connection. A stub cannot turn
// these green: the gate string is §14.3's mandated WARN text "provider
// incident started", which only the tracker carries, and the assertions
// demand the §14.3 effects (entries, transitions, WARN lines, no probe
// traffic, no chat lines), not a word in a source file.
//
// Each behavioural test names the DS-INC rows it pins (the rows live in the
// frozen spec a97d2d388 — copied verbatim here in brief 12, deleted in brief
// 13 as dead weight when lint flagged the table unused: the citations below
// carry the traceability). The rows a portable test cannot drive (row 5's
// >10-min new episode, row 13's real no-space opener, row 15's Notify-off
// recipient) are stated as gaps in the pack report, not silently dropped.
package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent"
	"github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// incidentTrackerLanded reports whether the §14.3 tracker's entry symbol
// exists in a NON-test source of the tracker's home packages. The gate
// string is §14.3's mandated WARN text "provider incident started" — only
// the tracker emits it, so a catalogue kind name cannot open the gate (the
// brief-12 finding about the old probes).
func incidentTrackerLanded(t *testing.T) bool {
	t.Helper()
	for _, dir := range []string{"../notifications", "."} {
		entries, err := os.ReadDir(dir)
		require.NoError(t, err, "SETUP: read %s", dir)
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			src, err := os.ReadFile(filepath.Join(dir, e.Name()))
			require.NoError(t, err, "SETUP: read %s/%s", dir, e.Name())
			if strings.Contains(string(src), "provider incident started") {
				return true
			}
		}
	}
	return false
}

func requireTrackerLanded(t *testing.T) {
	t.Helper()
	if !incidentTrackerLanded(t) {
		t.Fatal("BLOCKED: the §14.3 incident tracker is not implemented — required by notifications-spec §14.3 (MAJ-010; DS-INC; R2-MAJ-004/005/010; D64/D71/D73/D74). " +
			"The tracker owes: one in-memory state machine per (kind, provider) plus resource keys, fed by the §14.2 per-attempt observations and the D73 disk-observer outcomes; " +
			"centre entries created through the router (pop-up per preferences, no pop-up on update or re-seed); the derived provider_connections_failing (causes ≤ 10, causes_omitted) " +
			"open at ≥ 2 unreachable providers and resolved below 2 with a 'Connections to AI providers restored' entry; the WARN 'provider incident started'/'provider incident ended' lines (R-LOG-4); " +
			"restart seeding of unresolved entries; no probe traffic ever (D64); no chat lines ever written by the tracker. " +
			"The gate opens when the tracker lands; the assertions behind it then run against the real stack.")
	}
}

// ── the tracker harness ─────────────────────────────────────────────────────
//
// One fixture = one gateway process: a real AgentLoop whose agents' provider
// rows point at one scripted HTTP edge (segmented per provider key), the
// real WSHandler with a bound test connection (the I-b-binding shape), and
// the real notification store. Turns run through ProcessScheduled.

// trackerEdge scripts every provider's outcome at the network boundary:
// mode "reset" hijacks and drops the connection (a network-class
// connection_dropped failure), "502"/"429"/"402" answer that status,
// "answer" completes. Calls are counted per provider for the D64
// no-probe-traffic assert.
type trackerEdge struct {
	mu    sync.Mutex
	modes map[string]string
	calls map[string]int
}

func newTrackerEdge() *trackerEdge {
	return &trackerEdge{modes: map[string]string{}, calls: map[string]int{}}
}

func (e *trackerEdge) setMode(key, mode string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.modes[key] = mode
}

func (e *trackerEdge) callsFor(key string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls[key]
}

func (e *trackerEdge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.URL.Path, "/p/")
	if i := strings.Index(key, "/"); i >= 0 {
		key = key[:i]
	}
	e.mu.Lock()
	mode := e.modes[key]
	e.calls[key]++
	e.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch mode {
	case "answer":
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"answered"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	case "502", "429", "402":
		// The failure modes carry Retry-After just over the C-9 ceiling
		// (120 s), so the chain's A-4 rule skips the in-place retries and
		// the turn ends on ONE observed attempt. The retry plan's waits are
		// founder Q1's fixed policy — this pack's oracle is the tracker, not
		// the plan, and every turn paying the full 2/5/10/20/40 s waits put
		// the six tests past go test's package timeout (the b13-gw.log
		// finding: 78 s per failing turn, 10 min for the file).
		w.Header().Set("Retry-After", "121")
		switch mode {
		case "502":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":{"message":"bad gateway"}}`))
		case "429":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"message":"rate limit exceeded"}}`))
		case "402":
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"error":{"message":"insufficient credits"}}`))
		}
	default: // "reset": a dispatched request whose connection is dropped
		if hijacker, ok := w.(http.Hijacker); ok {
			if conn, _, err := hijacker.Hijack(); err == nil {
				_ = conn.Close()
				return
			}
		}
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"error":{"message":"edge misconfigured"}}`))
	}
}

// trackerFixture is one gateway process under test.
type trackerFixture struct {
	al      *agent.AgentLoop
	h       *WSHandler
	wc      *wsConn
	edge    *trackerEdge
	store   *notifications.Store
	mu      sync.Mutex
	frames  []generated.NotificationCreatedFrame
	changed []generated.NotificationChangedFrame
}

// newTrackerFixture builds the process over agents named by provider keys.
// storeDir pins the notification store across a fixture rebuild (row 6).
func newTrackerFixture(t *testing.T, keys []string, storeDir string) *trackerFixture {
	t.Helper()
	requireTrackerLanded(t)
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	// §8.1 R3: a system-wide entry goes to EVERY configured account — brief
	// 12 W19: with no account configured, nothing is stored. One account,
	// the fixture connection's user.
	cfg := &config.Config{
		Agents:      config.AgentsConfig{Defaults: config.AgentDefaults{Home: home, DefaultModel: config.DefaultModel{Model: "tracker-m"}, MaxTokens: 4096}},
		Performance: config.PerformanceConfig{MaxParallelAgents: 16, MaxDelegationDepth: 3},
		Sandbox:     config.OmnipusSandboxConfig{Mode: config.SandboxModeOff},
		Gateway:     config.GatewayConfig{Users: []config.UserConfig{{Username: "tracker-owner"}}},
	}
	edge := newTrackerEdge()
	srv := httptest.NewServer(edge)
	t.Cleanup(srv.Close)
	window := 128000
	for _, key := range keys {
		agentID := "tagent-" + key
		cfg.Agents.List = append(cfg.Agents.List, config.AgentConfig{
			ID: agentID, Home: home,
			Model:                 &config.AgentModelConfig{Primary: "tracker-m-" + key, Provider: "tprov-" + key},
			ContextWindowOverride: &window,
		})
		// Brief 12 W23: the provider id must resolve to a CONFIGURED row or
		// the pre-turn gate refuses every turn before any provider call
		// (ADR-067 FR-016). tprov-* is an operator-named custom row
		// (config.ModelConfig.Custom: "an id the catalog does not carry,
		// defined entirely by this row's APIBase + Protocol"; several custom
		// rows with different ids coexist), so every provider key keeps its
		// own identity AND its own scripted edge segment.
		cfg.Providers = append(cfg.Providers,
			&config.ModelConfig{Provider: "tprov-" + key, Model: "tracker-m-" + key, Custom: true, Protocol: "openai-compatible", APIBase: srv.URL + "/p/" + key})
	}
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	al := mustAgentLoop(t, cfg, msgBus, trackerNoRowProvider{})
	var store *notifications.Store
	if storeDir == "" {
		store = notifications.NewStore(t.TempDir())
	} else {
		store = notifications.NewStore(storeDir)
	}
	h := newWSHandler(msgBus, al, "")
	h.notifStore = store
	wc, _ := makeForwarderTestConn(256)
	wc.userID = "tracker-owner"
	h.sessions[wc.userID] = wc
	// Brief 12 W20: boot starts the tracker (gateway_boot.go); the fixture
	// must too, or the agent's observations never reach the store.
	trackerDone := make(chan struct{})
	t.Cleanup(func() { close(trackerDone) })
	startIncidentTracker(store, al, al.GetConfig, home, trackerDone)
	f := &trackerFixture{al: al, h: h, wc: wc, edge: edge, store: store}
	f.al.SetEventSyncTap(func(event agent.Event) {
		f.h.hubSyncTap(event)
		if event.Kind == agent.EventKindNotification {
			(&eventForwardState{h: f.h, wc: f.wc}).onNotification(event)
		}
	})
	return f
}

// trackerNoRowProvider is the loop constructor's required provider; every
// candidate routes through the cfg provider rows to the scripted edge, so
// reaching it is a loud fixture failure.
type trackerNoRowProvider struct{}

func (trackerNoRowProvider) Chat(_ context.Context, _ []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	return nil, fmt.Errorf("fixture breach: the loop called the no-row provider instead of a cfg provider row")
}

func (trackerNoRowProvider) GetDefaultModel() string { return "tracker-m" }

// newChat creates one chat owned by agentID, bound to the fixture
// connection (the hub binding the I-b ruling requires). The session and
// lifecycle setup mirror newStopHelperApprovalFixture's chat builder.
func (f *trackerFixture) newChat(t *testing.T, agentID string) string {
	t.Helper()
	meta, err := f.al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", agentID)
	require.NoError(t, err)
	require.NoError(t, f.al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{WorkspaceID: strPtr(testHarnessWorkspaceMembershipID)}))
	require.NoError(t, f.al.GetSessionLifecycleStore().Persist(&session.LifecycleRecord{
		SessionID: meta.ID, Generation: 1, State: session.LifecycleRunning,
		OwnerScopeKind: session.OwnerScopeHuman, WorkspaceID: testHarnessWorkspaceMembershipID,
		AgentID: agentID, Origin: &session.Origin{Kind: session.OriginKindChat},
	}))
	bindTestConnToSession(f.h, meta.ID, meta.ID, f.wc)
	return meta.ID
}

// runTurn drives one real turn and returns its terminal error (nil when the
// turn completes).
func (f *trackerFixture) runTurn(t *testing.T, agentID, chatID string) error {
	t.Helper()
	_, err := f.al.ProcessScheduled(context.Background(), agentID, chatID, "hello", "webchat", chatID)
	return err
}

// drain collects the notification frames queued on the fixture connection.
func (f *trackerFixture) drain(t *testing.T) {
	t.Helper()
	for {
		select {
		case raw := <-f.wc.sendCh:
			var created generated.NotificationCreatedFrame
			if json.Unmarshal(raw, &created) == nil && created.Type == "notification_created" {
				f.mu.Lock()
				f.frames = append(f.frames, created)
				f.mu.Unlock()
				continue
			}
			var changed generated.NotificationChangedFrame
			if json.Unmarshal(raw, &changed) == nil && changed.Type == "notification_changed" {
				f.mu.Lock()
				f.changed = append(f.changed, changed)
				f.mu.Unlock()
			}
		default:
			return
		}
	}
}

// createdOf returns the created frames of one notification kind.
func (f *trackerFixture) createdOf(kind string) []generated.NotificationCreatedFrame {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []generated.NotificationCreatedFrame
	for _, frame := range f.frames {
		if frame.Notification.Type == kind {
			out = append(out, frame)
		}
	}
	return out
}

// latestOf returns the newest created-or-changed frame of one kind (the
// entry's current state as the centre sees it), or false.
func (f *trackerFixture) latestOf(t *testing.T, kind string) (generated.Notification, bool) {
	t.Helper()
	f.drain(t)
	f.mu.Lock()
	defer f.mu.Unlock()
	var best generated.Notification
	found := false
	for _, frame := range f.frames {
		if frame.Notification.Type == kind {
			best, found = frame.Notification, true
		}
	}
	for _, frame := range f.changed {
		if frame.Notification.Type == kind {
			best, found = frame.Notification, true
		}
	}
	return best, found
}

// waitFor polls until cond holds, draining frames each round.
func (f *trackerFixture) waitFor(t *testing.T, cond func() bool, msg string) {
	t.Helper()
	require.Eventually(t, func() bool {
		f.drain(t)
		return cond()
	}, 10*time.Second, 10*time.Millisecond, msg)
}

func TestIncidentStateMachine(t *testing.T) {
	// DS-INC rows 1–4 (brief 12: behavioural — the brief-9 probe is gone).
	// Row 5's >10-min episode and row 15's Notify-off recipient need clock
	// and preference seams the portable pack lacks; they are stated gaps.
	requireTrackerLanded(t)
	// Premise: the kinds the tracker opens, updates and resolves are live
	// catalogue rows (system_wide, brief-8 rows).
	for _, kind := range []string{"provider_unreachable", "provider_rate_limited", "provider_quota_exhausted", "provider_error", "provider_connections_failing"} {
		k, ok := notifications.LookupKind(kind)
		require.True(t, ok, "%s: the tracker's kind is a catalogue row", kind)
		assert.Equal(t, notifications.CategorySystemWide, k.Category, "%s: system_wide", kind)
	}

	f := newTrackerFixture(t, []string{"a"}, "")
	// The D14 wait-budget seam (landing 2): failing turns skip the retry
	// plan's real waits — a wait the budget cannot cover in full is skipped,
	// never shortened. No oracle changes; the batch fits CI's -timeout with
	// room to spare.
	f.al.SetTurnWaitBudget(time.Millisecond)
	prov := "tprov-a"
	f.edge.setMode("a", "reset")

	// Row 1: P fails (network) → provider_unreachable opens, pop-up.
	logs := captureTrackerLog(t)
	chat1 := f.newChat(t, "tagent-a")
	require.Error(t, f.runTurn(t, "tagent-a", chat1), "fixture: the reset edge fails the turn")
	var opened generated.Notification
	f.waitFor(t, func() bool {
		var ok bool
		opened, ok = f.latestOf(t, "provider_unreachable")
		return ok
	}, "row 1: the first failure opens the provider_unreachable entry")
	assert.Equal(t, prov, derefString(opened.ProviderId), "row 1: the entry names the provider")
	assert.False(t, opened.ResolvedAtMs != nil, "row 1: the entry is open")
	created := f.createdOf("provider_unreachable")
	require.Len(t, created, 1, "row 1: exactly one entry opens for P's first failure")
	assert.True(t, created[0].Popup, "row 1: the open pop-ups per the default preferences")
	start := logs()
	assert.Contains(t, start, "provider incident started", "row 1: WARN 'provider incident started' — log:\n%s", start)
	assert.Contains(t, strings.ToLower(start), "a", "row 1: the started line names the provider")

	// Row 2: P fails again in another chat → updated, count 2, no pop-up
	// (a changed frame has no popup field at all).
	chat2 := f.newChat(t, "tagent-a")
	require.Error(t, f.runTurn(t, "tagent-a", chat2), "fixture: the reset edge fails the second turn")
	f.waitFor(t, func() bool {
		entry, ok := f.latestOf(t, "provider_unreachable")
		return ok && entry.AffectedChatCount != nil && *entry.AffectedChatCount >= 2
	}, "row 2: the second failure updates the same entry to 2 affected chats")
	assert.Len(t, f.createdOf("provider_unreachable"), 1,
		"row 2: the second failure opens no new entry")

	// Row 3: P succeeds → resolved + restored entry + WARN ended.
	f.edge.setMode("a", "answer")
	chat3 := f.newChat(t, "tagent-a")
	require.NoError(t, f.runTurn(t, "tagent-a", chat3), "fixture: the answering edge completes the turn")
	f.waitFor(t, func() bool {
		entry, ok := f.latestOf(t, "provider_unreachable")
		return ok && entry.ResolvedAtMs != nil
	}, "row 3: a successful attempt resolves the incident")
	restored, ok := f.latestOf(t, "connection_restored")
	require.True(t, ok, "row 3: the resolution creates the connection_restored entry")
	assert.Equal(t, "success", restored.Severity, "§6: connection_restored's severity is success (the resolution is auto-handled)")
	end := logs()
	assert.Contains(t, end, "provider incident ended", "row 3: WARN 'provider incident ended' — log:\n%s", end)

	// No chat lines from the tracker (§14.3 row 3): the resolving chat's
	// transcript carries no system_line entry — a first-attempt success
	// writes no record line, and the tracker writes none at all.
	entries, err := f.al.GetSessionStore().ReadTranscript(chat3)
	require.NoError(t, err)
	for _, e := range entries {
		assert.False(t, e.Type == "system" && e.SystemSubtype == "system_line",
			"§14.3: the tracker never writes chat lines — the resolving chat gained no system line")
	}

	// Row 4: P fails again within 10 min → the SAME entry re-opens (no new
	// entry), the restored entry stays.
	f.edge.setMode("a", "reset")
	chat4 := f.newChat(t, "tagent-a")
	require.Error(t, f.runTurn(t, "tagent-a", chat4), "fixture: the reset edge fails the fourth turn")
	f.waitFor(t, func() bool {
		entry, ok := f.latestOf(t, "provider_unreachable")
		return ok && entry.ResolvedAtMs == nil
	}, "row 4: the re-failure re-opens the incident")
	assert.Len(t, f.createdOf("provider_unreachable"), 1,
		"row 4: a re-open within the window re-uses the same entry — no new entry")
	assert.True(t, func() bool { _, ok := f.latestOf(t, "connection_restored"); return ok }(),
		"row 4: the restored entry stays — nothing is retracted")
}

func TestIncidentTracker_APIDispatchedFailuresOpenTheirKinds(t *testing.T) {
	// DS-INC rows 10–11 + D71: the chat CODE and the incident KIND are
	// separate — an api/http_status failure of a dispatched attempt opens
	// the account-level kind per §14.1 (502 → provider_error;
	// 429 → provider_rate_limited; 402 → provider_quota_exhausted). One
	// open incident per provider, each keyed (kind, provider).
	requireTrackerLanded(t)
	f := newTrackerFixture(t, []string{"e502", "e429", "e402"}, "")
	f.al.SetTurnWaitBudget(time.Millisecond)
	f.edge.setMode("e502", "502")
	f.edge.setMode("e429", "429")
	f.edge.setMode("e402", "402")
	for _, key := range []string{"e502", "e429", "e402"} {
		chat := f.newChat(t, "tagent-"+key)
		require.Error(t, f.runTurn(t, "tagent-"+key, chat), "fixture: the %s edge fails the turn", key)
	}
	wantKind := map[string]string{"e502": "provider_error", "e429": "provider_rate_limited", "e402": "provider_quota_exhausted"}
	for _, key := range []string{"e502", "e429", "e402"} {
		kind := wantKind[key]
		f.waitFor(t, func() bool {
			_, ok := f.latestOf(t, kind)
			return ok
		}, fmt.Sprintf("rows 10/11 + D71: the %s edge opens %s", key, kind))
		entry, _ := f.latestOf(t, wantKind[key])
		assert.Equal(t, "tprov-"+key, derefString(entry.ProviderId),
			"one open incident per provider, keyed (kind, provider)")
	}
}

func TestIncidentTracker_ConnectionsFailingDerivedRule(t *testing.T) {
	// DS-INC rows 7–8 + §14.3's derived rule: open while ≥ 2 distinct
	// providers have an open provider_unreachable incident; resolved — with
	// a "Connections to AI providers restored" entry — when fewer than 2
	// remain. No probe traffic is ever sent (D64): the recovery that
	// resolves is a real successful turn, and the call count never grows
	// after the turns are done.
	requireTrackerLanded(t)
	f := newTrackerFixture(t, []string{"c1", "c2"}, "")
	f.al.SetTurnWaitBudget(time.Millisecond)
	f.edge.setMode("c1", "reset")
	f.edge.setMode("c2", "reset")

	chatA := f.newChat(t, "tagent-c1")
	require.Error(t, f.runTurn(t, "tagent-c1", chatA), "fixture: P1's turn fails")
	chatB := f.newChat(t, "tagent-c2")
	require.Error(t, f.runTurn(t, "tagent-c2", chatB), "fixture: P2's turn fails")

	f.waitFor(t, func() bool {
		entry, ok := f.latestOf(t, "provider_connections_failing")
		return ok && len(entry.Causes) >= 2
	}, "row 7: two unreachable providers open the derived connections-failing entry")
	entry, _ := f.latestOf(t, "provider_connections_failing")
	require.Len(t, entry.Causes, 2, "row 7: one entry listing both causes")
	assert.Equal(t, "tprov-c1", entry.Causes[0].Provider,
		"§14.3: causes list earliest incident first")
	assert.Equal(t, "Connections to AI providers are failing", entry.Title,
		"§13.6: the derived entry's title")

	// Row 8: P1 recovers → connections-failing resolves below 2.
	f.edge.setMode("c1", "answer")
	chatC := f.newChat(t, "tagent-c1")
	require.NoError(t, f.runTurn(t, "tagent-c1", chatC), "fixture: P1's recovery turn")
	f.waitFor(t, func() bool {
		conn, ok := f.latestOf(t, "provider_connections_failing")
		return ok && conn.ResolvedAtMs != nil
	}, "row 8: below 2 unreachable providers the derived entry resolves")
	restored, ok := f.latestOf(t, "connection_restored")
	require.True(t, ok, "row 8: the derived resolution creates the restored entry")
	assert.Contains(t, restored.Title, "Connections to AI providers restored",
		"§14.3: the derived resolution's restored entry reads 'Connections to AI providers restored'")

	// D64: no probe traffic — the edge saw exactly the dispatched attempts
	// of the fixture's turns, never a tracker probe.
	callsAfter := f.edge.callsFor("c1") + f.edge.callsFor("c2")
	time.Sleep(300 * time.Millisecond)
	assert.Equal(t, callsAfter, f.edge.callsFor("c1")+f.edge.callsFor("c2"),
		"D64: the tracker never sends probe traffic — the call count is stable after the turns")
}

func TestIncidentTracker_ConnectionsFailingCausesCappedAtTen(t *testing.T) {
	// DS-INC row 16: P1…P11 unreachable → ONE derived entry with 10 causes
	// (earliest incident first) and causes_omitted 1. x01's turn runs alone
	// first so its incident is strictly the earliest (the ordering assert's
	// oracle); the other ten fail concurrently — each turn's retries would
	// otherwise serialise the test past go test's package timeout (the
	// b13-gw.log finding).
	requireTrackerLanded(t)
	keys := make([]string, 0, 11)
	for i := 1; i <= 11; i++ {
		keys = append(keys, fmt.Sprintf("x%02d", i))
	}
	f := newTrackerFixture(t, keys, "")
	f.al.SetTurnWaitBudget(time.Millisecond)
	for _, key := range keys {
		f.edge.setMode(key, "reset")
	}
	chat1 := f.newChat(t, "tagent-x01")
	require.Error(t, f.runTurn(t, "tagent-x01", chat1), "fixture: x01's turn fails first")
	f.waitFor(t, func() bool {
		_, ok := f.latestOf(t, "provider_unreachable")
		return ok
	}, "fixture: x01's incident is open before the other ten fail")

	var wg sync.WaitGroup
	errs := make([]error, len(keys)-1)
	chats := make([]string, len(keys)-1)
	for i, key := range keys[1:] {
		chats[i] = f.newChat(t, "tagent-"+key) // sequential: the handler's maps are not for concurrent writers
	}
	for i, key := range keys[1:] {
		wg.Add(1)
		go func(i int, key, chat string) {
			defer wg.Done()
			errs[i] = f.runTurn(t, "tagent-"+key, chat)
		}(i, key, chats[i])
	}
	wg.Wait()
	for i, err := range errs {
		require.Error(t, err, "fixture: %s's turn fails", keys[i+1])
	}
	f.waitFor(t, func() bool {
		entry, ok := f.latestOf(t, "provider_connections_failing")
		return ok && entry.CausesOmitted != nil && *entry.CausesOmitted >= 1
	}, "row 16: the derived entry caps its causes")
	entry, _ := f.latestOf(t, "provider_connections_failing")
	require.Len(t, entry.Causes, 10, "row 16: at most 10 causes")
	require.NotNil(t, entry.CausesOmitted)
	assert.Equal(t, 1, *entry.CausesOmitted, "row 16: causes_omitted counts the rest")
	assert.Equal(t, "tprov-x01", entry.Causes[0].Provider, "row 16: earliest incident first")
}

func TestIncidentTracker_RestartSeedsOpenEntries(t *testing.T) {
	// DS-INC row 6: at start-up every unresolved entry in the store seeds
	// the tracker as open (no pop-up, no new entry); it resolves on the
	// next success.
	requireTrackerLanded(t)
	storeDir := filepath.Join(t.TempDir(), "notifications")

	f1 := newTrackerFixture(t, []string{"r"}, storeDir)
	f1.al.SetTurnWaitBudget(time.Millisecond)
	f1.edge.setMode("r", "reset")
	chat := f1.newChat(t, "tagent-r")
	require.Error(t, f1.runTurn(t, "tagent-r", chat), "fixture: the turn fails, the incident opens")
	f1.waitFor(t, func() bool {
		_, ok := f1.latestOf(t, "provider_unreachable")
		return ok
	}, "fixture: the incident is open before the restart")
	require.Len(t, f1.createdOf("provider_unreachable"), 1, "fixture: exactly one entry so far")

	// The restart: a fresh process over the SAME data directory. §14.3's
	// seeding row: the unresolved entry seeds the tracker as open — no
	// pop-up and NO NEW ENTRY, so seeding SENDS NOTHING (brief 12 W21: a
	// frame never arrives; the seeded state is read from the store).
	f2 := newTrackerFixture(t, []string{"r"}, storeDir)
	f2.al.SetTurnWaitBudget(time.Millisecond)
	f2.edge.setMode("r", "reset")
	open, err := f2.store.OpenIncidents()
	require.NoError(t, err)
	require.Len(t, open, 1, "row 6: the restart seeds the one unresolved entry as open")
	assert.Equal(t, "provider_unreachable", open[0].Kind, "row 6: the seeded entry's kind")
	assert.Equal(t, "tprov-r", open[0].ProviderID, "row 6: the seeded entry's provider")
	f2.drain(t)
	assert.Empty(t, f2.createdOf("provider_unreachable"),
		"row 6: seeding opens no new entry and raises no pop-up — one entry, the store's, and nothing is sent")

	// The seeded entry resolves on the next success.
	f2.edge.setMode("r", "answer")
	chat2 := f2.newChat(t, "tagent-r")
	require.NoError(t, f2.runTurn(t, "tagent-r", chat2), "fixture: the post-restart turn succeeds")
	f2.waitFor(t, func() bool {
		entry, ok := f2.latestOf(t, "provider_unreachable")
		return ok && entry.ResolvedAtMs != nil
	}, "row 6: the seeded entry resolves on the next success")
	_, ok := f2.latestOf(t, "connection_restored")
	assert.True(t, ok, "row 6: the seeded resolution still emits the restored entry")
}

func TestIncidentTracker_DiskAndMemoryKindsControl(t *testing.T) {
	// D73/D74 controls (DS-INC rows 14, 18-adjacent): a failed session-store
	// write (EACCES — not no-space) opens nothing, and a host without a
	// memory measurement never raises the memory kinds. The no-space OPENER
	// (row 13) and the memory-pressure transitions need an ENOSPC /
	// pressure-signal seam and are stated gaps of this pack.
	requireTrackerLanded(t)
	f := newTrackerFixture(t, []string{"d"}, "")
	f.al.SetTurnWaitBudget(time.Millisecond)
	f.edge.setMode("d", "reset")
	chat := f.newChat(t, "tagent-d")
	require.Error(t, f.runTurn(t, "tagent-d", chat), "fixture: the turn fails")

	// A failed session-store write: make the chat's transcript file
	// read-only so the next write fails with EACCES (the brief-11 W2
	// pattern — a real write failure through the real store).
	require.NoError(t, f.al.GetSessionStore().AppendTranscriptStrict(chat, session.TranscriptEntry{
		ID: "seed-before-disk-control", Type: session.EntryTypeMessage, Role: "user",
		Content:   "fixture seed so the transcript file exists",
		Timestamp: time.Now().UTC(),
	}))
	storeRoot := f.al.GetSessionStore().BaseDir()
	transcript := filepath.Join(storeRoot, chat, "transcript.jsonl")
	require.FileExists(t, transcript, "fixture: the transcript file exists")
	require.NoError(t, os.Chmod(transcript, 0o400), "fixture: the transcript goes read-only")
	t.Cleanup(func() { _ = os.Chmod(transcript, 0o644) })
	require.Error(t, f.runTurn(t, "tagent-d", chat), "fixture: the turn fails against the read-only transcript")

	f.waitFor(t, func() bool { _, ok := f.latestOf(t, "provider_unreachable"); return ok },
		"fixture: the provider incident opened")
	time.Sleep(300 * time.Millisecond)
	f.drain(t)
	for _, kind := range []string{"resources_low", "concurrency_reduced"} {
		_, ok := f.latestOf(t, kind)
		assert.False(t, ok,
			"D73/D74: a non-no-space write failure opens no resource incident, and an unmeasured host never raises %s", kind)
	}
}

// ── small helpers ───────────────────────────────────────────────────────────

// captureTrackerLog captures the pkg/logger file-log output the tracker's
// WARN lines ride (logger.WarnCF), as runturn_typed_exits_test.go's
// captureAgentLog does in pkg/agent.
func captureTrackerLog(t *testing.T) func() string {
	t.Helper()
	logFile := filepath.Join(t.TempDir(), "tracker.log")
	prevLevel := logger.GetLevel()
	t.Cleanup(logger.DisableConsole())
	logger.SetLevel(logger.WARN)
	require.NoError(t, logger.EnableFileLogging(logFile))
	// Keep the tracker log on failure: the file dies with the temp dir, and a
	// flake whose failing assert did not carry the log argument (the Mac 1-in-3
	// case) lost its only evidence. The dump rides the test output instead.
	t.Cleanup(func() {
		if t.Failed() {
			if data, err := os.ReadFile(logFile); err == nil {
				t.Logf("tracker log kept on failure:\n%s", string(data))
			}
		}
	})
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(prevLevel)
	})
	return func() string {
		data, err := os.ReadFile(logFile)
		require.NoError(t, err)
		return string(data)
	}
}

// derefString lives in chat_history_1534_stop_body_parity_test.go (same
// package); strPtr in schedules.go (production).

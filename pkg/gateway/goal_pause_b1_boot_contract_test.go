package gateway

// SCRATCH COMPOSITION DRAFT ONLY; not installed, formatted, compiled or run.
// Intended primary: pkg/gateway/goal_pause_b1_boot_contract_test.go.
// Actual boot handler + SAME exported PlanEngine.Tick; no future hook/API.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/agent"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/goal"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/notifications"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const b1CompOwner = "b1-fixture-owner"
const b1CompTitle = "B1 fixture chat"
const b1CompPrivateOutput = "B1_SYNTHETIC_OUTPUT_PRIVATE_68 question=fixture-only approval=fixture-only"
const b1CompOutputToolName = "b1_private_edge"

type b1CompOutputTool struct {
	tools.BaseTool
	calls atomic.Int32
}

func (*b1CompOutputTool) Name() string        { return b1CompOutputToolName }
func (*b1CompOutputTool) Description() string { return "B1 external output privacy fixture" }
func (*b1CompOutputTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}
func (*b1CompOutputTool) Scope() tools.ToolScope { return tools.ScopeGeneral }
func (p *b1CompOutputTool) Execute(context.Context, map[string]any) *tools.ToolResult {
	p.calls.Add(1)
	return &tools.ToolResult{ForLLM: b1CompPrivateOutput}
}

var errB1CompFailure = errors.New("B1 controlled provider failure")

type b1CompCall struct {
	record *session.LifecycleRecord
	err    error
}
type b1CompProvider struct {
	f                *b1CompFixture
	mu               sync.Mutex
	mode, evidence   string
	twice            bool
	sawPrivateOutput bool
	round            int
	entered          chan b1CompCall
}

func (*b1CompProvider) GetDefaultModel() string { return "b1-controlled-provider" }
func (p *b1CompProvider) Chat(ctx context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	r, err := p.f.al.GetSessionLifecycleStore().Load(p.f.sid)
	select {
	case p.entered <- b1CompCall{r, err}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	p.mu.Lock()
	mode, evidence, twice := p.mode, p.evidence, p.twice
	p.round++
	round := p.round
	for _, m := range messages {
		if strings.Contains(m.Content, b1CompPrivateOutput) {
			p.sawPrivateOutput = true
		}
	}
	p.mu.Unlock()
	if mode == "fail" {
		return nil, errB1CompFailure
	}
	if mode == "output" && round == 1 {
		return &providers.LLMResponse{FinishReason: "tool_calls", ToolCalls: []providers.ToolCall{{ID: "b1-output-load", Name: "ToolSearch", Arguments: map[string]any{"names": []string{b1CompOutputToolName}}}, {ID: "b1-output-proof", Name: b1CompOutputToolName, Arguments: map[string]any{}}}}, nil
	}
	if (mode == "blocked" || mode == "waiting_on_user") && round == 1 {
		calls := []providers.ToolCall{{ID: fmt.Sprintf("b1-real-claim-%d", p.f.seq), Name: "goal_claim", Arguments: map[string]any{"status": mode, "evidence": evidence}}}
		if twice {
			calls = append(calls, providers.ToolCall{ID: fmt.Sprintf("b1-real-claim-repeat-%d", p.f.seq), Name: "goal_claim", Arguments: map[string]any{"status": mode, "evidence": evidence}})
		}
		return &providers.LLMResponse{FinishReason: "tool_calls", ToolCalls: calls}, nil
	}
	return &providers.LLMResponse{Content: "B1 controlled natural reply"}, nil
}

type b1CompFixture struct {
	al                            *agent.AgentLoop
	rs                            *services
	h                             *WSHandler
	mb                            *bus.MessageBus
	cfg                           *config.Config
	pe                            *agent.PlanEngine
	p                             *b1CompProvider
	outputTool                    *b1CompOutputTool
	sid, gid, home, chat, logPath string
	wc                            *wsConn
	runCancel                     context.CancelFunc
	runDone                       chan error
	seq                           int
	events                        []agent.Event
	observeStop                   func()
	sub                           agent.EventSubscription
	shared                        bool
	liveOwn, liveForeign          <-chan []byte
	stopLive                      func()
	cleanupOnce                   sync.Once
}

func b1CompBoot(t *testing.T, shared, accountless bool) *b1CompFixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	// Configure ONLY the existing gateway logging startup functions; restore after
	// all services/ordinary owners have joined. No test-created logger or filter.
	level := logger.GetLevel()
	previousSlog := slog.Default()
	nativePath := filepath.Join(t.TempDir(), "b1-native-private.jsonl")
	require.NoError(t, logger.EnableFileLogging(nativePath))
	t.Cleanup(func() { slog.SetDefault(previousSlog); logger.DisableFileLogging(); logger.SetLevel(level) })
	logger.SetLevel(logger.WARN)
	installSlogBridge()
	logger.WarnCF("agent", "B1 native join instrument control", map[string]any{"control": true})
	require.Equal(t, 1, b1CompLogCount(t, nativePath, "B1 native join instrument control"))
	controlErr := errors.New("B1 log instrument error control")
	slog.Error("B1 existing bridge instrument control", "error", controlErr)
	require.Equal(t, 1, b1CompActualErrorCount(t, nativePath, controlErr), "SETUP: actual error severity and structured error must survive the existing boot bridge")
	cfg := seededBootConfig(t)
	// Bind the existing deterministic provider model through normal config;
	// do not clear or bypass the real model-assignment/readiness gates.
	cfg.Agents.Defaults.DefaultModel.Model = (&b1CompProvider{}).GetDefaultModel()
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Gateway.Host = "127.0.0.1"
	cfg.Gateway.Port = 0
	cfg.Gateway.Users = []config.UserConfig{{Username: b1CompOwner}, {Username: "b1-foreign-viewer"}}
	if accountless {
		cfg.Gateway.Users = nil
	}
	cfg.Sandbox.ToolPolicies[b1CompOutputToolName] = "allow" // test-only external edge, no product policy changed
	mb := bus.NewMessageBus()
	al := mustAgentLoop(t, cfg, mb, &restMockProvider{})
	// The D14 wait-budget seam (landing 2, Part D): the boot round's
	// failing turns skip the retry plan's real waits — a wait the budget
	// cannot cover in full is skipped, never shortened. No oracle change.
	al.SetTurnWaitBudget(time.Millisecond)
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes.Repeat([]byte{0x41}, 32)))
	bootCtx, bootCancel := context.WithCancel(context.Background())
	t.Cleanup(bootCancel)
	rs, err := setupAndStartServices(bootCtx, cfg, credentials.SecretBundle{}, al, mb, home, store, &SandboxApplyResult{}, tools.NewBuiltinRegistry(), tools.NewMCPRegistry(), false)
	require.NoError(t, err, "SETUP: genuine top-level boot must succeed")
	t.Cleanup(func() { bootCancel(); stopAndCleanupServices(rs, 5*time.Second, false) })
	require.NotNil(t, rs.PlanEngine)
	require.Same(t, rs.PlanEngine, agent.GetPlanEngine(al))
	ch, ok := rs.ChannelManager.GetChannel("webchat")
	require.True(t, ok)
	web, ok := ch.(*webchatChannel)
	require.True(t, ok)
	require.NotNil(t, web.wsHandler)
	// Join boot's periodic loops, retaining THIS object for public manual Tick.
	rs.PlanEngine.Stop()
	f := &b1CompFixture{al: al, rs: rs, h: web.wsHandler, mb: mb, cfg: cfg, pe: rs.PlanEngine, home: home, chat: "b1-real-intake", shared: shared || accountless, logPath: nativePath}
	t.Cleanup(func() {
		f.cleanupOnce.Do(func() {
			defer f.pe.Stop()
			defer func() {
				if f.observeStop != nil {
					f.observeStop()
				}
			}()
			defer func() {
				if f.stopLive != nil {
					f.stopLive()
				}
			}()
			f.joinReceiver(t)
		})
	}) // services stop next; mustAgentLoop's registered Close precedes logger restoration.
	f.p = &b1CompProvider{f: f, mode: "text", entered: make(chan b1CompCall, 128)}
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok)
	inst.Provider = f.p
	f.outputTool = &b1CompOutputTool{}
	al.RegisterTool(f.outputTool)
	meta, err := al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err)
	f.sid = meta.ID
	owner := b1CompOwner
	if shared || accountless {
		owner = ""
	}
	title := b1CompTitle
	require.NoError(t, al.GetSessionStore().SetMeta(f.sid, session.MetaPatch{Owner: &owner, Title: &title}))
	f.wc, _ = makeForwarderTestConn(4096)
	f.wc.userID = b1CompOwner
	if accountless {
		f.wc.userID = ""
	}
	bindTestConnToSession(f.h, f.chat, f.sid, f.wc)
	f.sub = al.SubscribeEvents(4096)
	var observerOnce sync.Once
	f.observeStop = func() { observerOnce.Do(func() { al.UnsubscribeEvents(f.sub.ID) }) }
	f.startLive(t)
	f.user(t, "text", "") // REAL handler stamps genuine UserInitiated; no manual bus input.
	return f
}
func (f *b1CompFixture) setMode(mode, evidence string) {
	f.p.mu.Lock()
	f.p.mode = mode
	f.p.evidence = evidence
	f.p.round = 0
	f.p.mu.Unlock()
	for len(f.p.entered) > 0 {
		<-f.p.entered
	}
}
func (f *b1CompFixture) startReceiver(t *testing.T) {
	t.Helper()
	require.Nil(t, f.runCancel)
	ctx, cancel := context.WithCancel(context.Background())
	f.runCancel = cancel
	f.runDone = make(chan error, 1)
	go func() { f.runDone <- f.al.Run(ctx) }()
}
func (f *b1CompFixture) joinReceiver(t *testing.T) {
	t.Helper()
	if f.runCancel == nil {
		return
	}
	f.runCancel()
	err := <-f.runDone
	f.runCancel = nil
	f.runDone = nil
	require.NoError(t, err)
	// Source Run waits actual worker.done; a bounded-drain warning INVALIDATES this proof.
	require.Equal(t, 0, b1CompLogCount(t, f.logPath, "Session worker did not drain within shutdown budget"), "INVALID fixture: full ordinary receiver/owner tail did not join")
}
func b1CompWait(t *testing.T, why string, condition func() bool) {
	t.Helper()
	until := time.NewTimer(10 * time.Second)
	defer until.Stop()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for {
		if condition() {
			return
		}
		select {
		case <-poll.C:
		case <-until.C:
			t.Fatal("INVALID fixture: " + why)
			return
		}
	}
}
func (f *b1CompFixture) finishProduced(t *testing.T) {
	t.Helper()
	var call b1CompCall
	select {
	case call = <-f.p.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("INVALID fixture: actual provider admission not reached")
	}
	require.NoError(t, call.err)
	require.NotNil(t, call.record)
	require.NotNil(t, call.record.ExecutionID)
	require.Equal(t, session.LifecycleRunning, call.record.State)
	runID := call.record.ExecutionID.RunID
	b1CompWait(t, "producing execution did not reach a canonical terminal state", func() bool {
		r, err := f.al.GetSessionLifecycleStore().Load(f.sid)
		return err == nil && r.Terminal() && r.ExecutionID != nil && r.ExecutionID.RunID == runID
	})
	// Terminal state is only a premise; the full normal receiver drain is the join.
	f.joinReceiver(t)
	r, err := session.NewLifecycleStore(f.al.GetSessionLifecycleStore().Dir()).Load(f.sid)
	require.NoError(t, err)
	require.True(t, r.Terminal())
	require.Equal(t, runID, r.ExecutionID.RunID)
}
func (f *b1CompFixture) user(t *testing.T, mode, evidence string) {
	t.Helper()
	f.setMode(mode, evidence)
	f.seq++
	f.h.handleChatMessageWithClientID(context.Background(), f.chat, f.sid, "B1 genuine fixture input", "mia", nil, "", "", fmt.Sprintf("b1-input-%d", f.seq), nil, f.wc)
	// Shared ownership is actual store data, not a metadata-read failure or fabricated principal.
	if f.shared {
		empty := ""
		require.NoError(t, f.al.GetSessionStore().SetMeta(f.sid, session.MetaPatch{Owner: &empty}))
	}
	f.startReceiver(t)
	f.finishProduced(t)
	if mode == "blocked" || mode == "waiting_on_user" {
		g, err := goal.NewStore(f.home).Get(f.gid)
		require.NoError(t, err)
		require.NotNil(t, g.LatestClaim)
		require.Equal(t, mode, string(g.LatestClaim.Status), "SETUP: actual successful goal_claim must persist before a missing bell is meaningful")
		require.Equal(t, "active", string(g.State))
		require.Equal(t, f.sid, g.ActiveSessionID)
		f.collectEvents()
		positive := false
		for _, e := range f.events {
			p, ok := e.Payload.(agent.GoalStatusChangedPayload)
			if e.Kind == agent.EventKindGoalStatusChanged && ok && p.SessionID == f.sid && p.GoalID == f.gid && p.State == mode {
				positive = true
			}
		}
		require.True(t, positive, "SETUP: actual existing claim-pause status must be positive before any missing-bell RED")
	}
}

func (f *b1CompFixture) arm(t *testing.T) {
	t.Helper()
	ac := task.AcceptanceCriterion{ID: "b1-ac", Kind: task.KindProse, Judgment: task.JudgmentBoolean, Text: "Fixture work complete", Status: task.CritPending, Author: task.CriterionAuthor{Kind: task.AuthorKindUser, ID: b1CompOwner}}
	dod := ac
	dod.ID = "b1-dod"
	dod.Text = "Independent evidence verified"
	g, err := goal.New(gen.GoalOwnerKindSession, f.sid, gen.GoalSourceChatCompiled, "Fixture goal", "", []task.AcceptanceCriterion{ac}, []task.AcceptanceCriterion{dod}, 5, time.Now().UTC())
	require.NoError(t, err)
	gs := goal.NewStore(f.home)
	require.NoError(t, gs.Create(g))
	_, err = gs.Update(g.GoalID, goal.Write{Mutate: func(cur *goal.Goal) error {
		cur.SetRoute("webchat", f.chat)
		return cur.Activate(f.sid, time.Now().UTC())
	}})
	require.NoError(t, err)
	f.gid = g.GoalID
	f.user(t, "text", "") // Genuine input uses the same stored activation routing; no manual authority bits.
}
func (f *b1CompFixture) age(t *testing.T) {
	t.Helper()
	past := time.Now().UTC().Add(-time.Hour)
	_, err := goal.NewStore(f.home).Update(f.gid, goal.Write{Mutate: func(g *goal.Goal) error { g.LastActivityAt = past; g.StartedAt = &past; return nil }})
	require.NoError(t, err)
}
func (f *b1CompFixture) tickProduced(t *testing.T, mode string) {
	t.Helper()
	f.setMode(mode, "")
	f.age(t)
	f.startReceiver(t)
	f.pe.Tick(context.Background())
	f.finishProduced(t)
}
func (f *b1CompFixture) pause(t *testing.T, failed bool) {
	t.Helper()
	n := 5
	mode := "text"
	if failed {
		n = 3
		mode = "fail"
	}
	for i := 0; i < n; i++ {
		f.tickProduced(t, mode)
	}
	f.age(t)
	f.pe.Tick(context.Background()) // FIRST retry gate assesses final settled producer.
	g, err := goal.NewStore(f.home).Get(f.gid)
	require.NoError(t, err)
	want := "No progress after 5 reminders — goal paused. Reply to continue."
	if failed {
		want = "3 reminder turns failed in a row — goal paused. Reply to continue."
	} else {
		require.Equal(t, 5, g.ZeroOutputPushes)
	}
	// Existing public pause line is preserved; exact cause source was read, no run-derived oracle.
	require.Equal(t, want, g.LatestReason, "SETUP: actual old pause, not empty bell alone, is the prerequisite")
	require.Equal(t, "active", string(g.State))
	require.Equal(t, f.sid, g.ActiveSessionID)
	entries, err := f.al.GetSessionStore().ReadTranscript(f.sid)
	require.NoError(t, err)
	notices := []session.TranscriptEntry{}
	for _, entry := range entries {
		if entry.Role == "system" && entry.GoalID == f.gid && entry.Content == want {
			notices = append(notices, entry)
		}
	}
	require.Len(t, notices, 1, "SETUP: genuine brake must have committed exactly one old public pause chat row")
	require.NotEmpty(t, notices[0].ID)
	f.collectEvents()
	matched := 0
	for _, event := range f.events {
		if event.Kind != agent.EventKindGoalStatusChanged {
			continue
		}
		p, ok := event.Payload.(agent.GoalStatusChangedPayload)
		if ok && p.SessionID == f.sid && p.GoalID == f.gid && p.State == "waiting_on_user" && p.LatestReason == want && p.ChatNotice != nil && p.ChatNotice.Id != nil && *p.ChatNotice.Id == notices[0].ID {
			matched++
		}
	}
	require.Equal(t, 1, matched, "SETUP: actual committed pause chat/status identity must be positive before any missing-bell RED")
}
func b1CompLogCount(t *testing.T, path, message string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		var row map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &row))
		if row["message"] == message {
			n++
		}
	}
	return n
}

// Match actual fault text at Error severity, without freezing an unspecified
// producer message/attribute name. A fixture marker cannot satisfy this match.
func b1CompActualErrorCount(t *testing.T, path string, expected error) int {
	t.Helper()
	require.Error(t, expected)
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var contains func(any) bool
	contains = func(v any) bool {
		switch x := v.(type) {
		case string:
			return strings.Contains(x, expected.Error())
		case map[string]any:
			for _, item := range x {
				if contains(item) {
					return true
				}
			}
		case []any:
			for _, item := range x {
				if contains(item) {
					return true
				}
			}
		}
		return false
	}
	n := 0
	for _, line := range strings.Split(string(data), "\n") {
		if line == "" {
			continue
		}
		var row map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &row))
		if row["level"] == "error" && contains(row) {
			n++
		}
	}
	return n
}
func (f *b1CompFixture) collectEvents() {
	for {
		select {
		case e, ok := <-f.sub.C:
			if !ok {
				return
			}
			f.events = append(f.events, e)
		default:
			return
		}
	}
}
func (f *b1CompFixture) bells() []agent.NotificationPayload {
	f.collectEvents()
	var out []agent.NotificationPayload
	for _, e := range f.events {
		p, ok := e.Payload.(agent.NotificationPayload)
		if e.Kind != agent.EventKindNotification || !ok || p.NotificationType != "goal_paused" {
			continue
		}
		// §8.3: a resolution (Change resolved) is centre bookkeeping — the
		// pause being handled — not a new bell; removal frames carry no
		// payload entry. Only created and refreshed pause notices count.
		if p.Change == "resolved" || p.Frame == "notification_deleted" || p.Frame == "notification_cleared" {
			continue
		}
		out = append(out, p)
	}
	return out
}
func (f *b1CompFixture) saved(t *testing.T, user string) []notifications.Notification {
	t.Helper()
	rows, err := notifications.NewStore(filepath.Join(f.home, "notifications")).ListForUser(user)
	require.NoError(t, err)
	return rows
}

func TestGoalPauseB1BootContract(t *testing.T) {
	t.Run("GeneratedClosedEnum", func(t *testing.T) {
		require.True(t, gen.NotificationKind("knowledge_drift").Valid())
		assert.True(t, gen.NotificationKind("goal_paused").Valid())
	})
	for _, failed := range []bool{true, false} {
		name := "FiveCompleted"
		if failed {
			name = "ThreeFailed"
		}
		t.Run(name+"RealBootTickToBell", func(t *testing.T) {
			f := b1CompBoot(t, false, false)
			f.arm(t)
			f.pause(t, failed)
			b1CompAssertBell(t, f, b1CompOwner, 1)
			f.pe.Tick(context.Background())
			assert.Len(t, f.bells(), 1, "same accepted pause cannot stack/re-push a bell")
		})
	}
	for _, status := range []string{"blocked", "waiting_on_user"} {
		t.Run(status+"GenuineClaimFirstSet", func(t *testing.T) {
			f := b1CompBoot(t, false, false)
			f.arm(t)
			f.p.mu.Lock()
			f.p.twice = true
			f.p.mu.Unlock()
			f.user(t, status, "Fixture pause reason")
			g, err := goal.NewStore(f.home).Get(f.gid)
			require.NoError(t, err)
			require.NotNil(t, g.LatestClaim)
			assert.Equal(t, status, string(g.LatestClaim.Status))
			b1CompAssertBell(t, f, b1CompOwner, 1)
			for n := 0; n < 3; n++ {
				f.pe.Tick(context.Background())
			}
			assert.Len(t, f.bells(), 1)
		})
	}
	t.Run("SharedUsesConfiguredRecipients", func(t *testing.T) {
		f := b1CompBoot(t, true, false)
		f.arm(t)
		f.user(t, "blocked", "Fixture shared pause")
		own := b1CompAssertBell(t, f, b1CompOwner, 1)
		all := f.bells()
		require.Len(t, all, 2)
		recipients := make([]string, 0, len(all))
		for _, bell := range all {
			recipients = append(recipients, bell.Recipient)
		}
		assert.ElementsMatch(t, []string{b1CompOwner, "b1-foreign-viewer"}, recipients)
		other := f.saved(t, "b1-foreign-viewer")
		require.Len(t, other, 1)
		assert.Equal(t, own.ID, other[0].ID,
			"§8.2: the one router mints the id BEFORE the recipient branches — one event, one id, two per-recipient rows")
		assert.Equal(t, "goal_paused:"+f.gid, other[0].CoalesceKey)
		assert.Equal(t, f.sid, other[0].SessionID)
	})
	t.Run("AccountlessPauseProducesNothing", func(t *testing.T) {
		f := b1CompBoot(t, true, true)
		f.arm(t)
		f.user(t, "blocked", "Fixture accountless pause")
		// §8.1: a readable session with NO owner and NO configured account has
		// nobody to receive the entry — one WARN, nothing stored, nothing
		// pushed. The retired live-only admin broadcast is gone.
		assert.Empty(t, f.bells(), "§8.1: with no recipient resolving, no bell may fire")
		assert.Empty(t, f.saved(t, agent.NotificationAdminBroadcast),
			"§8.1: with no recipient resolving, no entry may be stored")
	})
	t.Run("ResumeResolvesNotClearsThenRePauseOpensNewEntry", b1CompReadResume)
	t.Run("ResolvedPauseKeepsItsStateAndRePauseOpensNewEntry", b1CompUnreadCoalesces)
	t.Run("RealStoreFailureLogsErrorAndPushesNothing", b1CompStoreFailure)
	t.Run("ExactChiefUnicodeReasonProjection", b1CompReasonCases)
	t.Run("PositiveRawOutputDoesNotEnterBell", func(t *testing.T) {
		f := b1CompBoot(t, false, false)
		f.arm(t)
		f.user(t, "output", "")
		require.Equal(t, int32(1), f.outputTool.calls.Load())
		f.p.mu.Lock()
		seen := f.p.sawPrivateOutput
		f.p.mu.Unlock()
		require.True(t, seen, "SETUP: actual registry output must reach the next real provider request before privacy absence can mean anything")
		f.user(t, "blocked", "Fixture safe pause reason")
		row := b1CompAssertBell(t, f, b1CompOwner, 1)
		assert.NotContains(t, row.Title+row.Body, b1CompPrivateOutput)
	})
}
func b1CompAssertBell(t *testing.T, f *b1CompFixture, recipient string, total int) notifications.Notification {
	t.Helper()
	all := f.bells()
	bells := []agent.NotificationPayload{}
	for _, bell := range all {
		if bell.Recipient == recipient {
			bells = append(bells, bell)
		}
	}
	require.Len(t, bells, total, "actual pause/claim already committed; boot-installed bell must now be observable")
	if !f.shared {
		require.Len(t, all, total, "known owner cannot additionally broadcast to configured accounts")
	}
	last := bells[len(bells)-1]
	require.NotEmpty(t, last.ID)
	assert.Equal(t, recipient, last.Recipient)
	assert.Equal(t, "goal_paused", last.NotificationType)
	assert.Equal(t, "needs_you", last.Severity,
		"§6 (D67): goal_paused is a Needs-you kind — severity needs_you, both switches locked")
	assert.Equal(t, f.sid, last.SessionID)
	assert.Equal(t, "mia", last.AgentID)
	assert.Contains(t, last.Title, b1CompTitle)
	rows := f.saved(t, recipient)
	require.NotEmpty(t, rows)
	if total == 1 {
		require.Len(t, rows, 1, "one initial accepted pause creates exactly one saved item for this recipient")
	}
	var found *notifications.Notification
	for i := range rows {
		if rows[i].ID == last.ID {
			n := rows[i]
			found = &n
		}
	}
	require.NotNil(t, found)
	assert.Equal(t, "goal_paused:"+f.gid, found.CoalesceKey)
	assert.Equal(t, last.Title, found.Title)
	assert.Equal(t, last.Body, found.Body)
	assert.Equal(t, last.Severity, found.Severity)
	assert.Equal(t, last.NotificationType, found.Type)
	assert.Equal(t, last.AgentID, found.AgentID)
	assert.Equal(t, f.sid, found.SessionID)
	if !f.shared {
		assert.Empty(t, f.saved(t, "b1-foreign-viewer"), "known owner cannot become a configured-foreign-user fallback")
	}
	f.assertLive(t, last, f.shared)
	return *found
}
func b1CompReadResume(t *testing.T) {
	f := b1CompBoot(t, false, false)
	f.arm(t)
	f.user(t, "blocked", "Fixture initial pause")
	first := b1CompAssertBell(t, f, b1CompOwner, 1)
	// A genuine human message lifts the pause; the goal domain fires the
	// resume, which §8.3 resolves through.
	f.user(t, "text", "")
	rows := f.saved(t, b1CompOwner)
	require.Len(t, rows, 1, "the resume does not auto-clear the entry — the resolved pause stays in the centre (§8.3)")
	assert.Equal(t, first.ID, rows[0].ID)
	assert.True(t, rows[0].Read, "§8.3: the resolve the resume fires marks the entry read")
	assert.NotEmpty(t, rows[0].ResolvedAtMs, "§8.3: the resolve stamps resolved_at_ms")
	// The resolved entry freed the coalesce key, so the re-pause is a NEW
	// entry (§8.3: only a resolve frees the key for a new row).
	f.user(t, "waiting_on_user", "Fixture later pause")
	later := b1CompAssertBell(t, f, b1CompOwner, 2)
	assert.NotEqual(t, first.ID, later.ID)
	rows = f.saved(t, b1CompOwner)
	require.Len(t, rows, 2)
	assert.False(t, rows[0].Read, "the new pause arrives unread")
}
func b1CompUnreadCoalesces(t *testing.T) {
	f := b1CompBoot(t, false, false)
	f.arm(t)
	f.user(t, "blocked", "Fixture first pause")
	first := b1CompAssertBell(t, f, b1CompOwner, 1)
	// No manual read anywhere: the resume's own resolve (§8.3) is what reads
	// the first entry, and the re-pause must not disturb that resolved state.
	f.user(t, "text", "")
	f.user(t, "waiting_on_user", "Fixture second pause")
	later := b1CompAssertBell(t, f, b1CompOwner, 2)
	assert.NotEqual(t, first.ID, later.ID, "§8.3: the resolve freed the coalesce key — a re-pause opens a new entry")
	rows := f.saved(t, b1CompOwner)
	require.Len(t, rows, 2)
	assert.True(t, rows[1].Read, "the first entry keeps its resolved, read state")
	assert.NotEmpty(t, rows[1].ResolvedAtMs, "§8.3: the resolved entry keeps its stamp")
	assert.False(t, rows[0].Read, "the second pause arrives unread")
	assert.True(t, rows[0].ResolvedAtMs == 0, "the new pause is unresolved")
}
func b1CompStoreFailure(t *testing.T) {
	f := b1CompBoot(t, false, false)
	f.arm(t)
	dir := filepath.Join(f.home, "notifications")
	backup := dir + ".b1-original"
	hadDir := false
	if _, err := os.Stat(dir); err == nil {
		require.NoError(t, os.Rename(dir, backup))
		hadDir = true
	} else {
		require.ErrorIs(t, err, os.ErrNotExist)
	}
	require.NoError(t, os.WriteFile(dir, []byte("B1 fixture non-directory notification store"), 0600))
	var once sync.Once
	restore := func() {
		once.Do(func() {
			require.NoError(t, os.Remove(dir))
			if hadDir {
				require.NoError(t, os.Rename(backup, dir))
			}
		})
	}
	t.Cleanup(restore)
	_, probeErr := f.rs.notifStore.Create(notifications.Notification{Recipient: b1CompOwner, Type: "goal_paused", Title: "Fault positive control", Severity: "warning"})
	require.Error(t, probeErr, "SETUP: fresh actual store write must demonstrate the isolated fault")
	before := b1CompActualErrorCount(t, f.logPath, probeErr)
	f.user(t, "blocked", "Fixture save-failure pause")
	// §8.2 step 6: a failed store write pushes NOTHING — no bell payload, and
	// no goal_paused carrier may reach the live forwarder either. The frozen
	// spec reverses the old live-only push-anyway behaviour.
	assert.Empty(t, f.bells(), "§8.2 step 6: the failed store write must not produce a live bell")
	f.stopLive()
	liveFrames := b1CompFrames(t, f.liveOwn)
	f.startLive(t)
	assert.Empty(t, liveFrames, "§8.2 step 6: no goal_paused carrier may reach the live forwarder on a persist failure")
	assert.Greater(t, b1CompActualErrorCount(t, f.logPath, probeErr), before, "actual storage failure must be operationally logged at Error, not replaced by an unrelated fixture error or silent success")
	_, err := f.rs.notifStore.ListForUser(b1CompOwner)
	require.Error(t, err, "SETUP: actual store must be unavailable, not a mocked save result")
	restore()
	assert.Empty(t, f.saved(t, b1CompOwner), "a failed write leaves nothing durable (§8.2 step 6: no entry, no push)")
	// Exact identifying failure-log shape is not frozen; do not use unrelated
	// existing fixture policy errors as its positive proof. Combined CHECK must
	// verify the actual storage-failure diagnostic separately.
}
func (f *b1CompFixture) startLive(t *testing.T) {
	t.Helper()
	own, ownCh := makeForwarderTestConn(4096)
	own.userID = f.wc.userID
	other, otherCh := makeForwarderTestConn(4096)
	other.userID = "b1-foreign-viewer"
	a, b := f.al.SubscribeEvents(4096), f.al.SubscribeEvents(4096)
	ad, bd := make(chan struct{}), make(chan struct{})
	go f.h.eventForwarder(own, "b1-own-live", a, ad)
	go f.h.eventForwarder(other, "b1-foreign-live", b, bd)
	var once sync.Once
	f.stopLive = func() { once.Do(func() { f.al.UnsubscribeEvents(a.ID); f.al.UnsubscribeEvents(b.ID); <-ad; <-bd }) }
	f.liveOwn = ownCh
	f.liveForeign = otherCh
}

// b1CompFrames keeps the WP-0 carrier frames (§7.2): notification_created and
// notification_changed carrying a nested goal_paused entry. The retired flat
// `notification` frame this fixture once matched no longer exists.
func b1CompFrames(t *testing.T, ch <-chan []byte) []map[string]any {
	t.Helper()
	var out []map[string]any
	for {
		select {
		case raw := <-ch:
			var frame map[string]any
			require.NoError(t, json.Unmarshal(raw, &frame))
			typ, _ := frame["type"].(string)
			if typ != "notification_created" && typ != "notification_changed" {
				continue
			}
			item, _ := frame["notification"].(map[string]any)
			if item == nil {
				continue
			}
			if ntype, _ := item["type"].(string); ntype == "goal_paused" {
				out = append(out, frame)
			}
		default:
			return out
		}
	}
}

// b1CompCreatedOnly keeps the created carriers (a pause notice), dropping the
// changed/resolved bookkeeping carriers §8.3 also puts on the wire.
func b1CompCreatedOnly(t *testing.T, frames []map[string]any) []map[string]any {
	t.Helper()
	out := make([]map[string]any, 0, len(frames))
	for _, frame := range frames {
		if typ, _ := frame["type"].(string); typ == "notification_created" {
			out = append(out, frame)
		}
	}
	return out
}

// b1CompEntry reads the nested entry the WP-0 carrier transports.
func b1CompEntry(t *testing.T, frame map[string]any) map[string]any {
	t.Helper()
	item, ok := frame["notification"].(map[string]any)
	require.True(t, ok, "the WP-0 carrier transports the entry under notification")
	return item
}

func (f *b1CompFixture) assertLive(t *testing.T, p agent.NotificationPayload, broadcast bool) {
	t.Helper()
	f.stopLive()
	// §8.3: a resolution rides the same carrier as a changed frame; it is the
	// pause being handled, not a new bell, and is pinned at the store level
	// (and for the router in TestRouter_EmitsResolvedFrames). The live assert
	// below counts only the pause's own created carrier.
	own := b1CompCreatedOnly(t, b1CompFrames(t, f.liveOwn))
	other := b1CompCreatedOnly(t, b1CompFrames(t, f.liveForeign))
	require.Len(t, own, 1, "real boot producer must reach existing live notification forwarder")
	item := b1CompEntry(t, own[0])
	assert.Equal(t, p.ID, item["id"])
	if target, ok := item["target"].(map[string]any); ok {
		assert.Equal(t, p.SessionID, target["session_id"])
	} else {
		assert.Equal(t, p.SessionID, item["session_id"],
			"the entry carries its session in target.session_id (§7.6)")
	}
	assert.Equal(t, p.AgentID, item["agent_id"])
	assert.Equal(t, p.Title, item["title"])
	if broadcast {
		require.Len(t, other, 1)
		expected := p
		if p.Recipient != agent.NotificationAdminBroadcast {
			found := false
			for _, bell := range f.bells() {
				if bell.Recipient == "b1-foreign-viewer" {
					expected = bell
					found = true
				}
			}
			require.True(t, found, "SETUP: shared-chat second recipient requires its own actual positive producer event")
		}
		otherItem := b1CompEntry(t, other[0])
		assert.Equal(t, expected.ID, otherItem["id"])
		if target, ok := otherItem["target"].(map[string]any); ok {
			assert.Equal(t, expected.SessionID, target["session_id"])
		} else {
			assert.Equal(t, expected.SessionID, otherItem["session_id"])
		}
		assert.Equal(t, expected.Title, otherItem["title"])
	} else {
		assert.Empty(t, other, "configured foreign recipient zero is paired with actual owner positive")
	}
	f.startLive(t)
}
func b1CompReasonCases(t *testing.T) {
	for _, tc := range b1DraftReasonCases() {
		t.Run(tc.name, func(t *testing.T) {
			f := b1CompBoot(t, false, false)
			f.arm(t)
			f.user(t, "blocked", tc.input)
			row := b1CompAssertBell(t, f, b1CompOwner, 1)
			assert.Equal(t, "Goal paused in "+b1CompTitle, row.Title,
				"the title names only the chat; the reason is the body (§13.6)")
			assert.Equal(t, tc.want, row.Body,
				"the chief's 160-code-point reason projection lands on the body exactly: byte-exact at or below the cap, a trimmed prefix plus one ellipsis above")
			assert.LessOrEqual(t, utf8.RuneCountInString(row.Body), 160)
		})
	}
}

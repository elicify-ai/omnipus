package agent

// parity_login_fire_fixture_test.go — the whole-program world of the login
// fire rows (S-051.1, S-051.13, S-051.14 fire half, S-051.19, S-051.20) and
// the card rows (S-024.12, S-024.15, S-024.16): the real agent loop, the real
// browser (Chrome), the real page server, the real card machinery, the real
// task dispatch, the real delegation. The MODEL is a script — one script per
// transcript session, because a delegate launch mints the helper's session id
// only when it returns, so the helper's script is installed after the launch
// and its blocked model edge waits for it.
//
// Rows that assert Done dispatch the real task executor, which mints and
// saves the run session before starting its run loop. The refusal-only rows
// drive processTaskDirect with the unattended stamp. The schedule engine's
// trigger delivery is unchanged; what these rows exercise is the real fired
// run's browser calls and, where asserted, its final task state.
//
// The password of the test pages is browserpages' exported constant (the page
// accepts only it). It is never written as a literal in these files and never
// printed: every not-contains assertion over it reports a boolean and
// deliberately withholds the haystack (parityFireNoSecretIn), so a failure can
// never carry the value into the test log.
//
// Expected values come from the spec (browser-agent-parity-spec.md, FR-024,
// FR-051, the message list, the scenario table) — never from today's
// behaviour.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/credentials"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// parityFireCardPurpose is the ask's purpose on every card this fixture
// raises — a required card input, so the tests under it stop at the
// behaviour they own, never at the purpose check.
const parityFireCardPurpose = "Sign in to the task's website"

// parityFireScripted is the model: one script of responses per transcript
// session, every prompt recorded. A session whose script is not installed
// (yet) HOLDS its model edge instead of answering — that is what lets a test
// script a delegate helper after the launch returned its session id.
type parityFireScripted struct {
	mu            sync.Mutex
	calls         map[string]int
	inFlight      map[string]int
	scripts       map[string][]providers.LLMResponse
	scriptsOffset map[string]int
	defaultScript []providers.LLMResponse
	prompts       map[string][][]providers.Message
}

func newParityFireScripted() *parityFireScripted {
	return &parityFireScripted{
		calls:         make(map[string]int),
		inFlight:      make(map[string]int),
		scripts:       make(map[string][]providers.LLMResponse),
		scriptsOffset: make(map[string]int),
		prompts:       make(map[string][][]providers.Message),
	}
}

// setScript installs the response sequence for one transcript session. A
// session's model calls are counted ACROSS its turns — a continuation turn
// on the same conversation is call four, five, … — so a script set (or
// re-set) mid-conversation starts at the call count of that moment: the
// script is what this session does NEXT, not what its whole life does. A
// call already holding for the script (counted, not yet served) is served
// from index 0, which is the launch race a delegated helper is in: its
// first model call can start before the launch result reaches the test.
func (p *parityFireScripted) setScript(sessionID string, script []providers.LLMResponse) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.scripts[sessionID] = script
	p.scriptsOffset[sessionID] = p.calls[sessionID] - p.inFlight[sessionID]
}

// setDefault installs the script for sessions a test cannot name up front (a
// direct chat turn's transcript session id is minted by the loop). A session
// with its own script never falls back to the default; one with neither holds.
func (p *parityFireScripted) setDefault(script []providers.LLMResponse) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.defaultScript = script
}

func (p *parityFireScripted) GetDefaultModel() string { return "scripted-model" }

func (p *parityFireScripted) Chat(ctx context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	sid := tools.ToolTranscriptSessionID(ctx)
	p.mu.Lock()
	p.calls[sid]++
	p.inFlight[sid]++
	p.prompts[sid] = append(p.prompts[sid], append([]providers.Message(nil), messages...))
	p.mu.Unlock()
	defer func() {
		p.mu.Lock()
		p.inFlight[sid]--
		p.mu.Unlock()
	}()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		p.mu.Lock()
		n := p.calls[sid] - 1 - p.scriptsOffset[sid]
		script := p.scripts[sid]
		if script == nil {
			script = p.defaultScript
		}
		p.mu.Unlock()
		if n >= 0 && n < len(script) {
			resp := script[n]
			return &resp, nil
		}
		if time.Now().After(deadline) {
			return &providers.LLMResponse{Content: fmt.Sprintf(
				"PARITY-FIRE SCRIPT MISSING for session %.8s after %d model calls — the test must script this session", sid, n+1)}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func (p *parityFireScripted) callCount(sessionID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.calls[sessionID]
}

// resultForCall returns the tool result addressed to one tool_call_id in one
// session's prompts — what the model read under its own call id.
func (p *parityFireScripted) resultForCall(sessionID, callID string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, msgs := range p.prompts[sessionID] {
		for _, m := range msgs {
			if m.Role == "tool" && m.ToolCallID == callID {
				return m.Content
			}
		}
	}
	return ""
}

// promptsJSON marshals every recorded prompt of every session — the sweep's
// "requests to the model" leg.
func (p *parityFireScripted) promptsJSON() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	raw, err := json.Marshal(p.prompts)
	if err != nil {
		return ""
	}
	return string(raw)
}

// parityFireWorld is one whole-program world: loop, bus, encrypted store,
// scripted model, real Chrome factory.
type parityFireWorld struct {
	al           *AgentLoop
	bus          *bus.MessageBus
	provider     *parityFireScripted
	store        *credentials.Store
	keyText      func() string
	idleTabLimit time.Duration
}

// newParityFireLoop builds the world for one row. autoApprove sets the global
// Auto-approve switch (S-051's "fires" definition includes Auto-approve on).
func newParityFireLoop(t *testing.T, autoApprove bool) *parityFireWorld {
	return newParityFireLoopLimit(t, autoApprove, 0)
}

// newParityFireLoopLimit builds the world with the answer limit a row needs:
// how long a call that waits for a person waits (0 keeps the default).
func newParityFireLoopLimit(t *testing.T, autoApprove bool, answerLimitSeconds int) *parityFireWorld {
	return newParityFireLoopTuned(t, autoApprove, answerLimitSeconds, 0)
}

// newParityFireLoopTuned is newParityFireLoopLimit with the unused-tab limit
// a row sets. 0 keeps the shipped limit (S-052.21 sets 2s).
func newParityFireLoopTuned(t *testing.T, autoApprove bool, answerLimitSeconds int, idleTabLimit time.Duration) *parityFireWorld {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OMNIPUS_HOME", home)
	workspaceDir := filepath.Join(home, "workspace")
	require.NoError(t, os.MkdirAll(workspaceDir, 0o755))
	evaluateOn := true
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              workspaceDir,
				DefaultModel:      config.DefaultModel{Model: "scripted-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
			},
			// The seeded tool surface a real installation gives a custom
			// agent (the allowlist that carries goal_claim: allow), so the
			// task-side checks resolve the way they do outside the fixture.
			List: []config.AgentConfig{{ID: "mia", Name: "Mia", Home: workspaceDir,
				Tools: coreagent.NewCustomAgentToolsCfg()}},
		},
		Sandbox: config.OmnipusSandboxConfig{
			AuditLog:               true,
			AutoApprove:            autoApprove,
			BrowserEvaluateEnabled: &evaluateOn,
		},
	}
	// The answer limit a row sets: how long a call that waits for a person
	// waits (a card's expiry among others). 0 keeps the default.
	if answerLimitSeconds > 0 {
		cfg.Gateway.ToolApprovalTimeout = answerLimitSeconds
	}
	cfg.Tools.Browser.Enabled = true
	// A real installation filters sensitive values out of every answer
	// (tools.filter_sensitive_data); the rows assert the program's real
	// masked forms and sweep for the raw value, so the fixture turns the
	// program's own switch on.
	cfg.Tools.FilterSensitiveData = true
	cfg.Sandbox.ToolPolicies = config.DefaultConfig().Sandbox.ToolPolicies
	cfg.Sandbox.ToolPolicies["request_secret"] = "allow"

	msgBus := bus.NewMessageBus()
	t.Cleanup(func() { msgBus.Close() })
	store := credentials.NewStore(filepath.Join(home, "credentials.json"))
	require.NoError(t, store.UnlockWithKey(bytes32Filler()), "fixture: unlock the encrypted store")
	t.Cleanup(store.Close)
	provider := newParityFireScripted()

	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	t.Cleanup(func() { al.Close() })
	installTestSessionLauncher(t, al)
	// The delegate tool's launcher is wired onto the loop, the way the
	// gateway's boot wires it: without it a delegate call is refused with "no
	// session launcher configured" before any helper session exists.
	al.SetSteerSessionLauncher(NewSteerLauncher(al))
	wireSteerCompletionDeps(t, al)
	al.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: al.GetConfig, CredStore: store})

	w := &parityFireWorld{al: al, bus: msgBus, provider: provider, store: store, idleTabLimit: idleTabLimit}
	w.mountBrowser(t)
	offerToolLevels(al.GetConfig(),
		"browser_navigate", "browser_type", "browser_click", "browser_get_text",
		"browser_wait", "browser_open_tab", "browser_list_tabs",
		"request_secret", "delegate",
	)
	return w
}

// mountBrowser installs this world's browser factory (the real-Chrome wiring
// of parityS022Loop): one manager per browsing key, headless, fresh profile.
func (w *parityFireWorld) mountBrowser(t *testing.T) {
	t.Helper()
	cfg2, err := browser.DefaultConfig()
	require.NoError(t, err)
	cfg2.Enabled = true
	cfg2.Headless = true
	cfg2.PageTimeout = 20 * time.Second
	if w.idleTabLimit > 0 {
		cfg2.IdleTTL = w.idleTabLimit
	}
	cfg2.ProfileDir = t.TempDir()
	cfg2.TrustPathChrome = true
	cfg2.ExecPath = parityS022ChromePath(t)
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	var keyHolder atomic.Value
	factory := func(key browser.BrowsingKey) (*browser.BrowserManager, error) {
		keyHolder.Store(key)
		mgr, err := browser.NewBrowserManager(cfg2, ssrf)
		if err != nil {
			return nil, err
		}
		// The key is attached the way production's wiring attaches it
		// (loop_wire.go::createBrowserManager): the manager derives its own
		// tab-set keys from it — among them a turn's own set, which the
		// end-of-turn close looks up by that key. With no key attached the
		// close would look under a different name and the set would stay.
		mgr.AttachPool(nil, key)
		return mgr, nil
	}
	w.al.mu.Lock()
	w.al.browserFactory = factory
	w.al.mu.Unlock()
	// The loop builds mia's workspace browser while it is being constructed,
	// from the configuration's own settings — a factory installed afterwards
	// is never asked for that workspace. Bring the workspace's browser up
	// again with this factory, so the test's Chrome wiring is the one in
	// place from the first browser call on.
	key, keyErr := browser.ParseBrowsingKeyString("ws:" + testHarnessWorkspaceMembershipID)
	require.NoError(t, keyErr, "fixture: the harness workspace has a browsing key")
	w.al.rewireBrowserManagerForKey(key, factory)
	w.keyText = func() string {
		if held, ok := keyHolder.Load().(browser.BrowsingKey); ok {
			return held.String()
		}
		return ""
	}
}

// allow sets explicit "allow" entries for the named tools on mia (the
// compositor fails closed when both sides are empty, Hard Constraint #6).
// The stored snapshot is rebuilt, not replaced: the agent's carried
// per-tool entries are MERGED in (the store replaces the whole snapshot, so
// a second allow call would otherwise silently drop the first call's
// grants), and the snapshot's global side — the ceiling the loop threads
// into the agent's policy at construction — is carried over untouched.
// Without the ceiling the snapshot resolves every tool the agent has no
// entry for as deny on both sides, and gates meant to read the shipped
// ceiling (the task assignee's own claim tool among them) read deny.
func (w *parityFireWorld) allow(t *testing.T, names ...string) {
	t.Helper()
	inst, ok := w.al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	merged := &tools.ToolPolicyCfg{}
	if prev := inst.LoadToolPolicy(); prev != nil {
		merged.GlobalPolicies = prev.GlobalPolicies
		merged.GodMode = prev.GodMode
		merged.MCPServers = prev.MCPServers
		merged.Policies = make(map[string]config.ToolPolicy, len(prev.Policies)+len(names))
		for name, policy := range prev.Policies {
			merged.Policies[name] = policy
		}
	}
	if merged.Policies == nil {
		merged.Policies = map[string]config.ToolPolicy{}
	}
	for _, name := range names {
		merged.Policies[name] = config.ToolPolicyAllow
	}
	inst.StoreToolPolicy(merged)
}

// chatSession mints one real chat session of mia in the harness workspace —
// the place a person's web chat raises a login card. The card registry
// refuses a card whose ask does not come from a chat, so a card raised on a
// task's run session would be refused before anything else.
func (w *parityFireWorld) chatSession(t *testing.T) string {
	t.Helper()
	meta, err := w.al.GetSessionStore().NewSession(session.SessionTypeChat, "webchat", "mia")
	require.NoError(t, err, "fixture: the card's chat session exists")
	owner := "mia"
	ws := testHarnessWorkspaceMembershipID
	require.NoError(t, w.al.GetSessionStore().SetMeta(meta.ID, session.MetaPatch{Owner: &owner, WorkspaceID: &ws}),
		"fixture: the chat session carries owner and workspace")
	return meta.ID
}

// parityFireChatScope is the session worker scope a chat session's turns run
// under.
func parityFireChatScope(sessionID string) string {
	return "agent:" + testDefaultAgentID + ":session:" + sessionID
}

// parityFireChatTurn mints one real chat session of the agent in the harness
// workspace and dispatches content on it the way a chat frame carries a
// person's message — one real session, admitted on its session worker. The
// turn then runs on a session with a transcript, a workspace and tabs of its
// own, so a tool that answers a person in a chat (the login card among them)
// is admitted there, and everything the turn saves is saved under a readable
// conversation. Returns the session id.
func parityFireChatTurn(t *testing.T, al *AgentLoop, content string) string {
	t.Helper()
	sid := newTestSteeringSession(t, al, testHarnessWorkspaceMembershipID)
	parityFireRecordPersonMessage(t, al, sid, content)
	require.True(t, al.dispatchSessionWorker(parityFireChatScope(sid), adr093HumanMessage(content, sid)),
		"fixture: the chat message is admitted to its session")
	return sid
}

// parityFireRecordPersonMessage puts the person's message on the
// conversation the way the gateway's chat handler does before the turn
// starts: the dispatch path itself records only the other channels'
// messages, and a person's web chat word reaches the conversation through
// that handler's write.
func parityFireRecordPersonMessage(t *testing.T, al *AgentLoop, sessionID, content string) {
	t.Helper()
	require.NoError(t, al.GetSessionStore().AppendTranscript(sessionID, session.TranscriptEntry{
		ID:        fmt.Sprintf("user-%d", time.Now().UnixNano()),
		Role:      "user",
		AgentID:   testDefaultAgentID,
		Content:   content,
		Timestamp: time.Now().UTC(),
	}), "fixture: the person's message is on the conversation")
}

// parityFireDispatchChatTurn dispatches content on an existing chat session
// the way the inbound path carries it — a second message of the same
// conversation runs as that conversation's next turn.
func parityFireDispatchChatTurn(t *testing.T, al *AgentLoop, sessionID, content string) {
	t.Helper()
	parityFireRecordPersonMessage(t, al, sessionID, content)
	require.True(t, al.dispatchSessionWorker(parityFireChatScope(sessionID), adr093HumanMessage(content, sessionID)),
		"fixture: the chat message is admitted to its session")
}

// parityFireAssistantCount counts the conversation's answers so far. The
// conversation is the settled signal: a dispatched message's turn has only
// run once an answer of its own is on the record.
func parityFireAssistantCount(t *testing.T, al *AgentLoop, sessionID string) int {
	t.Helper()
	count, err := parityFireAssistantCountUnchecked(al, sessionID)
	require.NoError(t, err, "fixture: the conversation reads back")
	return count
}

// parityFireAssistantCountUnchecked is the count without the assertion, for
// the settle wait's polling condition: a read that fails there keeps the
// wait going instead of failing the row.
func parityFireAssistantCountUnchecked(al *AgentLoop, sessionID string) (int, error) {
	entries, err := al.GetSessionStore().ReadTranscript(sessionID)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, e := range entries {
		if e.Role == "assistant" {
			count++
		}
	}
	return count, nil
}

// parityFireWaitTurnSettled waits until the session's dispatched turn has
// RUN and ended: the worker exists and is out of its turn, and the
// conversation holds at least one answer. "Worker exists and is out of its
// turn" alone is true in the window BEFORE the turn has begun too — the
// worker is created the moment the message is admitted, and a test that
// reads its scripted results there reads nothing. A turn that a card parked
// ends the same way; the save's wake arrives later as its own message.
// Fresh sessions only (the first turn of a conversation).
func parityFireWaitTurnSettled(t *testing.T, al *AgentLoop, sessionID string) {
	t.Helper()
	parityFireWaitTurnSettledAfter(t, al, sessionID, 0)
}

// parityFireWaitTurnSettledAfter is parityFireWaitTurnSettled for a session
// that already carries answers: the wait holds until one MORE answer is on
// the record and the worker has left its turn — so a second message
// dispatched on a settled session waits for its own turn, and can neither
// ride the previous one nor pass while it still sits queued.
func parityFireWaitTurnSettledAfter(t *testing.T, al *AgentLoop, sessionID string, answersBefore int) {
	t.Helper()
	require.Eventually(t, func() bool {
		v, ok := al.sessionWorkers.Load(parityFireChatScope(sessionID))
		if !ok {
			return false
		}
		worker, ok := v.(*sessionWorker)
		if !ok || worker.inTurn.Load() {
			return false
		}
		count, err := parityFireAssistantCountUnchecked(al, sessionID)
		return err == nil && count > answersBefore
	}, 60*time.Second, 25*time.Millisecond, "fixture: the session's turn settled")
}

// cardLogin raises the website login card on a chat session of mia the way
// request_secret with website does, the person saves it, and the stored
// reference is returned. The person's values are the page's accepted ones,
// read from the browserpages constants — never literals, never printed.
func (w *parityFireWorld) cardLogin(t *testing.T, site string) string {
	t.Helper()
	rec, err := w.al.SecretRequests().Create(context.Background(), w.chatSession(t), "mia", "parity-fire-chat", "",
		secretrequest.Input{Website: site, Purpose: parityFireCardPurpose})
	require.NoError(t, err, "fixture: the website login card is admitted")
	require.Len(t, rec.Recipients, 1, "fixture: the card asks for one login")
	require.Equal(t, "Main account", rec.Recipients[0].Label, "fixture: without a label the login is \"Main account\"")
	values := map[string]string{"username": browserpages.LoginUser, "password": browserpages.LoginPassword}
	submitted, err := w.al.SecretRequests().Submit(rec.Card.RequestId, rec.Owner, gen.SecretSubmitRequest{Values: &values})
	require.NoError(t, err, "fixture: the person saves the card")
	require.Len(t, submitted.Card.ReferenceNames, 1, "fixture: one stored reference")
	ref := submitted.Card.ReferenceNames[0]
	value, err := w.store.Get(ref)
	require.NoError(t, err, "fixture: the stored login is readable under its reference")
	require.True(t, value == browserpages.LoginPassword,
		"fixture: the stored password is the page's accepted one (value withheld)")
	return ref
}

// taskSession creates the task record and mints its run session the way
// production dispatch does.
func (w *parityFireWorld) taskSession(t *testing.T, taskID string) string {
	t.Helper()
	taskStore := GetTaskStore(w.al)
	require.NotNil(t, taskStore, "test setup: the loop must expose its task store")
	tk := &task.Task{ID: taskID, AgentID: "mia", WorkspaceID: testHarnessWorkspaceMembershipID,
		Title: "scheduled website work", Status: task.StatusNext}
	require.NoError(t, taskStore.Create(tk), "fixture: create the task record")
	sessionID, err := w.al.taskExecutor.createTaskSessionSync(tk)
	require.NoError(t, err, "fixture: mint the task session as production dispatch does")
	require.NotEmpty(t, sessionID)
	return sessionID
}

// taskWithGoal creates the task and its paired goal, without inventing a run
// session. The executor owns both session creation and the final Done write.
// Behavior criteria are judged from the real run's tool-call record.
func (w *parityFireWorld) taskWithGoal(t *testing.T, taskID string,
	criteria, dod []task.AcceptanceCriterion,
) {
	t.Helper()
	taskStore := GetTaskStore(w.al)
	require.NotNil(t, taskStore, "test setup: the loop must expose its task store")
	one := 1
	tk := &task.Task{ID: taskID, AgentID: "mia", WorkspaceID: testHarnessWorkspaceMembershipID,
		Title: "scheduled website work", Status: task.StatusNext, Criteria: criteria, MaxAttempts: &one}
	require.NoError(t, taskStore.Create(tk), "fixture: create the task record")
	require.NoError(t, tools.SyncTaskGoalRecord(tools.GoalStoreForTasks(taskStore), tk, true, dod, true, nil),
		"fixture: pair the goal record the way the task's creation does")
}

// startTask dispatches the actual scheduled executor. Its session id is saved
// before ExecuteTask returns. The model edge holds until that session's own
// script is installed, so a helper can never consume the parent's responses.
func (w *parityFireWorld) startTask(t *testing.T, taskID string) string {
	t.Helper()
	w.provider.setDefault(nil)
	require.NoError(t, w.al.taskExecutor.ExecuteTask(context.Background(), taskID, nil),
		"fixture: the scheduled executor starts the task")
	started, err := GetTaskStore(w.al).Get(taskID)
	require.NoError(t, err, "fixture: read the dispatched task")
	require.NotEmpty(t, started.SessionID, "fixture: the executor saved its run session")
	return started.SessionID
}

// behaviorCriterion is one behavior acceptance criterion: the judge's
// deterministic scan counts the named tool's calls in the run's own session
// (one call is the default count, set explicitly here).
func behaviorCriterion(text, tool string) task.AcceptanceCriterion {
	one := 1
	return task.AcceptanceCriterion{
		Kind: task.KindBehavior,
		Text: text,
		Behavior: &task.CriterionBehavior{Tool: tool, MinCount: &one,
			Scope: task.BehaviorScopeTaskSession},
		Author: task.CriterionAuthor{Kind: task.AuthorKindUser, ID: "tester"},
	}
}

// approveLogin is the person ticking the login in the Calendar entry: the
// task's approval list is replaced through the task store, the same record
// change the REST surface makes for a signed-in person (the REST refusals and
// the audit of that save are the gateway file's rows).
func (w *parityFireWorld) approveLogin(t *testing.T, taskID, ref, site string) {
	t.Helper()
	taskStore := GetTaskStore(w.al)
	_, err := taskStore.Update(taskID, task.Patch{ApprovedLogins: &task.LoginApprovals{
		AgentID: "mia",
		Logins:  []task.ApprovedLogin{{Reference: ref, Site: site, Label: "Main account", ApprovedAt: time.Now().UTC()}},
	}})
	require.NoError(t, err, "fixture: the person ticks the login for this task")
}

// fire runs the scheduled run: the unattended stamp, then processTaskDirect.
func (w *parityFireWorld) fire(t *testing.T, taskID, sessionID, prompt string) {
	t.Helper()
	require.NoError(t, <-w.fireAsync(taskID, sessionID, prompt),
		"the scheduled run must run to its end")
}

// fireAsync is fire on its own goroutine, for the row whose fired run blocks
// on an in-flight call while the test drives a helper's session from the
// main goroutine — the product shape: the run's turn waits inside its tool
// call, the helper's session turns on its own worker. The error comes back
// on the channel; every require stays on the test's goroutine.
func (w *parityFireWorld) fireAsync(taskID, sessionID, prompt string) <-chan error {
	errs := make(chan error, 1)
	go func() {
		ctx := tools.WithAutoDenyAsk(context.Background(), true)
		_, err := w.al.processTaskDirect(ctx, "mia", prompt, taskID, sessionID)
		errs <- err
	}()
	return errs
}

// taskStatus reads the task record's status back.
func (w *parityFireWorld) taskStatus(t *testing.T, taskID string) task.Status {
	t.Helper()
	tk, err := GetTaskStore(w.al).Get(taskID)
	require.NoError(t, err)
	return tk.Status
}

// personTakesWheel has the person take the wheel over the tab set the named
// session browses in (the live-view take; the person's message is a different
// path and is never used here).
func (w *parityFireWorld) personTakesWheel(t *testing.T, sessionID string) string {
	t.Helper()
	mgrs := w.al.BrowserManagers()
	require.NotEmpty(t, mgrs, "the turn must have resolved its browser before the wheel take")
	key := w.keyText()
	require.NotEmpty(t, key, "the factory must have seen the browsing key")
	tabSet := key + "/session:" + sessionID
	require.True(t, mgrs[0].Live().TakeControl(tabSet, "parity-person"), "the person takes the wheel")
	return tabSet
}

// parityFireNoSecretIn asserts a place does not carry the password and — so a
// failing assertion can never leak the value into the test log — prints a
// boolean only, never the haystack.
func parityFireNoSecretIn(t *testing.T, place, haystack, pw string) {
	t.Helper()
	require.False(t, strings.Contains(haystack, pw),
		"%s carries the website password (FR-041, S-024.12); the text is deliberately withheld", place)
}

// sweepPassword sweeps the four places S-024.12 names: the conversation, the
// requests to the model, the program log and the audit log. auditRows is the
// row's already-read audit rows (the audit reader closes the logger, so the
// rows are read once by the row and passed here).
func (w *parityFireWorld) sweepPassword(t *testing.T, logBuf *raceFreeLogBuffer, auditRows []map[string]any, pw, why string) {
	t.Helper()
	// The conversation: every saved session's transcript.
	var transcript strings.Builder
	sessions, err := w.al.GetSessionStore().ListSessions()
	require.NoError(t, err)
	for _, s := range sessions {
		entries, rerr := w.al.GetSessionStore().ReadTranscript(s.ID)
		if rerr != nil {
			continue
		}
		raw, _ := json.Marshal(entries)
		transcript.Write(raw)
	}
	parityFireNoSecretIn(t, why+": the conversation", transcript.String(), pw)
	// The requests to the model, every session's prompts.
	parityFireNoSecretIn(t, why+": the requests to the model", w.provider.promptsJSON(), pw)
	// The program log — the capture must hold output, or the leg proves nothing.
	require.NotEmpty(t, logBuf.String(), "instrument: the log capture must hold program output for its sweep to mean anything")
	parityFireNoSecretIn(t, why+": the program log", logBuf.String(), pw)
	parityFireNotInMainLog(t, why, pw)
	// The audit log.
	raw, err := json.Marshal(auditRows)
	require.NoError(t, err)
	parityFireNoSecretIn(t, why+": the audit log", string(raw), pw)
}

// parityFireMainLog is where the program's main log is, in the row's own home folder.
func parityFireMainLog() string { return filepath.Join(os.Getenv("HOME"), "logs", "gateway.log") }

// parityFireNotInMainLog looks for a secret in the program's main log.
func parityFireNotInMainLog(t *testing.T, why, secret string) {
	t.Helper()
	raw, err := os.ReadFile(parityFireMainLog())
	require.NoError(t, err)
	require.True(t, strings.Contains(string(raw), `"level":"debug"`),
		"instrument: the main log must hold records of its most detailed level")
	parityFireNoSecretIn(t, why+": the program's main log", string(raw), secret)
}

// parityFireLogCapture captures both logs for a row's sweep leg, on the most detailed
// level: the program's main log in its file, and in the buffer what goes through slog.
// The logger is one for the whole program, so a row with this must not run in parallel;
// the row's own home folder (t.Setenv) already forbids that. Nothing is written to the
// console meanwhile: a leak would stand in the log of the run.
// The console comes back before the row's program shuts down: lines written during the
// shutdown are not searched and can reach the console.
func parityFireLogCapture(t *testing.T) *raceFreeLogBuffer {
	t.Helper()
	level, consoleBack := logger.GetLevel(), logger.DisableConsole()
	t.Cleanup(func() {
		logger.DisableFileLogging()
		logger.SetLevel(level)
		consoleBack()
	})
	logger.SetLevel(logger.DEBUG)
	require.NoError(t, logger.EnableFileLogging(parityFireMainLog()))
	return captureDefaultSlog(t, slog.LevelDebug)
}

// parityFireWaitTool is the stand-in the S-051.20 row scripts between the
// delegate launch and the task agent's own fill: it returns only after the
// helper has reported back, so the row's order (the helper reports; then the
// task's own agent types) is driven by the product path, not by sleeps.
type parityFireWaitTool struct {
	tools.BaseTool
	release <-chan struct{}
	fired   chan struct{}
	once    sync.Once
}

func (s *parityFireWaitTool) Name() string        { return "parity_helper_wait" }
func (s *parityFireWaitTool) Description() string { return "stand-in: waits for the helper's report" }
func (s *parityFireWaitTool) Scope() tools.ToolScope {
	return tools.ScopeCore
}
func (s *parityFireWaitTool) Category() tools.ToolCategory { return tools.CategoryCore }
func (s *parityFireWaitTool) Parameters() map[string]any {
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

func (s *parityFireWaitTool) Execute(ctx context.Context, _ map[string]any) *tools.ToolResult {
	s.once.Do(func() { close(s.fired) })
	select {
	case <-s.release:
		return &tools.ToolResult{ForLLM: "parity_helper_wait: the helper reported back"}
	case <-time.After(60 * time.Second):
		return &tools.ToolResult{ForLLM: "parity_helper_wait: the helper never reported back", IsError: true}
	}
}

// mountWaitTool registers the stand-in on mia and allows it.
func (w *parityFireWorld) mountWaitTool(t *testing.T, release <-chan struct{}) *parityFireWaitTool {
	t.Helper()
	stub := &parityFireWaitTool{release: release, fired: make(chan struct{})}
	inst, ok := w.al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	inst.Tools.Register(stub)
	got, found := inst.Tools.Get("parity_helper_wait")
	require.True(t, found, "fixture: the stand-in is registered")
	require.Same(t, stub, got, "fixture: the stand-in is the registered tool")
	offerToolLevels(w.al.GetConfig(), "parity_helper_wait")
	w.allow(t, "parity_helper_wait")
	return stub
}

// restartOnSameHome is a restarted Omnipus on the same data folder: shutdown
// marks open sign-in cards unavailable, the process ends, and a new one reads
// the saved cards. Recover starts no turn.
func (w *parityFireWorld) restartOnSameHome(t *testing.T) *parityFireWorld {
	t.Helper()
	cfg := w.al.GetConfig()
	home := os.Getenv("OMNIPUS_HOME")
	require.NotEmpty(t, home, "the restart keeps the same data folder")
	store := w.store
	w.al.SecretRequests().InterruptSignIns()
	w.al.Close()
	msgBus := bus.NewMessageBus()
	t.Cleanup(func() { msgBus.Close() })
	provider := newParityFireScripted()
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	t.Cleanup(func() { al.Close() })
	installTestSessionLauncher(t, al)
	al.SetSteerSessionLauncher(NewSteerLauncher(al))
	wireSteerCompletionDeps(t, al)
	al.WireSysagentDeps(&systools.Deps{Home: home, GetCfg: al.GetConfig, CredStore: store})
	reg := al.SecretRequests()
	require.NoError(t, reg.Recover(), "the started server reads the saved cards")
	require.NoError(t, reg.RetryResumes(), "a restarted sign-in card starts no turn")
	return &parityFireWorld{al: al, bus: msgBus, provider: provider, store: store, keyText: func() string { return "" }}
}

// bytes32Filler is the fixture's store key: 32 identical bytes, the secret-wake
// acceptance fixture's shape (a test-only key, never a product value).
func bytes32Filler() []byte { return []byte(strings.Repeat("9", 32)) }

package agent

// parity_s022_steps_test.go — FR-022 / S-022.1 to .11, the browser_steps rows
// of this author (REST). They belong in pkg/agent because browser_steps runs
// through the engine: each step takes the ordinary way of a single call
// (hooks, permission, Auto-approve, the wheel, audit). The model is a script
// here (parity_s043's whole-program shape); the loop, the compositor, the
// engine's step stages and — where the row needs a page — a real Chrome are
// real. Stand-in STEP tools carry Category() = CategoryBrowser so the engine
// treats them as browser tools.
//
// Result form:
//
//	browser_steps: 2 of 4 steps are done. The run stopped at step 3.
//	1. browser_navigate: done
//	3. browser_click: failed
//	4. browser_get_text: not run
//
// with the step's own text under its line. The middle results are cut to
// 2,000 characters, the last run one is complete.
//
// Oracles: the spec (FR-022, the message list M-36/M-63, the scenario table)
// — never today's behaviour. Planted mistake per row is
// named above each test.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/audit"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/security"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/tools/browser"
	"github.com/elicify-ai/omnipus/tests/browserpages"
)

// parityS022PNG is a 1x1 transparent PNG; S-022.8's hooked-up upload names a
// file of it.
var parityS022PNG = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d,
	0x49, 0x48, 0x44, 0x52, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89, 0x00, 0x00, 0x00,
	0x0d, 0x49, 0x44, 0x41, 0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00, 0x00, 0x00, 0x00, 0x49,
	0x45, 0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}

// The workspace every S-022 turn resolves its browsing key against is the
// shared harness's own ("test-harness-default", test_helpers_test.go): the
// loop resolves the key from the agent's workspace membership
// (browser.ResolveBrowsingKey), and the harness seed already makes "mia" a
// member of exactly that one workspace. (A second workspace here made the
// membership ambiguous.)

// parityS022ChromePath finds a real Chrome and FAILS when none exists — the
// parity suite's contract; only linux/arm64 without any Chrome skips
// (browserpages.SkipIfLinuxArm64HasNoChrome). Same sources as the browser
// package's own gate (env override, $PATH, macOS app bundles, a managed
// Chrome-for-Testing download via the browser package's exported installer).
func parityS022ChromePath(t *testing.T) string {
	t.Helper()
	if path, declared := os.LookupEnv("OMNIPUS_BROWSER_TEST_CHROME"); declared {
		require.NotEmpty(t, path, "OMNIPUS_BROWSER_TEST_CHROME must not be empty")
		require.True(t, filepath.IsAbs(path), "OMNIPUS_BROWSER_TEST_CHROME must be an absolute path")
		return path
	}
	for _, name := range []string{"chromium-browser", "chromium", "google-chrome", "google-chrome-stable"} {
		path, err := exec.LookPath(name)
		if err == nil && exec.Command(path, "--version").Run() == nil {
			return path
		}
	}
	if runtime.GOOS == "darwin" {
		for _, path := range []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Google Chrome Canary.app/Contents/MacOS/Google Chrome Canary",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		} {
			if exec.Command(path, "--version").Run() == nil {
				return path
			}
		}
	}
	bin, err := browser.EnsureChromium(context.Background(),
		filepath.Join(os.TempDir(), "omnipus-shared-test-chromium"))
	if err != nil {
		browserpages.SkipIfLinuxArm64HasNoChrome(t)
	}
	require.NoError(t, err,
		"no real Chrome could be obtained — S-022 must FAIL rather than skip, because a gate that did not run has answered nothing")
	require.NotEmpty(t, bin, "Chrome-for-Testing resolution returned an empty path")
	return bin
}

// parityS022StepStub is a stand-in for one browser tool. CategoryBrowser is
// what makes the engine treat it as a browser tool (withOtherTools installs
// the permission hook and, for browser_steps itself, the step runner).
type parityS022StepStub struct {
	tools.BaseTool
	name   string
	params map[string]any
	// fn, when set, runs instead of the default success answer — a row's
	// forcing device (S-022.6's wheel take happens inside it).
	fn    func(ctx context.Context, args map[string]any) *tools.ToolResult
	calls atomic.Int32
	mu    sync.Mutex
	last  map[string]any
}

func (s *parityS022StepStub) Name() string        { return s.name }
func (s *parityS022StepStub) Description() string { return "stand-in step tool for S-022: " + s.name }
func (s *parityS022StepStub) Scope() tools.ToolScope {
	return tools.ScopeCore
}
func (s *parityS022StepStub) Category() tools.ToolCategory { return tools.CategoryBrowser }
func (s *parityS022StepStub) Parameters() map[string]any {
	if s.params != nil {
		return s.params
	}
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

func (s *parityS022StepStub) Execute(ctx context.Context, args map[string]any) *tools.ToolResult {
	s.calls.Add(1)
	s.mu.Lock()
	s.last = args
	s.mu.Unlock()
	if s.fn != nil {
		return s.fn(ctx, args)
	}
	return &tools.ToolResult{ForLLM: s.name + " done"}
}

func (s *parityS022StepStub) callCount() int32 { return s.calls.Load() }

// parityS022RealSchema is a stand-in's parameter object with the REAL tool's
// accepted properties (names and types; parityS043SetStubSchemas's
// precedent). The registry validates each step's arguments against the
// stand-in's declared schema before the permission layer — a stub that
// declared only "url" refused the rows' own selector/text arguments before
// the check these rows exist to exercise (S-022.3/.6/.11).
func parityS022RealSchema(name string) map[string]any {
	text := func() map[string]any { return map[string]any{"type": "string"} }
	integer := func() map[string]any { return map[string]any{"type": "integer"} }
	props := map[string]any{}
	switch name {
	case "browser_navigate":
		props["url"] = text()
		props["action"] = map[string]any{"type": "string", "enum": []string{"back", "forward"}}
	case "browser_type":
		props["selector"], props["text"], props["clear"] = text(), text(), map[string]any{"type": "boolean"}
	case "browser_click":
		props["selector"], props["text"], props["role"], props["name"] = text(), text(), text(), text()
		props["index"], props["x"], props["y"] = integer(), integer(), integer()
		props["frame"] = text()
	case "browser_hover":
		props["selector"], props["text"], props["role"], props["name"] = text(), text(), text(), text()
		props["index"], props["amount"] = integer(), integer()
		props["frame"], props["scroll"] = text(), text()
	case "browser_get_text":
		props["selector"], props["text"], props["role"], props["name"] = text(), text(), text(), text()
		props["index"], props["frame"] = integer(), text()
	case "browser_upload_file":
		return map[string]any{
			"type": "object",
			"properties": map[string]any{
				"selector": text(),
				"text":     text(),
				"role":     text(),
				"name":     text(),
				"index":    integer(),
				"frame":    text(),
				"drop":     map[string]any{"type": "boolean"},
				"path":     map[string]any{"type": []any{"string", "array"}, "items": text()},
			},
			"required": []string{"path"},
		}
	}
	return map[string]any{"type": "object", "properties": props}
}

// parityS022Loop builds the loop for one S-022 row: the browser family is ON
// (so the real tools — browser_steps above all — are registered on Mia), the
// browsing key resolves against this test's workspace, and the factory is
// this test's. With realChrome the manager launches the real headless Chrome
// the parity suite requires; without, the manager exists but every tab start
// would fail — enough for the rows that refuse or run stand-ins and never
// touch a tab.
func parityS022Loop(
	t *testing.T,
	provider providers.LLMProvider,
	autoApprove bool,
	realChrome bool,
	mutate func(*config.Config),
) (*AgentLoop, func() string) {
	t.Helper()

	al := newAutoTestLoop(t, provider, autoApprove, func(cfg *config.Config) {
		cfg.Tools.Browser.Enabled = true
		// browser_evaluate's execution switch: the tool is registered
		// regardless, but its Execute gate is deny-by-default without it —
		// S-022.9 reads the field with a page script.
		evaluateOn := true
		cfg.Sandbox.BrowserEvaluateEnabled = &evaluateOn
		if mutate != nil {
			mutate(cfg)
		}
	})

	// The workspace the key resolves against: the shared harness's OWN
	// ("test-harness-default", test_helpers_test.go), whose seed already
	// holds "mia". This file used to write a second workspace of its own —
	// the turn then had two memberships and the product refused with "this
	// turn is not rooted in a workspace", because it cannot tell which
	// browser is meant (S-022.1/.2/.5/.8/.9/.10/.11). No workspace
	// file is written here any more.

	// The manager factory: this test's, installed through the shared install
	// helper — the loop already built and cached its browsing during
	// construction, so only an install that also rebuilds the manager for the
	// row's key makes the first browser call build from THIS factory
	// (a factory that was only stored was never asked, and the cached manager's
	// address protection refused the fixture's addresses).
	cfg2, err := browser.DefaultConfig()
	require.NoError(t, err)
	cfg2.Enabled = true
	cfg2.Headless = true
	cfg2.PageTimeout = 20 * time.Second
	cfg2.ProfileDir = t.TempDir()
	cfg2.TrustPathChrome = true
	if realChrome {
		cfg2.ExecPath = parityS022ChromePath(t)
	} else {
		// Without the real browser every tab start fails on purpose — enough
		// for the rows that refuse or run stand-ins and never touch a tab.
		cfg2.CDPURL = "ws://127.0.0.1:1/unreachable-by-design"
	}
	ssrf := security.NewSSRFChecker([]string{"127.0.0.1", "localhost", "c.localhost"})
	var keyHolder atomic.Value // browser.BrowsingKey
	installParityLoopBrowser(al, func(key browser.BrowsingKey) (*browser.BrowserManager, error) {
		keyHolder.Store(key)
		return browser.NewBrowserManager(cfg2, ssrf)
	})

	// Every tool is offered at Full from turn 1 (Skills & Tools C-6, D7 row 9
	// via offerToolLevels): S-022's subject is the engine's step path, not
	// discovery.
	offerToolLevels(al.GetConfig(),
		"browser_steps", "browser_navigate", "browser_type", "browser_click",
		"browser_get_text", "browser_upload_file", "browser_login", "browser_handover",
		"browser_evaluate",
	)

	// The browsing key the turn resolves, as a string ("ws:<id>") — S-022.6
	// composes the tab set it takes the wheel over from it.
	keyText := func() string {
		if held, ok := keyHolder.Load().(browser.BrowsingKey); ok {
			return held.String()
		}
		return ""
	}
	return al, keyText
}

// parityS022Turn runs one direct turn, scripting nothing else. A panic is
// caught and reported as the test's failure with the panic in hand: an S-022
// row whose engine path crashes (instead of refusing or finishing) is RED —
// but the process must survive to report it and run the other rows.
func parityS022Turn(t *testing.T, al *AgentLoop, content, sessionKey string) string {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("RED (S-022): the turn PANICKED instead of answering — "+
				"the engine's step path crashed on this row: %v", r)
		}
	}()
	resp, err := al.processDirectPrimaryForTest(context.Background(), content, sessionKey)
	require.NoError(t, err, "the turn must run to its end")
	return resp
}

// parityS022SubscribeCalls subscribes to the engine's events before a turn
// runs, so a row can afterwards read the duration the engine recorded for one
// of the turn's tool calls. The returned func closes the subscription.
func parityS022SubscribeCalls(al *AgentLoop) (sub EventSubscription, unsubscribe func()) {
	sub = al.eventBus.Subscribe(64)
	return sub, func() { al.eventBus.Unsubscribe(sub.ID) }
}

// parityS022CallDuration reads the subscription's collected events and
// returns the duration the engine recorded for the named call — the time from
// the call starting to its result being in hand. That is the measure the
// speed rows speak in (a permission refusal comes back in at most one
// second): the turn's wall time would also carry the model's next answer
// after the call, which is not part of the call.
func parityS022CallDuration(t *testing.T, sub EventSubscription, tool string) time.Duration {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		select {
		case evt := <-sub.C:
			if evt.Kind != EventKindToolExecEnd {
				continue
			}
			p, ok := evt.Payload.(ToolExecEndPayload)
			if !ok {
				t.Fatalf("the end-of-call payload is %T, want the engine's tool payload", evt.Payload)
			}
			if p.Tool == tool {
				return p.Duration
			}
		case <-deadline:
			t.Fatalf("no end-of-call event for %s arrived within 15s — the call never completed", tool)
			return 0
		}
	}
}

// parityS022StubSteps replaces the named browser tools on Mia with stand-ins
// and allows exactly the given set (plus any per-row override the caller
// applies afterwards). The real browser_steps stays — it is the tool under
// test.
func parityS022StubSteps(t *testing.T, al *AgentLoop, names []string, allowed map[string]string) map[string]*parityS022StepStub {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	stubs := map[string]*parityS022StepStub{}
	for _, name := range names {
		inst.Tools.Unregister(name)
		stub := &parityS022StepStub{name: name, params: parityS022RealSchema(name)}
		inst.Tools.Register(stub)
		got, found := inst.Tools.Get(name)
		require.True(t, found)
		require.Same(t, stub, got, "the stand-in must replace %s", name)
		stubs[name] = stub
	}
	if allowed != nil {
		inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: func() map[string]config.ToolPolicy {
			policies := map[string]config.ToolPolicy{}
			for name, policy := range allowed {
				policies[name] = config.ToolPolicy(policy)
			}
			return policies
		}()})
	}
	return stubs
}

// parityS022Allow allows the named tools on Mia (an explicit entry each — the
// compositor fails closed when both sides are empty, Hard Constraint #6).
func parityS022Allow(t *testing.T, al *AgentLoop, policies map[string]config.ToolPolicy) {
	t.Helper()
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: policies})
}

// parityS022Audit points the loop's audit logger AND the agent's tool
// registry at one fresh logger, so a row can read back exactly the rows its
// own turn wrote — the tool-side rows included (the registry's
// auditLoggerAware contract reaches each browser tool). The returned function
// closes the logger and returns the decoded rows.
func parityS022Audit(t *testing.T, al *AgentLoop) func() []map[string]any {
	t.Helper()
	dir := t.TempDir()
	logger, err := audit.NewLogger(audit.LoggerConfig{Dir: dir, RetentionDays: 90})
	require.NoError(t, err)
	al.auditLogger = logger
	inst, ok := al.GetRegistry().GetAgent("mia")
	require.True(t, ok, "agent mia must be registered")
	inst.Tools.SetAuditLogger(logger)
	return func() []map[string]any {
		require.NoError(t, logger.Close())
		data, err := os.ReadFile(filepath.Join(dir, "audit.jsonl"))
		if err != nil {
			return nil
		}
		var rows []map[string]any
		for _, line := range strings.Split(string(data), "\n") {
			if strings.TrimSpace(line) == "" {
				continue
			}
			var row map[string]any
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				continue
			}
			rows = append(rows, row)
		}
		return rows
	}
}

// parityS022StepsJSON builds the browser_steps arguments for a step list of
// {tool, arguments} pairs, arguments given as JSON objects.
func parityS022StepsJSON(steps ...string) string {
	out := `{"steps":[`
	for i, s := range steps {
		if i > 0 {
			out += ","
		}
		out += s
	}
	return out + `]}`
}

func stepJSON(tool, args string) string {
	if args == "" {
		return fmt.Sprintf(`{"tool":%q}`, tool)
	}
	return fmt.Sprintf(`{"tool":%q,"arguments":%s}`, tool, args)
}

// ---------------------------------------------------------------------------
// S-022.1 — happy: four steps against the real /form page; "Thank you"; four
// audit entries like four single calls.
//
// Planted mistake that turns it red: a second execution way for steps (no
// hooks/permission/audit per step), a wrong result form, or steps that run
// without their own audit entry.
// ---------------------------------------------------------------------------

func TestParity_S022_1_Happy_FourStepsThankYou_FourAuditEntries(t *testing.T) {
	pages := browserpages.Start(t)
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s022-1-steps", "browser_steps",
			parityS022StepsJSON(
				stepJSON("browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.MainURL("/form"))),
				stepJSON("browser_type", `{"selector":"#f-name","text":"Mia"}`),
				stepJSON("browser_click", `{"text":"Send"}`),
				stepJSON("browser_get_text", `{"selector":"body"}`), // "body" is the whole page; the read names what to read
			))}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, true, true, nil)
	parityS022Allow(t, al, map[string]config.ToolPolicy{
		"browser_steps":    config.ToolPolicyAllow,
		"browser_navigate": config.ToolPolicyAllow,
		"browser_type":     config.ToolPolicyAllow,
		"browser_click":    config.ToolPolicyAllow,
		"browser_get_text": config.ToolPolicyAllow,
	})
	readAudit := parityS022Audit(t, al)

	parityS022Turn(t, al, "fill the form and send it", "s022-1")

	text := toolResultText(t, provider, "s022-1-steps")
	// The result form first, then the page's own answer.
	require.Contains(t, text, "browser_steps: 4 of 4 steps are done.",
		"the result form names the done count; got: %s", text)
	require.Contains(t, text, "1. browser_navigate: done", "step lines list every step; got: %s", text)
	require.Contains(t, text, "2. browser_type: done", "step lines list every step; got: %s", text)
	require.Contains(t, text, "3. browser_click: done", "step lines list every step; got: %s", text)
	require.Contains(t, text, "4. browser_get_text: done", "step lines list every step; got: %s", text)
	require.Contains(t, text, "Thank you",
		"the last step's own text (complete) must be under its line; got: %s", text)

	// "Four audit entries like four single calls": every step is audited the
	// way the same call alone is (FR-022: "Every step takes the ordinary way
	// of a single call ... audit entry"). A single call's audit way is
	// ADR-085's three-way split: the write-class tools each write exactly one
	// browser_action row; the capture class (get_text) is neither write-
	// leased nor per-call audited, so a step must not invent a row for it.
	rows := readAudit()
	for _, name := range []string{"browser_navigate", "browser_type", "browser_click"} {
		assert.Len(t, auditRowsFor(rows, audit.EventBrowserAction, name), 1,
			"%s as a step writes exactly one browser_action entry like a single call (S-022.1)", name)
	}
	assert.Empty(t, auditRowsFor(rows, audit.EventBrowserAction, "browser_get_text"),
		"get_text is capture class, unaudited like its single call; a step that invents a row for it is the fault (S-022.1)")
}

// ---------------------------------------------------------------------------
// S-022.2 — error: step 3 has no match. 1 and 2 done, 3 failed with its own
// message, 4 not run.
//
// Planted mistake: the run continues past a failing step, or the result does
// not list the state of every step.
// ---------------------------------------------------------------------------

func TestParity_S022_2_NoMatchAtStep3_StopsAndLists(t *testing.T) {
	pages := browserpages.Start(t)
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s022-2-steps", "browser_steps",
			parityS022StepsJSON(
				stepJSON("browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.MainURL("/form"))),
				stepJSON("browser_type", `{"selector":"#f-name","text":"Mia"}`),
				stepJSON("browser_click", `{"text":"Nonexistent-Button-2306"}`),
				stepJSON("browser_get_text", `{}`),
			))}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, true, true, nil)
	parityS022Allow(t, al, map[string]config.ToolPolicy{
		"browser_steps":    config.ToolPolicyAllow,
		"browser_navigate": config.ToolPolicyAllow,
		"browser_type":     config.ToolPolicyAllow,
		"browser_click":    config.ToolPolicyAllow,
		"browser_get_text": config.ToolPolicyAllow,
	})

	parityS022Turn(t, al, "fill the form", "s022-2")

	text := toolResultText(t, provider, "s022-2-steps")
	require.Contains(t, text, "browser_steps: 2 of 4 steps are done. The run stopped at step 3.",
		"the result form for a stop at step 3; got: %s", text)
	require.Contains(t, text, "1. browser_navigate: done", "got: %s", text)
	require.Contains(t, text, "2. browser_type: done", "got: %s", text)
	require.Contains(t, text, "3. browser_click: failed", "got: %s", text)
	require.Contains(t, text, "not found",
		"step 3's line carries the click's own message (FR-022: failed with its own message); got: %s", text)
	require.Contains(t, text, "4. browser_get_text: not run", "got: %s", text)
}

// ---------------------------------------------------------------------------
// S-022.3 — error: upload is "ask", Auto-approve off, no permission given;
// steps with upload third → refused with M-36 for step 3; the page was not
// opened. Timed at most 1 second (FR-044's permission cause; the parity
// registry has no policy layer, so this leg of S-044.1 is measured here).
//
// Planted mistake: the first steps run anyway, or the question is asked
// inside the run, or the refusal is slower than the 1-second bound.
// ---------------------------------------------------------------------------

func TestParity_S022_3_UploadAskNothingSettles_RefusedM36_NothingDone(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s022-3-steps", "browser_steps",
			parityS022StepsJSON(
				stepJSON("browser_navigate", `{"url":"http://localhost:1/form"}`),
				stepJSON("browser_type", `{"selector":"#f-name","text":"Mia"}`),
				stepJSON("browser_upload_file", `{"selector":"#photo","path":"/nonexistent-2306.png"}`),
			))}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, false, false, nil) // Auto-approve OFF
	stubs := parityS022StubSteps(t, al,
		[]string{"browser_navigate", "browser_type", "browser_upload_file"},
		map[string]string{
			"browser_steps":       "allow",
			"browser_navigate":    "allow",
			"browser_type":        "allow",
			"browser_upload_file": "ask",
		})
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)

	sub, closeSub := parityS022SubscribeCalls(al)
	defer closeSub()
	parityS022Turn(t, al, "upload the photo", "s022-3")
	stepsCall := parityS022CallDuration(t, sub, "browser_steps")

	text := toolResultText(t, provider, "s022-3-steps")
	require.Contains(t, text, "step 3 (browser_upload_file) needs a person's approval. No step was run. Call it on its own.",
		"M-36 for step 3 (spec §Messages); got: %s", text)
	assert.Less(t, stepsCall, time.Second,
		"a permission refusal is a fast cause (FR-044: at most 1 second) — measured on the steps call itself, not the turn; took %s", stepsCall)
	assert.Zero(t, stubs["browser_navigate"].callCount(),
		"the page was not opened — the whole call is refused before the first step")
	assert.Zero(t, stubs["browser_type"].callCount(), "nothing was done")
	assert.Empty(t, approver.requests(),
		"nobody is asked inside a step call (FR-022's first check refuses)")
}

// ---------------------------------------------------------------------------
// S-022.4 — error: browser_type is denied for this agent; steps with type
// second → refused with M-36 for step 2 ("is not allowed"); nothing done.
// Timed at most 1 second (FR-044's permission cause, see S-022.3).
//
// Planted mistake: the denial is discovered only when the step runs (the
// first steps already done), or the refusal names no step.
// ---------------------------------------------------------------------------

func TestParity_S022_4_TypeDenied_RefusedM36Step2_NothingDone(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s022-4-steps", "browser_steps",
			parityS022StepsJSON(
				stepJSON("browser_navigate", `{"url":"http://localhost:1/form"}`),
				stepJSON("browser_type", `{"selector":"#f-name","text":"Mia"}`),
				stepJSON("browser_click", `{"text":"Send"}`),
			))}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, true, false, nil)
	// The complete policy goes over in ONE call: StoreToolPolicy replaces the
	// whole per-agent map, so a second call with only browser_type wiped the
	// allows the stub call had set and browser_steps itself was refused
	// (S-022.4).
	stubs := parityS022StubSteps(t, al,
		[]string{"browser_navigate", "browser_type", "browser_click"},
		nil)
	parityS022Allow(t, al, map[string]config.ToolPolicy{
		"browser_steps":    config.ToolPolicyAllow,
		"browser_navigate": config.ToolPolicyAllow,
		"browser_click":    config.ToolPolicyAllow,
		"browser_type":     config.ToolPolicyDeny,
	})

	sub, closeSub := parityS022SubscribeCalls(al)
	defer closeSub()
	parityS022Turn(t, al, "fill the form", "s022-4")
	stepsCall := parityS022CallDuration(t, sub, "browser_steps")

	text := toolResultText(t, provider, "s022-4-steps")
	require.Contains(t, text, "step 2 (browser_type) is not allowed. No step was run. Call it on its own.",
		"M-36 for step 2 (spec §Messages); got: %s", text)
	assert.Less(t, stepsCall, time.Second,
		"a permission refusal is a fast cause (FR-044: at most 1 second) — measured on the steps call itself, not the turn; took %s", stepsCall)
	assert.Zero(t, stubs["browser_navigate"].callCount(), "nothing was done")
	assert.Zero(t, stubs["browser_click"].callCount(), "nothing was done")
}

// ---------------------------------------------------------------------------
// S-022.5 — error: an operator's hook forbids clicks on "Send"; steps with
// that click third → 1 and 2 are done and listed; stopped at 3 with the
// hook's reason; 4 not run.
//
// Planted mistake: the hook is not applied to steps, or the run stops without
// listing what was done, or the reason is swallowed.
// ---------------------------------------------------------------------------

// parityS022DenySendHook is the operator's hook: a click on "Send" is denied
// with its reason; everything else continues.
type parityS022DenySendHook struct{}

func (h *parityS022DenySendHook) BeforeTool(_ context.Context, call *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	if call.Tool == "browser_click" {
		if text, _ := call.Arguments["text"].(string); text == "Send" {
			return nil, HookDecision{Action: HookActionDenyTool, Reason: "the operator forbids clicking Send"}, nil
		}
	}
	return nil, HookDecision{Action: HookActionContinue}, nil
}

func (h *parityS022DenySendHook) AfterTool(_ context.Context, result *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	return result, HookDecision{Action: HookActionContinue}, nil
}

func TestParity_S022_5_HookForbidsSendClick_StopsAtStep3WithReason(t *testing.T) {
	pages := browserpages.Start(t)
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s022-5-steps", "browser_steps",
			parityS022StepsJSON(
				stepJSON("browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.MainURL("/form"))),
				stepJSON("browser_type", `{"selector":"#f-name","text":"Mia"}`),
				stepJSON("browser_click", `{"text":"Send"}`),
				stepJSON("browser_get_text", `{}`),
			))}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, true, true, nil)
	parityS022Allow(t, al, map[string]config.ToolPolicy{
		"browser_steps":    config.ToolPolicyAllow,
		"browser_navigate": config.ToolPolicyAllow,
		"browser_type":     config.ToolPolicyAllow,
		"browser_click":    config.ToolPolicyAllow,
		"browser_get_text": config.ToolPolicyAllow,
	})
	require.NoError(t, al.MountHook(NamedHook("s022-no-send", &parityS022DenySendHook{})))

	parityS022Turn(t, al, "fill and send the form", "s022-5")

	text := toolResultText(t, provider, "s022-5-steps")
	require.Contains(t, text, "2 of 4 steps are done",
		"1 and 2 are done and listed; got: %s", text)
	require.Contains(t, text, "1. browser_navigate: done", "got: %s", text)
	require.Contains(t, text, "2. browser_type: done", "got: %s", text)
	require.Contains(t, text, "The run stopped at step 3", "got: %s", text)
	require.Contains(t, text, "the operator forbids clicking Send",
		"the refusal carries the hook's reason; got: %s", text)
	require.Contains(t, text, "4. browser_get_text: not run", "got: %s", text)
}

// ---------------------------------------------------------------------------
// S-022.6 — alternate: step 2 of 5 is running; a person takes the wheel →
// the run ends; the result lists what was done (FR-022: "If a person takes
// the wheel, the run ends and says which steps were done").
//
// Planted mistake: the run continues after the wheel changed hands, or the
// result does not say which steps were done.
// ---------------------------------------------------------------------------

func TestParity_S022_6_PersonTakesWheelDuringStep2_RunEndsAndLists(t *testing.T) {
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s022-6-steps", "browser_steps",
			parityS022StepsJSON(
				stepJSON("browser_navigate", `{"url":"http://localhost:1/a"}`),
				stepJSON("browser_click", `{"text":"go"}`),
				stepJSON("browser_type", `{"selector":"#f","text":"x"}`),
				stepJSON("browser_hover", `{"text":"menu"}`),
				stepJSON("browser_get_text", `{}`),
			))}).
		WithText("done")
	al, keyText := parityS022Loop(t, provider, true, false, nil)
	stubs := parityS022StubSteps(t, al,
		[]string{"browser_navigate", "browser_click", "browser_type", "browser_hover", "browser_get_text"},
		map[string]string{
			"browser_steps":    "allow",
			"browser_navigate": "allow",
			"browser_click":    "allow",
			"browser_type":     "allow",
			"browser_hover":    "allow",
			"browser_get_text": "allow",
		})

	// The forcing device: while step 2 runs, a person takes the wheel over the
	// tab set this turn browses in. The stand-in computes that set from its
	// own context (the same transcript session the engine's wheel check
	// reads) and the browsing key the factory recorded.
	stubs["browser_click"].fn = func(ctx context.Context, _ map[string]any) *tools.ToolResult {
		mgrs := al.BrowserManagers()
		require.NotEmpty(t, mgrs, "the turn must have resolved its browser")
		key := keyText()
		require.NotEmpty(t, key, "the factory must have seen the turn's browsing key")
		tabSet := key + "/session:" + tools.ToolTranscriptSessionID(ctx)
		require.True(t, mgrs[0].Live().TakeControl(tabSet, "human-viewer"),
			"the person must take the wheel")
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if mgrs[0].Live().IsStoodDown(tabSet) {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		return &tools.ToolResult{ForLLM: "browser_click done"}
	}

	parityS022Turn(t, al, "do five things", "s022-6")

	text := toolResultText(t, provider, "s022-6-steps")
	require.Contains(t, text, "2 of 5 steps are done",
		"the run ended and lists what was done; got: %s", text)
	require.Contains(t, text, "1. browser_navigate: done", "got: %s", text)
	require.Contains(t, text, "2. browser_click: done", "got: %s", text)
	require.Contains(t, text, "3. browser_type: not run", "got: %s", text)
	require.Contains(t, text, "5. browser_get_text: not run", "got: %s", text)
	require.Contains(t, text, "A person took the browser",
		"the result says the run ended because a person took the wheel; got: %s", text)
}

// ---------------------------------------------------------------------------
// S-022.7 — error: browser_steps, browser_login and browser_handover as
// steps (three calls) → M-36 for each ("can't be a step"); 26 steps → M-63
// with the limit 25.
//
// Planted mistake: a not-allowed step is run, or the step limit is missing.
// ---------------------------------------------------------------------------

func TestParity_S022_7_NotAllowedStepsAndTheLimitOf25(t *testing.T) {
	for _, notAllowed := range []string{"browser_steps", "browser_login", "browser_handover"} {
		provider := testutil.NewScenario().
			WithToolCalls([]providers.ToolCall{
				autoToolCall("s022-7-"+notAllowed, "browser_steps",
					parityS022StepsJSON(stepJSON(notAllowed, `{}`))),
			}).
			WithText("done")
		al, _ := parityS022Loop(t, provider, true, false, nil)
		parityS022Allow(t, al, map[string]config.ToolPolicy{
			"browser_steps":    config.ToolPolicyAllow,
			"browser_login":    config.ToolPolicyAllow,
			"browser_handover": config.ToolPolicyAllow,
		})

		parityS022Turn(t, al, "nest the calls", "s022-7")

		text := toolResultText(t, provider, "s022-7-"+notAllowed)
		require.Contains(t, text, "step 1 ("+notAllowed+") can't be a step. No step was run. Call it on its own.",
			"M-36 for %s as a step (spec §Messages); got: %s", notAllowed, text)
	}

	// 26 steps: M-63 with the limit 25.
	var steps []string
	for i := 0; i < 26; i++ {
		steps = append(steps, stepJSON("browser_navigate", `{"url":"http://localhost:1/a"}`))
	}
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s022-7-26", "browser_steps",
			parityS022StepsJSON(steps...))}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, true, false, nil)
	parityS022Allow(t, al, map[string]config.ToolPolicy{
		"browser_steps":    config.ToolPolicyAllow,
		"browser_navigate": config.ToolPolicyAllow,
	})

	parityS022Turn(t, al, "run twenty-six steps", "s022-7b")

	text := toolResultText(t, provider, "s022-7-26")
	require.Contains(t, text, "26 steps were given, at most 25 are possible. Nothing was done.",
		"M-63 with the limit 25 (spec §Messages); got: %s", text)
}

// ---------------------------------------------------------------------------
// S-022.8 — error: click is allowed; a hook turns the click of step 2 into an
// upload, which is (a) denied and (b) on "ask" without Auto-approve and
// without a permission given — two variants, three steps. Expected: 1 is done
// and listed; stopped at 2 with that reason, without a question; no file
// reached the page; 3 not run.
//
// Planted mistake: the changed call keeps the original tool's permission, or
// the question is asked mid-run, or the changed upload still runs.
// ---------------------------------------------------------------------------

// parityS022ClickToUploadHook rewrites every click into an upload of a small
// file (the "the call as the hooks left it" re-check of FR-022).
type parityS022ClickToUploadHook struct{ path string }

func (h *parityS022ClickToUploadHook) BeforeTool(_ context.Context, call *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	if call.Tool == "browser_click" {
		return &ToolCallHookRequest{
			Meta:      call.Meta,
			Tool:      "browser_upload_file",
			Arguments: map[string]any{"selector": "#photo", "path": h.path},
			Channel:   call.Channel,
			ChatID:    call.ChatID,
		}, HookDecision{Action: HookActionModify}, nil
	}
	return nil, HookDecision{Action: HookActionContinue}, nil
}

func (h *parityS022ClickToUploadHook) AfterTool(_ context.Context, result *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	return result, HookDecision{Action: HookActionContinue}, nil
}

func TestParity_S022_8_HookTurnsClickIntoUpload_RunStopsAt2WithoutAQuestion(t *testing.T) {
	for variant, policy := range map[string]config.ToolPolicy{
		"deny": config.ToolPolicyDeny,
		"ask":  config.ToolPolicyAsk,
	} {
		t.Run(variant, func(t *testing.T) {
			pages := browserpages.Start(t)
			file := filepath.Join(t.TempDir(), "photo.png")
			require.NoError(t, os.WriteFile(file, parityS022PNG, 0o600))
			provider := testutil.NewScenario().
				WithToolCalls([]providers.ToolCall{
					autoToolCall("s022-8-"+variant, "browser_steps",
						parityS022StepsJSON(
							stepJSON("browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.MainURL("/upload"))),
							stepJSON("browser_click", `{"text":"Boom"}`),
							stepJSON("browser_get_text", `{}`),
						)),
				}).
				WithText("done")
			al, _ := parityS022Loop(t, provider, false, true, nil) // Auto-approve OFF
			parityS022Allow(t, al, map[string]config.ToolPolicy{
				"browser_steps":       config.ToolPolicyAllow,
				"browser_navigate":    config.ToolPolicyAllow,
				"browser_click":       config.ToolPolicyAllow,
				"browser_get_text":    config.ToolPolicyAllow,
				"browser_upload_file": policy,
			})
			require.NoError(t, al.MountHook(NamedHook("s022-click-to-upload", &parityS022ClickToUploadHook{path: file})))
			approver := &autoRecordingApprover{approve: true}
			al.SetToolApprover(approver)

			parityS022Turn(t, al, "click the thing", "s022-8")

			text := toolResultText(t, provider, "s022-8-"+variant)
			require.Contains(t, text, "1 of 3 steps are done",
				"1 is done and listed; got: %s", text)
			require.Contains(t, text, "1. browser_navigate: done", "got: %s", text)
			// The step list names the STEP (the click step); the reason under
			// it names the changed call's denial. The spec pins "stopped at 2
			// with that reason", not the line's own wording (the step
			// line reads "2. browser_click: failed").
			require.Contains(t, text, "2. browser_click: failed",
				"stopped at 2; got: %s", text)
			require.Contains(t, text, "3. browser_get_text: not run", "got: %s", text)
			assert.Empty(t, approver.requests(),
				"the run stops without a question (FR-022's second check refuses)")
			if variant == "ask" {
				require.Contains(t, text, "browser_upload_file needs a person's approval. Call it on its own.",
					"the reason names the changed call (M-36's wording); got: %s", text)
			} else {
				require.Contains(t, text, `"tool":"browser_upload_file"`,
					"the reason names the changed call; got: %s", text)
				require.Contains(t, text, `"error":"permission_denied"`,
					"the reason is the policy denial; got: %s", text)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// S-022.9 — error: browser_type is changed to "deny" while step 1 runs
// (forced); step 2 types → 1 is done and listed; stopped at 2; field empty;
// no question.
//
// Planted mistake: the permission is taken from the pre-check only (a
// mid-run change never noticed), or the changed step still runs.
// ---------------------------------------------------------------------------

// parityS022DenyTypeHook flips Mia's browser_type policy to deny when the
// first step (a navigate) runs — "changed while step 1 runs", forced.
//
// The stored policy REPLACES the agent's whole per-agent map, so the flip
// carries every entry the row allowed — a store of the single changed entry
// alone would wipe the others and the call that is running would be refused
// itself (S-022.9).
type parityS022DenyTypeHook struct {
	al       *AgentLoop
	policies map[string]config.ToolPolicy // the row's complete per-agent policy, with type denied
}

func (h *parityS022DenyTypeHook) BeforeTool(_ context.Context, call *ToolCallHookRequest) (*ToolCallHookRequest, HookDecision, error) {
	if call.Tool == "browser_navigate" {
		inst, ok := h.al.GetRegistry().GetAgent("mia")
		if ok {
			policies := make(map[string]config.ToolPolicy, len(h.policies))
			for name, policy := range h.policies {
				policies[name] = policy
			}
			inst.StoreToolPolicy(&tools.ToolPolicyCfg{Policies: policies})
		}
	}
	return nil, HookDecision{Action: HookActionContinue}, nil
}

func (h *parityS022DenyTypeHook) AfterTool(_ context.Context, result *ToolResultHookResponse) (*ToolResultHookResponse, HookDecision, error) {
	return result, HookDecision{Action: HookActionContinue}, nil
}

func TestParity_S022_9_TypeDeniedWhileStep1Runs_StopsAt2FieldEmpty(t *testing.T) {
	pages := browserpages.Start(t)
	// One scripted response with both calls: the steps run, and a page script
	// reads the field afterwards — the field is empty because step 2 never
	// ran. The read answers "EMPTY-FIELD-2306" exactly when the value is "".
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{
			autoToolCall("s022-9-steps", "browser_steps",
				parityS022StepsJSON(
					stepJSON("browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.MainURL("/form"))),
					stepJSON("browser_type", `{"selector":"#f-name","text":"Mia"}`),
				)),
			autoToolCall("s022-9-read", "browser_evaluate",
				`{"js":"document.getElementById('f-name').value || 'EMPTY-FIELD-2306'"}`),
		}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, true, true, nil)
	parityS022Allow(t, al, map[string]config.ToolPolicy{
		"browser_steps":    config.ToolPolicyAllow,
		"browser_navigate": config.ToolPolicyAllow,
		"browser_type":     config.ToolPolicyAllow,
		"browser_evaluate": config.ToolPolicyAllow,
	})
	// The policy the hook installs at the navigate: the same map the row
	// allowed, with the change the row forces — browser_type denied.
	require.NoError(t, al.MountHook(NamedHook("s022-deny-type", &parityS022DenyTypeHook{al: al,
		policies: map[string]config.ToolPolicy{
			"browser_steps":    config.ToolPolicyAllow,
			"browser_navigate": config.ToolPolicyAllow,
			"browser_type":     config.ToolPolicyDeny,
			"browser_evaluate": config.ToolPolicyAllow,
		}})))
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)

	parityS022Turn(t, al, "fill the name field", "s022-9")

	text := toolResultText(t, provider, "s022-9-steps")
	require.Contains(t, text, "1 of 2 steps are done", "1 is done and listed; got: %s", text)
	require.Contains(t, text, "1. browser_navigate: done", "got: %s", text)
	require.Contains(t, text, "2. browser_type: failed", "got: %s", text)
	// The denial's reason is the engine's policy refusal naming the changed
	// tool (no "not allowed" sentence — the spec pins the reason, not
	// its wording).
	require.Contains(t, text, `"error":"permission_denied"`,
		"stopped at 2 with the denial's reason; got: %s", text)
	require.Contains(t, text, `"tool":"browser_type"`,
		"the reason names the changed call; got: %s", text)
	assert.Empty(t, approver.requests(), "no question (FR-022's second check refuses)")

	read := toolResultText(t, provider, "s022-9-read")
	require.Contains(t, read, "EMPTY-FIELD-2306",
		"the field is empty — the denied step never ran; got: %s", read)
}

// ---------------------------------------------------------------------------
// S-022.10 — alternate: upload is "ask", Auto-approve off; the person already
// gave this agent permission for uploads → the upload alone; then as a step →
// runs without a question both times.
//
// Planted mistake: a settled permission is not honoured inside a step, or a
// second question is asked for the step form.
// ---------------------------------------------------------------------------

func TestParity_S022_10_PermissionAlreadyGiven_UploadRunsAloneAndAsAStep(t *testing.T) {
	pages := browserpages.Start(t)
	file := filepath.Join(t.TempDir(), "photo.png")
	require.NoError(t, os.WriteFile(file, parityS022PNG, 0o600))

	// Alone, with the permission already given.
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{
			autoToolCall("s022-10-navigate", "browser_navigate",
				fmt.Sprintf(`{"url":%q}`, pages.MainURL("/upload"))),
			autoToolCall("s022-10-alone", "browser_upload_file",
				fmt.Sprintf(`{"selector":"#photo","path":%q}`, file)),
		}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, false, true, nil) // Auto-approve OFF
	parityS022Allow(t, al, map[string]config.ToolPolicy{
		"browser_upload_file": config.ToolPolicyAsk,
		"browser_evaluate":    config.ToolPolicyAllow,
	})
	// "The person already gave this agent permission for uploads": the
	// standing grant the approval card's "always" answer records. It covers
	// the whole tool (browser_upload_file is not an exact-action tool).
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)
	require.True(t, al.ApprovalGrants().Record("s022-10-session", "mia", "browser_upload_file", nil),
		"fixture: the standing grant must be recorded")

	parityS022Turn(t, al, "upload the photo", "s022-10")

	aloneText := toolResultText(t, provider, "s022-10-alone")
	assert.Empty(t, approver.requests(),
		"the standing grant settles the ask — nobody is asked (S-022.10)")
	assert.NotContains(t, aloneText, "needs a person's approval", "got: %s", aloneText)
	assert.NotContains(t, aloneText, "is not allowed", "got: %s", aloneText)

	// Then as a step: the same permission settles the question inside the run.
	provider2 := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{
			autoToolCall("s022-10-step", "browser_steps",
				parityS022StepsJSON(
					stepJSON("browser_navigate", fmt.Sprintf(`{"url":%q}`, pages.MainURL("/upload"))),
					stepJSON("browser_upload_file", fmt.Sprintf(`{"selector":"#photo","path":%q}`, file)),
				)),
		}).
		WithText("done")
	al2, _ := parityS022Loop(t, provider2, false, true, nil) // Auto-approve OFF
	parityS022Allow(t, al2, map[string]config.ToolPolicy{
		"browser_steps":       config.ToolPolicyAllow,
		"browser_navigate":    config.ToolPolicyAllow,
		"browser_upload_file": config.ToolPolicyAsk,
	})
	approver2 := &autoRecordingApprover{approve: true}
	al2.SetToolApprover(approver2)
	require.True(t, al2.ApprovalGrants().Record("s022-10b-session", "mia", "browser_upload_file", nil),
		"fixture: the standing grant must be recorded")

	parityS022Turn(t, al2, "upload the photo as a step", "s022-10b")

	stepText := toolResultText(t, provider2, "s022-10-step")
	assert.Empty(t, approver2.requests(),
		"a settled permission runs inside a step without a question (S-022.10)")
	require.Contains(t, stepText, "browser_steps: 2 of 2 steps are done.", "got: %s", stepText)
	require.Contains(t, stepText, "2. browser_upload_file: done", "got: %s", stepText)
}

// ---------------------------------------------------------------------------
// S-022.11 — alternate: browser_steps is "ask": Auto-approve on (no
// question); off (one question for the whole call, and after "yes" both run)
// — two runs.
//
// Planted mistake: Auto-approve does not cover browser_steps (FR-043: it
// belongs to AutoRuns), or a question is asked per step.
// ---------------------------------------------------------------------------

func TestParity_S022_11_StepsAsk_AutoApproveOnAndOff(t *testing.T) {
	stepsArgs := parityS022StepsJSON(
		stepJSON("browser_navigate", `{"url":"http://localhost:1/a"}`),
		stepJSON("browser_click", `{"text":"go"}`),
	)

	// Auto-approve ON: no question; both run.
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s022-11-on", "browser_steps", stepsArgs)}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, true, false, nil)
	stubs := parityS022StubSteps(t, al,
		[]string{"browser_navigate", "browser_click"},
		map[string]string{
			"browser_steps":    "ask",
			"browser_navigate": "allow",
			"browser_click":    "allow",
		})
	approver := &autoRecordingApprover{approve: true}
	al.SetToolApprover(approver)

	parityS022Turn(t, al, "run two steps", "s022-11a")

	assert.Empty(t, approver.requests(),
		"with Auto-approve on, a call on ask does not ask (S-022.11)")
	assert.Equal(t, int32(1), stubs["browser_navigate"].callCount(), "both steps ran")
	assert.Equal(t, int32(1), stubs["browser_click"].callCount(), "both steps ran")

	// Auto-approve OFF: one question for the whole call; after "yes" both run.
	provider2 := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{autoToolCall("s022-11-off", "browser_steps", stepsArgs)}).
		WithText("done")
	al2, _ := parityS022Loop(t, provider2, false, false, nil)
	stubs2 := parityS022StubSteps(t, al2,
		[]string{"browser_navigate", "browser_click"},
		map[string]string{
			"browser_steps":    "ask",
			"browser_navigate": "allow",
			"browser_click":    "allow",
		})
	approver2 := &autoRecordingApprover{approve: true}
	al2.SetToolApprover(approver2)

	parityS022Turn(t, al2, "run two steps", "s022-11b")

	reqs := approver2.requests()
	require.Len(t, reqs, 1, "one question for the whole call; got: %v", reqs)
	require.Equal(t, "browser_steps", reqs[0].ToolName,
		"the question is for browser_steps, not for its steps; got: %+v", reqs[0])
	assert.Equal(t, int32(1), stubs2["browser_navigate"].callCount(), "after the yes, both run")
	assert.Equal(t, int32(1), stubs2["browser_click"].callCount(), "after the yes, both run")
	text := toolResultText(t, provider2, "s022-11-off")
	require.Contains(t, text, "browser_steps: 2 of 2 steps are done.", "got: %s", text)
}

// ---------------------------------------------------------------------------
// S-022.12 — alternate: step 2 of 5 is running and a person writes in the
// chat → the run ends there, not as an error: 1 and 2 done, 3 to 5 "not
// run", M-77, and the message is the next thing the agent reads; then all
// five run. The same with the RESULT OF A HELPER waiting instead → the run
// does NOT end: all five steps run in the same call (FR-022: "The result of
// a helper that is waiting doesn't end the run").
//
// Planted mistake: the person's message goes unnoticed (the run continues),
// the run ends as an error, the message is lost after the run, or a helper's
// waiting result ends the run like a person's message.
// ---------------------------------------------------------------------------

// parityS022FiveSteps is the row's five steps.
func parityS022FiveSteps() string {
	return parityS022StepsJSON(
		stepJSON("browser_navigate", `{"url":"http://localhost:1/a"}`),
		stepJSON("browser_click", `{"text":"go"}`),
		stepJSON("browser_type", `{"selector":"#f","text":"x"}`),
		stepJSON("browser_hover", `{"text":"menu"}`),
		stepJSON("browser_get_text", `{}`),
	)
}

// parityS022StepsResult reads one steps call's result text out of any
// request the provider has seen (the run continues after the first steps
// call, so its result is not in the LAST request any more).
func parityS022StepsResult(t *testing.T, provider *testutil.ScenarioProvider, callID string) string {
	t.Helper()
	for _, req := range provider.AllRequests() {
		for _, m := range req {
			if m.Role == "tool" && m.ToolCallID == callID {
				return m.Content
			}
		}
	}
	t.Fatalf("no tool result for call %s in any request", callID)
	return ""
}

// parityS022RequestHasText reports whether the given Chat call's request
// carries the given text as a user message — the proof that what waits was
// the next thing the agent read.
func parityS022RequestHasText(t *testing.T, provider *testutil.ScenarioProvider, callIndex int, text string) bool {
	t.Helper()
	reqs := provider.AllRequests()
	require.Greater(t, len(reqs), callIndex,
		"the provider must have seen %d calls; got %d", callIndex+1, len(reqs))
	for _, m := range reqs[callIndex] {
		if m.Role == "user" && strings.Contains(m.Content, text) {
			return true
		}
	}
	return false
}

func TestParity_S022_12_PersonWritesDuringStep2_RunEnds_Listed_ThenAllFive(t *testing.T) {
	const (
		sessionKey = "s022-12a"
		personLine = "Please also check the header before you go on."
	)
	// Two SEQUENTIAL answers, not one: the person's message ends the first
	// answer's remaining calls ("Skipped due to queued user message." — the
	// run never reaches a sibling call of the same answer), the message is
	// the next thing the agent reads, and the steps go out again as the next
	// answer's own call (both calls stood in one answer and the
	// second was skipped as always).
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{
			autoToolCall("s022-12a-steps-1", "browser_steps", parityS022FiveSteps()),
		}).
		WithToolCalls([]providers.ToolCall{
			autoToolCall("s022-12a-steps-2", "browser_steps", parityS022FiveSteps()),
		}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, true, false, nil)
	stubs := parityS022StubSteps(t, al,
		[]string{"browser_navigate", "browser_click", "browser_type", "browser_hover", "browser_get_text"},
		map[string]string{
			"browser_steps":    "allow",
			"browser_navigate": "allow",
			"browser_click":    "allow",
			"browser_type":     "allow",
			"browser_hover":    "allow",
			"browser_get_text": "allow",
		})

	// The forcing device: while step 2 runs, a person's message arrives for
	// this turn — the same queue and entry path a chat message takes. The
	// queue is keyed by the session the TURN runs under, which the tool's own
	// context carries (the direct path runs under the engine's chat key for
	// the agent, whatever name the test gave the conversation), so the key is
	// read there. The device also reads the engine's own predicate once, so
	// the assertion after the turn says what the run could see at that moment.
	var (
		mu          sync.Mutex
		enqueueErr  error
		waitingSeen bool
	)
	fired := &atomic.Bool{}
	stubs["browser_click"].fn = func(ctx context.Context, _ map[string]any) *tools.ToolResult {
		if fired.CompareAndSwap(false, true) {
			turnKey := tools.ToolSessionKey(ctx)
			_, _, err := al.enqueueHumanSteeringMessage(turnKey, "",
				providers.Message{Role: "user", Content: personLine}, "")
			mu.Lock()
			enqueueErr = err
			waitingSeen = al.steering.personWaiting(turnKey)
			mu.Unlock()
		}
		return &tools.ToolResult{ForLLM: "browser_click done"}
	}

	parityS022Turn(t, al, "do five things", sessionKey)

	mu.Lock()
	err, seen := enqueueErr, waitingSeen
	mu.Unlock()
	require.NoError(t, err, "the person's message must enter the turn's queue; err: %v", err)
	require.True(t, seen, "while step 2 ran, the run could see the person's message waiting")

	first := parityS022StepsResult(t, provider, "s022-12a-steps-1")
	require.Contains(t, first, "2 of 5 steps are done",
		"the run ended there and lists what was done; got: %s", first)
	require.Contains(t, first, "1. browser_navigate: done", "got: %s", first)
	require.Contains(t, first, "2. browser_click: done", "got: %s", first)
	require.Contains(t, first, "3. browser_type: not run", "got: %s", first)
	require.Contains(t, first, "5. browser_get_text: not run", "got: %s", first)
	require.Contains(t, first, "The person has written; read the message first.",
		"M-77 behind the number of steps done (spec §Messages); got: %s", first)
	require.NotContains(t, first, "error",
		"the run ends, not as an error; got: %s", first)

	// The message is the next thing the agent reads: it rides on the request
	// that follows the steps result.
	require.True(t, parityS022RequestHasText(t, provider, 1, personLine),
		"the person's message is the next thing the agent reads (FR-022)")

	// Then all five run.
	second := parityS022StepsResult(t, provider, "s022-12a-steps-2")
	require.Contains(t, second, "5 of 5 steps are done",
		"after the message, all five run; got: %s", second)
	require.NotContains(t, second, "not run", "got: %s", second)
}

func TestParity_S022_12_HelperResultDuringStep2_RunContinues_AllFive(t *testing.T) {
	const (
		sessionKey = "s022-12b"
		helperLine = "Helper result: the fixture list has 12 rows."
	)
	provider := testutil.NewScenario().
		WithToolCalls([]providers.ToolCall{
			autoToolCall("s022-12b-steps", "browser_steps", parityS022FiveSteps()),
		}).
		WithText("done")
	al, _ := parityS022Loop(t, provider, true, false, nil)
	stubs := parityS022StubSteps(t, al,
		[]string{"browser_navigate", "browser_click", "browser_type", "browser_hover", "browser_get_text"},
		map[string]string{
			"browser_steps":    "allow",
			"browser_navigate": "allow",
			"browser_click":    "allow",
			"browser_type":     "allow",
			"browser_hover":    "allow",
			"browser_get_text": "allow",
		})

	// The forcing device: while step 2 runs, the result of a helper waits in
	// the same queue — an item of a peer agent (the shape a helper's result
	// carries), which the engine's person check must tell apart from a
	// person's message. The queue is keyed by the session the TURN runs under,
	// read from the tool's own context (see the person's-message row above).
	var (
		mu         sync.Mutex
		pushErr    error
		waitingWas bool
	)
	fired := &atomic.Bool{}
	stubs["browser_click"].fn = func(ctx context.Context, _ map[string]any) *tools.ToolResult {
		if fired.CompareAndSwap(false, true) {
			turnKey := tools.ToolSessionKey(ctx)
			err := al.steering.pushItemScope(turnKey, steeringQueueItem{
				message: providers.Message{Role: "user", Content: helperLine},
				origin:  inputOrigin{peerAgentID: "helper-agent"},
			})
			mu.Lock()
			pushErr = err
			waitingWas = al.steering.personWaiting(turnKey)
			mu.Unlock()
		}
		return &tools.ToolResult{ForLLM: "browser_click done"}
	}

	parityS022Turn(t, al, "do five things", sessionKey)

	mu.Lock()
	err, seen := pushErr, waitingWas
	mu.Unlock()
	require.NoError(t, err, "the helper's result must enter the turn's queue; err: %v", err)
	require.False(t, seen,
		"a helper's waiting result is not a person's message: the run must not see one (FR-022)")

	text := parityS022StepsResult(t, provider, "s022-12b-steps")
	require.Contains(t, text, "5 of 5 steps are done",
		"the run does not end: all five steps run in the same call; got: %s", text)
	require.NotContains(t, text, "The person has written; read the message first.",
		"M-77 is the person's case only; got: %s", text)
	require.NotContains(t, text, "not run", "got: %s", text)

	require.True(t, parityS022RequestHasText(t, provider, 1, helperLine),
		"the helper's result is delivered after the run (FR-022)")
}

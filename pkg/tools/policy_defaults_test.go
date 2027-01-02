package tools

import (
	"bytes"
	"errors"
	"log/slog"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
)

const sourcedName = "mcp_src_k3f9_send"

// recordingDefaults answers with policy and records each name it is asked about.
type recordingDefaults struct {
	mu     sync.Mutex
	policy config.ToolPolicy
	ok     bool
	panics bool
	asked  []string
}

func (r *recordingDefaults) layer(name string) (config.ToolPolicy, bool) {
	r.mu.Lock()
	r.asked = append(r.asked, name)
	policy, ok, panics := r.policy, r.ok, r.panics
	r.mu.Unlock()
	if panics {
		panic("default layer")
	}
	return policy, ok
}

func (r *recordingDefaults) askedAbout() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.asked...)
}

// withDefaults installs a layer answering policy and publishes the source names.
func withDefaults(t *testing.T, policy config.ToolPolicy, names ...string) *recordingDefaults {
	t.Helper()
	r := &recordingDefaults{policy: policy, ok: true}
	t.Cleanup(SetPolicyDefaultsForTest(r.layer))
	SetToolSourceNames(names)
	return r
}

// verdicts returns a tool's verdict from every resolver, which must agree.
func verdicts(t *testing.T, cfg *ToolPolicyCfg, name string) string {
	t.Helper()
	resolved := ResolveEffectivePolicy(cfg, name)
	assert.Equal(t, resolved, EffectiveToolPolicy(cfg, ScopeGeneral, "", name), "EffectiveToolPolicy")
	covered, ok := ResolveEffectivePolicyIfCovered(cfg, name)
	if ok {
		assert.Equal(t, resolved, covered, "ResolveEffectivePolicyIfCovered")
	} else {
		assert.Equal(t, string(config.ToolPolicyDeny), resolved, "only an uncovered tool may be uncovered")
	}
	kept, pmap := FilterToolsByPolicy([]Tool{newMockTool(name, "")}, "", cfg)
	if resolved == string(config.ToolPolicyDeny) {
		assert.Empty(t, kept, "FilterToolsByPolicy keeps a denied tool")
	} else {
		assert.Len(t, kept, 1, "FilterToolsByPolicy drops a %s tool", resolved)
		assert.Equal(t, resolved, pmap[name])
	}
	return resolved
}

func TestRegisterPolicyDefaults_PanicsOnNilAndSecondCall(t *testing.T) {
	t.Cleanup(SetPolicyDefaultsForTest(nil))
	assert.PanicsWithValue(t, "tools: RegisterPolicyDefaults called with a nil layer", func() { RegisterPolicyDefaults(nil) })
	layer := func(string) (config.ToolPolicy, bool) { return config.ToolPolicyAsk, true }
	RegisterPolicyDefaults(layer)
	assert.PanicsWithValue(t, "tools: RegisterPolicyDefaults called twice", func() { RegisterPolicyDefaults(layer) })
}

func TestRegisterPolicyDefaults_ConcurrentFirstCall(t *testing.T) {
	// Repeating the concurrent registrations catches an atomic Load-then-Store
	// regression with high probability in any mode. Running with -race also
	// catches a non-atomic write.
	previousProcs := runtime.GOMAXPROCS(2)
	defer runtime.GOMAXPROCS(previousProcs)
	t.Cleanup(SetPolicyDefaultsForTest(nil))
	const name = "mcp_src_concurrent_registration"

	type result struct {
		policy config.ToolPolicy
		panic  any
	}
	for i := range 200 {
		SetPolicyDefaultsForTest(nil)
		SetToolSourceNames([]string{name})

		results := make(chan result, 2)
		var ready atomic.Int32
		for _, policy := range []config.ToolPolicy{config.ToolPolicyAsk, config.ToolPolicyDeny} {
			go func() {
				defer func() { results <- result{policy, recover()} }()
				layer := func(string) (config.ToolPolicy, bool) { return policy, true }
				ready.Add(1)
				// Keep both callers on their Go processors as they enter
				// RegisterPolicyDefaults to exercise the short overlap window.
				for ready.Load() != 2 {
				}
				RegisterPolicyDefaults(layer)
			}()
		}
		first, second := <-results, <-results
		if first.panic != nil {
			first, second = second, first
		}
		require.Nil(t, first.panic, "iteration %d: one registration must succeed", i+1)
		require.Equal(t, "tools: RegisterPolicyDefaults called twice", second.panic,
			"iteration %d: the other registration must panic", i+1)
		verdict, covered := ResolveEffectivePolicyIfCovered(&ToolPolicyCfg{}, name)
		require.True(t, covered, "the winner must cover the tool")
		require.Equal(t, string(first.policy), verdict)
	}
}

// The open build registers no layer: every name resolves as before, the
// source's own names included.
func TestPolicyDefaults_OpenBuildIsUnchanged(t *testing.T) {
	t.Cleanup(SetPolicyDefaultsForTest(nil))
	SetToolSourceNames([]string{sourcedName})
	deny := string(config.ToolPolicyDeny)
	for _, name := range []string{"read_file", "mcp_user_srv_tool", sourcedName, "unknown_tool"} {
		assert.Equal(t, deny, verdicts(t, &ToolPolicyCfg{}, name), name)
		_, covered := ResolveEffectivePolicyIfCovered(&ToolPolicyCfg{}, name)
		assert.False(t, covered, name)
	}
	assert.Equal(t, string(config.ToolPolicyAllow), verdicts(t, &ToolPolicyCfg{
		GlobalPolicies: map[string]config.ToolPolicy{sourcedName: config.ToolPolicyAllow},
	}, sourcedName))
}

// ADR-077 amendment, condition 4: the layer may answer only ask or deny.
func TestPolicyDefaults_OnlyAskOrDeny(t *testing.T) {
	cases := []struct {
		answer config.ToolPolicy
		ok     bool
		panics bool
		want   config.ToolPolicy
	}{
		{config.ToolPolicyAsk, true, false, config.ToolPolicyAsk},
		{config.ToolPolicyDeny, true, false, config.ToolPolicyDeny},
		{config.ToolPolicyAllow, true, false, config.ToolPolicyDeny},
		{"", true, false, config.ToolPolicyDeny},
		{"bypass", true, false, config.ToolPolicyDeny},
		{config.ToolPolicyAsk, false, false, config.ToolPolicyDeny},
		{config.ToolPolicyAsk, true, true, config.ToolPolicyDeny},
	}
	for _, tc := range cases {
		r := withDefaults(t, tc.answer, sourcedName)
		r.ok, r.panics = tc.ok, tc.panics
		assert.Equal(t, string(tc.want), verdicts(t, &ToolPolicyCfg{}, sourcedName),
			"answer %q ok=%v panic=%v", tc.answer, tc.ok, tc.panics)
		_, covered := ResolveEffectivePolicyIfCovered(&ToolPolicyCfg{}, sourcedName)
		assert.Equal(t, tc.ok || tc.panics, covered, "only an answer covers the tool")
	}
}

// A nil cfg has no policy data at all, so every resolver denies, a source
// name included, and the layer is not asked.
func TestPolicyDefaults_NilCfgDenies(t *testing.T) {
	r := withDefaults(t, config.ToolPolicyAsk, sourcedName)
	assert.Equal(t, string(config.ToolPolicyDeny), verdicts(t, nil, sourcedName))
	assert.Empty(t, r.askedAbout())
}

// ADR-077 amendment, condition 2: the layer is asked only about the names the tool source
// registered.
func TestPolicyDefaults_AskedOnlyForSourceNames(t *testing.T) {
	r := withDefaults(t, config.ToolPolicyAsk, sourcedName)
	ask, deny := string(config.ToolPolicyAsk), string(config.ToolPolicyDeny)
	for _, name := range []string{"read_file", "mcp_user_srv_tool", "unknown_tool", "mcp_src_k3f9_other"} {
		assert.Equal(t, deny, verdicts(t, &ToolPolicyCfg{}, name), name)
	}
	assert.Empty(t, r.askedAbout(), "never asked about a builtin, an MCP tool or an unknown name")
	assert.Equal(t, ask, verdicts(t, &ToolPolicyCfg{}, sourcedName))
	assert.Contains(t, r.askedAbout(), sourcedName)

	// A name the source no longer registers is no longer answered.
	SetToolSourceNames(nil)
	assert.Equal(t, deny, verdicts(t, &ToolPolicyCfg{}, sourcedName))

	// Before the first refresh there is no name set at all.
	t.Cleanup(SetPolicyDefaultsForTest(r.layer))
	assert.Equal(t, deny, verdicts(t, &ToolPolicyCfg{}, sourcedName))
}

// ADR-077 amendment, condition 1: every stored entry wins, a deny included, and the layer is not
// asked.
func TestPolicyDefaults_ExplicitEntriesWin(t *testing.T) {
	p := func(kv ...string) map[string]config.ToolPolicy {
		m := map[string]config.ToolPolicy{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = config.ToolPolicy(kv[i+1])
		}
		return m
	}
	cases := []struct {
		name string
		cfg  ToolPolicyCfg
		want config.ToolPolicy
	}{
		{"global exact allow", ToolPolicyCfg{GlobalPolicies: p(sourcedName, "allow")}, config.ToolPolicyAllow},
		{"global exact deny", ToolPolicyCfg{GlobalPolicies: p(sourcedName, "deny")}, config.ToolPolicyDeny},
		{"agent exact allow", ToolPolicyCfg{Policies: p(sourcedName, "allow")}, config.ToolPolicyAllow},
		{"agent exact deny", ToolPolicyCfg{Policies: p(sourcedName, "deny")}, config.ToolPolicyDeny},
		{"global mcp_* allow", ToolPolicyCfg{GlobalPolicies: p("mcp_*", "allow")}, config.ToolPolicyAllow},
		{"the Judge's mcp_* deny", ToolPolicyCfg{Policies: p("mcp_*", "deny")}, config.ToolPolicyDeny},
		{"a user's account wildcard deny", ToolPolicyCfg{Policies: p("mcp_src_k3f9_*", "deny")}, config.ToolPolicyDeny},
		{"a user's account wildcard allow", ToolPolicyCfg{GlobalPolicies: p("mcp_src_k3f9_*", "allow")}, config.ToolPolicyAllow},
	}
	for _, tc := range cases {
		r := withDefaults(t, config.ToolPolicyAsk, sourcedName)
		assert.Equal(t, string(tc.want), verdicts(t, &tc.cfg, sourcedName), tc.name)
		assert.Empty(t, r.askedAbout(), "%s: the layer must not be asked", tc.name)
	}
}

// ADR-077 amendment, condition 3: under God Mode the global layer answers, so
// the default layer is not consulted: the tool is allowed unless an agent's
// own entry tightens it. The exception is an always-ask tool, which never
// receives the floor, so for it the layer is reached and still answers only
// ask or deny.
func TestPolicyDefaults_GodModeAnswersFirst(t *testing.T) {
	r := withDefaults(t, config.ToolPolicyDeny, sourcedName)
	assert.Equal(t, string(config.ToolPolicyAllow), verdicts(t, &ToolPolicyCfg{GodMode: true}, sourcedName))
	assert.Equal(t, string(config.ToolPolicyDeny), verdicts(t, &ToolPolicyCfg{
		GodMode:  true,
		Policies: map[string]config.ToolPolicy{"mcp_*": config.ToolPolicyDeny},
	}, sourcedName))
	assert.Empty(t, r.askedAbout())

	alwaysAsk := AlwaysAskTools[0]
	asked := withDefaults(t, config.ToolPolicyAsk, alwaysAsk)
	assert.Equal(t, string(config.ToolPolicyAsk), verdicts(t, &ToolPolicyCfg{GodMode: true}, alwaysAsk))
	assert.Contains(t, asked.askedAbout(), alwaysAsk, "an always-ask tool gets no floor, so the layer is reached")
}

// A nil cfg is logged at Error where it is denied, once per call, so an agent
// that loses every tool to a nil policy leaves a line.
func TestPolicyDefaults_NilCfgIsLogged(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	assert.Equal(t, string(config.ToolPolicyDeny), EffectiveToolPolicy(nil, ScopeGeneral, "", sourcedName))
	assert.Contains(t, buf.String(), "level=ERROR")
	assert.Contains(t, buf.String(), "EffectiveToolPolicy called with nil cfg")

	buf.Reset()
	kept, _ := FilterToolsByPolicy([]Tool{newMockTool("one", ""), newMockTool("two", "")}, "", nil)
	assert.Empty(t, kept)
	assert.Contains(t, buf.String(), "level=ERROR")
	assert.Equal(t, 1, strings.Count(buf.String(), "FilterToolsByPolicy called with nil cfg"), "logged once per call, not per tool")
}

// A bad answer (allow, an unknown value) and a panic are each logged once per
// tool name however many times the tool is resolved; a second name gets its
// own single line; repeats add nothing.
func TestPolicyDefaults_ClampedLoggedOncePerName(t *testing.T) {
	// Use names unique to this test so the process-global clampedDefaults
	// sync.Map does not carry state from other tests.
	nameA := "mcp_src_logonce_a"
	nameB := "mcp_src_logonce_b"
	// Clear any leftover entries from prior runs (-count >1).
	clampedDefaults.Delete(nameA)
	clampedDefaults.Delete(nameB)

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	// --- allow answer (bad): logged once for nameA ---
	r := withDefaults(t, config.ToolPolicyAllow, nameA, nameB)
	for range 3 {
		assert.Equal(t, string(config.ToolPolicyDeny), verdicts(t, &ToolPolicyCfg{}, nameA))
	}
	assert.Equal(t, 1, strings.Count(buf.String(), nameA),
		"a bad 'allow' answer logs one line for the name, not one per resolve")
	assert.Contains(t, buf.String(), `got="answer allow"`)

	// --- nameB gets its own single line ---
	assert.Equal(t, string(config.ToolPolicyDeny), verdicts(t, &ToolPolicyCfg{}, nameB))
	assert.Equal(t, 1, strings.Count(buf.String(), nameB),
		"a second name gets its own single log line")

	// --- repeats of both add nothing ---
	before := buf.String()
	for range 3 {
		verdicts(t, &ToolPolicyCfg{}, nameA)
		verdicts(t, &ToolPolicyCfg{}, nameB)
	}
	assert.Equal(t, before, buf.String(), "repeated resolves produce no additional log output")

	// --- unknown value: logged once per name ---
	nameD := "mcp_src_logonce_d"
	clampedDefaults.Delete(nameD)
	buf.Reset()
	r.policy = "bypass"
	SetToolSourceNames([]string{nameD})
	for range 3 {
		assert.Equal(t, string(config.ToolPolicyDeny), verdicts(t, &ToolPolicyCfg{}, nameD))
	}
	assert.Equal(t, 1, strings.Count(buf.String(), nameD),
		"an unknown value logs one line for the name, not one per resolve")
	assert.Contains(t, buf.String(), `got="unknown answer"`)

	// --- panic: logged once per name ---
	nameC := "mcp_src_logonce_c"
	clampedDefaults.Delete(nameC)
	buf.Reset()
	r.panics = true
	SetToolSourceNames([]string{nameC})
	for range 3 {
		assert.Equal(t, string(config.ToolPolicyDeny), verdicts(t, &ToolPolicyCfg{}, nameC))
	}
	assert.Equal(t, 1, strings.Count(buf.String(), nameC),
		"a panic logs one line for the name, not one per resolve")
	assert.Contains(t, buf.String(), "the policy default layer panicked; resolving to deny")
}

func TestPolicyDefaults_UnknownAnswerLoggedByByteLength(t *testing.T) {
	const name = "mcp_src_unknown_answer"
	const marker = "policy-defaults-unknown-answer-marker"
	const answer = config.ToolPolicy("é " + marker)
	t.Cleanup(func() { clampedDefaults.Delete(name) })

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	withDefaults(t, answer, name)

	assert.Equal(t, string(config.ToolPolicyDeny), verdicts(t, &ToolPolicyCfg{}, name))
	out := buf.String()
	assert.Contains(t, out, `got="unknown answer" answer_bytes=`+strconv.Itoa(len(answer))+"\n")
	assert.NotContains(t, out, marker, "the unknown answer reached the log")
}

func TestPolicyDefaults_CoveredCheckDeniesWhenAnswerDisappears(t *testing.T) {
	const name = "mcp_src_answer_disappears"
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	calls := 0
	t.Cleanup(SetPolicyDefaultsForTest(func(string) (config.ToolPolicy, bool) {
		calls++
		if calls == 1 {
			return config.ToolPolicyAsk, true
		}
		return "", false
	}))
	SetToolSourceNames([]string{name})

	verdict, covered := ResolveEffectivePolicyIfCovered(&ToolPolicyCfg{}, name)
	require.Equal(t, 2, calls)
	require.True(t, covered)
	require.Equal(t, string(config.ToolPolicyDeny), verdict)
	require.Contains(t, buf.String(),
		`level=ERROR msg="tools: no policy entry (global or agent) for tool; failing closed to deny" tool=`+name)
}

// TestRegisterPolicyDefaults_EndToEnd exercises the real RegisterPolicyDefaults
// and verifies when the resolver consults the registered layer.
func TestRegisterPolicyDefaults_EndToEnd(t *testing.T) {
	t.Cleanup(SetPolicyDefaultsForTest(nil))
	const name = "mcp_src_e2e_tool"
	const badName = "mcp_src_e2e_bad"
	t.Cleanup(func() { clampedDefaults.Delete(badName) })

	r := &recordingDefaults{policy: config.ToolPolicyAsk, ok: true}
	RegisterPolicyDefaults(func(toolName string) (config.ToolPolicy, bool) {
		if toolName == badName {
			return config.ToolPolicyAllow, true // bad answer
		}
		return r.layer(toolName)
	})
	SetToolSourceNames([]string{name, badName})

	ask := string(config.ToolPolicyAsk)
	deny := string(config.ToolPolicyDeny)

	// The layer is consulted: an uncovered source name gets "ask".
	assert.Equal(t, ask, ResolveEffectivePolicy(&ToolPolicyCfg{}, name),
		"the layer should answer for an uncovered source tool")
	assert.Contains(t, r.askedAbout(), name, "the layer must have been asked about the tool")

	// A stored global entry wins; the layer is not consulted.
	r.asked = nil
	assert.Equal(t, deny, ResolveEffectivePolicy(&ToolPolicyCfg{
		GlobalPolicies: map[string]config.ToolPolicy{name: config.ToolPolicyDeny},
	}, name), "a stored global deny must win over the layer")
	assert.Empty(t, r.askedAbout(), "the layer must not be asked when a stored entry exists")

	// A stored agent-only allow wins.
	r.asked = nil
	assert.Equal(t, string(config.ToolPolicyAllow), ResolveEffectivePolicy(&ToolPolicyCfg{
		Policies: map[string]config.ToolPolicy{name: config.ToolPolicyAllow},
	}, name), "a stored agent allow must win over the layer")
	assert.Empty(t, r.askedAbout(), "the layer must not be asked when a stored entry exists")

	// A bad answer (allow) from the layer resolves to deny.
	assert.Equal(t, deny, ResolveEffectivePolicy(&ToolPolicyCfg{}, badName),
		"a layer answer of allow must be clamped to deny")

	// A non-source name is not answered by the layer.
	r.asked = nil
	assert.Equal(t, deny, ResolveEffectivePolicy(&ToolPolicyCfg{}, "read_file"),
		"a builtin must not reach the layer")
	assert.Empty(t, r.askedAbout(), "the layer must not be asked about a builtin")
}

// A panicking layer resolves to deny. Its log includes the tool and panic type.
func TestPolicyDefaults_PanicValueNeverLogged(t *testing.T) {
	const marker = "policy-defaults-panic-marker"
	type panicPayload struct {
		Detail string
		Value  string
	}
	cases := []struct {
		name      string
		tool      string
		value     any
		panicType string
	}{
		{"string", "mcp_src_panicval_string", "connector data " + marker, "string"},
		{"error", "mcp_src_panicval_error", errors.New("credential " + marker), "*errors.errorString"},
		{"struct", "mcp_src_panicval_struct", panicPayload{Detail: "connector data " + marker, Value: marker}, "tools.panicPayload"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Cleanup(func() { clampedDefaults.Delete(tc.tool) })
			var buf bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
			t.Cleanup(func() { slog.SetDefault(prev) })
			t.Cleanup(SetPolicyDefaultsForTest(func(string) (config.ToolPolicy, bool) { panic(tc.value) }))
			SetToolSourceNames([]string{tc.tool})

			assert.Equal(t, string(config.ToolPolicyDeny), verdicts(t, &ToolPolicyCfg{}, tc.tool))

			out := buf.String()
			lines := strings.Split(strings.TrimSpace(out), "\n")
			require.Len(t, lines, 1, "exactly one record: %s", out)
			_, record, _ := strings.Cut(lines[0], " ") // Skip the timestamp.
			assert.Equal(t, `level=ERROR msg="tools: the policy default layer panicked; resolving to deny" tool=`+tc.tool+" panic_type="+tc.panicType, record)
			assert.NotContains(t, out, marker, "the panic value reached the log")
		})
	}
}

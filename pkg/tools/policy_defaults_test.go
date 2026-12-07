package tools

import (
	"bytes"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"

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

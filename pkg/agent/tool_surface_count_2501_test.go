//go:build goolm && stdjson

package agent

// RED tests for #2501: sentToolSurfaceTokens (loop_window.go) and
// manifestNoteTokens (midturn_budget.go) must count only the tool surface that
// the real request actually sends — starting from the agent's policy-allowed
// tools plus always-sent manifest infrastructure (ToolSearch) — rather than
// every registered tool on agent.Tools.
//
// Oracle independence: every expected value in these four cases is measured
// directly from the real provider request captured by a scripted LLMProvider
// (its ToolDefinitions slice and the "# More tools (load before use)" block
// carried in the consolidated volatile message), never from
// sentToolSurfaceTokens, manifestNoteTokens, or BuildManifest.
//
// Fixed-estimate note: sentToolSurfaceTokens and manifestNoteTokens price the
// manifest note as a standalone message via estimateMessageTokens
// (pkg/agent/context_budget.go), which adds a fixed 12-rune per-message
// overhead ((runes + 12) * 2 / 5). On the wire, consolidateVolatileNotes merges
// the manifest note with the "## Current Time" clock note into one user-role
// message joined by "\n\n", so that standalone 12-rune overhead is not shown as
// a separate message on the wire. tsc2501MessageOverheadRunes names that fixed
// 12-rune estimate explicitly so the exact wire-derived sum
// (estimateToolDefsTokens(req.defs) + wireManifestNoteTokens(wireNote)) can be
// compared without calling the functions under test.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

const (
	// tsc2501MessageOverheadRunes mirrors const messageOverhead = 12 in
	// pkg/agent/context_budget.go::estimateMessageTokens, which both
	// sentToolSurfaceTokens and manifestNoteTokens apply when pricing the
	// manifest note as a standalone message.
	tsc2501MessageOverheadRunes = 12

	tsc2501Case1AllowedLazy = "tsc2501_c1_allowed_lazy"
	tsc2501Case1DeniedFull  = "tsc2501_c1_denied_full"
	tsc2501Case1DeniedNAD   = "tsc2501_c1_denied_lazy_nad"
	tsc2501Case1DeniedName  = "tsc2501_c1_denied_lazy_name"

	tsc2501Case2Full = "tsc2501_c2_full"
	tsc2501Case2Lazy = "tsc2501_c2_lazy"

	tsc2501Case3Lazy = "tsc2501_c3_lazy"

	tsc2501Case4AllowedLazy      = "tsc2501_c4_allowed_lazy"
	tsc2501Case4LoadedThenDenied = "tsc2501_c4_loaded_then_denied"
)

type tsc2501StubSpec struct {
	name        string
	level       string
	description string
	paramCount  int
}

type tsc2501StubTool struct {
	tools.BaseTool
	name        string
	description string
	paramCount  int
}

func (s *tsc2501StubTool) Name() string        { return s.name }
func (s *tsc2501StubTool) Description() string { return s.description }
func (s *tsc2501StubTool) Parameters() map[string]any {
	props := make(map[string]any, s.paramCount)
	for i := range s.paramCount {
		props[fmt.Sprintf("param_%02d", i)] = map[string]any{
			"type":        "string",
			"description": fmt.Sprintf("Parameter %d for %s tool surface accounting.", i, s.name),
		}
	}
	return map[string]any{
		"type":       "object",
		"properties": props,
	}
}
func (s *tsc2501StubTool) Scope() tools.ToolScope { return tools.ScopeGeneral }
func (s *tsc2501StubTool) Execute(_ context.Context, _ map[string]any) *tools.ToolResult {
	return &tools.ToolResult{ForLLM: "ok"}
}

type tsc2501Request struct {
	msgs []providers.Message
	defs []providers.ToolDefinition
}

type tsc2501Turn struct {
	requests []tsc2501Request
}

type tsc2501Provider struct {
	mu    sync.Mutex
	queue []*providers.LLMResponse
	reqs  []tsc2501Request
}

func (p *tsc2501Provider) Chat(
	_ context.Context,
	messages []providers.Message,
	toolDefs []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.reqs = append(p.reqs, tsc2501Request{
		msgs: append([]providers.Message(nil), messages...),
		defs: append([]providers.ToolDefinition(nil), toolDefs...),
	})
	if len(p.queue) > 0 {
		next := p.queue[0]
		p.queue = p.queue[1:]
		return next, nil
	}
	return &providers.LLMResponse{Content: "done"}, nil
}

func (p *tsc2501Provider) GetDefaultModel() string { return "tsc2501-test-model" }

type tsc2501World struct {
	t    *testing.T
	al   *AgentLoop
	inst *AgentInstance
	prov *tsc2501Provider
}

func newTSC2501World(t *testing.T, agentID string, stubs []tsc2501StubSpec) *tsc2501World {
	t.Helper()
	if prev, registered := sandbox.RegisteredTurnPolicyBase(); registered {
		t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(&prev) })
	} else {
		t.Cleanup(func() { sandbox.RegisterTurnPolicyBase(nil) })
	}
	sandbox.RegisterTurnPolicyBase(nil)

	tmp := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(tmp, "skills"), 0o700))
	t.Setenv(config.EnvHome, tmp)
	t.Setenv(config.EnvConfig, filepath.Join(tmp, "config.json"))

	agentCfg := config.AgentConfig{
		ID:   agentID,
		Home: tmp,
	}
	persisted := persistSkillGrantFixture(t, tmp, agentCfg)

	prov := &tsc2501Provider{}
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              tmp,
				DefaultModel:      config.DefaultModel{Model: "tsc2501-test-model"},
				MaxTokens:         4096,
				MaxToolIterations: 4,
			},
			List: []config.AgentConfig{persisted},
		},
	}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), prov)
	t.Cleanup(al.Close)

	inst, ok := al.GetRegistry().GetAgent(agentID)
	require.True(t, ok, "fixture: agent %q must be registered", agentID)

	levels := make(map[string]string)
	for _, existing := range inst.Tools.GetAll() {
		levels[existing.Name()] = config.FreshInstallToolLevel(existing.Name())
	}
	for _, spec := range stubs {
		stub := &tsc2501StubTool{
			name:        spec.name,
			description: spec.description,
			paramCount:  spec.paramCount,
		}
		inst.Tools.Register(stub)
		got, found := inst.Tools.Get(spec.name)
		require.True(t, found, "fixture: stub %q must be registered on %q", spec.name, agentID)
		require.Same(t, stub, got, "fixture: registry must hold stub %q", spec.name)
		levels[spec.name] = spec.level
	}
	al.GetConfig().Sandbox.ToolVisibility = levels

	return &tsc2501World{t: t, al: al, inst: inst, prov: prov}
}

// setAgentPolicy sets a complete global "allow" ceiling and sets per-agent
// policies to "deny" for every tool named in denied and "allow" for all other
// registered tools, then installs the snapshot atomically on the instance.
func (w *tsc2501World) setAgentPolicy(denied map[string]bool) {
	w.t.Helper()
	all := w.inst.Tools.GetAll()
	globals := make(map[string]config.ToolPolicy, len(all))
	policies := make(map[string]config.ToolPolicy, len(all))
	for _, tool := range all {
		name := tool.Name()
		globals[name] = config.ToolPolicyAllow
		if denied[name] {
			policies[name] = config.ToolPolicyDeny
		} else {
			policies[name] = config.ToolPolicyAllow
		}
	}
	w.inst.StoreToolPolicy(&tools.ToolPolicyCfg{
		GlobalPolicies: globals,
		Policies:       policies,
	})
}

func (w *tsc2501World) turn(sessionKey, transcriptID string, script ...*providers.LLMResponse) tsc2501Turn {
	w.t.Helper()
	w.prov.mu.Lock()
	w.prov.queue = script
	before := len(w.prov.reqs)
	w.prov.mu.Unlock()

	_, err := w.al.runAgentLoop(context.Background(), w.inst, processOptions{
		SessionKey:          sessionKey,
		TranscriptSessionID: transcriptID,
		Channel:             "cli",
		ChatID:              "direct",
		UserMessage:         "hello",
		DefaultResponse:     defaultResponse,
		SendResponse:        false,
	})
	require.NoError(w.t, err)

	w.prov.mu.Lock()
	defer w.prov.mu.Unlock()
	out := tsc2501Turn{requests: append([]tsc2501Request(nil), w.prov.reqs[before:]...)}
	require.NotEmpty(w.t, out.requests, "turn must send at least one request to the provider")
	return out
}

func tsc2501TurnState(al *AgentLoop, inst *AgentInstance, transcriptID, sessionKey string) *turnState {
	return &turnState{
		agent:       inst,
		sessionKey:  sessionKey,
		opts:        processOptions{TranscriptSessionID: transcriptID, SessionKey: sessionKey},
		toolSurface: al.readTurnToolSurface(),
	}
}

type tsc2501WireSurface struct {
	defNames    []string
	note        string
	defsTokens  int
	noteRunes   int
	noteTokens  int
	totalTokens int
}

func tsc2501DefNames(defs []providers.ToolDefinition) []string {
	names := make([]string, 0, len(defs))
	for _, d := range defs {
		names = append(names, d.Function.Name)
	}
	sort.Strings(names)
	return names
}

func tsc2501DefsByNames(t *testing.T, defs []providers.ToolDefinition, names ...string) []providers.ToolDefinition {
	t.Helper()
	want := make(map[string]bool, len(names))
	for _, n := range names {
		want[n] = true
	}
	var out []providers.ToolDefinition
	for _, d := range defs {
		if want[d.Function.Name] {
			out = append(out, d)
			delete(want, d.Function.Name)
		}
	}
	require.Empty(t, want, "wire request must contain expected tool definitions %v", want)
	return out
}

// tsc2501ExtractWireManifestNote extracts the "# More tools (load before use)"
// block from the real request that reached the scripted provider.
func tsc2501ExtractWireManifestNote(t *testing.T, msgs []providers.Message) string {
	t.Helper()
	require.NotEmpty(t, msgs, "wire request must contain messages")
	last := msgs[len(msgs)-1]
	const clockHeader = "## Current Time\n"
	const sep = "\n\n" + clockHeader
	if strings.HasPrefix(last.Content, clockHeader) {
		return ""
	}
	idx := strings.Index(last.Content, sep)
	require.Greater(t, idx, 0,
		"consolidated volatile message must place the manifest note before %q; got:\n%s",
		sep, last.Content)
	note := last.Content[:idx]
	require.True(t, strings.HasPrefix(note, "# More tools (load before use)\n"),
		"wire manifest note must start with the manifest header; got:\n%s", note)
	return note
}

func tsc2501MeasureWire(t *testing.T, req tsc2501Request) tsc2501WireSurface {
	t.Helper()
	note := tsc2501ExtractWireManifestNote(t, req.msgs)
	defsTokens := estimateToolDefsTokens(req.defs)
	noteRunes := utf8.RuneCountInString(note)
	noteTokens := 0
	if note != "" {
		noteTokens = (noteRunes + tsc2501MessageOverheadRunes) * 2 / 5
	}
	return tsc2501WireSurface{
		defNames:    tsc2501DefNames(req.defs),
		note:        note,
		defsTokens:  defsTokens,
		noteRunes:   noteRunes,
		noteTokens:  noteTokens,
		totalTokens: defsTokens + noteTokens,
	}
}

// Case 1: An agent with few allowed tools — both sentToolSurfaceTokens and
// manifestNoteTokens must equal what the real request carries, excluding every
// denied Full tool and every denied listed lazy tool.
func TestToolSurfaceCount2501_Case1_FewAllowedToolsMatchesSent(t *testing.T) {
	w := newTSC2501World(t, "tsc2501-narrow", []tsc2501StubSpec{
		{
			name:        tsc2501Case1AllowedLazy,
			level:       config.VisibilityNameAndDescription,
			description: "Inspect the single allowed lazy widget.",
			paramCount:  6,
		},
		{
			name:        tsc2501Case1DeniedFull,
			level:       config.VisibilityFull,
			description: "Denied full-tier stub whose schema must never be counted.",
			paramCount:  16,
		},
		{
			name:        tsc2501Case1DeniedNAD,
			level:       config.VisibilityNameAndDescription,
			description: "Denied name_and_description lazy stub whose manifest line must never be counted.",
			paramCount:  12,
		},
		{
			name:        tsc2501Case1DeniedName,
			level:       config.VisibilityNameOnly,
			description: "Denied name_only lazy stub whose manifest line must never be counted.",
			paramCount:  12,
		},
	})

	// Deny every registered tool except read_file, ToolSearch, and the single
	// allowed lazy stub.
	denied := make(map[string]bool)
	deniedFullCount := 0
	surface := w.al.readTurnToolSurface()
	for _, tool := range w.inst.Tools.GetAll() {
		name := tool.Name()
		if name == "read_file" || name == "ToolSearch" || name == tsc2501Case1AllowedLazy {
			continue
		}
		denied[name] = true
		if surface.TierOf(name) == tools.ManifestFull {
			deniedFullCount++
		}
	}
	require.Greater(t, deniedFullCount, 10,
		"fixture precondition: narrow agent must deny many registered Full tools (got %d)", deniedFullCount)
	w.setAgentPolicy(denied)

	const (
		sessionKey   = "agent:tsc2501-narrow:session:c1"
		transcriptID = "tsc2501-c1-transcript"
	)
	turn := w.turn(sessionKey, transcriptID)
	wire := tsc2501MeasureWire(t, turn.requests[0])

	require.ElementsMatch(t,
		[]string{"ToolSearch", "read_file"},
		wire.defNames,
		"wire request must carry only the agent's allowed Full tools plus ToolSearch")
	require.Contains(t, wire.note, tsc2501Case1AllowedLazy,
		"wire manifest note must list the allowed unloaded lazy tool")
	require.NotContains(t, wire.note, "tsc2501_c1_denied_",
		"wire manifest note must exclude every denied lazy tool")
	require.Positive(t, wire.noteTokens,
		"fixture precondition: wire manifest note must be non-empty for the allowed lazy tool")

	gotSurface := w.al.sentToolSurfaceTokens(w.inst, transcriptID, sessionKey)
	gotNote := w.al.manifestNoteTokens(tsc2501TurnState(w.al, w.inst, transcriptID, sessionKey), w.al.GetConfig())

	t.Logf("case1: registered=%d denied_full=%d sent_defs=%d (%d toks) sent_note=%d toks (%d runes) sent_total=%d counted_surface=%d counted_note=%d",
		len(w.inst.Tools.GetAll()), deniedFullCount,
		len(wire.defNames), wire.defsTokens, wire.noteTokens, wire.noteRunes, wire.totalTokens,
		gotSurface, gotNote)

	assert.Equal(t, wire.totalTokens, gotSurface,
		"sentToolSurfaceTokens must equal the real request surface (defs=%d + note=%d = %d), excluding %d denied Full tools and denied lazy tools; counted=%d sent=%d",
		wire.defsTokens, wire.noteTokens, wire.totalTokens, deniedFullCount, gotSurface, wire.totalTokens)
	assert.Equal(t, wire.noteTokens, gotNote,
		"manifestNoteTokens must equal the real wire manifest note (%d runes + %d fixed overhead = %d toks), excluding denied lazy tools; counted=%d sent=%d",
		wire.noteRunes, tsc2501MessageOverheadRunes, wire.noteTokens, gotNote, wire.noteTokens)
}

// Case 2: An agent with everything allowed — the count equals what the real
// request carries (same number as before the repair; guard).
func TestToolSurfaceCount2501_Case2_AllToolsAllowedMatchesSent(t *testing.T) {
	w := newTSC2501World(t, "tsc2501-all", []tsc2501StubSpec{
		{
			name:        tsc2501Case2Full,
			level:       config.VisibilityFull,
			description: "Allowed full-tier stub sent on every turn.",
			paramCount:  10,
		},
		{
			name:        tsc2501Case2Lazy,
			level:       config.VisibilityNameAndDescription,
			description: "Allowed lazy stub listed in the manifest note.",
			paramCount:  8,
		},
	})
	w.setAgentPolicy(nil)

	const (
		sessionKey   = "agent:tsc2501-all:session:c2"
		transcriptID = "tsc2501-c2-transcript"
	)
	turn := w.turn(sessionKey, transcriptID)
	wire := tsc2501MeasureWire(t, turn.requests[0])

	require.Greater(t, len(wire.defNames), 10,
		"fixture precondition: all-allowed agent must send the full catalog of Full tools")
	require.Contains(t, wire.defNames, "ToolSearch")
	require.Contains(t, wire.defNames, "read_file")
	require.Contains(t, wire.defNames, "bash")
	require.Contains(t, wire.defNames, tsc2501Case2Full)
	require.NotContains(t, wire.defNames, tsc2501Case2Lazy,
		"unloaded lazy tool must stay out of wire ToolDefs")
	require.Contains(t, wire.note, tsc2501Case2Lazy,
		"unloaded allowed lazy tool must appear in the wire manifest note")
	require.Positive(t, wire.noteTokens)

	gotSurface := w.al.sentToolSurfaceTokens(w.inst, transcriptID, sessionKey)
	gotNote := w.al.manifestNoteTokens(tsc2501TurnState(w.al, w.inst, transcriptID, sessionKey), w.al.GetConfig())

	t.Logf("case2: registered=%d sent_defs=%d (%d toks) sent_note=%d toks (%d runes) sent_total=%d counted_surface=%d counted_note=%d",
		len(w.inst.Tools.GetAll()), len(wire.defNames), wire.defsTokens, wire.noteTokens, wire.noteRunes,
		wire.totalTokens, gotSurface, gotNote)

	assert.Equal(t, wire.totalTokens, gotSurface,
		"with all tools allowed, sentToolSurfaceTokens must equal the wire request surface (defs=%d + note=%d = %d); counted=%d sent=%d",
		wire.defsTokens, wire.noteTokens, wire.totalTokens, gotSurface, wire.totalTokens)
	assert.Equal(t, wire.noteTokens, gotNote,
		"with all tools allowed, manifestNoteTokens must equal the wire manifest note (%d toks); counted=%d sent=%d",
		wire.noteTokens, gotNote, wire.noteTokens)
}

// Case 3: ToolSearch counts even when the agent's policy denies it, because it
// is always sent in compressed mode (guard).
func TestToolSurfaceCount2501_Case3_DeniedToolSearchStillCounts(t *testing.T) {
	w := newTSC2501World(t, "tsc2501-toolsearch", []tsc2501StubSpec{
		{
			name:        tsc2501Case3Lazy,
			level:       config.VisibilityNameAndDescription,
			description: "Allowed lazy stub listed in the manifest note.",
			paramCount:  8,
		},
	})
	w.setAgentPolicy(map[string]bool{"ToolSearch": true})

	require.Equal(t, "deny",
		tools.EffectiveToolPolicy(w.inst.LoadToolPolicy(), tools.ScopeGeneral, w.inst.AgentType, "ToolSearch"),
		"fixture precondition: policy must resolve ToolSearch to deny")

	const (
		sessionKey   = "agent:tsc2501-toolsearch:session:c3"
		transcriptID = "tsc2501-c3-transcript"
	)
	turn := w.turn(sessionKey, transcriptID)
	wire := tsc2501MeasureWire(t, turn.requests[0])

	require.Contains(t, wire.defNames, "ToolSearch",
		"wire request must still send ToolSearch even when policy denies it")
	require.Contains(t, wire.note, tsc2501Case3Lazy)
	toolSearchTokens := estimateToolDefsTokens(tsc2501DefsByNames(t, turn.requests[0].defs, "ToolSearch"))
	require.Positive(t, toolSearchTokens, "ToolSearch definition must cost tokens")

	gotSurface := w.al.sentToolSurfaceTokens(w.inst, transcriptID, sessionKey)
	gotNote := w.al.manifestNoteTokens(tsc2501TurnState(w.al, w.inst, transcriptID, sessionKey), w.al.GetConfig())

	t.Logf("case3: toolsearch_def_toks=%d sent_defs=%d (%d toks) sent_note=%d toks sent_total=%d counted_surface=%d counted_note=%d",
		toolSearchTokens, len(wire.defNames), wire.defsTokens, wire.noteTokens,
		wire.totalTokens, gotSurface, gotNote)

	assert.Equal(t, wire.totalTokens, gotSurface,
		"sentToolSurfaceTokens must still count ToolSearch (%d toks) even when policy denies it (defs=%d + note=%d = %d); counted=%d sent=%d",
		toolSearchTokens, wire.defsTokens, wire.noteTokens, wire.totalTokens, gotSurface, wire.totalTokens)
	assert.Equal(t, wire.noteTokens, gotNote,
		"manifestNoteTokens must equal the wire manifest note (%d toks); counted=%d sent=%d",
		wire.noteTokens, gotNote, wire.noteTokens)
}

func (w *tsc2501World) measureCounts(transcriptID, sessionKey string) (surface, note int) {
	w.t.Helper()
	surface = w.al.sentToolSurfaceTokens(w.inst, transcriptID, sessionKey)
	note = w.al.manifestNoteTokens(tsc2501TurnState(w.al, w.inst, transcriptID, sessionKey), w.al.GetConfig())
	return surface, note
}

// Case 4: A lazy tool that was loaded via ToolSearch and then denied no longer
// counts in sentToolSurfaceTokens (even before the next turn prunes loadedTools)
// and does not reappear in manifestNoteTokens.
func TestToolSurfaceCount2501_Case4_LoadedThenDeniedToolStopsCounting(t *testing.T) {
	w := newTSC2501World(t, "tsc2501-loaded-deny", []tsc2501StubSpec{
		{
			name:        tsc2501Case4AllowedLazy,
			level:       config.VisibilityNameAndDescription,
			description: "Allowed lazy stub that stays unloaded in the manifest note.",
			paramCount:  6,
		},
		{
			name:        tsc2501Case4LoadedThenDenied,
			level:       config.VisibilityNameAndDescription,
			description: "Lazy stub loaded in turn 1 via ToolSearch and then denied before turn 2.",
			paramCount:  16,
		},
	})
	// Start with every tool allowed so pre-deny accounting has zero unrelated
	// denied-tool noise and isolates the loaded-then-denied tool completely.
	w.setAgentPolicy(nil)

	const (
		sessionKey   = "agent:tsc2501-loaded-deny:session:c4"
		transcriptID = "tsc2501-c4-transcript"
	)
	loadArgsBytes, err := json.Marshal(map[string]any{"names": []string{tsc2501Case4LoadedThenDenied}})
	require.NoError(t, err)

	// Turn 1: model calls ToolSearch to load tsc2501Case4LoadedThenDenied.
	turn1 := w.turn(sessionKey, transcriptID, &providers.LLMResponse{
		ToolCalls: []providers.ToolCall{
			scriptedToolCall("tsc2501-c4-load", "ToolSearch", string(loadArgsBytes)),
		},
	})
	require.GreaterOrEqual(t, len(turn1.requests), 2,
		"turn 1 must send a second request after ToolSearch loads the lazy tool")

	wireBeforeLoad := tsc2501MeasureWire(t, turn1.requests[0])
	require.NotContains(t, wireBeforeLoad.defNames, tsc2501Case4LoadedThenDenied,
		"turn 1 request 1 must not send the lazy tool before ToolSearch loads it")
	require.Contains(t, wireBeforeLoad.note, tsc2501Case4LoadedThenDenied,
		"turn 1 request 1 manifest note must list the unloaded lazy tool")

	wireAfterLoad := tsc2501MeasureWire(t, turn1.requests[1])
	require.Contains(t, wireAfterLoad.defNames, tsc2501Case4LoadedThenDenied,
		"turn 1 request 2 must send the loaded lazy tool's full definition")
	require.NotContains(t, wireAfterLoad.note, tsc2501Case4LoadedThenDenied,
		"turn 1 request 2 manifest note must omit the loaded lazy tool")
	require.Contains(t, wireAfterLoad.note, tsc2501Case4AllowedLazy,
		"turn 1 request 2 manifest note must still list the remaining allowed unloaded lazy tool")

	loadedToolTokens := estimateToolDefsTokens(
		tsc2501DefsByNames(t, turn1.requests[1].defs, tsc2501Case4LoadedThenDenied),
	)
	require.Positive(t, loadedToolTokens, "loaded lazy tool's full definition must cost positive tokens")

	// Control check before denying the loaded tool: both counts match the wire.
	beforeDenySurface, beforeDenyNote := w.measureCounts(transcriptID, sessionKey)
	require.Equal(t, wireAfterLoad.totalTokens, beforeDenySurface,
		"control before deny: sentToolSurfaceTokens must match turn 1 request 2 surface")
	require.Equal(t, wireAfterLoad.noteTokens, beforeDenyNote,
		"control before deny: manifestNoteTokens must match turn 1 request 2 manifest note")

	// Deny ONLY the loaded tool; all other tools stay allowed.
	w.setAgentPolicy(map[string]bool{tsc2501Case4LoadedThenDenied: true})
	require.Equal(t, "deny",
		tools.EffectiveToolPolicy(w.inst.LoadToolPolicy(), tools.ScopeGeneral, w.inst.AgentType, tsc2501Case4LoadedThenDenied),
		"fixture precondition: loaded tool must now resolve to deny")

	// Measure BEFORE turn 2 runs (while loadedTools and advertised still hold
	// the now-denied tool, matching the real pre-turn budget call order).
	afterDenySurface, afterDenyNote := w.measureCounts(transcriptID, sessionKey)

	// Turn 2 in the same session: capture the real post-deny wire request.
	turn2 := w.turn(sessionKey, transcriptID)
	wireAfterDeny := tsc2501MeasureWire(t, turn2.requests[0])
	require.NotContains(t, wireAfterDeny.defNames, tsc2501Case4LoadedThenDenied,
		"turn 2 wire request must exclude the loaded-then-denied tool from ToolDefs")
	require.NotContains(t, wireAfterDeny.note, tsc2501Case4LoadedThenDenied,
		"turn 2 wire manifest note must not relist the loaded-then-denied tool")
	require.Contains(t, wireAfterDeny.note, tsc2501Case4AllowedLazy,
		"turn 2 wire manifest note must still list the allowed unloaded lazy tool")

	afterTurn2Surface, afterTurn2Note := w.measureCounts(transcriptID, sessionKey)

	t.Logf("case4: loaded_tool_toks=%d before_deny_surface=%d after_deny_before_turn_surface=%d after_turn2_surface=%d sent_after_deny=%d (defs=%d note=%d) after_deny_note=%d after_turn2_note=%d sent_note=%d",
		loadedToolTokens, beforeDenySurface, afterDenySurface, afterTurn2Surface,
		wireAfterDeny.totalTokens, wireAfterDeny.defsTokens, wireAfterDeny.noteTokens,
		afterDenyNote, afterTurn2Note, wireAfterDeny.noteTokens)

	assert.Equal(t, wireAfterDeny.totalTokens, afterDenySurface,
		"after denying the loaded tool %s (%d toks), sentToolSurfaceTokens before turn 2 must equal the real turn 2 wire surface (defs=%d + note=%d = %d); counted=%d sent=%d",
		tsc2501Case4LoadedThenDenied, loadedToolTokens,
		wireAfterDeny.defsTokens, wireAfterDeny.noteTokens, wireAfterDeny.totalTokens,
		afterDenySurface, wireAfterDeny.totalTokens)
	assert.Equal(t, loadedToolTokens, beforeDenySurface-afterDenySurface,
		"denying the loaded tool %s must reduce sentToolSurfaceTokens by exactly its definition tokens (%d); before=%d after=%d drop=%d",
		tsc2501Case4LoadedThenDenied, loadedToolTokens,
		beforeDenySurface, afterDenySurface, beforeDenySurface-afterDenySurface)
	assert.Equal(t, wireAfterDeny.noteTokens, afterDenyNote,
		"manifestNoteTokens after denying the loaded tool must equal the turn 2 wire manifest note (%d toks); counted=%d sent=%d",
		wireAfterDeny.noteTokens, afterDenyNote, wireAfterDeny.noteTokens)
	assert.Equal(t, wireAfterDeny.totalTokens, afterTurn2Surface,
		"sentToolSurfaceTokens after turn 2 must still equal the turn 2 wire surface (defs=%d + note=%d = %d); counted=%d sent=%d",
		wireAfterDeny.defsTokens, wireAfterDeny.noteTokens, wireAfterDeny.totalTokens,
		afterTurn2Surface, wireAfterDeny.totalTokens)
	assert.Equal(t, wireAfterDeny.noteTokens, afterTurn2Note,
		"manifestNoteTokens after turn 2 must still equal the turn 2 wire manifest note (%d toks); counted=%d sent=%d",
		wireAfterDeny.noteTokens, afterTurn2Note, wireAfterDeny.noteTokens)
}

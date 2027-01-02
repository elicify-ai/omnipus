//go:build goolm && stdjson

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	partCSlug    = "swatch-notebook"
	partCDone    = "The fixture turn is complete."
	partCInvite  = "load it again if you need it"
	partCTooLong = "this skill is too long for this model"
	// Design §4.C specifies 2.5 characters/token for ASCII source and a
	// 5,000-token restored prefix. Keep the fixture arithmetic independent.
	partCPerSkill  = 5_000
	partCAggregate = 25_000
	partCPrefix    = partCPerSkill * 5 / 2
)

type partCSkill struct{ slug, body string }

type partCRequest struct {
	freshSkillRequest
	window session.WindowView
}

func (r partCRequest) earlier() string {
	for _, m := range r.messages {
		if m.Role != "system" {
			continue
		}
		for _, p := range m.SystemParts {
			if strings.HasPrefix(p.Text, "## Earlier in this conversation") {
				return p.Text
			}
		}
	}
	return ""
}

func (r partCRequest) occurrences(text string) int {
	var n int
	for _, m := range r.messages {
		// Provider adapters may serialize the structured prompt instead of
		// Content. They are two views of one message, not two copies.
		if m.Role == "system" && len(m.SystemParts) > 0 {
			for _, p := range m.SystemParts {
				n += strings.Count(p.Text, text)
			}
		} else {
			n += strings.Count(m.Content, text)
		}
	}
	return n
}

type partCReply func(partCRequest) (*providers.LLMResponse, error)

type partCProvider struct {
	mu       sync.Mutex
	store    session.ContextWindowStore
	key      string
	requests []partCRequest
	reply    partCReply
}

func (*partCProvider) GetDefaultModel() string { return freshSkillModel }

func (p *partCProvider) Chat(ctx context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	view, err := p.store.WindowView(ctx, p.key)
	if err != nil {
		return nil, fmt.Errorf("fixture: read durable window at provider: %w", err)
	}
	r := partCRequest{freshSkillRequest{slices.Clone(msgs), slices.Clone(defs), model}, view}
	for i := range r.messages {
		r.messages[i].SystemParts = slices.Clone(msgs[i].SystemParts)
	}
	p.requests = append(p.requests, r)
	if p.reply == nil {
		return partCStop()
	}
	return p.reply(r)
}

func partCStop() (*providers.LLMResponse, error) {
	return &providers.LLMResponse{Content: partCDone, FinishReason: "stop"}, nil
}

func partCCall(r partCRequest, call providers.ToolCall) (*providers.LLMResponse, error) {
	if !slices.ContainsFunc(r.defs, func(d providers.ToolDefinition) bool { return d.Function.Name == call.Name }) {
		return nil, fmt.Errorf("fixture: tool %s not offered for %s", call.Name, call.ID)
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{call}, FinishReason: "tool_calls"}, nil
}

func partCLoad(id, slug string, offset int) providers.ToolCall {
	return scriptedToolCall(id, "Skill", fmt.Sprintf(`{"name":%q,"offset":%d}`, slug, offset))
}

type partCWorld struct {
	home, ws string
	cfg      *config.Config
	al       *AgentLoop
	inst     *AgentInstance
	provider *partCProvider
	store    *session.UnifiedStore
	close    func()
}

func partCWriteSkill(t *testing.T, home string, skill partCSkill) {
	t.Helper()
	dir := filepath.Join(home, "skills", skill.slug)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	require.NoError(t, partCWriteInstalledSkill(home, skill))
}

func partCWriteInstalledSkill(home string, skill partCSkill) error {
	source := fmt.Sprintf("---\nname: %s\ndescription: Synthetic restoration fixture.\n---\n\n%s\n", skill.slug, skill.body)
	return os.WriteFile(filepath.Join(home, "skills", skill.slug, "SKILL.md"), []byte(source), 0o600)
}

func newPartCWorld(t *testing.T, window, pageCap int, installed ...partCSkill) *partCWorld {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	var names []string
	if len(installed) > 0 {
		names = make([]string, 0, len(installed))
	}
	for _, skill := range installed {
		partCWriteSkill(t, home, skill)
		names = append(names, skill.slug)
	}
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Home = filepath.Join(home, "agents")
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: freshSkillModel}
	cfg.Agents.Defaults.MaxTokens = 1024
	cfg.Agents.Defaults.MaxToolIterations = 12
	cfg.Agents.List = []config.AgentConfig{persistSkillGrantFixture(t, home, config.AgentConfig{
		ID: "mia", Home: filepath.Join(home, "agents", "mia"), Skills: names, ContextWindowOverride: &window,
	})}
	for name := range cfg.Sandbox.ToolPolicies {
		cfg.Sandbox.ToolPolicies[name] = "deny"
	}
	cfg.Sandbox.ToolPolicies["Skill"] = "allow"
	cfg.Sandbox.ToolPolicies["read_file"] = "allow"
	cfg.Sandbox.ToolVisibility = freshInstallLevels(map[string]string{"Skill": "full", "read_file": "full"})
	cfg.Context.BuiltinSuccessCap = pageCap
	// The paging rows isolate total request pressure, not the independent
	// limit for the tool-result share of the window.
	cfg.Context.ToolResultShareFraction = 1
	return openPartCWorld(t, home, cfg, "")
}

func openPartCWorld(t *testing.T, home string, cfg *config.Config, savedKey string) *partCWorld {
	t.Helper()
	p := &partCProvider{}
	b := bus.NewMessageBus()
	t.Cleanup(b.Close)
	al := mustNewAgentLoop(t, cfg, b, p)
	closeLoop := sync.OnceFunc(al.Close)
	t.Cleanup(closeLoop)
	inst, ok := al.registry.GetAgent("mia")
	require.True(t, ok, "fixture: Mia registered")
	store, ok := inst.Sessions.(*session.UnifiedStore)
	require.True(t, ok, "fixture: uses real saved model history")
	if savedKey == "" {
		meta, err := store.NewSession(session.SessionTypeChat, "cli", inst.ID)
		require.NoError(t, err, "fixture: create a real synthetic chat")
		savedKey = meta.ID
	}
	p.store, p.key = store, savedKey
	ws, err := workspace.ResolveDefaultID(home)
	require.NoError(t, err)
	return &partCWorld{home, ws, cfg, al, inst, p, store, closeLoop}
}

func (w *partCWorld) turn(t *testing.T, input string, reply partCReply) []partCRequest {
	t.Helper()
	p := w.provider
	p.mu.Lock()
	p.requests, p.reply = nil, reply
	p.mu.Unlock()
	out, err := w.al.runAgentLoop(t.Context(), w.inst, processOptions{
		SessionKey: p.key, Channel: "cli", ChatID: "direct", WorkspaceID: w.ws,
		UserMessage: input, DefaultResponse: defaultResponse, SendResponse: false,
	})
	require.NoError(t, err, "fixture: the real turn should finish")
	require.Equal(t, partCDone, out, "fixture: provider final reply should reach turn output")
	p.mu.Lock()
	defer p.mu.Unlock()
	require.NotEmpty(t, p.requests, "fixture: actual provider was called")
	for _, r := range p.requests {
		require.Equal(t, freshSkillModel, r.model)
	}
	return slices.Clone(p.requests)
}

func (w *partCWorld) calls(t *testing.T, input string, calls ...providers.ToolCall) []partCRequest {
	t.Helper()
	step := 0
	requests := w.turn(t, input, func(r partCRequest) (*providers.LLMResponse, error) {
		if step >= len(calls) {
			return partCStop()
		}
		call := calls[step]
		step++
		return partCCall(r, call)
	})
	require.Len(t, requests, len(calls)+1, "fixture: each requested tool produces one following provider request")
	return requests
}

func (w *partCWorld) view(t *testing.T) session.WindowView {
	t.Helper()
	view, err := w.store.WindowView(t.Context(), w.provider.key)
	require.NoError(t, err)
	return view
}

func (w *partCWorld) archivedResult(t *testing.T, id, expected string) session.ModelSlot {
	t.Helper()
	view := w.view(t)
	var hits []session.ModelSlot
	require.NoError(t, w.store.ReadModelSlots(t.Context(), w.provider.key, 0, view.State.Count-1, func(s session.ModelSlot, _ []byte) error {
		if s.Message.Role == "tool" && s.Message.ToolCallID == id {
			hits = append(hits, s)
		}
		return nil
	}))
	require.Len(t, hits, 1, "fixture: one genuinely executed result for %s", id)
	require.True(t, strings.Contains(hits[0].Message.Content, expected),
		"fixture: %s archived expected source (%d chars); result starts %.135q", id, len(expected), hits[0].Message.Content)
	return hits[0]
}

func partCEvicted(t *testing.T, view session.WindowView, slot session.ModelSlot) {
	t.Helper()
	require.GreaterOrEqual(t, slot.Ordinal, view.State.ClearFloor, "fixture: skill is not from before a clear")
	require.Less(t, slot.Ordinal, view.State.Skip, "fixture: result %s actually outside retained window", slot.Message.ToolCallID)
	_, live := view.Slot(slot.Ordinal)
	require.False(t, live, "fixture: no retained slot at archive ordinal %d", slot.Ordinal)
	t.Logf("durable eviction: result=%s ordinal=%d ClearFloor=%d Skip=%d", slot.Message.ToolCallID, slot.Ordinal, view.State.ClearFloor, view.State.Skip)
}

func (w *partCWorld) trimOldTurn(t *testing.T) {
	t.Helper()
	before := w.view(t).State.Skip
	res, changed := w.al.windowTrimForce(w.inst, "", w.provider.key, true)
	require.NoError(t, res.Err, "fixture: real forced window cleanup succeeded")
	require.True(t, changed, "fixture: real cleanup made progress")
	require.Greater(t, w.view(t).State.Skip, before, "fixture: cleanup evicted, not just shortened")
}

func (w *partCWorld) evictEarlierTurns(t *testing.T) {
	t.Helper()
	fence := w.view(t).State.Count // first ordinal of the new tail turn
	w.turn(t, "Leave one short completed turn after the loaded skills.", nil)
	// Normal pressure can already have advanced Skip. Remove only what
	// remains of the actual old prefix, not a hard-coded number of trims.
	for w.view(t).State.Skip < fence {
		w.trimOldTurn(t)
	}
}

func partCExactlyOnce(t *testing.T, r partCRequest, body string) {
	t.Helper()
	assert.Equal(t, 1, strings.Count(r.earlier(), body), "restoration must put the exact saved instructions once in Earlier in this conversation")
	assert.Equal(t, 1, r.occurrences(body), "next provider request must carry one copy of the exact saved instructions")
}

func TestSkillRestorePartC2501NewestSavedVersion(t *testing.T) {
	old := partCSkill{partCSlug, freshSkillBody("obsolete-orchid", 1200, false)}
	newer := partCSkill{partCSlug, freshSkillBody("newest-amber", 1300, false)}
	disk := partCSkill{partCSlug, freshSkillBody("unread-indigo", 1400, false)}
	w := newPartCWorld(t, 95_000, 0, old)
	r0 := w.calls(t, "Load the old skill.", partCLoad("part-c-old", partCSlug, 0))
	oldSlot := w.archivedResult(t, "part-c-old", old.body)
	require.Contains(t, freshSkillResult(t, r0[1].messages, "part-c-old").Content, old.body)
	partCWriteSkill(t, w.home, newer)
	r1 := w.calls(t, "Load the skill again after its instructions changed.", partCLoad("part-c-new", partCSlug, 0))
	newSlot := w.archivedResult(t, "part-c-new", newer.body)
	require.Contains(t, freshSkillResult(t, r1[1].messages, "part-c-new").Content, newer.body)
	revisions := regexp.MustCompile(`revision="[^"]+"`)
	require.NotEmpty(t, revisions.FindString(oldSlot.Message.Content), "fixture: original version is identified")
	require.NotEmpty(t, revisions.FindString(newSlot.Message.Content), "fixture: later version is identified")
	require.NotEqual(t, revisions.FindString(oldSlot.Message.Content), revisions.FindString(newSlot.Message.Content), "fixture: two actual saved versions")
	partCWriteSkill(t, w.home, disk)
	w.evictEarlierTurns(t)
	r := w.turn(t, "Check the latest loaded instructions.", nil)[0]
	partCEvicted(t, r.window, oldSlot)
	partCEvicted(t, r.window, newSlot)
	assert.Zero(t, r.occurrences(old.body), "superseded offset-zero body must not return")
	assert.Zero(t, r.occurrences(disk.body), "unloaded filesystem body must not be read for restoration")
	partCExactlyOnce(t, r, newer.body)
}

const partCProjectMount = "fixture-project"

func partCMountProject(t *testing.T, w *partCWorld, skill partCSkill) string {
	t.Helper()
	root := t.TempDir()
	path := filepath.Join(root, ".claude", "skills", skill.slug, "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	partCWriteProject(t, path, skill)
	mount, _, err := workspace.CreateMount(w.home, w.ws, partCProjectMount, root)
	require.NoError(t, err, "fixture: attach a real synthetic project folder")
	resolved, ok := w.inst.ContextBuilder.ResolveSkillFullForWorkspace(w.ws, skill.slug)
	require.True(t, ok, "fixture: real per-workspace discovery finds the mounted skill")
	require.Equal(t, skills.ShelfProject, resolved.Shelf)
	require.Equal(t, mount.Name, resolved.MountName)
	t.Logf("fixture: project skill %s resolved from mount %s", skill.slug, mount.Name)
	return path
}

func partCWriteProject(t *testing.T, path string, skill partCSkill) {
	t.Helper()
	source := fmt.Sprintf("---\nname: %s\ndescription: Synthetic restoration fixture.\n---\n\n%s", skill.slug, skill.body)
	require.NoError(t, os.WriteFile(path, []byte(source), 0o600))
}

func partCLoadProjectBeginning(t *testing.T, w *partCWorld, skill partCSkill, id string) session.ModelSlot {
	t.Helper()
	requests := w.calls(t, "Load the notebook from this project.", partCLoad(id, skill.slug, 0))
	result := freshSkillResult(t, requests[1].messages, id)
	slot := w.archivedResult(t, id, skill.body)
	require.True(t, result.Content == skill.body && slot.Message.Content == skill.body,
		"fixture: the real successful project result is the exact body, with no revision header")
	return slot
}

func TestSkillRestorePartC2501ProjectSavedBeginning(t *testing.T) {
	s := partCSkill{partCSlug, freshSkillBody("project-historical", 1550, false)}
	w := newPartCWorld(t, 95_000, 0)
	path := partCMountProject(t, w, s)
	slot := partCLoadProjectBeginning(t, w, s, "project-beginning")
	disk := partCSkill{s.slug, freshSkillBody("project-unloaded", 1550, false)}
	partCWriteProject(t, path, disk)
	w.evictEarlierTurns(t)
	r := w.turn(t, "Check the instructions from the saved project load.", nil)[0]
	partCEvicted(t, r.window, slot)
	partCExactlyOnce(t, r, s.body)
	assert.Zero(t, r.occurrences(disk.body), "unloaded project disk text must not replace the saved beginning")
}

func TestSkillRestorePartC2501DetachedProjectLeavesNoTextOrLine(t *testing.T) {
	s := partCSkill{partCSlug, freshSkillBody("detached-project", 1550, false)}
	w := newPartCWorld(t, 95_000, 0)
	path := partCMountProject(t, w, s)
	slot := partCLoadProjectBeginning(t, w, s, "project-before-detach")

	// Detach the synthetic mount without deleting any fixture artifact. Move
	// both the link and the authoritative mount record out of discovery.
	record, err := workspace.MountStorePath(w.home, w.ws)
	require.NoError(t, err)
	detached := t.TempDir()
	require.NoError(t, os.Rename(filepath.Join(workspace.WorkDir(w.home, w.ws), partCProjectMount), filepath.Join(detached, "mount-link")))
	require.NoError(t, os.Rename(record, filepath.Join(detached, "mount-record.json")))
	mounts, ok := workspace.LoadMounts(w.home, w.ws)
	require.True(t, ok, "fixture: detached mount is absent, not a read error")
	require.Empty(t, mounts)
	require.FileExists(t, path, "fixture: the project skill itself was preserved")
	require.NotContains(t, w.inst.ContextBuilder.ProjectShelfForWorkspace(w.ws), s.slug)
	_, found := w.inst.ContextBuilder.ResolveSkillFullForWorkspace(w.ws, s.slug)
	require.False(t, found, "fixture: real discovery no longer resolves the detached skill")
	t.Logf("fixture: project skill %s no longer resolves; source file retained", s.slug)

	w.evictEarlierTurns(t)
	r := w.turn(t, "Check the context after the project folder was detached.", nil)[0]
	partCEvicted(t, r.window, slot)
	assert.Zero(t, r.occurrences(s.body[:160]), "detached skill's saved body must not return, even partially")
	block := strings.ToLower(r.earlier())
	assert.NotContains(t, block, s.slug, "detached skill must not be named in Earlier")
	assert.NotContains(t, block, "load it again", "the only loaded skill is detached, so even unnamed reload advice is wrong")
	assert.NotContains(t, block, partCTooLong, "detached skill must not leave unnamed too-long advice")
}

func TestSkillRestorePartC2501EligibilityGuards(t *testing.T) {
	for _, scenario := range []string{"matching-page-still-live", "already-full", "revoked", "denied", "before-clear-floor"} {
		t.Run(scenario, func(t *testing.T) {
			skill := partCSkill{partCSlug, freshSkillBody("catalog-lilac", 1700, false)}
			w := newPartCWorld(t, 95_000, 0, skill)
			w.calls(t, "Load the notebook.", partCLoad("part-c-before", skill.slug, 0))
			old := w.archivedResult(t, "part-c-before", skill.body)
			wantCopies := 0
			switch scenario {
			case "matching-page-still-live":
				w.calls(t, "Load the same instructions again.", partCLoad("part-c-matching", skill.slug, 0))
				w.trimOldTurn(t)
				wantCopies = 1
			case "already-full", "revoked":
				w.evictEarlierTurns(t)
				w.close()
				if scenario == "already-full" {
					w.cfg.Sandbox.SkillVisibility = map[string]string{skill.slug: config.VisibilityFull}
					wantCopies = 1
				} else {
					updated, err := agentstore.New(w.home).Update(w.inst.ID, func(a *config.AgentConfig) error {
						a.Skills = nil
						a.SkillGrants = nil
						return nil
					})
					require.NoError(t, err, "fixture: persist the grant revocation")
					w.cfg.Agents.List[0] = *updated
				}
				w = openPartCWorld(t, w.home, w.cfg, w.provider.key)
			case "denied":
				w.evictEarlierTurns(t)
				// Control: while the skill is allowed it does come back.
				partCExactlyOnce(t, w.turn(t, "Inspect while the skill is allowed.", nil)[0], skill.body)
				require.NoError(t, w.al.MutateConfig(func(cfg *config.Config) error {
					cfg.Sandbox.SkillPolicies = map[string]string{config.NormalizeSkillKey(skill.slug): "deny"}
					return nil
				}), "fixture: the owner sets the skill to Deny")
			case "before-clear-floor":
				require.NoError(t, clearSessionWindow(w.store, w.provider.key), "fixture: clear the real model window")
				w.turn(t, "A short turn after clearing.", nil)
				w.evictEarlierTurns(t)
			}
			r := w.turn(t, "Inspect the current request without loading any skill.", nil)[0]
			if scenario == "before-clear-floor" {
				require.Less(t, old.Ordinal, r.window.State.ClearFloor, "fixture: result actually below ClearFloor")
				require.Less(t, r.window.State.ClearFloor, r.window.State.Skip, "fixture: there is other evicted post-clear history")
			} else {
				partCEvicted(t, r.window, old)
			}
			if scenario == "matching-page-still-live" {
				live := w.archivedResult(t, "part-c-matching", skill.body)
				_, present := r.window.Slot(live.Ordinal)
				require.True(t, present, "fixture: later load of the same version/offset still in the window")
				require.Contains(t, freshSkillResult(t, r.messages, "part-c-matching").Content, skill.body)
			}
			if scenario == "revoked" {
				_, granted := w.inst.ContextBuilder.ResolveSkillFullForWorkspace(w.ws, skill.slug)
				require.False(t, granted, "fixture: current agent no longer resolves the grant")
			}
			if scenario == "denied" {
				resolved, found := w.inst.ContextBuilder.ResolveSkillFullForWorkspace(w.ws, skill.slug)
				require.True(t, found, "fixture: the denied skill is still found, so only the permission can stop it")
				allowed, err := w.al.canUseResolvedSkill(w.inst.ID, w.ws, resolved)
				require.NoError(t, err, "fixture: the permission is readable")
				require.False(t, allowed, "fixture: the permission is Deny")
				// §8: Deny leaves neither text nor line. The ordinary list of old entries
				// still quotes the head of the old result, so the bare name is not ruled out.
				block := strings.ToLower(r.earlier())
				assert.Zero(t, r.occurrences(skill.body[:160]), "denied skill text must not come back, even partially")
				assert.NotContains(t, block, "saved instructions for", "no skill text section for a denied skill")
				assert.NotContains(t, block, "- "+skill.slug+":", "denied skill must not get a line of its own")
				assert.NotContains(t, block, partCInvite, "the only loaded skill is denied, so there is no reload advice")
				assert.NotContains(t, block, partCTooLong, "the only loaded skill is denied, so there is no too-long advice")
			}
			if scenario == "already-full" {
				require.Positive(t, w.inst.fullSkillTokens.Load(), "fixture: live turn has nonzero Full-skill accounting")
			}
			assert.NotContains(t, r.earlier(), skill.body, "ineligible or already present skill must not be restored")
			assert.Equal(t, wantCopies, r.occurrences(skill.body), "ineligible skill has no added copy anywhere in the provider request")
		})
	}
}

func TestSkillRestorePartC2501RestorationCaps(t *testing.T) {
	for _, row := range []struct {
		name   string
		window int
	}{{"aggregate-25000", 145_000}, {"quarter-of-actual-budget", 59_000}} {
		t.Run(row.name, func(t *testing.T) {
			const count = 6
			skills := make([]partCSkill, 0, count)
			for i := range count {
				name := fmt.Sprintf("swatch-%d", i)
				// A distinct ASCII source extends past the independently
				// calculated 12,500-character cut, but fits the tool's page.
				skills = append(skills, partCSkill{name, freshSkillBody(name, partCPrefix+900, false)})
			}
			w := newPartCWorld(t, row.window, 0, skills...)
			slots := make([]session.ModelSlot, 0, len(skills))
			for _, s := range skills {
				w.calls(t, "Load "+s.slug+" now.", partCLoad(s.slug+"-load", s.slug, 0))
				slots = append(slots, w.archivedResult(t, s.slug+"-load", s.body))
			}
			w.evictEarlierTurns(t)
			r := w.turn(t, "Inspect all eligible notebook instructions after cleanup.", nil)[0]
			for _, slot := range slots {
				partCEvicted(t, r.window, slot)
			}
			budget := agentContextBudget(w.inst)
			want := min(partCAggregate, budget/4) / partCPerSkill
			if row.name == "aggregate-25000" {
				require.Greater(t, budget/4, partCAggregate, "fixture: aggregate, not quarter, is the binding cap")
				require.Equal(t, 5, want)
			} else {
				require.GreaterOrEqual(t, want, 2, "fixture: at least two skills fit the quarter")
				require.Less(t, want, 5, "fixture: quarter, not aggregate, is the binding cap")
			}
			t.Logf("fixture: input budget=%d quarter=%d expected whole 5000-token prefixes=%d", budget, budget/4, want)
			block, prev := r.earlier(), -1
			for i := count - 1; i >= 0; i-- {
				s := skills[i]
				prefix := s.body[:partCPrefix]
				if count-1-i >= want {
					assert.NotContains(t, block, s.body[:160], "%s must be named, not restored, after the cap", s.slug)
					assert.True(t, partCLineHas(block, s.slug, "load it again"), "%s missing its cap-overflow reload invitation", s.slug)
					continue
				}
				at := strings.Index(block, prefix)
				if assert.GreaterOrEqual(t, at, 0, "%s missing exact 12,500-character prefix", s.slug) {
					assert.Greater(t, at, prev, "restored bodies must be newest first")
					prev = at
				}
				assert.NotContains(t, block, s.body[:partCPrefix+1], "%s must stop at exactly 5,000 source tokens", s.slug)
				assert.Equal(t, 1, r.occurrences(prefix), "%s appears exactly once", s.slug)
			}
		})
	}
}

// §4.C: 25,000 tokens together, also where a quarter of the budget has room for
// more. The oldest skill is small enough to fit beside five full beginnings
// inside the quarter, so only the together limit can keep it out.
func TestSkillRestorePartC2501TogetherCapBelowQuarter(t *testing.T) {
	const smallChars = 1_300 // 520 tokens at 2.5 characters per token
	skills := make([]partCSkill, 0, 6)
	for i := range 6 {
		name, size := fmt.Sprintf("together-%d", i), partCPrefix
		if i == 0 {
			size = smallChars
		}
		skills = append(skills, partCSkill{name, freshSkillBody(name, size, false)})
	}
	w := newPartCWorld(t, 145_000, 0, skills...)
	for _, s := range skills {
		w.calls(t, "Load "+s.slug+" now.", partCLoad(s.slug+"-load", s.slug, 0))
	}
	w.evictEarlierTurns(t)
	require.GreaterOrEqual(t, agentContextBudget(w.inst)/4, partCAggregate+smallChars*2/5,
		"fixture: the quarter of the budget has room for the sixth skill too")
	r := w.turn(t, "Inspect the restored instructions.", nil)[0]
	for _, s := range skills[1:] {
		partCExactlyOnce(t, r, s.body)
	}
	assert.Zero(t, r.occurrences(skills[0].body[:160]), "the sixth skill is over 25,000 tokens together")
}

func partCLineHas(block, subject, phrase string) bool {
	for line := range strings.SplitSeq(strings.ToLower(block), "\n") {
		if strings.Contains(line, strings.ToLower(subject)) && strings.Contains(line, strings.ToLower(phrase)) {
			return true
		}
	}
	return false
}

func TestSkillRestorePartC2501RestartRebuildsExactBlock(t *testing.T) {
	skill := partCSkill{partCSlug, freshSkillBody("restart-periwinkle", 1500, false)}
	w := newPartCWorld(t, 95_000, 0, skill)
	w.calls(t, "Load the instructions that must survive a restart.", partCLoad("part-c-restart", skill.slug, 0))
	slot := w.archivedResult(t, "part-c-restart", skill.body)
	w.evictEarlierTurns(t)
	// Freeze only the relative-time decoration; no source or restore state
	// comes from the test clock.
	now, oldClock := time.Now(), breadcrumbNowFn
	breadcrumbNowFn = func() time.Time { return now }
	t.Cleanup(func() { breadcrumbNowFn = oldClock })
	const input = "Check the saved notebook instructions."
	before := w.turn(t, input, nil)[0]
	beforeClose := w.view(t)
	w.close()
	reopened := openPartCWorld(t, w.home, w.cfg, w.provider.key)
	require.NotSame(t, w.store, reopened.store, "fixture: restart must open another store object")
	require.Equal(t, beforeClose, reopened.view(t), "fixture: no change to the saved window across restart itself")
	require.Equal(t, slot, reopened.archivedResult(t, "part-c-restart", skill.body), "fixture: historical source reopened unchanged")
	after := reopened.turn(t, input, nil)[0]
	partCEvicted(t, before.window, slot)
	partCEvicted(t, after.window, slot)
	require.Equal(t, before.window.State.ClearFloor, after.window.State.ClearFloor)
	require.Equal(t, before.window.State.Skip, after.window.State.Skip, "fixture: exact evicted source range survives reopen")
	partCExactlyOnce(t, before, skill.body)
	partCExactlyOnce(t, after, skill.body)
	assert.Equal(t, before.earlier(), after.earlier(), "reopen must rederive the same Earlier block word for word")
}

func TestSkillRestorePartC2501ShortenedInPlaceIsNotRestored(t *testing.T) {
	const id = "part-c-in-place"
	skill := partCSkill{partCSlug, freshSkillBody("retain-recall-marker", 16_000, false)}
	w := newPartCWorld(t, 60_000, 0, skill)
	step := 0
	reqs := w.turn(t, "Load a single skill in this new chat.", func(r partCRequest) (*providers.LLMResponse, error) {
		step++
		switch step {
		case 1:
			return partCCall(r, partCLoad(id, skill.slug, 0))
		case 2:
			return nil, errors.New("status 400: context_length_exceeded")
		default:
			return partCStop()
		}
	})
	require.Len(t, reqs, 3, "fixture: one refused request followed by one smaller retry")
	first := freshSkillResult(t, reqs[1].messages, id)
	short := freshSkillResult(t, reqs[2].messages, id)
	slot := w.archivedResult(t, id, skill.body)
	require.Contains(t, first.Content, skill.body, "fixture: refused request carried the full skill")
	require.Less(t, len(short.Content), len(first.Content), "fixture: retry actually shortens the result")
	require.Equal(t, reqs[1].window.State.Skip, reqs[2].window.State.Skip, "fixture: shortening did not advance Skip")
	_, live := reqs[2].window.Slot(slot.Ordinal)
	require.True(t, live, "fixture: shortened result still occupies the original live slot")
	require.Contains(t, short.Content, `"error":"tool_result_recall_mark"`, "in-place shortening must keep the original retrieval path")
	assert.NotContains(t, reqs[2].earlier(), skill.body[:300], "shortened retained instructions must not return through Earlier")
	assert.Zero(t, reqs[2].occurrences(skill.body), "whole restored copy must not appear in the retry")
	t.Logf("in-place relief: ordinal=%d Skip=%d source_result_bytes=%d retry_result_bytes=%d", slot.Ordinal, reqs[2].window.State.Skip, len(first.Content), len(short.Content))
}

func (w *partCWorld) read(t *testing.T, id, text string) providers.ToolCall {
	t.Helper()
	root := workspace.WorkDir(w.home, w.ws)
	require.NoError(t, os.MkdirAll(root, 0o700))
	path := filepath.Join(root, id+".txt")
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	return freshSkillCall(t, id, "read_file", map[string]any{"path": path, "length": len(text)})
}

var partCPageNotice = regexp.MustCompile(`Part of this skill: characters 0 to ([0-9]+) of ([0-9]+)\. Read the rest before you start: Skill with name "swatch-notebook" and offset ([1-9][0-9]*)\.`)

func partCNext(s string) (int, error) {
	m := partCPageNotice.FindStringSubmatch(s)
	if m == nil {
		return 0, errors.New("fixture: actual first page did not advertise a continuation")
	}
	return strconv.Atoi(m[3])
}

const partCLaterText = "Write TEMPEST SWATCH SIX in the cedar index."

func partCMarkedBody(label string, size, markerAt int) string {
	body := freshSkillBody(label, size, false)
	return body[:markerAt] + partCLaterText + body[markerAt+len(partCLaterText):]
}

func TestSkillRestorePartC2501FirstPageReturnsWithContinuation(t *testing.T) {
	skill := partCSkill{partCSlug, partCMarkedBody("paged-notebook", 34_000, 10_500)}
	w := newPartCWorld(t, 93_000, 10_000, skill) // Offset-zero page itself fits below the 5,000-token restoration cap.
	first := w.calls(t, "Load the first page.", partCLoad("part-c-page-zero", skill.slug, 0))
	page := freshSkillResult(t, first[1].messages, "part-c-page-zero").Content
	offset, err := partCNext(page)
	require.NoError(t, err)
	require.Greater(t, offset, 160, "fixture: first page contains original payload")
	require.Less(t, offset, partCPrefix, "fixture: entire first page can be restored")
	firstSlot := w.archivedResult(t, "part-c-page-zero", skill.body[:offset])
	w.calls(t, "Read the later page of the notebook.", partCLoad("part-c-later-page", skill.slug, offset))
	later := w.archivedResult(t, "part-c-later-page", partCLaterText)
	w.evictEarlierTurns(t)
	r := w.turn(t, "Check which pages remain available.", nil)[0]
	partCEvicted(t, r.window, firstSlot)
	partCEvicted(t, r.window, later)
	partCExactlyOnce(t, r, skill.body[:offset])
	assert.Contains(t, r.earlier(), partCPageNotice.FindString(page), "the restored beginning must tell the model the real next offset")
	// The middle of the later page is unique; repeated filler is not used as
	// an absence oracle. Use that page's actual offset for the notice.
	assert.Zero(t, r.occurrences(partCLaterText), "lost later page's unique instruction must not reappear as text")
	assert.True(t, partCInviteAt(r.earlier(), offset), "lost later page must be named by its exact offset, with reload guidance")
}

func partCInviteAt(block string, offset int) bool {
	label := fmt.Sprintf("offset %d", offset)
	for line := range strings.SplitSeq(strings.ToLower(block), "\n") {
		_, end, found := strings.Cut(line, label)
		if found && len(end) > 0 && (end[0] < '0' || end[0] > '9') && strings.Contains(end, partCInvite) {
			return true
		}
	}
	return false
}

const (
	partCZeroID  = "part-c-paging-zero"
	partCLaterID = "part-c-paging-later"
	partCAgainID = "part-c-paging-later-again"
)

type partCPaging struct {
	*partCWorld
	skill    partCSkill
	input    string
	readBody string
	reads    [2]providers.ToolCall
	budget   int
	offset   int
}

func newPartCPaging(t *testing.T, project bool) *partCPaging {
	t.Helper()
	const pageCap = 22_000
	s := partCSkill{partCSlug, partCMarkedBody("tight-pages", 42_000, 28_000)}
	var w *partCWorld
	if project {
		w = newPartCWorld(t, 38_000, pageCap)
		partCMountProject(t, w, s)
	} else {
		w = newPartCWorld(t, 38_000, pageCap, s)
	}
	base := w.turn(t, "Calibrate the real tool surface.", nil)[0].tokens().total
	budget := agentContextBudget(w.inst)
	// Make the untrimmable initiating input leave about 15,000 tokens for
	// results. About 16,800 tokens of source are split into two real pages;
	// either page fits alone, but not beside the other or the ~8,400-token read.
	const roomForResults = 15_000
	require.Greater(t, budget/2*5/2, pageCap, "fixture: configured cap, not half-budget clamp, determines first offset")
	require.Greater(t, budget, base+roomForResults, "fixture: positive initiating-input pressure")
	input := "Read the notebook in parts and use its actual recovery guidance.\n" + strings.Repeat("q ", (budget-base-roomForResults)*5/4)
	readBody := freshSkillBody("reading-under-room-pressure", 21_000, false)
	return &partCPaging{partCWorld: w, skill: s, input: input, readBody: readBody,
		reads: [2]providers.ToolCall{w.read(t, "part-c-page-pressure-one", readBody), w.read(t, "part-c-page-pressure-two", readBody)}, budget: budget}
}

func partCFindTool(r partCRequest, id string) (providers.Message, bool) {
	for _, m := range r.messages {
		if m.Role == "tool" && m.ToolCallID == id {
			return m, true
		}
	}
	return providers.Message{}, false
}

func (p *partCPaging) begin(step int, r partCRequest) (*providers.LLMResponse, error) {
	switch step {
	case 0:
		return partCCall(r, partCLoad(partCZeroID, p.skill.slug, 0))
	case 1:
		first, ok := partCFindTool(r, partCZeroID)
		if !ok {
			return nil, errors.New("fixture: first page never reached the provider")
		}
		offset, err := partCNext(first.Content)
		if err != nil {
			return nil, err
		}
		p.offset = offset
		return partCCall(r, partCLoad(partCLaterID, p.skill.slug, p.offset))
	default: // step 2: admit a real result that cannot coexist with the later page.
		return partCCall(r, p.reads[0])
	}
}

func (p *partCPaging) offsetLabel() string { return fmt.Sprintf("offset %d", p.offset) }

func (p *partCPaging) proveFirstEvictions(t *testing.T, requests []partCRequest) session.ModelSlot {
	t.Helper()
	require.GreaterOrEqual(t, len(requests), 4, "fixture: page zero, later page and pressure must all reach the turn")
	require.Greater(t, p.offset, 1, "fixture: real second page has positive offset")
	require.Less(t, p.offset, len(p.skill.body), "fixture: real offset is inside the source")
	zero := p.archivedResult(t, partCZeroID, p.skill.body[:p.offset])
	later := p.archivedResult(t, partCLaterID, partCLaterText)
	for i, s := range []session.ModelSlot{zero, later} {
		r := requests[i+1]
		_, live := r.window.Slot(s.Ordinal)
		require.True(t, live, "fixture: page result occupied a real live slot before eviction")
		require.Equal(t, s.Message.Content, freshSkillResult(t, r.messages, s.Message.ToolCallID).Content, "fixture: actual numbered page reached provider whole")
	}
	partCEvicted(t, requests[2].window, zero)
	partCEvicted(t, requests[3].window, later)
	// Use the measured later request and archive bodies to show why the
	// pair cannot stay together, independent of the presence of a notice.
	laterTotal := requests[2].tokens().total
	require.Greater(t, laterTotal+estimateMessageTokens(zero.Message), p.budget, "fixture: both pages cannot fit with the anchor")
	require.Contains(t, freshSkillResult(t, requests[3].messages, p.reads[0].ID).Content, p.readBody, "fixture: real fresh read supplied pressure")
	return later
}

func TestSkillRestorePartC2501NoticeDrivesAtMostOneReload(t *testing.T) {
	partCNoticeDrivesAtMostOneReload(t, newPartCPaging(t, false))
}

func TestSkillRestorePartC2501NoticeDrivesAtMostOneReloadProject(t *testing.T) {
	partCNoticeDrivesAtMostOneReload(t, newPartCPaging(t, true))
}

func partCNoticeDrivesAtMostOneReload(t *testing.T, p *partCPaging) {
	t.Helper()
	tiny := p.read(t, "part-c-follow-through", "The cobalt swatch is now on the small table.")
	tinyAgain := p.read(t, "part-c-follow-through-two", "Keep the cobalt swatch on the table.")
	const steerText = "While you work, keep the same notebook task."
	step := -1
	reqs := p.turn(t, p.input, func(r partCRequest) (*providers.LLMResponse, error) {
		step++
		switch step {
		case 0, 1, 2:
			return p.begin(step, r)
		case 3, 5:
			// These decisions actually read the emitted model context. A
			// mistaken second invitation elicits a third load; the test does
			// not hard-code a retry budget into the simulated model.
			if partCInviteAt(r.earlier(), p.offset) {
				id := partCAgainID
				if step == 5 {
					id = "part-c-unwanted-third-load"
				}
				return partCCall(r, partCLoad(id, p.skill.slug, p.offset))
			}
			if step == 5 && strings.Contains(strings.ToLower(r.earlier()), partCTooLong) {
				if err := p.al.steering.pushScope(p.provider.key, providers.Message{Role: "user", Content: steerText}); err != nil {
					return nil, fmt.Errorf("fixture: submit true mid-turn input: %w", err)
				}
				return partCCall(r, tiny)
			}
			return partCStop()
		case 4:
			return partCCall(r, p.reads[1])
		case 6:
			return partCCall(r, tinyAgain)
		default:
			return partCStop()
		}
	})
	p.proveFirstEvictions(t, reqs)
	assert.Zero(t, reqs[3].occurrences(partCLaterText), "evicted later page appears as guidance, not instructions")
	require.True(t, partCInviteAt(reqs[3].earlier(), p.offset),
		"missing later part at %s must invite exactly one reload after its first load (offset zero is a different part)", p.offsetLabel())
	require.GreaterOrEqual(t, len(reqs), 6, "fixture: script followed the actual invitation and applied pressure after the reload")
	again := p.archivedResult(t, partCAgainID, partCLaterText)
	require.Contains(t, freshSkillResult(t, reqs[4].messages, partCAgainID).Content, partCLaterText)
	partCEvicted(t, reqs[5].window, again)
	for i, r := range reqs[5:] {
		assert.Equal(t, 1, strings.Count(strings.ToLower(r.earlier()), partCTooLong), "one persistent too-long notice per skill, subsequent request %d", i+1)
		assert.False(t, partCInviteAt(r.earlier(), p.offset), "exhausted part must not invite another reload, subsequent request %d", i+1)
		assert.Zero(t, r.occurrences(partCLaterText), "evicted later instructions must stay absent from subsequent request %d", i+1)
	}
	require.Len(t, reqs, 8, "the too-long branch must drive two more requests in the same turn")
	require.Equal(t, 1, reqs[6].occurrences(steerText), "fixture: actual mid-turn input arrived on a subsequent request")
}

func TestSkillRestorePartC2501NewTurnReopensExhaustedPage(t *testing.T) {
	p := newPartCPaging(t, false)
	step := -1
	// Intentionally load twice as the stimulus for this separate reset test;
	// the notice-driven model in the preceding test is the retry-limit oracle.
	oldTurn := p.turn(t, p.input, func(r partCRequest) (*providers.LLMResponse, error) {
		step++
		switch step {
		case 0, 1, 2:
			return p.begin(step, r)
		case 3:
			return partCCall(r, partCLoad(partCAgainID, p.skill.slug, p.offset))
		case 4:
			return partCCall(r, p.reads[1])
		default:
			return partCStop()
		}
	})
	p.proveFirstEvictions(t, oldTurn)
	require.Len(t, oldTurn, 6, "fixture: exactly two later-page loads in the old turn")
	again := p.archivedResult(t, partCAgainID, partCLaterText)
	partCEvicted(t, oldTurn[5].window, again)
	assert.Equal(t, 1, strings.Count(strings.ToLower(oldTurn[5].earlier()), partCTooLong), "old turn must actually exhaust the same missing page")
	const newInput = "Start a new notebook turn. Which page should be loaded again?"
	next := p.turn(t, newInput, nil)[0]
	partCEvicted(t, next.window, again)
	require.Equal(t, 1, next.occurrences(newInput), "fixture: a separately completed turn invocation actually supplied the next user input")
	assert.True(t, partCInviteAt(next.earlier(), p.offset), "the same missing page must be invited again on the next true turn")
	assert.NotContains(t, strings.ToLower(next.earlier()), partCTooLong, "exhaustion from the old turn must not bleed into this turn")
}

func TestSkillRestorePartC2501ChangedSkillCountsSameNameAndOffset(t *testing.T) {
	p := newPartCPaging(t, false)
	const id = "part-c-reload-after-edit"
	const newText = "Write SUNSPOT SWATCH TWO in the cedar index."
	changed := partCSkill{p.skill.slug, strings.Replace(p.skill.body, partCLaterText, newText, 1)}
	require.Len(t, changed.body, len(p.skill.body), "fixture: the update does not move the page boundary")
	variant := strings.ToUpper(p.skill.slug)
	require.NotEqual(t, p.skill.slug, variant, "fixture: the second successful call uses different casing")
	step := -1
	reqs := p.turn(t, p.input, func(r partCRequest) (*providers.LLMResponse, error) {
		step++
		switch step {
		case 0, 1, 2:
			return p.begin(step, r)
		case 3:
			// Only the page display uses revisions. This second load has the
			// same name (ignoring case) and offset as the single earlier load.
			if err := partCWriteInstalledSkill(p.home, changed); err != nil {
				return nil, fmt.Errorf("fixture: update skill between calls: %w", err)
			}
			return partCCall(r, partCLoad(id, variant, p.offset))
		case 4:
			return partCCall(r, p.reads[1])
		default:
			return partCStop()
		}
	})
	old := p.proveFirstEvictions(t, reqs)
	require.Len(t, reqs, 6, "fixture: exactly two same-offset loads in one turn, with the edit between them")
	newer := p.archivedResult(t, id, newText)
	revisions := regexp.MustCompile(`revision="[^"]+"`)
	oldRev, newRev := revisions.FindString(old.Message.Content), revisions.FindString(newer.Message.Content)
	require.NotEmpty(t, oldRev, "fixture: old later page is versioned")
	require.NotEmpty(t, newRev, "fixture: new later page is versioned")
	require.NotEqual(t, oldRev, newRev, "fixture: same offset loaded from a distinct real version")
	require.True(t, strings.Contains(freshSkillResult(t, reqs[4].messages, id).Content, newText),
		"fixture: second successful load reaches the provider with the changed instructions")
	partCEvicted(t, reqs[5].window, newer)
	t.Logf("fixture: %s and %s both loaded at %s across a real edit in one turn", p.skill.slug, variant, p.offsetLabel())
	assert.True(t, partCInviteAt(reqs[3].earlier(), p.offset), "first evicted load must invite a reload at that offset")
	assert.Equal(t, 1, strings.Count(strings.ToLower(reqs[5].earlier()), partCTooLong), "two same-name same-offset loads exhaust attempts even across a revision and case change")
	assert.False(t, partCInviteAt(reqs[5].earlier(), p.offset), "do not invite a third load of the same missing part")
	assert.Zero(t, reqs[5].occurrences(newText), "new version's evicted later text should not be replayed")

	next := p.turn(t, "Start a new notebook turn after the edit.", nil)[0]
	partCEvicted(t, next.window, newer)
	assert.True(t, partCInviteAt(next.earlier(), p.offset), "the next true turn resets the same-name same-offset advice")
	assert.NotContains(t, strings.ToLower(next.earlier()), partCTooLong, "exhaustion from before the new turn must not persist")
}

func TestSkillRestorePartC2501NewBeginningDiscardsOlderLaterPage(t *testing.T) {
	old := partCSkill{partCSlug, partCMarkedBody("outdated-pattern", 19_000, 13_500)}
	newer := partCSkill{partCSlug, freshSkillBody("revised-pattern", 19_000, false)}
	w := newPartCWorld(t, 93_000, 10_000, old)
	first := w.calls(t, "Load the beginning of the notebook.", partCLoad("part-c-old-beginning", old.slug, 0))
	offset, err := partCNext(freshSkillResult(t, first[1].messages, "part-c-old-beginning").Content)
	require.NoError(t, err)
	require.Greater(t, offset, 160, "fixture: a distinctive beginning reached the provider")
	require.Less(t, offset, partCPrefix, "fixture: both beginnings fit the restoration cap")
	oldBeginning := w.archivedResult(t, "part-c-old-beginning", old.body[:offset])
	later := w.calls(t, "Load the next part of the old text.", partCLoad("part-c-old-later", old.slug, offset))
	require.True(t, strings.Contains(freshSkillResult(t, later[1].messages, "part-c-old-later").Content, partCLaterText),
		"fixture: the old later part reached the provider before the edit")
	oldLater := w.archivedResult(t, "part-c-old-later", partCLaterText)
	w.evictEarlierTurns(t)
	before := w.turn(t, "Check which parts are missing before the edit.", nil)[0]
	partCEvicted(t, before.window, oldBeginning)
	partCEvicted(t, before.window, oldLater)
	assert.True(t, partCInviteAt(before.earlier(), offset), "positive control: the old later part was eligible before the new beginning")

	partCWriteSkill(t, w.home, newer)
	// Omit the offset this time: §8 makes this the new offset-zero load.
	const id = "part-c-new-default-beginning"
	call := scriptedToolCall(id, "Skill", fmt.Sprintf(`{"name":%q}`, newer.slug))
	second := w.calls(t, "Load the beginning again after the notebook was edited.", call)
	page := freshSkillResult(t, second[1].messages, id).Content
	nextOffset, err := partCNext(page)
	require.NoError(t, err)
	require.Equal(t, offset, nextOffset, "fixture: the old later offset is still a valid continuation of the new beginning")
	t.Logf("fixture: a load without offset returned the new beginning with the same continuation offset %d", nextOffset)
	newBeginning := w.archivedResult(t, id, newer.body[:nextOffset])
	require.Greater(t, newBeginning.Ordinal, oldLater.Ordinal, "fixture: later part was loaded before the replacement beginning")
	w.evictEarlierTurns(t)
	r := w.turn(t, "Check which parts are missing after the new beginning.", nil)[0]
	for _, slot := range []session.ModelSlot{oldBeginning, oldLater, newBeginning} {
		partCEvicted(t, r.window, slot)
	}
	partCExactlyOnce(t, r, newer.body[:nextOffset])
	assert.True(t, strings.Contains(r.earlier(), partCPageNotice.FindString(page)), "the lawful continuation of the new beginning still names its offset")
	assert.Zero(t, r.occurrences(old.body[:160]), "older beginning must not come back, even partially")
	assert.Zero(t, r.occurrences(partCLaterText), "old later instructions must not come back")
	assert.False(t, partCInviteAt(r.earlier(), offset), "a later part loaded before the newest beginning must not get a reload invitation")
	assert.False(t, strings.Contains(strings.ToLower(r.earlier()), fmt.Sprintf("part from offset %d is no longer here", offset)),
		"the old later part must not be named as missing, independently of the allowed continuation")
	assert.False(t, strings.Contains(strings.ToLower(r.earlier()), partCTooLong), "the discarded old part must not leave a too-long notice")
}

func TestSkillRestorePartC2501RoomPressureDropsOldestBeforeFresh(t *testing.T) {
	old := partCSkill{"old-swatch", freshSkillBody("evict-oldest-body", partCPrefix, false)}
	newer := partCSkill{"new-swatch", freshSkillBody("preserve-newest-body", 1300, false)}
	w := newPartCWorld(t, 35_000, 0, old, newer)
	for _, s := range []partCSkill{old, newer} {
		w.calls(t, "Load the historical "+s.slug+".", partCLoad(s.slug, s.slug, 0))
	}
	oldSlot := w.archivedResult(t, old.slug, old.body)
	newSlot := w.archivedResult(t, newer.slug, newer.body)
	w.evictEarlierTurns(t)
	fresh := freshSkillBody("fresh-exact-reading", 4800, false)
	read := w.read(t, "part-c-fresh-read", fresh)
	const prompt = "Read the fixture file and preserve its entire result."
	roomy := w.calls(t, prompt, read)[1]
	partCEvicted(t, roomy.window, oldSlot)
	partCEvicted(t, roomy.window, newSlot)
	require.Contains(t, freshSkillResult(t, roomy.messages, read.ID).Content, fresh, "fixture: unpressured fresh result is whole")
	partCExactlyOnce(t, roomy, old.body)
	partCExactlyOnce(t, roomy, newer.body)

	budget := agentContextBudget(w.inst)
	base := roomy.tokens().total
	newTokens := len(newer.body) * 2 / 5
	require.Greater(t, budget/4, partCPerSkill+newTokens, "fixture: both sources are eligible under the quarter cap")
	// Use a real note to leave little more than the combined restoration
	// charge, then let the fresh tool result tip the request over budget.
	const slackAfterFresh = 4_900 // comfortably greater than the smaller restored body alone
	noteTokens := budget - base - slackAfterFresh
	require.Positive(t, noteTokens, "fixture: a real workspace note can raise room pressure")
	w.evictEarlierTurns(t) // don't count the roomy control's tool result as fresh pressure
	require.NoError(t, workspace.WriteInstructions(w.home, w.ws, strings.Repeat("q ", noteTokens*5/4)))
	pressRead := w.read(t, "part-c-pressured-read", fresh)
	requests := w.calls(t, prompt, pressRead)
	pressured := requests[1]
	partCEvicted(t, pressured.window, oldSlot)
	partCEvicted(t, pressured.window, newSlot)
	used := pressured.tokens()
	t.Logf("pressure: input budget=%d roomy_nonblock=%d pressure_nonblock=%d pressured_notes=%d", budget, base, used.total, used.notes)
	require.Greater(t, used.notes, roomy.tokens().notes, "fixture: provider gets the real pressure note")
	archived := w.archivedResult(t, pressRead.ID, fresh)
	// Use the original before any shortening, so an incorrectly cut fresh
	// result can't cause a fixture-budget check instead of the target failure.
	observed := freshSkillResult(t, pressured.messages, pressRead.ID)
	unshortened := used.total - estimateMessageTokens(observed) + estimateMessageTokens(archived.Message)
	require.Greater(t, unshortened+partCPerSkill+newTokens, budget, "fixture: adding both source bodies would really exceed budget")
	require.Less(t, unshortened+newTokens, budget, "fixture: the whole fresh result and newest body fit without the old body")
	assert.NotContains(t, pressured.earlier(), old.body[:300], "older restored body must yield first")
	assert.True(t, partCLineHas(pressured.earlier(), old.slug, "load it again"), "the removed body is named with reload guidance")
	partCExactlyOnce(t, pressured, newer.body)
	assert.True(t, strings.Contains(observed.Content, fresh), "fresh result stays whole when shedding older restored instructions suffices")
}

func (r partCRequest) textBytes() int {
	var n int
	for _, m := range r.messages {
		if m.Role == "system" && len(m.SystemParts) > 0 {
			for _, p := range m.SystemParts {
				n += len(p.Text)
			}
		} else {
			n += len(m.Content)
		}
	}
	return n
}

func TestSkillRestorePartC2501ProviderRetryShrinksRestorationBeforeFresh(t *testing.T) {
	skill := partCSkill{partCSlug, freshSkillBody("restoration-refusal", 7300, false)}
	w := newPartCWorld(t, 94_000, 0, skill)
	w.calls(t, "Load the historical skill before the refusal experiment.", partCLoad("part-c-retry-history", skill.slug, 0))
	slot := w.archivedResult(t, "part-c-retry-history", skill.body)
	w.evictEarlierTurns(t)
	fresh := freshSkillBody("retry-fresh-whole", 15_000, false)
	read := w.read(t, "part-c-retry-fresh", fresh)
	step, limit := 0, 0
	reqs := w.turn(t, "Read the file and keep its whole result.", func(r partCRequest) (*providers.LLMResponse, error) {
		step++
		if step == 1 {
			return partCCall(r, read)
		}
		if step == 2 {
			// Simulated server limit: another small text turn leaving won't
			// suffice, but losing this one restored body will. The decision
			// on each retry is made from the actual received payload size.
			limit = r.textBytes() - len(skill.body)/2
		}
		if r.textBytes() > limit {
			return nil, errors.New("status 400: context_length_exceeded")
		}
		return partCStop()
	})
	require.GreaterOrEqual(t, len(reqs), 3, "fixture: refusal was followed by a real smaller request")
	first := reqs[1]
	partCEvicted(t, first.window, slot)
	require.Contains(t, freshSkillResult(t, first.messages, read.ID).Content, fresh, "fixture: original request held a whole fresh result")
	partCExactlyOnce(t, first, skill.body)
	previous := first.textBytes()
	for _, r := range reqs[2:] {
		t.Logf("provider refusal retry: previous_text_bytes=%d retry_text_bytes=%d server_limit=%d", previous, r.textBytes(), limit)
		assert.Less(t, r.textBytes(), previous, "a resend must really reduce the provider request")
		previous = r.textBytes()
		result := freshSkillResult(t, r.messages, read.ID)
		assert.True(t, strings.Contains(result.Content, fresh), "retry must shed restored instructions before shortening the fresh result")
	}
	last := reqs[len(reqs)-1]
	assert.LessOrEqual(t, last.textBytes(), limit, "fixture: final provider request fits the scripted rejection threshold")
	assert.Zero(t, last.occurrences(skill.body), "the restored body must leave to satisfy the refusal")
}

// §10 — inspect only the exact synthetic result's linkage and top-level
// skill_part, not the archived payload. The member need not exist in Go yet.
type partCResultLink struct {
	Issuer    string          `json:"assistant_entry_id"`
	CallID    string          `json:"tool_call_id"`
	SkillPart json.RawMessage `json:"-"` // Filled from the top-level envelope only.
}

func partCLinkAt(t *testing.T, w *partCWorld, slot session.ModelSlot) partCResultLink {
	t.Helper()
	archive, err := session.NewArchiveDayStore(w.store.BaseDir(), w.provider.key)
	require.NoError(t, err)
	raw, _, err := archive.ReadAtRaw(slot.Addr)
	require.NoError(t, err, "fixture: read only the addressed result envelope")
	var envelope struct {
		Link      *partCResultLink `json:"tool_result_for"`
		SkillPart json.RawMessage  `json:"skill_part"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		t.Fatalf("fixture: cannot decode addressed result linkage (%T)", err)
	}
	require.NotNil(t, envelope.Link, "fixture: actual result envelope has issuer linkage")
	require.Equal(t, slot.Message.ToolCallID, envelope.Link.CallID)
	require.NotEmpty(t, envelope.Link.Issuer)
	envelope.Link.SkillPart = envelope.SkillPart
	return *envelope.Link
}

func partCAssertSkillPart(t *testing.T, link partCResultLink, name string, offset int, label string) {
	t.Helper()
	if !assert.NotEmpty(t, link.SkillPart, "%s: exact result envelope must contain top-level skill_part", label) {
		return
	}
	var part struct {
		Name   string `json:"name"`
		Offset *int   `json:"offset"`
	}
	if err := json.Unmarshal(link.SkillPart, &part); err != nil {
		t.Errorf("%s: skill_part must decode as a name and integer offset (%T)", label, err)
		return
	}
	assert.Equal(t, strings.ToLower(name), strings.ToLower(part.Name), "%s: skill_part names the loaded skill", label)
	if assert.NotNil(t, part.Offset, "%s: skill_part must encode the offset explicitly, including zero", label) {
		assert.Equal(t, offset, *part.Offset, "%s: skill_part stores the requested offset", label)
	}
}

func partCAssertNoSkillPart(t *testing.T, link partCResultLink, label string) {
	t.Helper()
	assert.Len(t, link.SkillPart, 0, "%s: exact result envelope must omit skill_part (not even null)", label)
}

// Restrict matching to the exact issuing provider round's newly saved places;
// the same ID in another answer is not even in this read.
func partCResultInRound(t *testing.T, w *partCWorld, before, after partCRequest, id, proof string) session.ModelSlot {
	t.Helper()
	from, end := before.window.State.Count, after.window.State.Count
	require.Greater(t, end, from, "fixture: the real provider round advanced the saved window")
	var result session.ModelSlot
	var issuers []session.ModelSlot
	hits := 0
	require.NoError(t, w.store.ReadModelSlots(t.Context(), w.provider.key, from, end-1, func(s session.ModelSlot, _ []byte) error {
		if s.Message.Role == "assistant" && slices.ContainsFunc(s.Message.ToolCalls, func(c providers.ToolCall) bool { return c.ID == id && c.Name == "Skill" }) {
			issuers = append(issuers, s)
		}
		if s.Message.Role == "tool" && s.Message.ToolCallID == id {
			result = s
			hits++
		}
		return nil
	}))
	require.Len(t, issuers, 1, "fixture: exact issuing round has one assistant for this call")
	require.Equal(t, 1, hits, "fixture: exact issuing round has one saved result for this call")
	require.Greater(t, result.Ordinal, issuers[0].Ordinal)
	require.True(t, strings.Contains(result.Message.Content, proof), "fixture: saved result in this round has the requested outcome (%s)", id)
	require.Equal(t, issuers[0].Addr.EntryID, partCLinkAt(t, w, result).Issuer, "fixture: disk binds the exact result to this assistant, not a match by ID alone")
	t.Logf("fixture: call=%s issuer_ordinal=%d result_ordinal=%d", id, issuers[0].Ordinal, result.Ordinal)
	return result
}

func partCNoFailedSkill(t *testing.T, r partCRequest, slot session.ModelSlot, name string, offset int) {
	t.Helper()
	assert.Zero(t, r.occurrences(slot.Message.Content), "failed call's exact result text must not return")
	block := strings.ToLower(r.earlier())
	assert.False(t, strings.Contains(block, name), "failed-only skill %s must not be named in Earlier", name)
	assert.False(t, partCInviteAt(block, offset), "failed-only offset %d must not receive reload guidance", offset)
	assert.False(t, strings.Contains(block, partCTooLong), "a failed-only load must not cause too-long advice")
}

func TestSkillRestorePartC2501FailedLoadsLeaveNoTextOrLine(t *testing.T) {
	known := partCSkill{"range-notebook", freshSkillBody("range-source", 1100, false)}
	// The stock archive pointer can quote the beginning of the unknown-tool
	// error, which itself names the slug. Make the invented slug long enough
	// that the stock 80-character snippet cannot contain the full name; a
	// separate skill recovery line naming it would still fail the assertion.
	unknown := partCSkill{"unfound-notebook-for-the-mica-and-cedar-swatch-archive", freshSkillBody("late-discovery-source", 1200, false)}
	const refusedAt, unknownAt = 2200, 0
	w := newPartCWorld(t, 95_000, 0, known)
	reqs := w.calls(t, "Try those two notebooks.", partCLoad("range-refusal", known.slug, refusedAt), partCLoad("unknown-skill", unknown.slug, unknownAt))
	refused := partCResultInRound(t, w, reqs[0], reqs[1], "range-refusal", "is past the end")
	missing := partCResultInRound(t, w, reqs[1], reqs[2], "unknown-skill", `"skill_not_found"`)
	nameAt := strings.Index(missing.Message.Content, unknown.slug)
	require.GreaterOrEqual(t, nameAt, 0, "fixture: the real not-found result identifies the requested name")
	require.Greater(t, nameAt+len(unknown.slug), 80, "fixture: the ordinary archive quote cannot fit the full name")
	partCAssertNoSkillPart(t, partCLinkAt(t, w, refused), "range refusal")
	partCAssertNoSkillPart(t, partCLinkAt(t, w, missing), "unknown name")
	// Both names are discoverable at selection time; discovery alone must
	// never make either of the historical failures a successful load.
	partCMountProject(t, w, unknown)
	_, found := w.inst.ContextBuilder.ResolveSkillFullForWorkspace(w.ws, known.slug)
	require.True(t, found, "fixture: the refused skill remains discovered")
	w.evictEarlierTurns(t)
	r := w.turn(t, "Check which notebook instructions were saved.", nil)[0]
	partCEvicted(t, r.window, refused)
	partCEvicted(t, r.window, missing)
	partCNoFailedSkill(t, r, refused, known.slug, refusedAt)
	partCNoFailedSkill(t, r, missing, unknown.slug, unknownAt)
}

func TestSkillRestorePartC2501FailedLoadDoesNotCount(t *testing.T) {
	t.Run("past-end-refusal", func(t *testing.T) { partCOneSuccessfulLaterLoad(t, false, false, false) })
	t.Run("unknown-then-discovered", func(t *testing.T) { partCOneSuccessfulLaterLoad(t, true, false, false) })
}

// Let a genuine failure and a genuine success at the same name/offset both
// leave one turn. The failure happens against a shorter source or an absent
// file, not via a mocked tool result, grant edit or disabled check.
func partCOneSuccessfulLaterLoad(t *testing.T, unknown, successFirst, duplicateID bool) {
	t.Helper()
	p := newPartCPaging(t, true)
	const offset = 22_000 // Within the long fixture's later page, past the short file.
	resolved, ok := p.inst.ContextBuilder.ResolveSkillFullForWorkspace(p.ws, p.skill.slug)
	require.True(t, ok)
	path := resolved.Path
	parked := filepath.Join(t.TempDir(), "held-synthetic-skill.md")
	projectSource := func(body string) []byte {
		return []byte(fmt.Sprintf("---\nname: %s\ndescription: Synthetic restoration fixture.\n---\n\n%s", p.skill.slug, body))
	}
	setSource := func(success bool) error {
		switch {
		case unknown && !success:
			return os.Rename(path, parked)
		case unknown:
			return os.Rename(parked, path)
		case success:
			return os.WriteFile(path, projectSource(p.skill.body), 0o600)
		default:
			return os.WriteFile(path, projectSource("The mica swatch belongs in the short notebook."), 0o600)
		}
	}
	if !successFirst {
		require.NoError(t, setSource(false))
	}
	failureID, successID := "same-offset-failure", "same-offset-success"
	if duplicateID {
		failureID = successID
	}
	bad := partCLoad(failureID, p.skill.slug, offset)
	good := partCLoad(successID, p.skill.slug, offset)
	first, second := bad, good
	if successFirst {
		first, second = good, bad
	}
	step := -1
	reqs := p.turn(t, p.input, func(r partCRequest) (*providers.LLMResponse, error) {
		step++
		switch step {
		case 0:
			return partCCall(r, first)
		case 1:
			if err := setSource(!successFirst); err != nil {
				return nil, fmt.Errorf("fixture: switch the synthetic page source: %w", err)
			}
			return partCCall(r, second)
		case 2:
			if successFirst {
				if err := setSource(true); err != nil {
					return nil, fmt.Errorf("fixture: return the long synthetic page source: %w", err)
				}
			}
			return partCCall(r, p.reads[0])
		case 3:
			return partCCall(r, p.reads[1])
		default:
			return partCStop()
		}
	})
	require.Len(t, reqs, 5, "fixture: two loads and two real pressure reads")
	failRound, goodRound := 0, 1
	if successFirst {
		failRound, goodRound = 1, 0
	}
	failureProof := "is past the end"
	if unknown {
		failureProof = `"skill_not_found"`
	}
	failed := partCResultInRound(t, p.partCWorld, reqs[failRound], reqs[failRound+1], failureID, failureProof)
	success := partCResultInRound(t, p.partCWorld, reqs[goodRound], reqs[goodRound+1], successID, partCLaterText)
	badLink, goodLink := partCLinkAt(t, p.partCWorld, failed), partCLinkAt(t, p.partCWorld, success)
	require.NotEqual(t, badLink.Issuer, goodLink.Issuer, "fixture: distinct issuing answers even when their call IDs match")
	r := reqs[4]
	partCEvicted(t, r.window, failed)
	partCEvicted(t, r.window, success)
	partCAssertNoSkillPart(t, badLink, "failed later-page occurrence")
	partCAssertSkillPart(t, goodLink, p.skill.slug, offset, "successful later-page occurrence")
	assert.Zero(t, r.occurrences(failed.Message.Content), "failed occurrence must not return as text")
	assert.Zero(t, r.occurrences(partCLaterText), "successful later page is advice, not replayed text")
	assert.True(t, partCInviteAt(r.earlier(), offset), "one successful same-name/offset load still invites reloading after the failed call")
	assert.False(t, strings.Contains(strings.ToLower(r.earlier()), partCTooLong), "the failed same-name/offset occurrence must not count as a second load")
}

func partCAppendFixtureSlot(t *testing.T, w *partCWorld, msg providers.Message, source string, issuer *session.ArchiveAddress) (session.ModelSlot, session.WindowView) {
	t.Helper()
	slot, view, err := w.store.AppendModelMessage(t.Context(), w.provider.key, session.ModelAppend{
		Message: msg, ViewMembership: session.ViewMembershipModel, Source: session.EntrySource{Kind: source},
		ToolResultFor: issuer, AgentID: w.inst.ID,
	})
	require.NoError(t, err, "fixture: persist checked synthetic model slot")
	return slot, view
}

func TestSkillRestorePartC2501LegacyResultWithoutAttestation(t *testing.T) {
	old := partCSkill{"legacy-notebook", freshSkillBody("legacy-not-published", 1250, false)}
	live := partCSkill{"current-notebook", freshSkillBody("real-live-positive", 1200, false)}
	w := newPartCWorld(t, 95_000, 0, old, live)
	requests := w.calls(t, "Load today's notebook.", partCLoad("legacy-live-control", live.slug, 0))
	modern := partCResultInRound(t, w, requests[0], requests[1], "legacy-live-control", live.body)

	// Use the checked legacy producer shape on this synthetic chat. This is
	// not an admitted result from the live tool, so it has no attestation;
	// nothing is stripped from, or rewritten in, a saved record.
	partCAppendFixtureSlot(t, w, providers.Message{Role: "user", Content: "Read the older notebook."}, "user", nil)
	call := partCLoad("legacy-old-result", old.slug, 0)
	issuer, _ := partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", ToolCalls: []providers.ToolCall{call}}, "agent", nil)
	legacy, _ := partCAppendFixtureSlot(t, w, providers.Message{Role: "tool", ToolCallID: call.ID, Content: old.body}, "tool", &issuer.Addr)
	partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", Content: "The old turn ended."}, "agent", nil)
	oldLink := partCLinkAt(t, w, legacy)
	require.Equal(t, issuer.Addr.EntryID, oldLink.Issuer)
	require.True(t, len(oldLink.SkillPart) == 0, "fixture: this checked legacy record actually lacks skill_part")
	w.evictEarlierTurns(t)
	saved := w.view(t).State
	w.close()
	reopened := openPartCWorld(t, w.home, w.cfg, w.provider.key)
	require.NotSame(t, w.store, reopened.store)
	require.Equal(t, saved, reopened.view(t).State, "fixture: reopened the same saved window")
	var reread session.ModelSlot
	require.NoError(t, reopened.store.ReadModelSlots(t.Context(), reopened.provider.key, legacy.Ordinal, legacy.Ordinal, func(s session.ModelSlot, _ []byte) error {
		reread = s
		return nil
	}))
	require.Equal(t, legacy.Addr, reread.Addr)
	require.True(t, reread.Message.Content == old.body, "fixture: legacy slot is readable at its exact original address")
	require.True(t, len(partCLinkAt(t, reopened, reread).SkillPart) == 0, "fixture: reopened old record still lacks skill_part")
	_, found := reopened.inst.ContextBuilder.ResolveSkillFullForWorkspace(reopened.ws, old.slug)
	require.True(t, found, "fixture: the old skill is still discoverable")
	r := reopened.turn(t, "Check the saved instructions after reopening.", nil)[0]
	partCEvicted(t, r.window, reread)
	partCEvicted(t, r.window, modern)
	assert.Zero(t, r.occurrences(old.body[:160]), "old unattested body must not return, even partially")
	assert.False(t, strings.Contains(strings.ToLower(r.earlier()), old.slug), "the old unattested skill must not be named")
	partCAssertSkillPart(t, partCLinkAt(t, reopened, modern), live.slug, 0, "live-load control after reopen")
	partCExactlyOnce(t, r, live.body)
}

func TestSkillRestorePartC2501RepeatedCallIDUsesExactResult(t *testing.T) {
	for _, successFirst := range []bool{false, true} {
		order := "failure-then-success"
		if successFirst {
			order = "success-then-failure"
		}
		t.Run(order+"/beginning", func(t *testing.T) { partCRepeatedBeginning(t, successFirst) })
		t.Run(order+"/later-count", func(t *testing.T) { partCOneSuccessfulLaterLoad(t, false, successFirst, true) })
	}
}

func partCRepeatedBeginning(t *testing.T, successFirst bool) {
	t.Helper()
	good := partCSkill{"success-notebook", freshSkillBody("repeated-id-original", 1500, false)}
	bad := partCSkill{"refused-notebook", freshSkillBody("repeated-id-refusal-source", 1000, false)}
	w := newPartCWorld(t, 95_000, 0, good, bad)
	const id, refusedAt = "repeat-this-id", 2500
	calls := []providers.ToolCall{partCLoad(id, bad.slug, refusedAt), partCLoad(id, good.slug, 0)}
	proofs := []string{"is past the end", good.body}
	if successFirst {
		calls[0], calls[1] = calls[1], calls[0]
		proofs[0], proofs[1] = proofs[1], proofs[0]
	}
	var slots [2]session.ModelSlot
	for i, call := range calls {
		r := w.calls(t, "Try a notebook in this answer.", call)
		slots[i] = partCResultInRound(t, w, r[0], r[1], id, proofs[i])
	}
	require.Less(t, slots[0].Ordinal, slots[1].Ordinal, "fixture: distinct ordered occurrences were both saved")
	require.NotEqual(t, partCLinkAt(t, w, slots[0]).Issuer, partCLinkAt(t, w, slots[1]).Issuer)
	failed, passed := slots[0], slots[1]
	if successFirst {
		failed, passed = passed, failed
	}
	w.evictEarlierTurns(t)
	r := w.turn(t, "Check the instructions from those two answers.", nil)[0]
	partCEvicted(t, r.window, failed)
	partCEvicted(t, r.window, passed)
	partCAssertNoSkillPart(t, partCLinkAt(t, w, failed), "failed collision")
	partCAssertSkillPart(t, partCLinkAt(t, w, passed), good.slug, 0, "successful collision")
	partCNoFailedSkill(t, r, failed, bad.slug, refusedAt)
	partCExactlyOnce(t, r, good.body)
}

func TestSkillRestorePartC2501NewestThousandEvictedPlaces(t *testing.T) {
	sk := [2]partCSkill{
		{"mica-notebook", freshSkillBody("boundary-mica", 1900, false)},
		{"cedar-notebook", freshSkillBody("boundary-cedar", 1900, false)},
	}
	w := newPartCWorld(t, 95_000, 0, sk[:]...)
	const a, b = "boundary-a", "boundary-b"
	step := 0
	reqs := w.turn(t, "Load both notebooks in one answer.", func(r partCRequest) (*providers.LLMResponse, error) {
		step++
		if step != 1 {
			return partCStop()
		}
		resp, err := partCCall(r, partCLoad(a, sk[0].slug, 0))
		if err != nil {
			return nil, err
		}
		resp.ToolCalls = append(resp.ToolCalls, partCLoad(b, sk[1].slug, 0))
		return resp, nil
	})
	require.Len(t, reqs, 2)
	slots := [2]session.ModelSlot{
		partCResultInRound(t, w, reqs[0], reqs[1], a, sk[0].body),
		partCResultInRound(t, w, reqs[0], reqs[1], b, sk[1].body),
	}
	if slots[0].Ordinal > slots[1].Ordinal {
		slots[0], slots[1] = slots[1], slots[0]
		sk[0], sk[1] = sk[1], sk[0]
	}
	require.Equal(t, slots[0].Ordinal+1, slots[1].Ordinal, "fixture: candidate results occupy adjacent places")
	for i, s := range sk {
		_, found := w.inst.ContextBuilder.ResolveSkillFullForWorkspace(w.ws, s.slug)
		require.True(t, found, "fixture: both names remain discoverable")
		partCAssertSkillPart(t, partCLinkAt(t, w, slots[i]), s.slug, 0, "boundary candidate "+s.slug)
	}
	require.Greater(t, min(partCAggregate, agentContextBudget(w.inst)/4), (len(sk[0].body)+len(sk[1].body))*2/5,
		"fixture: admitting both restores would fit under the token caps")
	const places = 1000
	bound := slots[1].Ordinal + places
	partCFillToEvictionBoundary(t, w, bound)
	r := w.turn(t, "Check the saved notebook instructions beyond the long history.", nil)[0]
	require.Zero(t, r.window.State.ClearFloor, "fixture: no clear moved the lower boundary")
	require.Empty(t, r.window.Excluded, "fixture: no rollback or exclusion can mask the limit")
	require.Empty(t, r.window.ExpiryNote, "fixture: neither candidate expired")
	require.Equal(t, bound, r.window.State.Skip, "fixture: provider sees the exact saved eviction boundary")
	for i, slot := range slots {
		partCEvicted(t, r.window, slot)
		require.Equal(t, places+1-i, r.window.State.Skip-slot.Ordinal, "fixture: exact distance measured in saved places")
		_ = partCLinkAt(t, w, slot) // Still readable at its original address, including the 1,001st place.
		t.Logf("fixture: candidate=%s ordinal=%d Skip=%d places_back=%d", sk[i].slug, slot.Ordinal, r.window.State.Skip, r.window.State.Skip-slot.Ordinal)
	}
	partCExactlyOnce(t, r, sk[1].body)
	assert.Zero(t, r.occurrences(sk[0].body[:160]), "the 1,001st place must not restore even a prefix")
	assert.False(t, strings.Contains(strings.ToLower(r.earlier()), sk[0].slug), "the 1,001st place must not even be named")
}

// Low-cost durable filler, no per-place model calls. Publish the cursor in
// small steps so the production store only loads a small live window during
// setup; the last checkpoint makes the exact boundary the reader will see.
func partCFillToEvictionBoundary(t *testing.T, w *partCWorld, bound int) {
	t.Helper()
	view := w.view(t)
	start := view.State.Count
	require.Less(t, start, bound)
	for view.State.Count < bound {
		_, view = partCAppendFixtureSlot(t, w, providers.Message{Role: "assistant", Content: "Filler."}, "agent", nil)
		if view.State.Count%32 == 0 || view.State.Count == bound {
			before := view.State
			after := before.Clone()
			after.Skip = before.Count
			require.NoError(t, w.store.CommitWindow(t.Context(), w.provider.key, before, after), "fixture: commit real eviction cursor")
		}
	}
	t.Logf("fixture: committed %d low-cost filler slots without provider calls", bound-start)
}

func TestSkillRestorePartC2501SkillPartSurvivesReopen(t *testing.T) {
	s := partCSkill{partCSlug, freshSkillBody("succeeded-restart", 1500, false)}
	w := newPartCWorld(t, 95_000, 0, s)
	const id = "succeeded-restart-load"
	reqs := w.calls(t, "Load the notebook before reopening.", partCLoad(id, s.slug, 0))
	slot := partCResultInRound(t, w, reqs[0], reqs[1], id, s.body)
	before := partCLinkAt(t, w, slot)
	partCAssertSkillPart(t, before, s.slug, 0, "successful live result before close")
	w.evictEarlierTurns(t)
	w.close()
	reopened := openPartCWorld(t, w.home, w.cfg, w.provider.key)
	require.NotSame(t, w.store, reopened.store)
	var saved session.ModelSlot
	require.NoError(t, reopened.store.ReadModelSlots(t.Context(), reopened.provider.key, slot.Ordinal, slot.Ordinal, func(s session.ModelSlot, _ []byte) error {
		saved = s
		return nil
	}))
	require.Equal(t, slot.Addr, saved.Addr, "fixture: exact ordinal still resolves to its original address")
	after := partCLinkAt(t, reopened, saved)
	require.Equal(t, before.Issuer, after.Issuer)
	require.Equal(t, before.CallID, after.CallID)
	partCAssertSkillPart(t, after, s.slug, 0, "same successful result after reopen")
	assert.True(t, string(before.SkillPart) == string(after.SkillPart), "reopen must preserve the same raw skill_part")
	r := reopened.turn(t, "Which notebook instructions still apply?", nil)[0]
	partCEvicted(t, r.window, saved)
	partCExactlyOnce(t, r, s.body)
}

// §10 row 6l: search and the empty terminal page are successful calls, but
// only the nonempty by-name page returns any of the skill's instructions.
func TestSkillRestorePartC2501OnlyInstructionPagesSaveSkillPart(t *testing.T) {
	const prefix = "Mica: "
	const instructions = "File the cedar swatch under the blue divider."
	const endNotice = "End of skill."
	s := partCSkill{"mica-terminal-notebook", prefix + instructions}
	w := newPartCWorld(t, 95_000, 0)
	partCMountProject(t, w, s)
	const searchID, endID, pageID = "part-search", "part-terminal", "part-instructions"
	// The source is ASCII: its byte length gives the exact terminal character
	// offset, and the shorter prefix length leaves a nonempty last page.
	const terminalOffset, pageOffset = len(prefix + instructions), len(prefix)
	reqs := w.calls(t, "Find and read the mica notebook.",
		scriptedToolCall(searchID, "Skill", fmt.Sprintf(`{"query":%q}`, s.slug)),
		partCLoad(endID, s.slug, terminalOffset),
		partCLoad(pageID, s.slug, pageOffset))

	search := partCResultInRound(t, w, reqs[0], reqs[1], searchID, `"matches"`)
	type match struct {
		Name string `json:"name"`
	}
	var catalogue struct {
		Matches []match `json:"matches"`
	}
	// Skill search frames its catalogue JSON after a human-readable line.
	_, catalogueJSON, found := strings.Cut(search.Message.Content, "\n")
	require.True(t, found, "fixture: search returned a catalogue after the opening line")
	require.NoError(t, json.Unmarshal([]byte(catalogueJSON), &catalogue), "fixture: real search returned catalogue JSON")
	require.True(t, slices.ContainsFunc(catalogue.Matches, func(m match) bool { return m.Name == s.slug }), "fixture: search found the invented notebook")
	terminal := partCResultInRound(t, w, reqs[1], reqs[2], endID, endNotice)
	require.Equal(t, endNotice, terminal.Message.Content, "fixture: terminal result has no instructions or framing beyond the notice")
	page := partCResultInRound(t, w, reqs[2], reqs[3], pageID, instructions)
	require.Less(t, search.Ordinal, terminal.Ordinal)
	require.Less(t, terminal.Ordinal, page.Ordinal)
	t.Logf("fixture: terminal-only offset=%d, nonempty by-name offset=%d", terminalOffset, pageOffset)
	partCAssertNoSkillPart(t, partCLinkAt(t, w, search), "catalogue search")
	partCAssertNoSkillPart(t, partCLinkAt(t, w, terminal), "terminal-only page")
	link := partCLinkAt(t, w, page)
	if len(link.SkillPart) == 0 {
		t.Fatal("BLOCKED: nonempty by-name page has no top-level skill_part — required by #2501 Part C §10 row 6l")
	}
	partCAssertSkillPart(t, link, s.slug, pageOffset, "nonempty by-name page")
}

// §10 row 6m: use the real addressed reader to decode newline-framed JSON
// into ArchiveRecord, then call its real validation with the typed result.
func TestSkillRestorePartC2501ArchiveRejectsSkillPartOnNonToolResult(t *testing.T) {
	const archiveID, partition, entryID = "part-c-validator", "2026-01-01", "section10-assistant"
	const message = `{"id":"` + entryID + `","role":"assistant","view_membership":"model","timestamp":"2026-01-01T00:00:00Z","agent_id":"fixture","source":{"kind":"agent"},"model_message":{"role":"assistant","content":"The swatch is blue."}`
	const control = message + "}\n"
	const withPart = message + `,"skill_part":{"name":"mica-terminal-notebook","offset":0}}` + "\n"
	base := t.TempDir()
	dir := filepath.Join(base, archiveID)
	require.NoError(t, os.Mkdir(dir, 0o700))
	// Write the two specimens in a fresh synthetic rolled partition so the
	// write-side validator cannot prevent the reader from seeing the second.
	require.NoError(t, os.WriteFile(filepath.Join(dir, partition+".jsonl"), []byte(control+withPart), 0o600))
	archive, err := session.NewArchiveDayStore(base, archiveID)
	require.NoError(t, err)
	addr := session.ArchiveAddress{PartitionKey: partition, EntryID: entryID}
	valid, err := archive.ReadAt(addr)
	require.NoError(t, err, "fixture: production reader decodes the control")
	require.NotNil(t, valid.ModelMessage)
	require.Equal(t, "assistant", valid.ModelMessage.Role)
	require.NoError(t, valid.Validate(), "control: the otherwise identical assistant message without skill_part validates")
	addr.ByteOffset = int64(len(control))
	invalid, err := archive.ReadAt(addr)
	require.NoError(t, err, "fixture: production reader decodes the field-bearing specimen")
	require.Equal(t, valid.ModelMessage, invalid.ModelMessage, "fixture: both records contain the same non-tool model message")
	if invalid.Validate() == nil {
		t.Fatal("BLOCKED: ArchiveRecord.Validate accepts top-level skill_part on a non-tool-result message — required by #2501 Part C §10 row 6m")
	}
	partCAssertToolSkillPartValues(t)
}

// §10 step 3: on a tool result, an empty name and a negative offset are refused
// as well. The control differs only in those two values, so it proves that the
// value, not the record around it, is what gets refused.
func partCAssertToolSkillPartValues(t *testing.T) {
	t.Helper()
	const result = `{"id":"section10-result","role":"tool","view_membership":"model","timestamp":"2026-01-01T00:00:00Z",` +
		`"agent_id":"fixture","source":{"kind":"agent"},` +
		`"model_message":{"role":"tool","content":"The swatch is blue.","tool_call_id":"swatch-call"},` +
		`"tool_result_for":{"assistant_entry_id":"section10-assistant","tool_call_id":"swatch-call"},"skill_part":`
	validate := func(part string) error {
		var record session.ArchiveRecord
		require.NoError(t, json.Unmarshal([]byte(result+part+"}"), &record), "fixture: specimen decodes")
		return record.Validate()
	}
	require.NoError(t, validate(`{"name":"mica-terminal-notebook","offset":0}`), "control: a named part at offset 0 validates")
	// The wording is the product's; the decision only requires the refusal.
	const refusal = "skill_part needs a name and a nonnegative offset"
	assert.ErrorContains(t, validate(`{"name":"","offset":0}`), refusal, "an empty skill name must be refused")
	assert.ErrorContains(t, validate(`{"name":"mica-terminal-notebook","offset":-1}`), refusal, "a negative offset must be refused")
}

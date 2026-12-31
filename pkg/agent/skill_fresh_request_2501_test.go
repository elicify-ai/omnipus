//go:build goolm && stdjson

package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

// Only the provider is scripted. Tool calls, skill
// grants, filesystem reads, archive admission and request cleanup are real.
const (
	freshSkillName  = "request-fixture"
	freshSkillID    = "load-fixture"
	freshSkillModel = "scripted-fresh-skill"
	freshSkillReadA = "read-a"
	freshSkillReadB = "read-b"
)

type freshSkillRequest struct {
	messages []providers.Message
	defs     []providers.ToolDefinition
	model    string
}

type freshSkillProvider struct {
	mu       sync.Mutex
	replies  [][]providers.ToolCall
	requests []freshSkillRequest
}

func (*freshSkillProvider) GetDefaultModel() string { return freshSkillModel }

func (p *freshSkillProvider) Chat(_ context.Context, msgs []providers.Message, defs []providers.ToolDefinition, model string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	// Take a snapshot, not a reference to messages the loop may subsequently
	// reproject. Keep the native fields, including request-only note metadata.
	snapshot := freshSkillRequest{slices.Clone(msgs), slices.Clone(defs), model}
	for i := range snapshot.messages {
		m := &snapshot.messages[i]
		m.ToolCalls = slices.Clone(m.ToolCalls)
		for j := range m.ToolCalls {
			if f := m.ToolCalls[j].Function; f != nil {
				functionCopy := *f
				m.ToolCalls[j].Function = &functionCopy
			}
		}
	}
	p.requests = append(p.requests, snapshot)
	if len(p.replies) != 0 {
		calls := p.replies[0]
		p.replies = p.replies[1:]
		return &providers.LLMResponse{ToolCalls: calls, FinishReason: "tool_calls"}, nil
	}
	return &providers.LLMResponse{Content: "fixture turn complete", FinishReason: "stop"}, nil
}

type freshSkillWorld struct {
	loop      *AgentLoop
	inst      *AgentInstance
	provider  *freshSkillProvider
	home      string
	workspace string
}

func newFreshSkillWorld(t *testing.T, window int, body string, keepDefaultTools bool) freshSkillWorld {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	dir := filepath.Join(home, "skills", freshSkillName)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	frontmatter := fmt.Sprintf("---\nname: %s\ndescription: Fixture for checking the model request.\n---\n\n", freshSkillName)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(frontmatter+body+"\n"), 0o600))

	cfg := config.DefaultConfig()
	agentHome := filepath.Join(home, "agents", "mia")
	require.NoError(t, os.MkdirAll(agentHome, 0o700))
	cfg.Agents.Defaults.Home = filepath.Dir(agentHome)
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: freshSkillModel}
	cfg.Agents.Defaults.MaxTokens = 1024
	cfg.Agents.Defaults.MaxToolIterations = 5
	cfg.Agents.List = []config.AgentConfig{persistSkillGrantFixture(t, home, config.AgentConfig{
		ID: "mia", Home: agentHome, Skills: []string{freshSkillName}, ContextWindowOverride: &window,
	})}
	if !keepDefaultTools {
		// A workspace note sets the pressure in these rows. Keep the two
		// real tools under test and exclude unrelated tool definitions.
		for name := range cfg.Sandbox.ToolPolicies {
			cfg.Sandbox.ToolPolicies[name] = "deny"
		}
	}
	cfg.Sandbox.ToolPolicies["Skill"] = "allow"
	cfg.Sandbox.ToolPolicies["read_file"] = "allow"
	p := &freshSkillProvider{}
	al := mustNewAgentLoop(t, cfg, bus.NewMessageBus(), p)
	t.Cleanup(al.Close)
	inst, exists := al.registry.GetAgent("mia")
	require.True(t, exists, "fixture agent is registered")
	ws, err := workspace.ResolveDefaultID(home)
	require.NoError(t, err, "fixture workspace is registered")
	return freshSkillWorld{al, inst, p, home, ws}
}

func (w freshSkillWorld) turn(t *testing.T, key, text string, replies ...[]providers.ToolCall) []freshSkillRequest {
	t.Helper()
	w.provider.mu.Lock()
	before := len(w.provider.requests)
	w.provider.replies = replies
	w.provider.mu.Unlock()
	resp, err := w.loop.runAgentLoop(context.Background(), w.inst, processOptions{
		SessionKey: key, Channel: "cli", ChatID: "direct", WorkspaceID: w.workspace,
		UserMessage: text, DefaultResponse: defaultResponse, SendResponse: false,
	})
	require.NoError(t, err, "real turn must finish")
	require.Equal(t, "fixture turn complete", resp, "scripted final reply must travel through the turn")
	w.provider.mu.Lock()
	defer w.provider.mu.Unlock()
	got := w.provider.requests[before:]
	require.Len(t, got, len(replies)+1, "each scripted answer must get exactly one following request")
	for _, req := range got {
		require.Equal(t, freshSkillModel, req.model)
	}
	for i, calls := range replies {
		for _, call := range calls {
			require.True(t, slices.ContainsFunc(got[i].defs, func(d providers.ToolDefinition) bool {
				return d.Function.Name == call.Name
			}), "fixture: %s must have been offered in request %d", call.Name, i+1)
		}
	}
	return got
}

type freshSkillTokens struct{ tools, notes, chat, results, total int }

func (r freshSkillRequest) tokens() freshSkillTokens {
	// The provider receives one merged system message. Restore the two kinds
	// of request-only system notes this fixture can carry so the production
	// estimator charges them instead of treating them as pinned prompt text.
	msgs := slices.Clone(r.messages)
	if len(msgs) != 0 && msgs[0].Role == "system" {
		for _, part := range msgs[0].SystemParts {
			if strings.HasPrefix(part.Text, "# Workspace Instructions\n\n") || strings.HasPrefix(part.Text, "[context notice: ") {
				msgs = append(msgs, providers.Message{Role: "system", Content: part.Text})
			}
		}
	}
	n := freshSkillTokens{tools: estimateToolDefsTokens(r.defs), total: requestTokens(msgs, r.defs)}
	for i, m := range msgs {
		switch {
		case i == 0 && m.Role == "system": // The budget already excludes the pinned prompt.
		case m.Role == "system" || m.Volatile:
			n.notes += estimateMessageTokens(m)
		case m.Role == "tool":
			n.results += estimateMessageTokens(m)
		default:
			n.chat += estimateMessageTokens(m)
		}
	}
	return n
}

func requireFreshSkillRequestFits(t *testing.T, budget int, used freshSkillTokens) {
	t.Helper()
	t.Logf("next request: total_tokens=%d budget=%d tools=%d notes=%d chat=%d results=%d",
		used.total, budget, used.tools, used.notes, used.chat, used.results)
	require.Equal(t, used.total, used.tools+used.notes+used.chat+used.results, "the breakdown must account for the whole estimated request")
	require.LessOrEqual(t, used.total, budget, "the next model request must fit its input budget")
}

func freshSkillCall(t *testing.T, id, name string, args map[string]any) providers.ToolCall {
	t.Helper()
	raw, err := json.Marshal(args)
	require.NoError(t, err)
	return scriptedToolCall(id, name, string(raw))
}

func freshSkillBody(label string, size int, unicodeText bool) string {
	start, end := "BEGIN-"+label+"\n", "\nEND-"+label
	middle := "\nMIDDLE-" + label + ": follow the exact instructions.\n"
	pattern := "Use the violet notebook to record the next step.\n"
	if unicodeText {
		pattern = "Écoutez — «café» 🧭 漢字 🙂; use the violet notebook.\n"
	}
	pad := size - len(start) - len(end) - len(middle)
	filler := []rune(strings.Repeat(pattern, pad/utf8.RuneCountInString(pattern)+1))
	return start + string(filler[:pad/2]) + middle + string(filler[:pad-pad/2]) + end
}

func freshSkillResult(t *testing.T, messages []providers.Message, callID string) providers.Message {
	t.Helper()
	var results []providers.Message
	for _, m := range messages {
		if m.Role == "tool" && m.ToolCallID == callID {
			results = append(results, m)
		}
	}
	require.Len(t, results, 1, "one tool result for %s", callID)
	return results[0]
}

// Log original characters, not recall notices, activation metadata or file headers.
// The release retains source at either end; matching the fixture from those ends
// counts the surviving text without assuming a particular recall-marker format.
func freshSkillRetention(t *testing.T, label, got, source string) (whole bool, retained int) {
	t.Helper()
	whole = strings.Contains(got, source)
	want := []rune(source)
	if whole {
		retained = len(want)
	} else {
		top, bottom := got, got
		// A release recall mark occupies its own line, bracketed by two
		// added newlines. Exclude those as well as the mark from the count.
		for line := range strings.SplitSeq(got, "\n") {
			if strings.HasPrefix(line, "{") && strings.Contains(line, `"error":"tool_result_recall_mark"`) {
				if left, right, ok := strings.Cut(got, "\n"+line+"\n"); ok {
					top, bottom = left, right
				}
				break
			}
		}
		startLabel := source[:strings.IndexByte(source, '\n')]
		if start := strings.Index(top, startLabel); start >= 0 {
			for _, c := range top[start:] {
				if retained == len(want) || c != want[retained] {
					break
				}
				retained++
			}
		}
		endLabel := source[strings.LastIndexByte(source, '\n')+1:]
		if end := strings.LastIndex(bottom, endLabel); end >= 0 {
			tail := []rune(bottom[:end+len(endLabel)])
			suffix := 0
			for suffix < min(len(tail), len(want)-retained) && tail[len(tail)-1-suffix] == want[len(want)-1-suffix] {
				suffix++
			}
			retained += suffix
		}
	}
	t.Logf("%s: original_chars=%d/%d (%.2f%%) result_chars=%d whole=%t middle_present=%t",
		label, retained, len(want), 100*float64(retained)/float64(len(want)), utf8.RuneCountInString(got), whole,
		strings.Contains(got, "MIDDLE-"+label+": follow the exact instructions."))
	return whole, retained
}

// Verify successful execution separately from request delivery. The archived
// body is not the oracle: check it against the prepared source, too.
func (w freshSkillWorld) archiveResults(t *testing.T, key string, bodies map[string]string) map[string]int {
	t.Helper()
	store, ok := w.inst.Sessions.(*session.UnifiedStore)
	require.True(t, ok, "fixture uses the real session archive")
	archive, err := store.ReadArchive(context.Background(), key)
	require.NoError(t, err)
	msgs := make([]providers.Message, 0, len(archive))
	for _, entry := range archive {
		msgs = append(msgs, entry.Message)
	}
	tokens := make(map[string]int, len(bodies))
	for _, id := range []string{freshSkillID, freshSkillReadA, freshSkillReadB} {
		if body, want := bodies[id]; want {
			m := freshSkillResult(t, msgs, id)
			require.True(t, strings.Contains(m.Content, body), "fixture: %s did not archive its exact source (result starts %.180q)", id, m.Content)
			tokens[id] = estimateMessageTokens(m)
			t.Logf("tool execution verified: %s archived all %d source characters; full tool message tokens=%d", id, utf8.RuneCountInString(body), tokens[id])
		}
	}
	return tokens
}

func TestFreshSkillFitsAfterFullChatCleanup(t *testing.T) {
	for _, percent := range []int{85, 70} {
		t.Run(fmt.Sprintf("tools-and-notes-%d-percent", percent), func(t *testing.T) {
			body := freshSkillBody("skill", 10_000, false)
			// Use the same window for both rows: the skill is small enough to
			// fit below 80% at 70% occupancy after old chat leaves, but adding
			// it before cleanup still takes a 97%-full request over budget.
			w := newFreshSkillWorld(t, 65_000, body, false)
			budget := agentContextBudget(w.inst)
			baseline := w.turn(t, "fresh-skill-calibration", "Calibrate the request surface.")[0].tokens()
			// Fill with a real workspace note; never stub out tool definitions or
			// the token counter. Leave 3% slack before the skill executes.
			target := budget * percent / 100
			noteTokens := target - baseline.tools - baseline.notes
			require.Positive(t, noteTokens, "fixture: tool definitions leave room for the note")
			note := strings.Repeat("n", noteTokens*5/2)
			require.NoError(t, workspace.WriteInstructions(w.home, w.workspace, note))
			const key, user = "fresh-skill-full-chat", "Load the assigned skill now."
			store, ok := w.inst.Sessions.(session.ContextWindowStore)
			require.True(t, ok)
			prior := "PRIOR-TURN " + strings.Repeat("h", (budget*97/100-target)*5/2)
			for _, m := range []providers.Message{{Role: "user", Content: prior}, {Role: "assistant", Content: "Earlier turn complete."}} {
				producer := windowProducerUser
				if m.Role == "assistant" {
					producer = windowProducerAssistant
				}
				_, _, err := store.AppendModelMessage(context.Background(), key, producer.modelAppend(m, w.inst.ID))
				require.NoError(t, err)
			}
			call := freshSkillCall(t, freshSkillID, "Skill", map[string]any{"name": freshSkillName})
			reqs := w.turn(t, key, user, []providers.ToolCall{call})
			initial, next := reqs[0].tokens(), reqs[1].tokens()
			skillTokens := w.archiveResults(t, key, map[string]string{freshSkillID: body})[freshSkillID]
			t.Logf("budget=%d first_tools=%d first_notes=%d first_chat=%d first_total=%d tools_and_notes=%.2f%% full_skill_result_tokens=%d next_tools=%d next_notes=%d next_chat=%d next_skill_result_tokens=%d",
				budget, initial.tools, initial.notes, initial.chat, initial.total,
				100*float64(initial.tools+initial.notes)/float64(budget), skillTokens, next.tools, next.notes, next.chat, next.results)
			require.True(t, slices.ContainsFunc(reqs[0].messages, func(m providers.Message) bool { return m.Content == prior }), "fixture: the full old chat turn reached the initial request")
			require.InDelta(t, percent, 100*float64(initial.tools+initial.notes)/float64(budget), 1, "fixture: tools and notes are within one point of the specified load")
			firstTotal := initial.total
			require.GreaterOrEqual(t, firstTotal, budget*96/100, "fixture: chat fills the request before loading the skill")
			require.LessOrEqual(t, firstTotal, budget, "fixture: the first request fits")
			require.Greater(t, firstTotal+skillTokens, budget, "fixture: adding the skill to the full chat triggers cleanup")
			withoutOldChat := initial.tools + initial.notes + estimateMessageTokens(providers.Message{Role: "user", Content: user}) + skillTokens
			require.Less(t, withoutOldChat, budget, "fixture: after discarding old chat, the skill itself fits")
			if percent == 70 {
				require.Less(t, withoutOldChat, budget*80/100,
					"fixture: the whole result has room below the old cleanup target once old chat leaves")
			}
			got := freshSkillResult(t, reqs[1].messages, freshSkillID)
			whole, kept := freshSkillRetention(t, "skill", got.Content, body)
			requireFreshSkillRequestFits(t, budget, next)
			require.True(t, whole, "the next model request must contain the skill word for word; retained %d/10000 source characters", kept)
		})
	}
}

func TestFreshSkillIsSentWholeWhenToolsExceedBudget(t *testing.T) {
	const key = "fresh-skill-oversized-tools"
	body := freshSkillBody("skill", 10_000, false)
	// A small model window and the normal tool list create pressure without
	// a large chat or workspace note. The tools are real and stay available.
	w := newFreshSkillWorld(t, 42_000, body, true)
	call := freshSkillCall(t, freshSkillID, "Skill", map[string]any{"name": freshSkillName})
	reqs := w.turn(t, key, "Load the assigned skill now.", []providers.ToolCall{call})
	budget := agentContextBudget(w.inst)
	first, next := reqs[0].tokens(), reqs[1].tokens()
	t.Logf("budget=%d first_tools=%d next_tools=%d next_notes=%d next_chat=%d next_results=%d next_total=%d",
		budget, first.tools, next.tools, next.notes, next.chat, next.results, next.total)
	require.Greater(t, first.tools, budget, "the initial request must exceed budget from tool definitions alone")
	require.Greater(t, next.tools, budget, "the next request must still be over budget from tool definitions alone")
	w.archiveResults(t, key, map[string]string{freshSkillID: body})
	got := freshSkillResult(t, reqs[1].messages, freshSkillID)
	whole, kept := freshSkillRetention(t, "skill", got.Content, body)
	require.True(t, whole, "when tools alone exceed the budget, send the next request with the skill word for word; retained %d/10000 source characters", kept)
}

func TestFreshSkillFitsAlongsideShortenedReads(t *testing.T) {
	for slot, order := range []string{"skill-first", "skill-middle", "skill-last"} {
		t.Run(order, func(t *testing.T) {
			body := freshSkillBody("skill", 10_000, false)
			w := newFreshSkillWorld(t, 62_000, body, false)
			root := workspace.WorkDir(w.home, w.workspace)
			require.NoError(t, os.MkdirAll(root, 0o700))
			skill := freshSkillCall(t, freshSkillID, "Skill", map[string]any{"name": freshSkillName})
			bodies := map[string]string{freshSkillID: body}
			var calls []providers.ToolCall
			for _, id := range []string{freshSkillReadA, freshSkillReadB} {
				const size = 64_000 // ASCII so file bytes equal characters.
				path := filepath.Join(root, id+".txt")
				bodies[id] = freshSkillBody(id, size, false)
				require.NoError(t, os.WriteFile(path, []byte(bodies[id]), 0o600))
				calls = append(calls, freshSkillCall(t, id, "read_file", map[string]any{"path": path, "length": size}))
			}
			calls = slices.Insert(calls, slot, skill)
			const key = "fresh-skill-with-two-reads"
			// Leave enough room after the real batch admission cap for any
			// pair of calls to fit, but not all three. This makes cleanup see
			// the whole group regardless of call order, not just the first read.
			require.NoError(t, workspace.WriteInstructions(w.home, w.workspace, strings.Repeat("n", 22_500)))
			user := "Load the skill and read both files.\n" + strings.Repeat("q", 50_000)
			reqs := w.turn(t, key, user, calls)
			first, next := reqs[0].tokens(), reqs[1].tokens()
			budget := agentContextBudget(w.inst)
			readCap := capPolicyFor(w.loop.GetConfig().Context, budget).effectiveCap(surfaceBuiltinSuccess, len(calls))
			t.Logf("budget=%d first_tools=%d first_notes=%d first_chat=%d admitted_read_envelope_chars=%d next_result_tokens=%d call_order=%s,%s,%s",
				budget, first.tools, first.notes, first.chat, readCap, next.results, calls[0].Name, calls[1].Name, calls[2].Name)
			base := first.total
			readTokens := estimateMessageTokens(providers.Message{Role: "tool", Content: strings.Repeat("a", readCap), ToolCallID: freshSkillReadA})
			skillTokens := estimateMessageTokens(providers.Message{Role: "tool", Content: body, ToolCallID: freshSkillID})
			require.Less(t, base+2*readTokens, budget, "fixture: the largest pair of admitted results fits before the whole group is present")
			require.Greater(t, base+2*readTokens+skillTokens, budget, "fixture: all three admitted results together trigger cleanup")
			w.archiveResults(t, key, bodies)
			var whollyRetained bool
			var skillKept int
			for _, id := range []string{freshSkillID, freshSkillReadA, freshSkillReadB} {
				result := freshSkillResult(t, reqs[1].messages, id)
				label := id
				if id == freshSkillID {
					label = "skill"
				}
				whole, kept := freshSkillRetention(t, label, result.Content, bodies[id])
				if id == freshSkillID {
					whollyRetained, skillKept = whole, kept
				} else if whole || kept >= 64_000 {
					t.Errorf("%s must make space for the skill; retained %d/64000 source characters", id, kept)
				}
			}
			requireFreshSkillRequestFits(t, budget, next)
			require.True(t, whollyRetained, "the skill must stay whole when reads are shortened regardless of call order; retained %d/10000 source characters", skillKept)
		})
	}
}

func TestLongSkillFirstRequestNamesNextOffset(t *testing.T) {
	body := freshSkillBody("skill", 150_000, true)
	require.Equal(t, 150_000, utf8.RuneCountInString(body))
	w := newFreshSkillWorld(t, 256_000, body, false) // Empty chat and enough room to isolate the per-result cut.
	call := freshSkillCall(t, freshSkillID, "Skill", map[string]any{"name": freshSkillName})
	// Ask for a later character position even when
	// the first request does not advertise a continuation.
	const laterID = "load-fixture-with-offset"
	later := freshSkillCall(t, laterID, "Skill", map[string]any{"name": freshSkillName, "offset": 62_000})
	reqs := w.turn(t, "fresh-long-skill", "Load the assigned skill now.", []providers.ToolCall{call}, []providers.ToolCall{later})
	m := freshSkillResult(t, reqs[1].messages, freshSkillID)
	offsetResult := freshSkillResult(t, reqs[2].messages, laterID)
	t.Logf("offset=62000 provider_result_chars=%d repeats_source_start=%t first_result_starts=%.72q offset_result_starts=%.72q",
		utf8.RuneCountInString(offsetResult.Content), strings.Contains(offsetResult.Content, "BEGIN-skill"), m.Content, offsetResult.Content)
	n := reqs[1].tokens()
	t.Logf("budget=%d tools=%d notes=%d chat=%d next_skill_result_tokens=%d", agentContextBudget(w.inst), n.tools, n.notes, n.chat, n.results)
	_, kept := freshSkillRetention(t, "skill", m.Content, body)
	require.Positive(t, kept, "fixture: the real Skill call delivered source text (result starts %.180q)", m.Content)
	require.True(t, utf8.ValidString(m.Content), "provider request contains valid UTF-8")
	// The first part must carry the same notice at both ends. Do not pin the
	// implementation's envelope size or how much room it leaves for the body.
	notice := regexp.MustCompile(`Part of this skill: characters 0 to ([0-9]+) of 150000\. Read the rest before you start: Skill with name "request-fixture" and offset ([1-9][0-9]*)\.`)
	notices := notice.FindAllStringSubmatchIndex(m.Content, -1)
	if len(notices) != 2 {
		t.Fatalf("The first model request must advertise the next character offset at both ends; found %d notices; retained %d/150000 source characters", len(notices), kept)
	}
	top, bottom := notices[0], notices[1]
	require.Equal(t, m.Content[top[0]:top[1]], m.Content[bottom[0]:bottom[1]], "top and bottom must name the same continuation")
	next, err := strconv.Atoi(m.Content[top[4]:top[5]])
	require.NoError(t, err)
	require.Less(t, next, 150_000, "the first part must leave something for the next request")
	require.Equal(t, strconv.Itoa(next-1), m.Content[top[2]:top[3]], "inclusive end is one character before next offset")
	require.True(t, strings.Contains(m.Content[top[1]:bottom[0]], string([]rune(body)[:next])), "the two notices must bracket the complete first part")
}

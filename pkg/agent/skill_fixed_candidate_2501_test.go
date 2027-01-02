//go:build goolm && stdjson

package agent

import (
	"context"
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

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/stretchr/testify/require"
)

const (
	fixedSkillName2501   = "fixed-skill-check"
	fixedSkillFirst2501  = "fixed-skill-first"
	fixedSkillNext2501   = "fixed-skill-next"
	fixedSkillAnswer2501 = "Finished reading the fixture."
)

// Fixed-candidate smoke checks only. The redaction case is an ordinary single
// result with filtering on. Paging uses unrelated, entirely ordinary prose.
func TestFixedSkillDelivery2501(t *testing.T) {
	t.Run("configured_redaction_preserves_instructions", func(t *testing.T) {
		const before = "Label the violet notebook.\n"
		const after = "\nClose the notebook and return it to the shelf."
		marker := strings.Repeat("sample-paper-star", 2)
		p := &fixedSkillProvider2501{first: func(result string) (int, error) {
			body, ok := fixedSkillInstructions2501(result)
			if !ok || body != before+"[FILTERED]"+after || strings.Contains(result, marker) {
				return 0, errors.New("ordinary Skill result did not preserve the exact redacted instructions")
			}
			return 0, nil
		}}
		runFixedSkill2501(t, before+marker+after, p, 2, func(cfg *config.Config) {
			// Registration publishes process-wide logger and notification filters.
			t.Cleanup(logger.SetSensitiveValueReplacer(nil))
			t.Cleanup(logger.SetSensitiveMaskValues(nil))
			cfg.Tools.FilterSensitiveData = true
			cfg.RegisterSensitiveValues([]string{marker})
		})
	})

	t.Run("advertised_offset_delivers_next_instructions", func(t *testing.T) {
		const line = "Use the café notebook to label the watercolor swatches.\n"
		const pageCap = 2_048
		// Longer than one page but shorter than two. Non-ASCII prose makes the
		// documented character offset measurably different from the byte offset.
		source := []rune(strings.Repeat(line, 54) + "Return the notebook to the shelf.")
		require.True(t, pageCap < len(source) && len(source) < 2*pageCap, "fixture must need two instruction pages")
		p := &fixedSkillProvider2501{
			first: func(result string) (int, error) {
				next, ok := fixedSkillOffset2501(result, len(source))
				if !ok {
					return 0, errors.New("first page lacked matching continuation notices with a valid character offset")
				}
				body, ok := fixedSkillInstructions2501(result)
				if !ok || body != string(source[:next]) {
					return 0, errors.New("first page instructions did not match the advertised character range")
				}
				return next, nil
			},
			next: func(offset int, result string) error {
				body, ok := fixedSkillInstructions2501(result)
				if !ok || body != string(source[offset:]) || !strings.HasSuffix(result, "\nEnd of skill.") {
					return errors.New("continuation did not deliver the exact remaining instructions and end notice")
				}
				return nil
			},
		}
		runFixedSkill2501(t, string(source), p, 3, func(cfg *config.Config) {
			cfg.Context.BuiltinSuccessCap = pageCap
		})
	})
}

func runFixedSkill2501(t *testing.T, body string, p *fixedSkillProvider2501, requests int, configure func(*config.Config)) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvHome, home)
	t.Setenv(config.EnvConfig, filepath.Join(home, "config.json"))
	dir := filepath.Join(home, "skills", fixedSkillName2501)
	require.NoError(t, os.MkdirAll(dir, 0o700))
	frontmatter := "---\nname: " + fixedSkillName2501 + "\ndescription: A local fixture for inspecting delivered instructions.\n---\n\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(frontmatter+body+"\n"), 0o600))

	cfg := config.DefaultConfig()
	agentHome := filepath.Join(home, "agents", "mia")
	require.NoError(t, os.MkdirAll(agentHome, 0o700))
	cfg.Agents.Defaults.Home = filepath.Dir(agentHome)
	cfg.Agents.Defaults.DefaultModel = config.DefaultModel{Model: p.GetDefaultModel()}
	cfg.Agents.Defaults.MaxTokens = 1_024
	cfg.Agents.Defaults.MaxToolIterations = 5
	window := 128_000 // No turn-window pressure; the per-result cap drives paging.
	cfg.Agents.List = []config.AgentConfig{persistSkillGrantFixture(t, home, config.AgentConfig{
		ID: "mia", Home: agentHome, Skills: []string{fixedSkillName2501}, ContextWindowOverride: &window,
	})}
	for name := range cfg.Sandbox.ToolPolicies {
		cfg.Sandbox.ToolPolicies[name] = "deny"
	}
	cfg.Sandbox.ToolPolicies["Skill"] = "allow"
	configure(cfg)
	msgBus := bus.NewMessageBus()
	t.Cleanup(msgBus.Close)
	ensureTestWorkspaceMembership(t, cfg)
	loop, err := NewAgentLoop(cfg, msgBus, p)
	require.True(t, err == nil, "fixture: agent loop construction failed")
	t.Cleanup(loop.Close)
	inst, ok := loop.registry.GetAgent("mia")
	require.True(t, ok, "fixture: agent was not registered")
	ws, ok := workspace.FindForAgent(home, inst.ID)
	require.True(t, ok, "fixture: workspace membership was not found")
	answer, turnErr := loop.runAgentLoop(t.Context(), inst, processOptions{
		SessionKey: "fixed-skill-delivery", Channel: "cli", ChatID: "direct", WorkspaceID: ws,
		UserMessage: "Read the assigned skill through the end.", DefaultResponse: defaultResponse,
	})
	p.mu.Lock()
	defer p.mu.Unlock()
	require.NoError(t, p.failure, "provider observations must match the positive check") // Fixed labels only.
	require.Equal(t, requests, p.calls, "turn must make every scripted request, with no extras")
	require.True(t, turnErr == nil && answer == fixedSkillAnswer2501, "turn did not finish with the scripted answer")
}

// Inspect the real provider inputs in memory without saving any request bodies.
type fixedSkillProvider2501 struct {
	mu      sync.Mutex
	calls   int
	offset  int
	failure error
	first   func(string) (int, error)
	next    func(int, string) error
}

func (*fixedSkillProvider2501) GetDefaultModel() string { return "scripted-fixed-skill" }

func (p *fixedSkillProvider2501) Chat(_ context.Context, msgs []providers.Message, defs []providers.ToolDefinition, _ string, _ map[string]any) (*providers.LLMResponse, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.failure != nil {
		return nil, p.failure
	}
	resp, err := p.respond(msgs, defs)
	p.failure = err
	return resp, err
}

func (p *fixedSkillProvider2501) respond(msgs []providers.Message, defs []providers.ToolDefinition) (*providers.LLMResponse, error) {
	switch p.calls {
	case 1:
		if !slices.ContainsFunc(defs, func(d providers.ToolDefinition) bool { return d.Function.Name == "Skill" }) {
			return nil, errors.New("fixture: granted Skill tool was not offered")
		}
		return fixedSkillCall2501(fixedSkillFirst2501, 0), nil
	case 2:
		result, ok := fixedSkillResult2501(msgs, fixedSkillFirst2501)
		if !ok {
			return nil, errors.New("expected one first Skill tool result in the next provider request")
		}
		offset, err := p.first(result)
		if err != nil {
			return nil, err
		}
		if p.next != nil {
			p.offset = offset
			return fixedSkillCall2501(fixedSkillNext2501, offset), nil
		}
	case 3:
		if p.next == nil {
			return nil, errors.New("unexpected provider call after the single-result check")
		}
		result, ok := fixedSkillResult2501(msgs, fixedSkillNext2501)
		if !ok {
			return nil, errors.New("expected one continuation Skill tool result in the next provider request")
		}
		if err := p.next(p.offset, result); err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("unexpected provider call after the continuation check")
	}
	return &providers.LLMResponse{Content: fixedSkillAnswer2501, FinishReason: "stop"}, nil
}

func fixedSkillCall2501(id string, offset int) *providers.LLMResponse {
	args := fmt.Sprintf(`{"name":%q,"offset":%d}`, fixedSkillName2501, offset)
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{scriptedToolCall(id, "Skill", args)}, FinishReason: "tool_calls"}
}

func fixedSkillResult2501(msgs []providers.Message, id string) (content string, ok bool) {
	for _, msg := range msgs {
		if msg.Role != "tool" || msg.ToolCallID != id {
			continue
		}
		if ok {
			return "", false
		}
		content, ok = msg.Content, true
	}
	return content, ok && content != ""
}

func fixedSkillInstructions2501(result string) (string, bool) {
	_, rest, found := strings.Cut(result, "<instructions>\n")
	body, _, closed := strings.Cut(rest, "\n</instructions>")
	return body, found && closed && body != ""
}

var fixedSkillNotice2501 = regexp.MustCompile(`^Part of this skill: characters 0 to ([0-9]+) of ([0-9]+)\. Read the rest before you start: Skill with name "` + fixedSkillName2501 + `" and offset ([1-9][0-9]*)\.$`)

func fixedSkillOffset2501(result string, wantTotal int) (int, bool) {
	top, _, hasTop := strings.Cut(result, "\n")
	bottomAt := strings.LastIndexByte(result, '\n')
	if !hasTop || result[bottomAt+1:] != top {
		return 0, false
	}
	parts := fixedSkillNotice2501.FindStringSubmatch(top)
	if parts == nil {
		return 0, false
	}
	last, lastErr := strconv.Atoi(parts[1])
	total, totalErr := strconv.Atoi(parts[2])
	next, nextErr := strconv.Atoi(parts[3])
	return next, lastErr == nil && totalErr == nil && nextErr == nil && total == wantTotal && next > 0 && next < total && last == next-1
}

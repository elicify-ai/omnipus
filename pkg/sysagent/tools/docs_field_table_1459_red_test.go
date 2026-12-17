package systools_test

// RED test for epic #1459 lane C: the docs field table covers every
// selectable name. Spec: docs/internal/specs/agent-definition-read-1459-spec.md
// section 9 test 37; FR-002 + FR-017 (BDD-18). Per O-5 the name list is held
// HERE (the contract-owner-approved list: the 32 pinned names + the six new
// names in contract order at 95d7c6e7ae) and is never read from
// AgentFieldNames; the check proves TABLE COVERAGE only — content is test 54,
// the docs-verifier's job (lane D), not written by lane C.
//
// Status: RED in round 0 (round-0 report row 37: the docs field table covered
// 8 of the 38 held names) and RED in the round-1 narrow run — the pending
// docs/agents.md table extension IS the failure this test exists to catch
// (BDD-18). It is neither a guard nor counted as RED proof for a production
// change; the matching docs update lands in the same change as the
// implementation (user-facing docs rule). The CA-approved name-list
// correction from round 0 (one of the two protected round-0 edits) stays.
import (
	"bufio"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDocsFieldTable_CoversAllNames(t *testing.T) {
	held := []string{
		"name", "description", "type", "locked", "figure", "role", "color", "voice",
		"model", "provider", "reasoning_effort", "fallback_models", "model_chain", "model_params",
		"max_tool_iterations", "context_window_override", "memory_enabled",
		"soul", "agent_md", "skills", "stale_skill_grants", "tool_permissions", "skill_permissions", "stored_overrides",
		"connectors", "executor", "runnable", "program_warning", "programs",
		"activation_status", "editable_fields", "has_main_chat",
		// #1459, contract order (AgentDetail.yaml at 95d7c6e7ae):
		"legacy_fallbacks", "skill_grants", "stored_skill_overrides", "subagents",
		"created_at", "updated_at",
	}
	f, err := os.Open("../../../docs/agents.md")
	require.NoError(t, err, "docs/agents.md must exist beside the repo root")
	defer func() { _ = f.Close() }()

	documented := map[string]bool{}
	backticked := regexp.MustCompile("`([^`]+)`")
	inFieldTable := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "| Property | What it shows |" {
			inFieldTable = true
			continue
		}
		if !inFieldTable || !strings.HasPrefix(line, "|") {
			if inFieldTable && !strings.HasPrefix(line, "|") {
				inFieldTable = false
			}
			continue
		}
		// A row may cover several names in one first cell ("soul`, `agent_md"):
		// every backticked token in the property cell counts as documented.
		cells := strings.Split(strings.Trim(line, "|"), "|")
		if len(cells) == 0 {
			continue
		}
		for _, m := range backticked.FindAllStringSubmatch(cells[0], -1) {
			documented[strings.TrimSpace(m[1])] = true
		}
	}
	require.NoError(t, sc.Err())
	for _, name := range held {
		assert.True(t, documented[name], "docs/agents.md field table must list %q (FR-002/BDD-18)", name)
	}
}

package gateway

// B11 inventory guard for #2486 "tool calls sent together run together".
//
// Spec section "Built-in decisions": one production table keyed by exact
// registered tool name in pkg/tools/tool_execution_order.go gives every
// registered built-in tool its execution-order class — T (together), K
// (together for independent known targets) or O (in order). Unlisted or
// replaced-by-unknown tools default to O.
//
// This test is red by not compiling until that table exists: it names the
// symbol the implementation must provide:
//
//	pkg/tools/tool_execution_order.go:
//	    type ToolExecutionOrder uint8
//	    const (
//	        ToolTogether ToolExecutionOrder = iota // T
//	        ToolKeyed                               // K
//	        ToolOrdered                             // O
//	    )
//	    func ToolExecutionOrderTable() map[string]ToolExecutionOrder

import (
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/tools"
)

// TestBuiltinToolExecutionOrder_CoversRegisteredTools checks that the one
// execution-order table names every built-in tool the central catalogue
// offers or a live agent registry actually registers, that it names no other
// tool, and that representative tools carry the class the spec's table gives
// them (#2486 spec, Built-in decisions).
func TestBuiltinToolExecutionOrder_CoversRegisteredTools(t *testing.T) {
	catalog := catalogToolNames(t)
	live := implementedBuiltinToolNames(t)
	table := tools.ToolExecutionOrderTable()

	universe := make(map[string]bool, len(catalog)+len(live))
	for _, name := range catalog {
		universe[name] = true
	}
	for _, name := range live {
		universe[name] = true
	}
	require.NotEmpty(t, universe, "SETUP: the registered tool universe must not be empty")

	// Positive controls: the instrument must see tools the spec names.
	for _, control := range []string{"fetch_url", "grep", "write_file", "bash", "knowledge_edit", "create_image"} {
		require.True(t, universe[control], "SETUP: inventory universe is missing required control tool %q", control)
	}
	require.NotEmpty(t, table, "tools.ToolExecutionOrderTable must not be empty")

	// Check 1: coverage — every registered tool has an explicit table entry.
	var missing []string
	for name := range universe {
		if _, ok := table[name]; !ok {
			missing = append(missing, name)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("execution-order table is missing %d registered tool(s): %s — every registered built-in tool needs an explicit T/K/O entry in tools.ToolExecutionOrderTable (#2486 spec, Built-in decisions); unlisted tools default to O",
			len(missing), strings.Join(missing, ", "))
	}

	// Check 2: no stale entries — every table key must be a registered tool.
	var stale []string
	for name := range table {
		if !universe[name] {
			stale = append(stale, name)
		}
	}
	sort.Strings(stale)
	if len(stale) > 0 {
		t.Errorf("execution-order table names %d tool(s) that are neither in the builtin catalog nor in any live agent registry: %s — stale rows hide a removed or renamed tool (#2486 spec, Built-in decisions)",
			len(stale), strings.Join(stale, ", "))
	}

	// Check 3: representative classes from the spec's table.
	specClass := map[string]tools.ToolExecutionOrder{
		// T rows of the spec table.
		"fetch_url":      tools.ToolTogether,
		"grep":           tools.ToolTogether,
		"list_directory": tools.ToolTogether,
		"read_file":      tools.ToolTogether,
		"remember":       tools.ToolTogether,
		"recall_memory":  tools.ToolTogether,
		"create_image":   tools.ToolTogether,
		"run_doctor":     tools.ToolTogether,
		// K rows of the spec table (knowledge_edit is K only for its two
		// independent-note modes, so its name-level class is checked by B11
		// pairs, not here).
		"write_file":  tools.ToolKeyed,
		"edit_file":   tools.ToolKeyed,
		"append_file": tools.ToolKeyed,
		// O: every tool not listed T or K in the spec table.
		"bash":                  tools.ToolOrdered,
		"browser_get_text":      tools.ToolOrdered,
		"preview_document":      tools.ToolOrdered,
		"ToolSearch":            tools.ToolOrdered,
		"set_goal":              tools.ToolOrdered,
		"knowledge_base_create": tools.ToolOrdered,
	}
	names := make([]string, 0, len(specClass))
	for name := range specClass {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		got, ok := table[name]
		if !ok {
			continue // already reported by Check 1
		}
		assert.Equal(t, specClass[name], got, "spec class for %q (#2486 spec, Built-in decisions table)", name)
	}

	// Check 4: policy-only names are not registered tools and must not be
	// required in the table as if they were. The spec names these three.
	known := buildKnownBuiltinToolNames()
	for _, name := range []string{"connect_mailbox", "read_conversation", "list_mailboxes"} {
		_, isKnown := known[name]
		assert.True(t, isKnown, "SETUP: %q must be a known policy name", name)
		assert.False(t, universe[name], "policy-only name %q must not appear in the registered tool universe; it has no live registration (#2486 spec, Built-in decisions)", name)
	}
}

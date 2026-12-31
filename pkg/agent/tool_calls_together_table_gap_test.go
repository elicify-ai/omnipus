package agent

import (
	"maps"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// A replacement may advertise the same name without being the trusted builtin.
type togetherGapForeignTool struct{ tools.Tool }

func TestToolCallsTogether_TableGap(t *testing.T) {
	t.Setenv("OMNIPUS_HOME", t.TempDir())
	knowledgeTools := tools.NewToolRegistry()
	registerKnowledgeTools(knowledgeTools)
	catalog := slices.Concat(tools.GeneralBuiltinMetadata(), systools.AllTools(&systools.Deps{}),
		knowledgeTools.GetAll(), []tools.Tool{tools.NewGrepTool("", false)})
	byName := make(map[string]tools.Tool, len(catalog))
	for _, tool := range catalog {
		byName[tool.Name()] = tool
	}

	order := tools.ToolExecutionOrderTable()
	for _, name := range slices.Sorted(maps.Keys(order)) {
		if order[name] != tools.ToolTogether && order[name] != tools.ToolKeyed {
			continue
		}
		t.Run(name, func(t *testing.T) {
			tool, found := byName[name]
			if !found {
				t.Fatalf("scheduling table marks %s eligible but the catalog fixture has no concrete tool", name)
			}
			var args map[string]any
			if name == "knowledge_edit" {
				args = map[string]any{"op": "append_section"}
			}
			if !canOverlapToolCall(tool, name, args) {
				t.Errorf("scheduling table marks %s eligible, but the scheduler keeps %T ordered", name, tool)
			}
		})
	}

	t.Run("same_name_foreign_tool", func(t *testing.T) {
		tool := &togetherGapForeignTool{Tool: tools.NewReadFileTool("", false, 0)}
		if canOverlapToolCall(tool, tool.Name(), nil) {
			t.Error("a foreign implementation named read_file was eligible to overlap")
		}
	})
	t.Run("ordered_knowledge_edit_mode", func(t *testing.T) {
		if canOverlapToolCall(byName["knowledge_edit"], "knowledge_edit", map[string]any{"op": "create"}) {
			t.Error("knowledge_edit with op=create was eligible to overlap")
		}
	})

	notDestructive := false
	for _, tc := range []struct {
		name        string
		annotations *mcp.ToolAnnotations
		want        bool
	}{
		{name: "read_only", annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}, want: true},
		{name: "no_hint"},
		{name: "false_read_only", annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}},
		{name: "not_destructive_only", annotations: &mcp.ToolAnnotations{DestructiveHint: &notDestructive}},
	} {
		t.Run("connected_server/"+tc.name, func(t *testing.T) {
			tool := tools.NewMCPTool(nil, "fixture", &mcp.Tool{Name: "lookup", Annotations: tc.annotations})
			if got := canOverlapToolCall(tool, tool.Name(), nil); got != tc.want {
				t.Errorf("connected tool overlap eligibility = %t, want %t", got, tc.want)
			}
		})
	}
}

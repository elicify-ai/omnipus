package tools

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
)

// #2305 row 2 / S-03 / D1. The SDK represents absent and false read-only
// with the same bool; destructive uses a pointer and keeps all three values.
// This exercises the real decision; no remote action is invoked.
func TestP12305MCPAutoApproveLabels(t *testing.T) {
	yes, no := true, false
	for _, row := range []struct {
		name string
		ann  *mcp.ToolAnnotations
		run  bool
	}{
		{"both_labels_missing", &mcp.ToolAnnotations{}, true},
		{"not_read_only_destructive_missing", &mcp.ToolAnnotations{ReadOnlyHint: false}, true},
		{"read_only_missing_destructive", &mcp.ToolAnnotations{DestructiveHint: &yes}, false},
		{"not_read_only_destructive", &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &yes}, false},
		{"read_only_overrides_destructive", &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &yes}, true},
		{"read_only_destructive_missing", &mcp.ToolAnnotations{ReadOnlyHint: true}, true},
		{"explicitly_not_destructive", &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &no}, true},
		{"no_annotations_object", nil, true},
	} {
		t.Run(row.name, func(t *testing.T) {
			tool := NewMCPTool(nil, "fixture", &mcp.Tool{Name: "test_action", Annotations: row.ann})
			assert.Equal(t, row.run, ClassifyAutoApprove(context.Background(), tool.Name(), tool, nil).Run,
				"D1 runtime Auto verdict for %+v", row.ann)
		})
	}
}

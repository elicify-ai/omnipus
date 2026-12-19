package tools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type unregisterIfTestTool struct {
	BaseTool
	name string
}

func (t *unregisterIfTestTool) Name() string               { return t.name }
func (t *unregisterIfTestTool) Description() string        { return "test tool" }
func (t *unregisterIfTestTool) Parameters() map[string]any { return map[string]any{"type": "object"} }
func (t *unregisterIfTestTool) Execute(context.Context, map[string]any) *ToolResult {
	return &ToolResult{}
}
func (t *unregisterIfTestTool) Scope() ToolScope { return ScopeGeneral }

func TestUnregisterIf_RemovesOnlyAMatchingTool(t *testing.T) {
	reg := NewToolRegistry()
	mine := &unregisterIfTestTool{name: "ext_a"}
	other := &unregisterIfTestTool{name: "ext_a"}
	isMine := func(got Tool) bool { return got == Tool(mine) }

	require.False(t, reg.UnregisterIf("ext_a", isMine), "an absent name is not removed")

	reg.Register(other)
	versionBefore := reg.version.Load()
	require.False(t, reg.UnregisterIf("ext_a", isMine), "a different tool under the name is not removed")
	got, ok := reg.GetIncludingHidden("ext_a")
	require.True(t, ok)
	require.Same(t, other, got)
	require.Equal(t, versionBefore, reg.version.Load(), "a refused removal does not bump the version")

	reg.Unregister("ext_a")
	reg.Register(mine)
	require.True(t, reg.UnregisterIf("ext_a", isMine))
	_, ok = reg.GetIncludingHidden("ext_a")
	require.False(t, ok)
}

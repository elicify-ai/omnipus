package tools

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/media"
)

// setterPanicTool panics in SetMediaStore, which the registry calls after it
// has inserted the tool.
type setterPanicTool struct{ unregisterIfTestTool }

func (*setterPanicTool) SetMediaStore(media.MediaStore) { panic("SetMediaStore") }

// valueSetterPanicTool is the same, held by value.
type valueSetterPanicTool struct {
	BaseTool
	name string
}

func (v valueSetterPanicTool) Name() string                 { return v.name }
func (valueSetterPanicTool) Description() string            { return "test tool" }
func (valueSetterPanicTool) Parameters() map[string]any     { return map[string]any{"type": "object"} }
func (valueSetterPanicTool) Scope() ToolScope               { return ScopeGeneral }
func (valueSetterPanicTool) SetMediaStore(media.MediaStore) { panic("SetMediaStore") }
func (valueSetterPanicTool) Execute(context.Context, map[string]any) *ToolResult {
	return &ToolResult{}
}

// A setter that panics after the insert leaves the registry as it was: the
// panic still reaches the caller, and no partly configured tool is left under
// the name, whether the tool is a pointer or a value, and a replaced tool is
// put back.
func TestRegisterToolLocked_SetterPanicLeavesTheRegistryAsItWas(t *testing.T) {
	newRegistry := func() *ToolRegistry {
		reg := NewToolRegistry()
		reg.SetMediaStore(media.NewFileMediaStore())
		return reg
	}
	t.Run("pointer tool, new name", func(t *testing.T) {
		reg := newRegistry()
		require.Panics(t, func() { reg.RegisterMCP(&setterPanicTool{unregisterIfTestTool{name: "ext_a"}}) })
		_, ok := reg.GetIncludingHidden("ext_a")
		require.False(t, ok)
	})
	t.Run("value tool, new name", func(t *testing.T) {
		reg := newRegistry()
		require.Panics(t, func() { reg.RegisterMCP(valueSetterPanicTool{name: "ext_a"}) })
		_, ok := reg.GetIncludingHidden("ext_a")
		require.False(t, ok)
	})
	t.Run("replacing puts the old tool back", func(t *testing.T) {
		reg := newRegistry()
		old := &unregisterIfTestTool{name: "ext_a"}
		reg.Register(old)
		require.Panics(t, func() { reg.RegisterReplacing(&setterPanicTool{unregisterIfTestTool{name: "ext_a"}}) })
		got, ok := reg.GetIncludingHidden("ext_a")
		require.True(t, ok)
		require.Same(t, old, got)
	})
}

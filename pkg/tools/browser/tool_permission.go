package browser

import "context"

// ToolPermission says whether a tool may do its work inside the call of another
// one, without a question to a person.
type ToolPermission int

const (
	// ToolForbidden: the agent may not use the tool.
	ToolForbidden ToolPermission = iota
	// ToolPermitted: allowed, or the question is settled by Auto-approve or by a
	// permission that a person gave before.
	ToolPermitted
	// ToolNeedsApproval: a person would have to be asked.
	ToolNeedsApproval
)

type toolPermissionKey struct{}

// WithToolPermission gives a call the way to ask about the permission of another
// tool. Whoever checks the permission of the call itself sets it. Without it the
// other tool may not run.
func WithToolPermission(ctx context.Context, ask func(tool string, args map[string]any) ToolPermission) context.Context {
	return context.WithValue(ctx, toolPermissionKey{}, ask)
}

func toolPermission(ctx context.Context, tool string, args map[string]any) ToolPermission {
	ask, ok := ctx.Value(toolPermissionKey{}).(func(string, map[string]any) ToolPermission)
	if !ok {
		return ToolForbidden
	}
	return ask(tool, args)
}

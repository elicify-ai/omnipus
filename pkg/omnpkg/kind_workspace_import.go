package omnpkg

// kind_workspace_import.go — the workspace kind, import side (epic #1094
// landing 1, B6: D6-5 to D6-14, B6W-10 to B6W-19). Owned by the
// workspace-kinds lane (BE4). Plan, the name allocator, the three phases,
// Undo and Present follow in the next commits of the lane; until then they
// answer not_built.

import "context"

func (workspaceKind) Plan(context.Context, Host, []ManifestElement, PayloadSource, bool) (KindPlan, error) {
	return KindPlan{}, newErr(CodeNotBuilt)
}

func (workspaceKind) Write(context.Context, Host, *JournalItem, PayloadSource) error {
	return newErr(CodeNotBuilt)
}

// Publish is a no-op: Write publishes (B6 kind table).
func (workspaceKind) Publish(context.Context, Host, *JournalItem) error { return nil }

func (workspaceKind) Undo(context.Context, Host, JournalItem) error { return newErr(CodeNotBuilt) }

func (workspaceKind) Present(context.Context, Host, JournalItem) (bool, error) {
	return false, newErr(CodeNotBuilt)
}

package omnpkg

// kind_memory_import.go — the memory kind, import side (epic #1094 landing 1,
// slice B5, spec-b5-memory.md B5-13 to B5-18, B5-27, B5-28, B5-RM). Writer:
// BE5 only. The type, Info, the D5-1 path builders (memoryOwnerDir,
// memoryPackagePath, memoryRoomPath, memoryPartOf, memoryNoteID,
// memorySummaryAgent, memoryRef) and the name patterns live in
// kind_memory.go (BE2) and are read, never changed, here.
//
// Interface step: every member answers not_built.

import "context"

func (memoryKind) Plan(context.Context, Host, []ManifestElement, PayloadSource, bool) (KindPlan, error) {
	return KindPlan{}, newErr(CodeNotBuilt)
}

func (memoryKind) Write(context.Context, Host, *JournalItem, PayloadSource) error {
	return newErr(CodeNotBuilt)
}

func (memoryKind) Publish(context.Context, Host, *JournalItem) error { return nil }

func (memoryKind) Undo(context.Context, Host, JournalItem) error { return newErr(CodeNotBuilt) }

func (memoryKind) Present(context.Context, Host, JournalItem) (bool, error) {
	return false, newErr(CodeNotBuilt)
}

func (memoryKind) CleanOwned(context.Context, Host, ElementRef, string, *UndoGuard) error {
	return newErr(CodeNotBuilt)
}

func (memoryKind) Changed(context.Context, Host, JournalItem) (bool, string, UndoParts, error) {
	return false, "", nil, newErr(CodeNotBuilt)
}

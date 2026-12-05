package omnpkg

// kind_memory_check.go — the memory kind's upload check (epic #1094
// landing 1, slice B5, spec-b5-memory.md B5-10, B5-11). Writer: BE6.

// Check answers not_built until the B5-11 upload check is built.
func (memoryKind) Check(ManifestElement, *Manifest, PayloadSource) error {
	return newErr(CodeNotBuilt)
}

package omnpkg

// B5RollbackMemoryKindForTest exposes only the already-declared concrete kind
// to the external test package. The registry/reachability test stays separate
// and failing if this kind is not registered. No production API is changed.
func B5RollbackMemoryKindForTest() ItemKind { return memoryKind{} }

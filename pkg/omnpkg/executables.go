// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package omnpkg

// ElementExecutables returns the set of bundle paths of el that are written
// as executable files (the manifest's executable list, base S2). A kind
// that restores the executable bit stores these paths in its own Plan or
// journal item; PayloadSource is unchanged (Chief Architect ruling 51, G2 C).
// The map is never nil; a path not in it is not executable.
func ElementExecutables(el ManifestElement) map[string]bool {
	out := make(map[string]bool, len(el.Executable))
	for _, p := range el.Executable {
		out[p] = true
	}
	return out
}

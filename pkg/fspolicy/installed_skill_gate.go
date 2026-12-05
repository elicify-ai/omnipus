// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package fspolicy

// Skills & Tools V-6: the installed-skill gate. An installed skill folder the
// acting agent is granted but may not use this turn (C-11 outcome deny or
// ask_pending) is already refused by the home guard, because it is not in
// the turn's loadable set (HomeGuard.SkillFolders). This gate never decides
// access; it only carries the sentence that names the setting, so a refusal
// the predicate already made tells the person and the model where to change
// it (C-25 "refused naming the setting, as for installed skills").

import "path/filepath"

// InstalledSkillGateFor returns the installed-skill gate covering cleanPath,
// if any. Identity-based containment, as for the project-skill gate, so
// case, Unicode and symlink spellings of one folder get one answer. Callers
// use it only for a path the predicate already refused.
func InstalledSkillGateFor(cleanPath string, policy FSPolicy) (ProjectSkillGate, bool) {
	cleanPath = filepath.Clean(cleanPath)
	for _, g := range policy.HomeGuard.InstalledSkillGates {
		if g.Folder != "" && CoversForDeny(filepath.Clean(g.Folder), cleanPath) {
			return g, true
		}
	}
	return ProjectSkillGate{}, false
}

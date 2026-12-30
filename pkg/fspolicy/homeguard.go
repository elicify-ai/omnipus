// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package fspolicy

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/skillname"
)

// This file evaluates the #1284 home guard (amendment §2 D1/D4/D5):
//
//	protected(path) = inInventory(path)                       -- named, wins
//	                OR ( under($OMNIPUS_HOME, path) AND NOT allowed(path) )
//	allowed(path)   = within a HomeGuard.Allow entry OR within the turn's
//	                  WorkDir (own-tree exception, narrowed by D4)
//
// It is the ONE predicate leg behind IsCarveOut, so ResolvePath, grep's
// carveOutFS, the bash command check and the D7 pre-flight all inherit it
// through that single function. A zero HomeGuard (Home == "") disables the
// leg entirely — the pre-#1284 behaviour every hand-constructed policy keeps.

// homeGuardDeny reports whether the home guard denies cleanPath (already
// filepath.Clean'd by the caller). Identity-based containment throughout
// (CoversForDeny / CoversForGrant), so case, Unicode-normalisation and
// symlink-spelling aliases of the same location cannot split the answer —
// pathidentity.go's header records the measured leaks a byte comparison
// allowed.
func homeGuardDeny(cleanPath string, policy FSPolicy) bool {
	home := policy.HomeGuard.Home
	if home == "" {
		return false
	}
	if !CoversForDeny(home, cleanPath) {
		// Outside the home: the guard has no opinion (D3 A9 — ordinary
		// external paths are unchanged).
		return false
	}

	// The named inventory always wins — over allow entries, over mounts,
	// over the own-tree exception (after D4's narrowing, below).
	if inventoryDenies(home, cleanPath, policy) {
		return true
	}

	// Default-deny: anything under the home that no explicit allowance and
	// no own-tree exception re-admits is protected, whether or not it exists
	// yet (D1: a forgotten future directory is safe by construction).
	return !allowedUnderHome(cleanPath, policy)
}

// inventoryDenies reports whether cleanPath matches the named protected
// inventory (amendment §2 D2) or one of its prefix rules, or the D4
// agent-home-internal set.
func inventoryDenies(home, cleanPath string, policy FSPolicy) bool {
	// The turn's own document cache lies below the named "cache" entry. Only
	// the exact folders of this work folder pass (HomeGuard.OwnPlaces).
	if _, own := OwnPlaceFor(cleanPath, policy); own {
		return false
	}
	for _, name := range ProtectedInventoryNames {
		if CoversForDeny(filepath.Join(home, name), cleanPath) {
			return true
		}
	}

	// boot_epoch* — prefix-matched directly in $OMNIPUS_HOME (a minted file
	// may not exist yet; the prefix covers it by construction). Secret-backup
	// prefixes (config.json.* and friends) are checked earlier in IsCarveOut
	// by CoversSecretBackup and are deliberately not repeated here.
	if dir := filepath.Dir(cleanPath); SameLocationForDeny(dir, home) &&
		hasProtectedInventoryPrefix(filepath.Base(cleanPath)) {
		return true
	}

	// Skills spec r15 §6.1 item 2: the registry shelf $OMNIPUS_HOME/skills
	// is readable exactly per skill folder of the turn's loadable set, or
	// wholesale for an editor; the shelf root and every registry control
	// entry (a dot name or a non-slug name directly under skills/) are
	// refused for everyone. Because inventoryDenies runs before every
	// mount, path grant, setup root and work dir, none of them re-admits a
	// refused skill path. Skills under an agent home are D4-protected
	// wholesale below.
	if skillsRoot := filepath.Join(home, "skills"); CoversForDeny(skillsRoot, cleanPath) {
		return skillPathDenied(skillsRoot, cleanPath, policy.HomeGuard)
	}

	return agentHomeInternalDeny(cleanPath, policy)
}

// skillPathDenied is §6.1 item 2's rule for a path at or under the registry
// skills root.
func skillPathDenied(skillsRoot, cleanPath string, guard HomeGuard) bool {
	first := firstComponentUnder(skillsRoot, cleanPath)
	if first == "" || strings.HasPrefix(first, ".") || !skillname.Valid(first) {
		return true
	}
	if guard.SkillsReadAll {
		return false
	}
	for _, folder := range guard.SkillFolders {
		if folder != "" && CoversForGrant(filepath.Clean(folder), cleanPath) {
			return false
		}
	}
	return true
}

// firstComponentUnder returns the first path component of cleanPath below
// root ("" for root itself or a path that does not resolve below it).
func firstComponentUnder(root, cleanPath string) string {
	rel, err := filepath.Rel(root, cleanPath)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return strings.SplitN(filepath.ToSlash(rel), "/", 2)[0]
}

// allowedUnderHome reports whether an explicit allowance re-admits cleanPath:
// a HomeGuard.Allow entry (media, skill helper files, the turn's own upload
// dirs, workspace mounts) or the turn's WorkDir. Inventory matches never
// reach here — inventoryDenies has already answered.
func allowedUnderHome(cleanPath string, policy FSPolicy) bool {
	// §6.1 item 3: a registry skill path the skills rule in inventoryDenies
	// did not deny is admitted (that rule already decided it, per folder).
	if home := policy.HomeGuard.Home; home != "" {
		if skillsRoot := filepath.Join(home, "skills"); CoversForDeny(skillsRoot, cleanPath) {
			return !skillPathDenied(skillsRoot, cleanPath, policy.HomeGuard)
		}
	}
	for _, entry := range policy.HomeGuard.Allow {
		if entry.Path == "" {
			continue
		}
		if CoversForGrant(filepath.Clean(entry.Path), cleanPath) {
			return true
		}
	}
	if _, own := OwnPlaceFor(cleanPath, policy); own {
		return true
	}
	if policy.WorkDir != "" && CoversForGrant(filepath.Clean(policy.WorkDir), cleanPath) {
		return true
	}
	// A8 setup roots are validated workspace work folders, not broad home
	// allowances. Keep the inventory-first decision above them, and do not
	// let a hand-constructed malformed root bypass that boundary.
	for _, root := range policy.SetupRoots {
		cleanRoot := filepath.Clean(root)
		if isWorkspaceWorkDir(cleanRoot, policy.CarveOuts) && CoversForGrant(cleanRoot, cleanPath) {
			return true
		}
	}
	return false
}

// OwnPlaceFor returns the innermost of the turn's own places
// (HomeGuard.OwnPlaces) that contains path, so the writable cache inside the
// read-only programs folder answers for itself. It judges the path it is
// given: a caller that must not follow a link out of the folder asks with the
// resolved path.
func OwnPlaceFor(path string, policy FSPolicy) (AllowRoot, bool) {
	var best AllowRoot
	found := false
	clean := filepath.Clean(path)
	for _, place := range policy.HomeGuard.OwnPlaces {
		if place.Path == "" || (found && len(place.Path) <= len(best.Path)) {
			continue
		}
		if CoversForGrant(filepath.Clean(place.Path), clean) {
			best, found = place, true
		}
	}
	return best, found
}

// agentHomeInternalDeny applies the D4 narrowing: for an agent-home-rooted
// turn (WorkDir == <home>/agents/<id> or below it), the own-tree exception
// stays for the agent home as a working area, but these entries inside it
// remain protected: .omnipus/**, memory/, sessions/, skills/, SOUL.md,
// AGENT.md, HEARTBEAT.md and MEMORY.md.
//
// Shape-matched by NAME under the caller's own agent home, and only there:
// during a workspace-rooted turn the default-deny leg already denies every
// agent's home, so restricting the rule to agent-home-rooted turns costs
// nothing and never fires inside a workspace work tree (an agent-created
// directory that happens to be named "agents/x/skills" stays reachable).
//
// Deny-side: the name comparison folds case, so a spelled-up "SOUL.md" alias
// of the definition file is still refused; over-matching a distinctly-named
// file inside the agent's own internal directories withholds only an access
// the agent has no legitimate claim to.
func agentHomeInternalDeny(cleanPath string, policy FSPolicy) bool {
	work := filepath.Clean(policy.WorkDir)
	if work == "" || !isAgentHomeRoot(policy.HomeGuard.Home, work) {
		return false
	}
	// Only the caller's OWN tree can reach this rule — anything else under
	// the home is already denied by the default-deny leg, and the rule's one
	// job is to stop the own-tree exception from re-admitting the internal
	// entries (D4).
	if !CoversForGrant(work, cleanPath) {
		return false
	}
	// The first name below the own tree, found by identity: cleanPath may
	// spell the tree itself in another way than work does.
	head := ""
	for p := cleanPath; !SameLocationForDeny(p, work); p = filepath.Dir(p) {
		if p == filepath.Dir(p) {
			// Unrelatable to the own tree: deny (fail closed).
			return true
		}
		head = strings.ToLower(filepath.Base(p))
	}
	if head == "" {
		return false // the work dir itself stays operable
	}
	for _, name := range AgentHomeInternalFiles {
		if head == strings.ToLower(name) {
			return true
		}
	}
	for _, name := range AgentHomeInternalDirs {
		if head == strings.ToLower(name) {
			return true
		}
	}
	return false
}

// VisibleDirectoryEntries omits protected child paths from a directory listing.
// Use the resolved directory and its turn policy before pagination, so neither
// names nor page totals disclose protected entries. Ordinary files with the
// same basenames elsewhere remain visible because IsCarveOut is path-based.
func VisibleDirectoryEntries(dir string, entries []os.DirEntry, policy FSPolicy) []os.DirEntry {
	visible := make([]os.DirEntry, 0, len(entries))
	for _, entry := range entries {
		if !IsCarveOut(filepath.Join(dir, entry.Name()), policy) {
			visible = append(visible, entry)
		}
	}
	return visible
}

// isAgentHomeRoot reports whether workDir is an agent home — <home>/agents/<id>
// or a directory strictly below one. Identity-based on the home coverage and
// shape-based on the agents/ component, which is exactly the granularity the
// D4 rule needs.
func isAgentHomeRoot(home, workDir string) bool {
	if home == "" || !CoversForDeny(home, workDir) {
		return false
	}
	rel, err := filepath.Rel(home, workDir)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	return len(parts) >= 2 && strings.EqualFold(parts[0], "agents") && parts[1] != ""
}

// IsProtectedHomePath is the turn-free, conservative form of the home guard:
// everything under home is protected except the base read-only allow entries
// (media), the workspace work trees (workspaces/<id>/work/**, by shape), and
// the workspace records'/internal trees' explicit answers. No session-scoped
// upload allowance and no mount knowledge — a caller with a turn must use
// IsCarveOut with a real FSPolicy instead. Used by consumers that run before
// or without a turn policy: the no-sandbox read-only allowlist gate and the
// bash command guard's fail-closed fallback when the turn policy cannot be
// resolved.
//
// Skills helper files are deliberately NOT re-admitted here: this predicate
// speaks for spawned children and unclassifiable commands, and children keep
// the whole-directory kernel deny on skills (ADR-072 D10.3).
func IsProtectedHomePath(rawPath, home string) bool {
	if home == "" {
		return false
	}
	clean := filepath.Clean(rawPath)
	if !CoversForDeny(home, clean) {
		return false
	}

	// Backup copies and boot_epoch minted files, directly in $OMNIPUS_HOME.
	if dir := filepath.Dir(clean); SameLocationForDeny(dir, home) {
		base := filepath.Base(clean)
		if hasSecretBackupPrefix(base) || hasProtectedInventoryPrefix(base) {
			return true
		}
	}

	// Named inventory.
	for _, name := range ProtectedInventoryNames {
		if CoversForDeny(filepath.Join(home, name), clean) {
			return true
		}
	}

	// Workspace shape, without a turn: the work tree of a workspace the
	// gateway actually knows (its record file exists) is the one part of a
	// workspace an agent legitimately reaches; the record files, the
	// internal .omnipus directory, other workspaces' trees and every other
	// workspace entry stay protected. The record-existence guard is what
	// keeps a foreign or orphaned workspace's work tree denied here — with a
	// real turn, IsCarveOut answers from the turn's actual WorkDir instead
	// and this shape leg never runs.
	rel, err := filepath.Rel(home, clean)
	if err != nil {
		return true
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	if len(parts) >= 3 && strings.EqualFold(parts[0], "workspaces") {
		if strings.EqualFold(parts[2], workspaceWorkDirName) {
			return !workspaceRecordExists(home, parts[1])
		}
		if strings.EqualFold(parts[2], workspaceInternalDir) {
			return true
		}
	}
	if len(parts) == 2 && strings.EqualFold(parts[0], "workspaces") &&
		strings.HasSuffix(strings.ToLower(parts[1]), ".json") {
		return true // the workspace record file
	}

	// Base read-only allow entries (A3 media) stay reachable; A7 skills stays
	// protected (see this function's doc comment).
	for _, name := range BaseAllowRelative {
		if strings.EqualFold(name, "skills") {
			continue
		}
		if CoversForGrant(filepath.Join(home, name), clean) {
			return false
		}
	}
	return true
}

// workspaceRecordExists reports whether the workspace record file
// workspaces/<id>.json exists under home. Existence only — the record is
// NOT parsed — because this predicate runs without a turn and may only
// narrow a deny when the gateway demonstrably knows the workspace; an
// unreadable record still shows the workspace is managed.
func workspaceRecordExists(home, wsID string) bool {
	if wsID == "" || strings.ContainsAny(wsID, "/\\") || wsID == "." || wsID == ".." {
		return false
	}
	_, err := os.Stat(filepath.Join(home, "workspaces", wsID+".json"))
	return err == nil
}

// InventoryGuarded reports whether a resolved path is held by the #1284
// STRUCTURAL protection against operator-grant reopening (fix round 1): the
// named protected inventory and its prefixes, the D4 agent-home-internal set,
// the workspace internal directory shape, and the uploads tree outside the
// turn's explicit session-scoped allowances (amendment §2 D2 names
// "uploads/ minus allow entry A4"). Operator pattern adapters consult this
// before turning a matched location into a home-guard allowance: a pattern
// may open an ordinary non-internal home location (D3 A2) but never one of
// these — named inventory always wins.
func InventoryGuarded(policy FSPolicy, path string) bool {
	home := policy.HomeGuard.Home
	if home == "" {
		return false
	}
	clean := filepath.Clean(path)
	if inventoryDenies(home, clean, policy) {
		return true
	}
	// uploads: D2-named minus A4. Inside the acting/root session's own
	// uploads dir the turn's existing allowance already answers; anywhere
	// else under uploads/ an operator pattern must not reach.
	if CoversForDeny(filepath.Join(home, "uploads"), clean) {
		for _, entry := range policy.HomeGuard.Allow {
			if entry.Path != "" && CoversForGrant(filepath.Clean(entry.Path), clean) {
				return false
			}
		}
		return true
	}
	// workspaces/<id>/.omnipus/** by shape.
	rel, err := filepath.Rel(home, clean)
	if err != nil {
		return true
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	if len(parts) >= 3 && strings.EqualFold(parts[0], "workspaces") &&
		strings.EqualFold(parts[2], workspaceInternalDir) {
		return true
	}
	return false
}

// WorkTreeRootFor widens path to its containing workspace work tree —
// <home>/workspaces/<id>/work — when path lies inside one by shape, and
// returns path unchanged otherwise. The God Mode floor uses this so its
// enumeration keeps the turn's WHOLE work tree open (read and write) while a
// deeper per-turn branch such as an environment_setup installation prefix
// would otherwise leave the work tree's own files on the denied side of the
// walk — the exact gap the D7 probe (workspace read from a setup child)
// exercises.
func WorkTreeRootFor(home, path string) string {
	if home == "" || path == "" {
		return path
	}
	cleanHome, cleanPath := filepath.Clean(home), filepath.Clean(path)
	if !CoversForDeny(cleanHome, cleanPath) {
		return path
	}
	rel, err := filepath.Rel(cleanHome, cleanPath)
	if err != nil {
		return path
	}
	parts := strings.Split(filepath.ToSlash(filepath.Clean(rel)), "/")
	// FR-010/FR-011 (#1979): inside a helper's isolated copy,
	// workspaces/<id>/children/<child>/..., the widening stops at that one
	// copy folder. The project's work tree, children/ itself and every
	// sibling copy stay on the denied side.
	if len(parts) >= 4 && strings.EqualFold(parts[0], "workspaces") && parts[1] != "" &&
		parts[2] == isolationCopiesDirName && parts[3] != "" {
		return filepath.Join(cleanHome, "workspaces", parts[1], parts[2], parts[3])
	}
	if len(parts) >= 3 && strings.EqualFold(parts[0], "workspaces") && parts[1] != "" {
		return filepath.Join(cleanHome, "workspaces", parts[1], workspaceWorkDirName)
	}
	return path
}

// isolationCopiesDirName is the workspace folder that holds helpers'
// isolated copies (pkg/agent isolation_copy.go isolationCopiesFolder).
const isolationCopiesDirName = "children"

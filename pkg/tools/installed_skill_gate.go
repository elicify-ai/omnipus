// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// Skills & Tools V-6: a refused installed skill folder names the setting
// that refuses it. The folders are computed beside the loadable set in
// resolveTurnSkillAuthority and carried in HomeGuard.InstalledSkillGates;
// they widen and narrow nothing. Where the predicate already refused a path
// (resolvePath.protectedPathDenial, bash's protected-operand leg) the refusal
// uses the gate's sentence instead of the generic protected-file text.

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

// errInstalledSkillGated is the class of an installed-skill refusal.
var errInstalledSkillGated = errors.New("installed skill gated")

// installedSkillGateError carries the exact refusal text of one gate.
type installedSkillGateError struct{ gate fspolicy.ProjectSkillGate }

func (e *installedSkillGateError) Error() string { return e.gate.Reason }

func (e *installedSkillGateError) Unwrap() error { return errInstalledSkillGated }

// InstalledSkillAskText is the refusal of an installed skill whose outcome is
// still ask_pending for the agent: the C-25 ask text without "project".
func InstalledSkillAskText(slug string) string {
	return "`" + slug + "` is a skill this agent may not use yet. Approve it when it is loaded, or change its permission in Skills & Tools."
}

// InstalledSkillDenyText is the refusal of an installed skill this agent may
// not use: the C-11 sentence, plus where to change it.
func InstalledSkillDenyText(slug string, reason SkillDenyReason) string {
	text := SkillRefusalText(slug, reason)
	switch reason {
	case SkillDenyPermission:
		return text + " Change its permission there to use it."
	case SkillDenyTrust:
		return text + " Change that setting there to use it."
	}
	return text
}

// installedSkillGate builds the gate of one refused installed skill folder.
// folder must be the real path; ok is false for an outcome that refuses
// nothing.
func installedSkillGate(folder, slug string, d SkillDecision) (fspolicy.ProjectSkillGate, bool) {
	switch d.Outcome {
	case SkillOutcomeAskPending:
		return fspolicy.ProjectSkillGate{Folder: folder, Slug: slug, Outcome: fspolicy.ProjectSkillGateAsk, Reason: InstalledSkillAskText(slug)}, true
	case SkillOutcomeDeny:
		return fspolicy.ProjectSkillGate{Folder: folder, Slug: slug, Outcome: fspolicy.ProjectSkillGateDeny, Reason: InstalledSkillDenyText(slug, d.Reason)}, true
	}
	return fspolicy.ProjectSkillGate{}, false
}

// installedSkillGates returns the gates of the refused installed skills under
// skillsDir. A folder whose real path cannot be read gets no gate: it keeps
// the generic refusal, which still refuses it.
func installedSkillGates(skillsDir string, refused []refusedSkill) []fspolicy.ProjectSkillGate {
	var gates []fspolicy.ProjectSkillGate
	for _, r := range refused {
		folder, err := installedSkillFolderRealpath(skillsDir, r.slug)
		if err != nil {
			// No gate: the folder keeps the generic refusal, which still
			// refuses it. Only the sentence naming the setting is lost.
			logger.WarnCF("tools", "skills authority: refused installed skill folder unreadable; it keeps the generic refusal",
				map[string]any{"skill": r.slug, "error": err.Error()})
			continue
		}
		if g, ok := installedSkillGate(folder, r.slug, r.decision); ok {
			gates = append(gates, g)
		}
	}
	return gates
}

// installedSkillFolderRealpath returns the real path of an existing installed
// skill folder. It resolves through the sanctioned realpath layer
// (resolvepath.go), not a direct filepath.EvalSymlinks (FR-034's chokepoint
// rule; the lint allowlist is not widened). The must-exist check keeps the
// EvalSymlinks contract: a missing folder or a dangling link is an error, so
// the resolver's not-yet-existing-leaf fallback never invents a folder.
func installedSkillFolderRealpath(skillsDir, slug string) (string, error) {
	folder := filepath.Join(skillsDir, slug)
	if _, err := os.Stat(folder); err != nil {
		return "", err
	}
	return resolveRealpathUnderWorkDir(folder, skillsDir)
}

// installedSkillOperandRefusal is bash's sentence for an operand the
// protected-operand leg already refused that lies in a gated installed skill
// folder.
func installedSkillOperandRefusal(p string, policy fspolicy.FSPolicy) (string, bool) {
	g, ok := fspolicy.InstalledSkillGateFor(p, policy)
	if !ok {
		if resolved, err := resolvePathAgainstExistingAncestor(p); err == nil && resolved != p {
			g, ok = fspolicy.InstalledSkillGateFor(resolved, policy)
		}
	}
	if !ok {
		return "", false
	}
	return "Command blocked: " + g.Reason, true
}

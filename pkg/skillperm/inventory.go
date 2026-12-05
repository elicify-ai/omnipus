// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package skillperm

// The skills the self-heal gives keys to: the installed skills of a home and
// the project skills of every workspace (C-2, C-19).

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// readProjectSkillKeys lists the project skill keys of every workspace of
// home. A workspace whose mounts cannot be read in full is left out, and so
// is every workspace when the workspace list cannot be read; each is logged
// at Warn. The heal only adds keys, so a skipped workspace gets its keys at
// a later heal.
func readProjectSkillKeys(home string) []string {
	ids, err := workspace.ListWorkspaceIDs(home)
	if err != nil {
		logger.WarnCF(logComponent, "skill self-heal: the list of workspaces could not be read; project skills are healed later",
			map[string]any{"error": err.Error()})
		return nil
	}
	sort.Strings(ids)
	var out []string
	for _, w := range ids {
		keys, complete := workspaceProjectKeys(home, w)
		if !complete {
			logger.WarnCF(logComponent, "skill self-heal: the project skills of a workspace could not be read; they are healed later",
				map[string]any{"workspace_id": w})
			continue
		}
		out = append(out, sortedKeys(keys)...)
	}
	return out
}

// readInstalledSkills lists the installed skill keys of home. A missing
// skills folder is empty and complete; any other read error is returned.
func readInstalledSkills(home string) ([]string, error) {
	root := filepath.Join(home, "skills")
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return []string{}, fmt.Errorf("list %s: %w", root, err)
	}
	out := []string{}
	var firstErr error
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		_, statErr := os.Stat(filepath.Join(root, e.Name(), "SKILL.md"))
		switch {
		case statErr == nil:
			out = append(out, config.NormalizeSkillKey(e.Name()))
		case errors.Is(statErr, os.ErrNotExist):
		default:
			if firstErr == nil {
				firstErr = fmt.Errorf("read %s: %w", filepath.Join(e.Name(), "SKILL.md"), statErr)
			}
		}
	}
	sort.Strings(out)
	return out, firstErr
}

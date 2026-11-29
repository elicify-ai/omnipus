// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package skillperm

// Skills & Tools C-19 inventory rule (review NM-02): a conversion that turns
// an old Skill value into one value per skill needs every skill, so the list
// is read with errors kept. "Could not be read" is never "empty": only a
// missing skills folder counts as empty and complete.

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// ReadSkillInventory lists the installed skills of home and the project
// skills of every workspace. Complete is false, with the observed cause,
// when the skills folder, a skill's SKILL.md, the workspace list, a mount
// record or a mount folder cannot be read in full.
func ReadSkillInventory(home string) config.SkillInventory {
	inv := config.SkillInventory{ProjectByWorkspace: map[string][]string{}, Complete: true}
	installed, err := readInstalledSkills(home)
	if err != nil {
		markIncomplete(&inv, config.SkillListSkillsFolderUnreadable, "", "the installed skills",
			"the skills folder can't be read ("+err.Error()+")")
	}
	inv.Installed = installed
	ids, err := workspace.ListWorkspaceIDs(home)
	if err != nil {
		markIncomplete(&inv, config.SkillListWorkspaceListUnreadable, "", "your workspaces",
			"the list of workspaces can't be read ("+err.Error()+")")
		return inv
	}
	sort.Strings(ids)
	for _, w := range ids {
		keys, reason, cause := workspaceProjectKeysChecked(home, w)
		if reason != "" {
			markIncomplete(&inv, reason, w, workspacePlace(home, w), cause)
			continue
		}
		if len(keys) > 0 {
			inv.ProjectByWorkspace[w] = sortedKeys(keys)
		}
	}
	return inv
}

// markIncomplete records the first observed cause; later ones only keep the
// list incomplete.
func markIncomplete(inv *config.SkillInventory, reason, workspaceID, place, cause string) {
	if !inv.Complete {
		return
	}
	inv.Complete = false
	inv.Reason, inv.WorkspaceID, inv.Place, inv.Incomplete = reason, workspaceID, place, cause
}

// workspacePlace is the workspace's display name, or its id when it has
// none.
func workspacePlace(home, w string) string {
	if name, _, ok := workspace.LoadTitle(home, w); ok && name != "" {
		return name
	}
	return w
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

// agentProjectSkills lists the project skills of the workspaces agent id
// belongs to. complete is false, with the cause, when one of them cannot be
// read in full.
func agentProjectSkills(home, id string) (keys []string, complete bool, cause string) {
	ws, _ := workspace.FindAllForAgent(home, id)
	sort.Strings(ws)
	for _, w := range ws {
		found, reason, why := workspaceProjectKeysChecked(home, w)
		if reason != "" {
			return nil, false, why
		}
		keys = append(keys, sortedKeys(found)...)
	}
	return keys, true, ""
}

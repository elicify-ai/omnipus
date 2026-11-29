// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package skillperm

// Skills & Tools C-23 and FR-080: a deleted workspace or a removed project
// folder takes its project:<W>/<slug> keys out of sandbox.skill_policies,
// sandbox.skill_visibility and every agent's skills.policies at the next
// reconcile (the self-heal). A key is removed only on a complete answer: its
// workspace no longer exists, or every mount of the workspace was read in
// full and none holds the slug. A workspace whose mounts cannot be read in
// full keeps its keys.
//
// The config maps are edited inside UpdateConfigFile. Agent records are
// cleaned afterwards, record by record through agentstore.Store.UpdateRaw:
// inside each record's own lock the gone keys are checked again, so a key
// whose skill came back, or an override stored meanwhile, stays (W4-02).

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// GoneProjectKeys returns the project keys among keys whose workspace or
// folder is gone, by the same complete-answer rule as the self-heal. The
// gateway uses it to drop those keys from the live agent copies in the step
// that heals the stored maps.
func GoneProjectKeys(home string, keys []string) (map[string]struct{}, error) {
	return goneProjectKeys(home, keys)
}

// goneProjectKeys returns the project keys among keys whose workspace or
// folder is gone. It fails when the workspace list cannot be read.
func goneProjectKeys(home string, keys []string) (map[string]struct{}, error) {
	byWorkspace := map[string][]string{}
	for _, k := range keys {
		if w, _, ok := config.ParseProjectSkillKey(k); ok {
			byWorkspace[w] = append(byWorkspace[w], k)
		}
	}
	gone := map[string]struct{}{}
	if len(byWorkspace) == 0 {
		return gone, nil
	}
	ids, err := workspace.ListWorkspaceIDs(home)
	if err != nil {
		return nil, fmt.Errorf("skillperm: list workspaces for project skill keys: %w", err)
	}
	exists := keySetRaw(ids)
	for w, wkeys := range byWorkspace {
		if _, ok := exists[w]; !ok {
			for _, k := range wkeys {
				gone[k] = struct{}{}
			}
			continue
		}
		present, complete := workspaceProjectKeys(home, w)
		if !complete {
			continue
		}
		for _, k := range wkeys {
			if _, ok := present[config.NormalizeSkillKey(k)]; !ok {
				gone[k] = struct{}{}
			}
		}
	}
	return gone, nil
}

// workspaceProjectKeys lists the project keys of workspace w's mounts.
// complete is false when a mount record or a mount could not be read in full.
func workspaceProjectKeys(home, w string) (map[string]struct{}, bool) {
	keys, reason, _ := workspaceProjectKeysChecked(home, w)
	return keys, reason == ""
}

// workspaceProjectKeysChecked lists the project keys of workspace w's
// mounts. reason is empty when the answer is complete; otherwise it is
// mount_record_unreadable or mount_unavailable, with the observed cause.
func workspaceProjectKeysChecked(home, w string) (keys map[string]struct{}, reason, cause string) {
	mounts, ok, dropped := workspace.LoadMountsWithDropStatus(home, w)
	if !ok || dropped {
		return nil, config.SkillListMountRecordUnreadable, "the folder list of workspace " + w + " can't be read"
	}
	pm := make([]skills.ProjectMount, 0, len(mounts))
	for _, m := range mounts {
		pm = append(pm, skills.ProjectMount{Name: m.Name, Root: m.HostPath})
	}
	shelf, _, err := skills.MergeProjectSkillsChecked(pm)
	if err != nil {
		logger.WarnCF(logComponent, "project skill keys: a mount could not be read in full; its workspace keeps its keys",
			map[string]any{"workspace_id": w, "error": err.Error()})
		return nil, config.SkillListMountUnavailable, "a folder of workspace " + w + " isn't available (" + err.Error() + ")"
	}
	out := make(map[string]struct{}, len(shelf))
	for _, ps := range shelf {
		out[config.ProjectSkillKey(w, ps.ID)] = struct{}{}
	}
	return out, "", ""
}

func keySetRaw(names []string) map[string]struct{} {
	out := make(map[string]struct{}, len(names))
	for _, n := range names {
		out[n] = struct{}{}
	}
	return out
}

// removeKeys deletes every key of gone from m and reports whether one was
// deleted.
func removeKeys(m map[string]any, gone map[string]struct{}) bool {
	removed := false
	for k := range m {
		if _, ok := gone[k]; ok {
			delete(m, k)
			removed = true
		}
	}
	return removed
}

// agentRecordIDs lists the agent record ids of home, sorted.
func agentRecordIDs(home string) ([]string, error) {
	dir := agentstore.RecordsDir(home)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("skillperm: list agent records: %w", err)
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".json") || strings.HasPrefix(name, ".") {
			continue
		}
		out = append(out, strings.TrimSuffix(name, ".json"))
	}
	sort.Strings(out)
	return out, nil
}

// removeGoneProjectKeysFromConfig removes the gone project keys from the two
// raw config maps and reports whether one changed.
func removeGoneProjectKeysFromConfig(home string, rawPolicies, rawVisibility map[string]any) (bool, error) {
	var keys []string
	for k := range rawPolicies {
		keys = append(keys, k)
	}
	for k := range rawVisibility {
		keys = append(keys, k)
	}
	gone, err := goneProjectKeys(home, keys)
	if err != nil || len(gone) == 0 {
		return false, err
	}
	changed := removeKeys(rawPolicies, gone)
	changed = removeKeys(rawVisibility, gone) || changed
	return changed, nil
}

// removeGoneProjectKeysFromAgents removes, record by record, the project keys
// whose workspace or folder is gone from each agent's skills.policies. Each
// record is read and checked inside its own lock; with an incomplete answer
// nothing is removed from it. A record that cannot be read is left as it is.
func removeGoneProjectKeysFromAgents(home string) error {
	ids, err := agentRecordIDs(home)
	if err != nil {
		return err
	}
	store := agentstore.New(home)
	var errs []error
	for _, id := range ids {
		_, uerr := store.UpdateRaw(id, func(converted []byte) ([]byte, error) {
			var rec map[string]any
			if json.Unmarshal(converted, &rec) != nil {
				return nil, nil
			}
			policies := childMap(childMap(childMap(rec, "tools"), "skills"), "policies")
			keys := make([]string, 0, len(policies))
			for k := range policies {
				keys = append(keys, k)
			}
			gone, gerr := goneProjectKeys(home, keys)
			if gerr != nil {
				return nil, gerr
			}
			if !removeKeys(policies, gone) {
				return converted, nil
			}
			return json.MarshalIndent(rec, "", "  ")
		})
		if uerr != nil {
			errs = append(errs, fmt.Errorf("remove project skill keys from %s: %w", filepath.Base(id), uerr))
		}
	}
	return errors.Join(errs...)
}

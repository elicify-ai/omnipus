// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package skillperm

// Skills & Tools C-2 self-heal of the two skill maps, the skills twin of
// ReconcileToolPolicyCeiling. It runs inside config.UpdateConfigFile, after
// the caller's change, on every load and every write of config.json. It
// never overwrites a stored value, an unrecognised one included (C-3). It
// also removes the project
// keys of a deleted workspace or a removed project folder
// (project_keys_gone.go, FR-080), and gives a tool or MCP server with no
// stored level its fresh-install starting level (C-6, Dataset D7 row 18).
// It is otherwise additive and never overwrites: a skill key with no stored
// permission gets ask (ST-Q3 B), except a built-in skill shipped by a newer
// release, which gets allow, its shipped default (ST-Q10 A); a key with no
// stored level gets name_and_description.
//
// "Shipped by a newer release" needs a memory of the built-ins this home
// already had: system/known-builtin-skills.json. The heal only reads it
// (inside the config.json lock). Its growth is work outside config.json and
// runs after UpdateConfigFile returned without an error, committed or not:
// under its own path mutex and sidecar lock it re-reads the stored set and
// writes the union with the built-ins installed and healed in this run, never
// a smaller or older set (W4-02, R5-02). A first record is seeded from the
// built-ins that already hold a stored permission.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/fileutil"
	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/skills"
)

const knownBuiltinsName = "known-builtin-skills.json"

type knownBuiltinsRecord struct {
	Keys []string `json:"keys"`
}

func init() {
	config.RegisterSkillMapHeal(func(home string, m map[string]any) (bool, func() error, error) {
		return healSkillMaps(home, m, skills.DefaultSkillNames())
	})
}

// HealSkillMaps runs the C-2 self-heal on a config.json document m of home,
// in place, and reports whether it changed m. It writes nothing outside m;
// config.UpdateConfigFile runs it (with its work outside config.json) on
// every load and write.
func HealSkillMaps(home string, m map[string]any) (changed bool, err error) {
	changed, _, err = healSkillMaps(home, m, skills.DefaultSkillNames())
	return changed, err
}

// HealConfigFile runs the heal on the config.json at configPath through the
// one writer (a write with no change of its own) and returns the stored
// skill maps afterwards, for the caller's in-memory config.
func HealConfigFile(configPath string) (policies, visibility map[string]string, err error) {
	if _, updateErr := config.UpdateConfigFile(configPath, nil); updateErr != nil {
		return nil, nil, fmt.Errorf("skillperm: self-heal: %w", updateErr)
	}
	view, err := config.ReadConfigView(configPath)
	if err != nil {
		return nil, nil, fmt.Errorf("skillperm: self-heal: read %s: %w", filepath.Base(configPath), err)
	}
	var doc struct {
		Sandbox struct {
			SkillPolicies   map[string]string `json:"skill_policies"`
			SkillVisibility map[string]string `json:"skill_visibility"`
		} `json:"sandbox"`
	}
	if err := json.Unmarshal(view, &doc); err != nil {
		return nil, nil, fmt.Errorf("skillperm: self-heal: parse %s: %w", filepath.Base(configPath), err)
	}
	policies, visibility = doc.Sandbox.SkillPolicies, doc.Sandbox.SkillVisibility
	if policies == nil {
		policies = map[string]string{}
	}
	if visibility == nil {
		visibility = map[string]string{}
	}
	return policies, visibility, nil
}

func healSkillMaps(home string, m map[string]any, builtins []string) (bool, func() error, error) {
	sandbox := childMap(m, "sandbox")
	rawPolicies := childMap(sandbox, "skill_policies")
	rawVisibility := childMap(sandbox, "skill_visibility")
	rawToolVisibility := childMap(sandbox, "tool_visibility")

	recordPath := knownBuiltinsPath(home)
	installedKeys, listErr := readInstalledSkills(home)
	if listErr != nil {
		logger.WarnCF(logComponent, "skill self-heal: some installed skills could not be listed; only the listed ones are healed",
			map[string]any{"error": listErr.Error()})
	}
	installed, seeded, installedBuiltins, err := classifyInstalled(home, installedKeys, rawPolicies, builtins)
	if err != nil {
		return false, nil, err
	}
	for _, k := range readProjectSkillKeys(home) {
		installed[k] = false
	}

	removed, err := removeGoneProjectKeysFromConfig(home, rawPolicies, rawVisibility)
	if err != nil {
		return false, nil, err
	}
	healedPolicies, healedVisibility := config.ReconcileSkillPolicyMaps(
		stringValues(rawPolicies), stringValues(rawVisibility), installed)
	added := addMissing(rawPolicies, healedPolicies)
	added = addMissing(rawVisibility, healedVisibility) || added
	added = healToolLevels(m, rawToolVisibility) || added

	changed := added || removed
	if changed {
		attachMap(m, "sandbox", sandbox)
		attachNonEmpty(sandbox, "skill_policies", rawPolicies)
		attachNonEmpty(sandbox, "skill_visibility", rawVisibility)
		attachNonEmpty(sandbox, "tool_visibility", rawToolVisibility)
	}
	effects := func() error {
		var errs []error
		if err := growKnownBuiltins(recordPath, seeded, installedBuiltins); err != nil {
			errs = append(errs, err)
		}
		if err := removeGoneProjectKeysFromAgents(home); err != nil {
			errs = append(errs, err)
		}
		return errors.Join(errs...)
	}
	return changed, effects, nil
}

// healToolLevels gives each static tool and each MCP server without a stored
// level its fresh-install starting level (C-6, D7 row 18). A server is
// covered by an exact or wildcard key that matches its tools.
func healToolLevels(m map[string]any, visibility map[string]any) bool {
	stored := stringValues(visibility)
	added := false
	for _, name := range sortedKeys(config.DefaultToolPolicyCeiling()) {
		if _, ok := visibility[name]; ok {
			continue
		}
		visibility[name] = config.FreshInstallToolLevel(name)
		added = true
	}
	servers := childMap(childMap(childMap(m, "tools"), "mcp"), "servers")
	for _, id := range sortedKeys(servers) {
		if config.ResolvePolicyFromMap(config.MCPServerProbe(id), stored) != "" {
			continue
		}
		key := config.MCPServerWildcardKey(id)
		if _, ok := visibility[key]; ok {
			continue
		}
		visibility[key] = config.FreshInstallServerLevel()
		added = true
	}
	return added
}

func attachMap(m map[string]any, key string, v map[string]any) {
	if _, ok := m[key].(map[string]any); !ok {
		m[key] = v
	}
}

func attachNonEmpty(m map[string]any, key string, v map[string]any) {
	if len(v) == 0 {
		return
	}
	attachMap(m, key, v)
}

func knownBuiltinsPath(home string) string {
	return filepath.Join(home, "system", knownBuiltinsName)
}

// classifyInstalled is the one ST-Q10 A / R5-02 rule: it maps each installed
// skill key to whether it is a built-in skill shipped by a newer release, a
// current built-in the known-builtins record of home does not hold (with no
// record: one that holds no stored permission). The heal and the permissions
// read model (CompleteSkillMaps) both take their C-2 defaults from it. It
// writes nothing; seeded and installedBuiltins are what the heal's growth
// step records.
func classifyInstalled[V any](home string, installedKeys []string, storedPolicies map[string]V, builtins []string) (
	installed map[string]bool, seeded, installedBuiltins map[string]struct{}, err error,
) {
	known, seeded, err := readKnownBuiltins(knownBuiltinsPath(home), builtins, storedPolicies)
	if err != nil {
		return nil, nil, nil, err
	}
	current := keySet(builtins)
	installed = map[string]bool{}
	installedBuiltins = map[string]struct{}{}
	for _, raw := range installedKeys {
		k := config.NormalizeSkillKey(raw)
		if k == "" {
			continue
		}
		_, isBuiltin := current[k]
		_, wasKnown := known[k]
		installed[k] = isBuiltin && !wasKnown
		if isBuiltin {
			installedBuiltins[k] = struct{}{}
		}
	}
	return installed, seeded, installedBuiltins, nil
}

// CompleteSkillMaps is the C-2 read model of the two skill maps: the stored
// maps, with every key of installedKeys that has no stored value completed
// at the value the heal gives it (config.ReconcileSkillPolicyMaps with
// classifyInstalled): allow for a built-in skill of a newer release, ask for
// any other skill, name_and_description for the level. It writes nothing,
// neither config.json nor the known-builtins record, so a read between an
// install and the next write shows what that write stores (R5-02, ST-Q3 B).
func CompleteSkillMaps(home string, installedKeys []string, policies, visibility map[string]string) (
	map[string]string, map[string]string, error,
) {
	installed, _, _, err := classifyInstalled(home, installedKeys, policies, skills.DefaultSkillNames())
	if err != nil {
		return nil, nil, err
	}
	outPolicies, outVisibility := config.ReconcileSkillPolicyMaps(policies, visibility, installed)
	return outPolicies, outVisibility, nil
}

// CompletePersistedSkillSettings returns s with its global skill
// permissions completed, by CompleteSkillMaps, for every installed skill of
// home that has no stored value: the C-2 read model for the readers that
// decide per agent (GET /agents/{id}/tools, get_agent), so they show the
// value the next write stores. A stored value is kept as it is, an
// unrecognised one read as deny included (C-3). It writes nothing.
func CompletePersistedSkillSettings(home string, s config.PersistedSkillSettings) (config.PersistedSkillSettings, error) {
	installed, err := skills.InstalledSkillKeys(filepath.Join(home, "skills"))
	if err != nil {
		return s, fmt.Errorf("skillperm: list installed skills: %w", err)
	}
	policies, _, err := CompleteSkillMaps(home, installed, s.Policies, nil)
	if err != nil {
		return s, err
	}
	s.Policies = policies
	return s, nil
}

// readKnownBuiltins reads the record without taking its lock (an atomic
// write is never seen torn). With no record, the first record is seeded in
// memory from the built-ins that already hold a stored permission; seeded
// is that set, written by the growth step.
func readKnownBuiltins[V any](path string, builtins []string, storedPolicies map[string]V) (known, seeded map[string]struct{}, err error) {
	raw, err := os.ReadFile(path)
	if err == nil {
		var rec knownBuiltinsRecord
		if parseErr := json.Unmarshal(raw, &rec); parseErr != nil {
			return nil, nil, fmt.Errorf("skillperm: parse %s: %w", knownBuiltinsName, parseErr)
		}
		return keySet(rec.Keys), nil, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, fmt.Errorf("skillperm: read %s: %w", knownBuiltinsName, err)
	}
	known = map[string]struct{}{}
	for k := range keySet(builtins) {
		if _, stored := storedPolicies[k]; stored {
			known[k] = struct{}{}
		}
	}
	return known, known, nil
}

var knownBuiltinsLocks sync.Map // cleaned path -> *sync.Mutex

// growKnownBuiltins re-reads the stored record under its own path mutex and
// sidecar lock and writes the union of the stored set, the seed (only when
// no record exists yet) and the built-ins installed in this run. It writes
// nothing when that adds nothing and never a smaller set.
func growKnownBuiltins(path string, seed, installedBuiltins map[string]struct{}) error {
	muAny, _ := knownBuiltinsLocks.LoadOrStore(filepath.Clean(path), &sync.Mutex{})
	mu, ok := muAny.(*sync.Mutex)
	if !ok {
		return fmt.Errorf("skillperm: lock table holds %T for %s, not a mutex", muAny, path)
	}
	mu.Lock()
	defer mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("skillperm: create %s: %w", filepath.Dir(path), err)
	}
	return fileutil.WithFlock(fileutil.SidecarLockPath(path), func() error {
		stored := map[string]struct{}{}
		exists := false
		raw, err := os.ReadFile(path)
		switch {
		case err == nil:
			var rec knownBuiltinsRecord
			if parseErr := json.Unmarshal(raw, &rec); parseErr != nil {
				return fmt.Errorf("skillperm: parse %s: %w", knownBuiltinsName, parseErr)
			}
			stored = keySet(rec.Keys)
			exists = true
		case !errors.Is(err, os.ErrNotExist):
			return fmt.Errorf("skillperm: read %s: %w", knownBuiltinsName, err)
		}
		union := make(map[string]struct{}, len(stored)+len(installedBuiltins))
		for k := range stored {
			union[k] = struct{}{}
		}
		if !exists {
			for k := range seed {
				union[k] = struct{}{}
			}
		}
		for k := range installedBuiltins {
			union[k] = struct{}{}
		}
		if exists && len(union) == len(stored) {
			return nil
		}
		return writeKnownBuiltins(path, union)
	})
}

func writeKnownBuiltins(path string, known map[string]struct{}) error {
	raw, err := json.MarshalIndent(knownBuiltinsRecord{Keys: sortedKeys(known)}, "", "  ")
	if err != nil {
		return fmt.Errorf("skillperm: encode %s: %w", knownBuiltinsName, err)
	}
	if err := fileutil.WriteFileAtomic(path, raw, 0o600); err != nil {
		return fmt.Errorf("skillperm: write %s: %w", knownBuiltinsName, err)
	}
	return nil
}

func keySet(names []string) map[string]struct{} {
	out := make(map[string]struct{}, len(names))
	for _, n := range names {
		if k := config.NormalizeSkillKey(n); k != "" {
			out[k] = struct{}{}
		}
	}
	return out
}

// stringValues copies the string entries of a raw config map; a key whose
// value is not a string is kept with an empty value so the heal never
// replaces it.
func stringValues(m map[string]any) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		s, _ := v.(string)
		out[k] = s
	}
	return out
}

// addMissing writes into raw every healed key raw does not hold and reports
// whether it added one.
func addMissing(raw map[string]any, healed map[string]string) bool {
	keys := make([]string, 0, len(healed))
	for k := range healed {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	added := false
	for _, k := range keys {
		if _, ok := raw[k]; !ok {
			raw[k] = healed[k]
			added = true
		}
	}
	return added
}

const logComponent = "skillperm"

func childMap(m map[string]any, key string) map[string]any {
	if c, ok := m[key].(map[string]any); ok {
		return c
	}
	return map[string]any{}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

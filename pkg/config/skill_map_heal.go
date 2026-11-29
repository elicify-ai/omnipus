// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// Skills & Tools C-2: the skill-map self-heal runs inside UpdateConfigFile
// (config_file_write.go), after the C-19 conversion, on every load and every
// write. It needs the installed skills of the home and the built-in skill
// names, which live in pkg/skills; pkg/skills imports this package, so the
// heal itself lives in pkg/skillperm and registers with RegisterSkillMapHeal.

// ApplyHealedSkillKeys brings an in-memory skill map in line with the map
// the heal left on disk: it adds every key of healed that dst does not hold
// and drops every project key (project:<W>/<slug>) of dst that healed no
// longer holds, because the heal removed it with its workspace or folder
// (FR-080). Stored values are never overwritten. A nil healed (the heal did
// not run) changes nothing.
func ApplyHealedSkillKeys(dst, healed map[string]string) map[string]string {
	if healed == nil {
		return dst
	}
	for k := range dst {
		if _, _, project := ParseProjectSkillKey(k); !project {
			continue
		}
		if _, ok := healed[k]; !ok {
			delete(dst, k)
		}
	}
	for k, v := range healed {
		if _, ok := dst[k]; ok {
			continue
		}
		if dst == nil {
			dst = make(map[string]string, len(healed))
		}
		dst[k] = v
	}
	return dst
}

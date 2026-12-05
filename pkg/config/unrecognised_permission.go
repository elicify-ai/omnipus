// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// Skills & Tools C-3 "Unrecognised stored values read as Deny" (CA ruling
// Q-A, FR-098). A stored trust or permission value outside the current words
// acts exactly as a stored deny in that place. The load goes on, the file is
// never rewritten for it, and the first load in a process that finds a value
// writes one Error line that names the file and the key path, never the
// stored text (ST-11: once per process per file and key path; later loads of
// the same file stay silent, also after the value was fixed and broken again).

import (
	"path/filepath"
	"sort"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// UnrecognisedValue is the audit old value of a save that replaced an
// unrecognised stored value (C-2): never the stored text.
const UnrecognisedValue = "unrecognised"

// IsRecognisedSkillTrust reports whether a stored sandbox.skill_trust value
// is one of the current words. "" is the fresh-install default and also
// counts as recognised (it reads as ask).
func IsRecognisedSkillTrust(stored string) bool {
	switch SkillTrustLevel(stored) {
	case "", SkillTrustAllow, SkillTrustAsk, SkillTrustDeny:
		return true
	}
	return false
}

// IsRecognisedToolPermission reports whether a stored permission of tool is
// recognised: allow, ask or deny, and for the Skill tool allow only. ""
// is not recognised.
func IsRecognisedToolPermission(tool, stored string) bool {
	if tool == SkillToolName {
		return ToolPolicy(stored) == ToolPolicyAllow
	}
	return isToolPolicyValue(stored)
}

// IsRecognisedSkillPermission reports whether a stored skill permission is
// allow, ask or deny. "" is not recognised.
func IsRecognisedSkillPermission(stored string) bool { return isToolPolicyValue(stored) }

// ToolPermissionOf is the permission a stored tool value acts as: the value
// when recognised, deny otherwise.
func ToolPermissionOf(tool, stored string) ToolPolicy {
	if IsRecognisedToolPermission(tool, stored) {
		return ToolPolicy(stored)
	}
	return ToolPolicyDeny
}

// SkillPermissionOf is the permission a stored skill value acts as: the
// value when recognised, deny otherwise.
func SkillPermissionOf(stored string) ToolPolicy {
	if IsRecognisedSkillPermission(stored) {
		return ToolPolicy(stored)
	}
	return ToolPolicyDeny
}

// UnrecognisedPermissionMessage is the sentence of the Error line (C-3).
func UnrecognisedPermissionMessage(file, keyPath string) string {
	return "Unrecognised permission value in " + file + " at " + keyPath +
		"; Omnipus treats it as Deny until it is saved again."
}

// unrecognisedLogged holds the file and key paths whose Error line this
// process has already written (ST-11). It is never cleared.
var unrecognisedLogged = struct {
	sync.Mutex
	seen map[string]struct{}
}{seen: map[string]struct{}{}}

// logUnrecognisedPermission writes the Error line the first time this process
// sees the file and key path; later calls for the same pair write nothing
// (ST-11). The sentence carries the file and the key path; no field repeats
// them or carries the value.
func logUnrecognisedPermission(file, keyPath string) {
	key := file + "\x00" + keyPath
	unrecognisedLogged.Lock()
	_, done := unrecognisedLogged.seen[key]
	if !done {
		unrecognisedLogged.seen[key] = struct{}{}
	}
	unrecognisedLogged.Unlock()
	if done {
		return
	}
	logger.ErrorCF("config", UnrecognisedPermissionMessage(file, keyPath), nil)
}

func absolutePath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// normalizeSandboxPermissions makes every unrecognised trust or permission
// value of a decoded config.json read as deny, in memory only. path is the
// file the values came from; when it is not "" each value is logged once.
func normalizeSandboxPermissions(s *OmnipusSandboxConfig, path string) {
	var report func(keyPath string)
	if path != "" {
		file := absolutePath(path)
		report = func(keyPath string) { logUnrecognisedPermission(file, keyPath) }
	}
	if !IsRecognisedSkillTrust(string(s.SkillTrust)) {
		s.SkillTrust = SkillTrustDeny
		if report != nil {
			report("sandbox.skill_trust")
		}
	}
	for _, k := range sortedMapKeys(s.ToolPolicies) {
		if !IsRecognisedToolPermission(k, s.ToolPolicies[k]) {
			s.ToolPolicies[k] = string(ToolPolicyDeny)
			if report != nil {
				report("sandbox.tool_policies." + k)
			}
		}
	}
	for _, k := range sortedMapKeys(s.SkillPolicies) {
		if !IsRecognisedSkillPermission(s.SkillPolicies[k]) {
			s.SkillPolicies[k] = string(ToolPolicyDeny)
			if report != nil {
				report("sandbox.skill_policies." + k)
			}
		}
	}
}

// NormalizeAgentPermissions makes every unrecognised value of an agent
// record's tools.builtin.policies and tools.skills.policies read as deny,
// in place. file is the record's path; when it is not "" each value is
// logged once (a load of the record). The tool settings and maps are
// replaced, never edited, so another copy of the record that shares them
// keeps its stored values.
func NormalizeAgentPermissions(a *AgentConfig, file string) {
	if a == nil || a.Tools == nil {
		return
	}
	var report func(keyPath string)
	if file != "" {
		abs := absolutePath(file)
		report = func(keyPath string) { logUnrecognisedPermission(abs, keyPath) }
	}
	tools := *a.Tools
	changed := false
	if next, ok := normalizePolicyMap(tools.Builtin.Policies, "tools.builtin.policies.", true, report); ok {
		tools.Builtin.Policies = next
		changed = true
	}
	if tools.Skills != nil {
		if next, ok := normalizePolicyMap(tools.Skills.Policies, "tools.skills.policies.", false, report); ok {
			skills := *tools.Skills
			skills.Policies = next
			tools.Skills = &skills
			changed = true
		}
	}
	if changed {
		a.Tools = &tools
	}
}

func normalizePolicyMap(m map[string]ToolPolicy, prefix string, tools bool, report func(string)) (map[string]ToolPolicy, bool) {
	var out map[string]ToolPolicy
	for _, k := range sortedMapKeys(m) {
		v := string(m[k])
		ok := IsRecognisedSkillPermission(v)
		if tools {
			ok = IsRecognisedToolPermission(k, v)
		}
		if ok {
			continue
		}
		if out == nil {
			out = make(map[string]ToolPolicy, len(m))
			for mk, mv := range m {
				out[mk] = mv
			}
		}
		out[k] = ToolPolicyDeny
		if report != nil {
			report(prefix + k)
		}
	}
	if out == nil {
		return m, false
	}
	return out, true
}

func sortedMapKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

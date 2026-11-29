// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

// Skills & Tools C-19 "Upgrade: each file converts itself, and nothing marks
// the upgrade" (founder rule 2026-11-28). The old values live in config.json
// and in each agent record; each file is converted in one atomic write of
// that same file, decided only by the old-shape values it holds. These are
// the two pure conversions; UpdateConfigFile and agentstore.Store.UpdateRaw
// apply them inside the file's writer lock.
//
// Old-shape values (the only triggers):
//   - config.json: tools.manifest.compressed or tools.manifest.preview_all_lazy
//     present; tools.mcp.servers.<id>.deferred present; sandbox.skill_trust an
//     old word; sandbox.tool_policies.Skill with a value other than allow.
//   - agent record: tools.builtin.policies.Skill present (any value).

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// SkillInventory is the skill list a conversion needs: the installed skills
// and the project skills of every workspace. Complete is false when any part
// could not be read; Incomplete then words the observed cause for the log,
// and Reason, WorkspaceID and Place carry it for SkillListIncompleteError.
type SkillInventory struct {
	Installed          []string
	ProjectByWorkspace map[string][]string
	Complete           bool
	Incomplete         string

	Reason      string
	WorkspaceID string
	Place       string
}

func (inv SkillInventory) incompleteError() *SkillListIncompleteError {
	return &SkillListIncompleteError{Reason: inv.Reason, WorkspaceID: inv.WorkspaceID, Place: inv.Place}
}

// ConfigConversion is what ConvertConfigJSON found. It is never serialized
// and never consulted by a later start.
type ConfigConversion struct {
	Changed  bool
	Deferred bool
	// TrustFrom and TrustTo name a converted old trust word (C-3).
	TrustFrom, TrustTo string
	// KeptKeys are the new keys that already held a value, kept as stored.
	KeptKeys []string
	// KeptSkill is the old global Skill value of a deferred file: the value
	// of every skill without its own value in the view (W-02).
	KeptSkill string
}

// The old trust words (C-3) and their translation.
var oldTrustWords = map[string]string{
	string(SkillTrustBlockUnverified): string(SkillTrustDeny),
	string(SkillTrustWarnUnverified):  string(SkillTrustAsk),
	string(SkillTrustAllowAll):        string(SkillTrustAllow),
}

// oldManifestCompressedDefault is what an absent tools.manifest.compressed
// meant before the switch left the code.
const oldManifestCompressedDefault = true

// hasOldShapeConfig reports whether a config.json document holds an
// old-shape value.
func hasOldShapeConfig(m map[string]any) bool {
	tools := jsonChild(m, "tools")
	manifest := jsonChild(tools, "manifest")
	if _, ok := manifest["compressed"]; ok {
		return true
	}
	if _, ok := manifest["preview_all_lazy"]; ok {
		return true
	}
	for _, server := range jsonChild(jsonChild(tools, "mcp"), "servers") {
		if s, ok := server.(map[string]any); ok {
			if _, ok := s["deferred"]; ok {
				return true
			}
		}
	}
	sandbox := jsonChild(m, "sandbox")
	if trust, ok := sandbox["skill_trust"].(string); ok {
		if _, old := oldTrustWords[trust]; old {
			return true
		}
	}
	if v, ok := jsonChild(sandbox, "tool_policies")["Skill"]; ok && v != string(ToolPolicyAllow) {
		return true
	}
	return false
}

// HasOldShapeConfigJSON reports whether config.json bytes hold an old-shape
// value. Malformed bytes report false.
func HasOldShapeConfigJSON(raw []byte) bool {
	m, err := decodeConfigObject(raw)
	return err == nil && hasOldShapeConfig(m)
}

// ConvertConfigJSON converts a config.json document (C-19 step B). A
// document without an old-shape value is returned byte-identical. Otherwise
// one write adds the new values where they are absent and removes the old
// keys: each skill's global value from the old global Skill value, the trust
// word (C-3), the tool and server levels of Dataset D7 (C-6), mcp_<S>_* = ask
// for each uncovered service (C-18), Skill = allow. A key that already holds
// a value is a person's choice and is kept (KeptKeys). When the document
// holds sandbox.tool_policies.Skill and inv is incomplete, the conversion is
// deferred: out is the in-memory view only (never written), with the old
// Skill value taken out of the tool policies and kept as the fallback of
// every skill without its own value (KeptSkill).
func ConvertConfigJSON(raw []byte, inv SkillInventory) (out []byte, change ConfigConversion, err error) {
	m, err := decodeConfigObject(raw)
	if err != nil {
		return nil, ConfigConversion{}, err
	}
	if !hasOldShapeConfig(m) {
		return raw, ConfigConversion{}, nil
	}
	sandbox, err := jsonObjectAt(m, "sandbox")
	if err != nil {
		return nil, ConfigConversion{}, err
	}
	toolPolicies, err := jsonObjectAt(sandbox, "tool_policies")
	if err != nil {
		return nil, ConfigConversion{}, err
	}
	oldSkillRaw, hasSkill := toolPolicies["Skill"]
	oldSkill, _ := oldSkillRaw.(string)
	deferred := hasSkill && !inv.Complete

	var kept []string
	keep := func(path, stored, planned string) {
		kept = append(kept, path)
		logger.WarnCF("config", "skill permissions conversion: kept a value set before the conversion",
			map[string]any{"key": path, "stored": stored, "planned": planned})
	}
	addAbsent := func(target map[string]any, section, key, value string) {
		cur, present := target[key]
		if !present {
			target[key] = value
			return
		}
		if s, _ := cur.(string); s != value {
			keep(section+"."+key, fmt.Sprint(cur), value)
		}
	}

	change = ConfigConversion{Changed: true, Deferred: deferred}

	if trust, ok := sandbox["skill_trust"].(string); ok {
		if to, old := oldTrustWords[trust]; old {
			sandbox["skill_trust"] = to
			if !deferred {
				change.TrustFrom, change.TrustTo = trust, to
			}
		}
	}

	skills := inventorySkillKeys(inv)
	if hasSkill && !deferred && isToolPolicyValue(oldSkill) {
		skillPolicies, spErr := jsonObjectAt(sandbox, "skill_policies")
		if spErr != nil {
			return nil, ConfigConversion{}, spErr
		}
		for _, k := range skills {
			addAbsent(skillPolicies, "sandbox.skill_policies", k, oldSkill)
		}
	}

	tools, err := jsonObjectAt(m, "tools")
	if err != nil {
		return nil, ConfigConversion{}, err
	}
	manifest := jsonChild(tools, "manifest")
	mcp := jsonChild(tools, "mcp")
	servers := jsonChild(mcp, "servers")
	in := VisibilityConversionInput{
		Compressed:       jsonBool(manifest, "compressed", oldManifestCompressedDefault),
		PreviewAllLazy:   jsonBool(manifest, "preview_all_lazy", false),
		DiscoveryEnabled: jsonBool(jsonChild(mcp, "discovery"), "enabled", false),
		StaticTools:      sortedStringKeys(DefaultToolPolicyCeiling()),
		Skills:           skills,
	}
	serverIDs := sortedStringKeys(servers)
	for _, id := range serverIDs {
		s := VisibilityConversionServer{ID: id}
		if d, ok := jsonChild(servers, id)["deferred"].(bool); ok {
			s.Deferred = &d
		}
		in.Servers = append(in.Servers, s)
	}
	toolVisibility, err := jsonObjectAt(sandbox, "tool_visibility")
	if err != nil {
		return nil, ConfigConversion{}, err
	}
	skillVisibility, err := jsonObjectAt(sandbox, "skill_visibility")
	if err != nil {
		return nil, ConfigConversion{}, err
	}
	skillSet := make(map[string]struct{}, len(skills))
	for _, k := range skills {
		skillSet[k] = struct{}{}
	}
	levels := PlanToolVisibilityConversion(in)
	for _, k := range sortedStringKeys(levels) {
		if _, isSkill := skillSet[k]; isSkill {
			addAbsent(skillVisibility, "sandbox.skill_visibility", k, levels[k])
		} else {
			addAbsent(toolVisibility, "sandbox.tool_visibility", k, levels[k])
		}
	}

	globalMCP := map[string]string{}
	for k, v := range toolPolicies {
		if s, ok := v.(string); ok && strings.HasPrefix(k, "mcp_") {
			globalMCP[k] = s
		}
	}
	coverage := PlanMCPServiceCoverage(globalMCP, serverIDs)
	for _, k := range sortedStringKeys(coverage) {
		addAbsent(toolPolicies, "sandbox.tool_policies", k, coverage[k])
	}

	if deferred {
		delete(toolPolicies, "Skill")
		change.KeptSkill = oldSkill
	} else {
		toolPolicies["Skill"] = string(ToolPolicyAllow)
	}

	delete(manifest, "compressed")
	delete(manifest, "preview_all_lazy")
	for _, id := range serverIDs {
		delete(jsonChild(servers, id), "deferred")
	}

	sort.Strings(kept)
	change.KeptKeys = kept
	out, err = json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, ConfigConversion{}, fmt.Errorf("config: encode converted config.json: %w", err)
	}
	return out, change, nil
}

// inventorySkillKeys is every installed and project skill key, sorted.
func inventorySkillKeys(inv SkillInventory) []string {
	seen := map[string]struct{}{}
	for _, k := range inv.Installed {
		if k = NormalizeSkillKey(k); k != "" {
			seen[k] = struct{}{}
		}
	}
	for _, keys := range inv.ProjectByWorkspace {
		for _, k := range keys {
			if k = NormalizeSkillKey(k); k != "" {
				seen[k] = struct{}{}
			}
		}
	}
	return sortedStringKeys(seen)
}

// ErrAgentRecordDeferred reports that an agent record holds Skill: ask or
// deny and the skill list of its mounts is incomplete: the record is left as
// it is (C-19 inventory rule).
var ErrAgentRecordDeferred = errors.New("config: agent record keeps its old Skill value until every skill of its mounts can be listed")

// AgentRecordMalformedError reports an agent record whose JSON, or whose
// tools, tools.builtin.policies or tools.skills.policies, is not an object.
// The record is left untouched and is never partly converted.
type AgentRecordMalformedError struct{ Cause string }

func (e *AgentRecordMalformedError) Error() string {
	return "config: agent record cannot be converted: " + e.Cause
}

// ConvertAgentRecordJSON converts one agent record (C-19 step A). A record
// without tools.builtin.policies.Skill is returned unchanged. An old
// Skill: ask or deny becomes the agent's override for each granted skill and
// each of projectSkills (its mounts' project skills) that has no value yet,
// then Skill is removed; with inventoryComplete false the record is returned
// unchanged with ErrAgentRecordDeferred. Any other old value (allow) is
// removed and not copied. A malformed record returns
// *AgentRecordMalformedError and is not changed.
func ConvertAgentRecordJSON(raw []byte, projectSkills []string, inventoryComplete bool) (out []byte, changed bool, err error) {
	var rec map[string]any
	if err = json.Unmarshal(raw, &rec); err != nil {
		return raw, false, &AgentRecordMalformedError{Cause: "invalid JSON: " + err.Error()}
	}
	if rec == nil {
		return raw, false, &AgentRecordMalformedError{Cause: "not an object"}
	}
	toolsV, ok := rec["tools"]
	if !ok || toolsV == nil {
		return raw, false, nil
	}
	tools, ok := toolsV.(map[string]any)
	if !ok {
		return raw, false, &AgentRecordMalformedError{Cause: "tools is not an object"}
	}
	var policies map[string]any
	if b, ok := tools["builtin"]; ok && b != nil {
		builtin, ok := b.(map[string]any)
		if !ok {
			return raw, false, &AgentRecordMalformedError{Cause: "tools.builtin is not an object"}
		}
		if p, ok := builtin["policies"]; ok && p != nil {
			if policies, ok = p.(map[string]any); !ok {
				return raw, false, &AgentRecordMalformedError{Cause: "tools.builtin.policies is not an object"}
			}
		}
	}
	var skillPolicies map[string]any
	var skillsObj map[string]any
	if s, ok := tools["skills"]; ok && s != nil {
		if skillsObj, ok = s.(map[string]any); !ok {
			return raw, false, &AgentRecordMalformedError{Cause: "tools.skills is not an object"}
		}
		if p, ok := skillsObj["policies"]; ok && p != nil {
			if skillPolicies, ok = p.(map[string]any); !ok {
				return raw, false, &AgentRecordMalformedError{Cause: "tools.skills.policies is not an object"}
			}
		}
	}
	old, has := policies["Skill"]
	if !has {
		return raw, false, nil
	}
	value, _ := old.(string)
	if value == string(ToolPolicyAsk) || value == string(ToolPolicyDeny) {
		if !inventoryComplete {
			return raw, false, ErrAgentRecordDeferred
		}
		var keys []string
		if granted, ok := rec["skills"].([]any); ok {
			for _, g := range granted {
				if s, ok := g.(string); ok {
					keys = append(keys, s)
				}
			}
		}
		keys = append(keys, projectSkills...)
		if len(keys) > 0 {
			if skillsObj == nil {
				skillsObj = map[string]any{}
				tools["skills"] = skillsObj
			}
			if skillPolicies == nil {
				skillPolicies = map[string]any{}
				skillsObj["policies"] = skillPolicies
			}
			for _, k := range keys {
				k = NormalizeSkillKey(k)
				if k == "" {
					continue
				}
				cur, present := skillPolicies[k]
				if !present {
					skillPolicies[k] = value
					continue
				}
				if s, _ := cur.(string); s != value {
					id, _ := rec["id"].(string)
					logger.WarnCF("config", "skill permissions conversion: kept a per-agent skill value set before the conversion",
						map[string]any{"agent": id, "skill": k, "stored": fmt.Sprint(cur), "planned": value})
				}
			}
		}
	}
	delete(policies, "Skill")
	out, err = json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return raw, false, fmt.Errorf("config: encode converted agent record: %w", err)
	}
	return out, true, nil
}

// AgentRecordNeedsSkillList reports whether a record holds Skill: ask or
// deny, the only per-agent old value whose conversion needs the skill list.
func AgentRecordNeedsSkillList(raw []byte) bool {
	var rec struct {
		Tools struct {
			Builtin struct {
				Policies map[string]any `json:"policies"`
			} `json:"builtin"`
		} `json:"tools"`
	}
	if json.Unmarshal(raw, &rec) != nil {
		return false
	}
	v, _ := rec.Tools.Builtin.Policies["Skill"].(string)
	return v == string(ToolPolicyAsk) || v == string(ToolPolicyDeny)
}

func jsonChild(m map[string]any, key string) map[string]any {
	if c, ok := m[key].(map[string]any); ok {
		return c
	}
	return map[string]any{}
}

// jsonObjectAt returns m[key] as an object, creating it when absent. A
// present non-object value is an error: the conversion never replaces it.
func jsonObjectAt(m map[string]any, key string) (map[string]any, error) {
	v, ok := m[key]
	if !ok || v == nil {
		c := map[string]any{}
		m[key] = c
		return c, nil
	}
	c, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("config: config.json %q is not an object", key)
	}
	return c, nil
}

func jsonBool(m map[string]any, key string, def bool) bool {
	if b, ok := m[key].(bool); ok {
		return b
	}
	return def
}

func sortedStringKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

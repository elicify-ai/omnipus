package gateway

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/elicify-ai/omnipus/pkg/skills"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/require"
)

// Independently construct archive bytes and inventories, never modify an
// engine-generated bundle to agree with its own planner.
func b8AgentRecordBundle(t *testing.T, record map[string]any, extra ...b8BundleElement) []byte {
	t.Helper()
	name, ok := record["name"].(string)
	require.True(t, ok, "fixture: record has its explicit input name")
	parts, doc := b2GatewayPartsFor(t, []string{specSourceID}, []string{name}, 3)
	files, ok := doc["files"].(map[string]any)
	require.True(t, ok)
	elements, ok := doc["elements"].([]map[string]any)
	require.True(t, ok)
	require.Len(t, elements, 1)
	// Ruling 169 / K3 / BASE-01/02: independently render format 3 refs.
	elements[0]["ref"] = "agent:" + specSourceID
	agentRequires := []string{}
	if rawSkills, given := record["skills"]; given {
		assigned, valid := rawSkills.([]string)
		require.True(t, valid, "fixture: explicit assigned skill names")
		for _, assignedName := range assigned {
			for _, addition := range extra {
				if addition.Element.Type == "skill" && addition.Element.SourceID == assignedName {
					agentRequires = append(agentRequires, "skill:"+assignedName)
					break
				}
			}
		}
	}
	elements[0]["requires"] = agentRequires
	replaced, agentBytes := 0, 0
	for i := 1; i < len(parts); i++ {
		if parts[i].name == agentRecordPath(specSourceID) {
			parts[i].body = b8JSON(t, record)
			files[parts[i].name] = map[string]any{"sha256": sha256hex(parts[i].body), "size": len(parts[i].body)}
			replaced++
		}
		agentBytes += len(parts[i].body)
	}
	require.Equal(t, 1, replaced, "fixture: exactly one agent record input changed")
	elements[0]["bytes"] = agentBytes
	counts, ok := doc["counts"].(map[string]int)
	require.True(t, ok)
	for _, addition := range extra {
		paths := make([]string, 0, len(addition.Files))
		for path := range addition.Files {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		size := 0
		for _, path := range paths {
			body := addition.Files[path]
			parts = append(parts, tarPart{name: path, body: body})
			files[path] = map[string]any{"sha256": sha256hex(body), "size": len(body)}
			size += len(body)
		}
		el := addition.Element
		element := map[string]any{"type": el.Type, "schema": 1, "ref": el.Type + ":" + el.SourceID,
			"source_id": el.SourceID, "name": el.Name, "files": paths, "bytes": size,
			"requires": append([]string{}, el.Requires...)}
		if el.Owner != "" {
			element["owner"] = el.Owner
		}
		elements = append(elements, element)
		counts[el.Type]++
	}
	doc["elements"] = elements
	return b2GatewayRender(t, parts, doc)
}

// CA156 H3: the agent kind plans before skill allocation, but mapping belongs
// at Write after all renames exist and the actual renamed skill is installed.
func TestB8AgentKind_MapAgentUsesFinalRenamesAtWrite(t *testing.T) {
	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			b8RequireAgentKind(t)
			f := newB8GatewayFixture(t, true)
			oldGeneration, _ := b8SeedSkill(t, f.api.homePath)
			const base = "omnipus/skills/b8-notes/"
			skill := b8BundleElement{Element: omnpkg.ManifestElement{Type: "skill", SourceID: "b8-notes", Name: "b8-notes"}, Files: map[string][]byte{
				base + "SKILL.md": []byte("---\nname: b8-notes\ndescription: Keeps imported working notes.\n---\n# Imported notes\n"),
				base + "new.md":   []byte("new independent notes\n"),
			}}
			record := mainRecord(specSourceID, "Writer", "Mapped writer")
			record["skills"] = []string{"b8-notes"}
			b8UploadBundle(t, f, b8AgentRecordBundle(t, record, skill))
			decisions := []gen.PackageImportDecision{{Ref: "skill:b8-notes", Action: "add"}}
			preview, row := b8AgentRow(t, b8Replan(t, f, f.first, mode, decisions))
			require.Equal(t, mode, string(row.Action))
			skillRow := b8Row(t, preview.Items, "skill:b8-notes")
			require.Equal(t, "add", string(skillRow.Action))
			require.NotNil(t, skillRow.ProposedName)
			require.Equal(t, "b8-notes-imported", *skillRow.ProposedName, "explicit Add uses the specified allocator suffix")
			got := b8Apply(t, f, f.first, mode, preview.PlanDigest, decisions)
			require.Equal(t, http.StatusOK, got.Code, "actual final-renames Write; body=%s", got.Body)
			require.Equal(t, mode, string(decodeApplyResult(t, got).Mode))
			agent, err := agentstore.New(f.api.homePath).Get(b8LiveAgentID)
			require.NoError(t, err)
			require.Equal(t, []string{"b8-notes-imported"}, agent.Skills, "never bind the pre-allocation source name")
			generation, err := skills.ReadGeneration(filepath.Join(f.api.homePath, "skills", "b8-notes-imported"))
			require.NoError(t, err)
			require.NotEmpty(t, generation, "positive control: real renamed skill installed")
			require.NotEqual(t, oldGeneration, generation)
			require.Equal(t, map[string]string{"b8-notes-imported": generation}, agent.SkillGrants, "grant binds the final installed generation")
			retained, err := skills.ReadGeneration(filepath.Join(f.api.homePath, "skills", "b8-notes"))
			require.NoError(t, err)
			require.Equal(t, oldGeneration, retained, "the person's explicit Add did not replace the old skill")
		})
	}
}

// CA156 H2 and B8R-08a: exercise the real gateway resolver provider through
// the actual agent-kind Write. Expected deny values are literal spec oracles;
// the real compositor is used only to read effective output, never to derive it.
func TestB8AgentKind_ToolPoliciesNeverLoosenExistingOrGlobal(t *testing.T) {
	b8RequireAgentKind(t)
	f := newB8GatewayFixture(t, true)
	cfg := f.api.agentLoop.GetConfig()
	cfg.Sandbox.ToolPolicies["read_file"] = "deny"
	store := agentstore.New(f.api.homePath)
	local, err := store.Get(b8LiveAgentID)
	require.NoError(t, err)
	local.Tools = &config.AgentToolsCfg{Builtin: config.AgentBuiltinToolsCfg{Policies: map[string]config.ToolPolicy{"write_file": config.ToolPolicyDeny}}}
	require.NoError(t, os.WriteFile(filepath.Join(f.api.homePath, "entities", "agents", b8LiveAgentID+".json"), b8JSON(t, local), 0o600))
	for i := range cfg.Agents.List {
		if cfg.Agents.List[i].ID == b8LiveAgentID {
			cfg.Agents.List[i] = *local
		}
	}
	record := mainRecord(specSourceID, "Writer", "Permission-preserving writer")
	record["tools"] = map[string]any{"builtin": map[string]any{"policies": map[string]string{"read_file": "allow", "write_file": "allow"}}}
	b8UploadBundle(t, f, b8AgentRecordBundle(t, record))
	preview, row := b8AgentRow(t, b8Replan(t, f, f.first, "replace", nil))
	require.Equal(t, "replace", string(row.Action))
	got := b8Apply(t, f, f.first, "replace", preview.PlanDigest, nil)
	require.Equal(t, http.StatusOK, got.Code, "real permissions Replace; body=%s", got.Body)
	var result gen.PackageImportResult
	require.NoError(t, json.Unmarshal(got.Body, &result))
	require.Equal(t, "replace", string(result.Mode))
	written, err := store.Get(b8LiveAgentID)
	require.NoError(t, err)
	require.NotNil(t, written.Tools)
	globalPolicies := make(map[string]config.ToolPolicy, len(cfg.Sandbox.ToolPolicies))
	for name, policy := range cfg.Sandbox.ToolPolicies {
		globalPolicies[name] = config.ToolPolicy(policy)
	}
	effective := tools.EffectivePolicyForAgentLayer(tools.ToolPolicyCfg{GlobalPolicies: globalPolicies})
	require.Equal(t, "deny", effective(written.Tools.Builtin.Policies, "read_file"), "global ceiling cannot be loosened by carried allow")
	require.Equal(t, "deny", effective(written.Tools.Builtin.Policies, "write_file"), "explicit local deny cannot be loosened by carried allow")
	require.Equal(t, config.ToolPolicyDeny, written.Tools.Builtin.Policies["write_file"], "retained target tightening is stored, not just masked by the ceiling")
}

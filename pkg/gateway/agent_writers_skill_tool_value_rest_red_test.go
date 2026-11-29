//go:build goolm && stdjson

package gateway

// Test 71, REST writers: POST /agents, PUT /agents/{id}/tools (both request
// envelopes), GET -> edit another tool -> PUT on a fresh agent and on an
// upgraded Mia after a real start, and PUT /agents/{id}. The oracle is in
// agent_writers_skill_tool_value_red_test.go (spec C-21 row "per-agent Skill
// tool value", test table row 71).

import (
	"net/http"
	"testing"

	"github.com/elicify-ai/omnipus/tests/helpers/agentrecord"
	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"

	"github.com/stretchr/testify/require"
)

// swCreateRows: REST create (C-21 row, first cell): allow accepted and not
// stored, ask or deny refused with the spec's sentence and nothing created.
func swCreateRows(t *testing.T) {
	for _, value := range []string{"ask", "deny"} {
		t.Run("Skill "+value+" in tools_cfg is refused with the spec sentence and creates nothing", func(t *testing.T) {
			api := swAPI(t)
			before := swRecordFiles(t, api.homePath)
			w := swCreate(t, api, "Refused "+value, map[string]any{"tools_cfg": swToolsCfg(swCompleteMap(value))})
			swRequireRefusal(t, w, "POST /agents, Skill "+value)
			require.Equal(t, before, swRecordFiles(t, api.homePath), "a refused create writes no agent record")
		})
	}
	t.Run("Skill allow in tools_cfg is accepted and not stored, the rest of the map is applied", func(t *testing.T) {
		api := swAPI(t)
		w := swCreate(t, api, "Allow Skill", map[string]any{"tools_cfg": swToolsCfg(swCompleteMap("allow"))})
		id := swCreatedID(t, w, "POST /agents, Skill allow")
		swRequireNoSkill(t, api.homePath, id, "POST /agents, Skill allow")
		require.Equal(t, "deny", agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin)["read_file"],
			"instrument: the submitted map was applied (read_file deny is the request's value), so the Skill claim is about a real write")
	})
	t.Run("a complete tools_cfg map that leaves Skill out is accepted and stores no Skill", func(t *testing.T) {
		api := swAPI(t)
		w := swCreate(t, api, "Without Skill", map[string]any{"tools_cfg": swToolsCfg(swCompleteMap(""))})
		id := swCreatedID(t, w, "POST /agents, Skill left out")
		swRequireNoSkill(t, api.homePath, id, "POST /agents, Skill left out")
		require.Equal(t, "deny", agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin)["read_file"],
			"instrument: the submitted map was applied")
	})
	t.Run("a create without tools_cfg stores a seeded map with no Skill", func(t *testing.T) {
		api := swAPI(t)
		id := swCreatedID(t, swCreate(t, api, "Plain", nil), "POST /agents, no tools_cfg")
		require.NotEmpty(t, agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin),
			"instrument: the create seed stored a tool map, so the Skill-absence claim is about a populated map")
		swRequireNoSkill(t, api.homePath, id, "POST /agents, no tools_cfg")
	})
}

var swEnvelopes = []string{"builtin", "config.builtin"}

// swToolsPutBody is a PUT /agents/{id}/tools body in one of the two request
// envelopes the generated request type accepts: the top-level builtin member,
// or the existing config wrapper (the shape GET answers with).
func swToolsPutBody(envelope string, policies map[string]string, overrideNames []string) map[string]any {
	body := map[string]any{"override_names": overrideNames}
	if envelope == "builtin" {
		body["builtin"] = map[string]any{"policies": policies}
	} else {
		body["config"] = swToolsCfg(policies)
	}
	return body
}

// swPutToolsRows: PUT /agents/{id}/tools refuses ask and deny in both
// envelopes, whether or not override_names lists Skill, with the sentence, and
// leaves the record byte-identical.
func swPutToolsRows(t *testing.T) {
	for _, envelope := range swEnvelopes {
		for _, value := range []string{"ask", "deny"} {
			for _, listed := range []bool{false, true} {
				names, listing := []string{}, "override_names omits Skill"
				if listed {
					names, listing = []string{"Skill"}, "override_names lists Skill"
				}
				label := envelope + " envelope, Skill " + value + ", " + listing
				t.Run(label, func(t *testing.T) {
					api := swAPI(t)
					before := swRecordBytes(t, api.homePath, "test-agent")
					w := swPutTools(t, api, "test-agent", swToolsPutBody(envelope, swCeilingMap(api, value), names))
					swRequireRefusal(t, w, "PUT /agents/{id}/tools, "+label)
					require.Equal(t, string(before), string(swRecordBytes(t, api.homePath, "test-agent")),
						"%s: a refused tools save leaves the record byte-identical", label)
				})
			}
		}
	}
}

// swSkillVariant is how the client treats the Skill key in the complete map it
// sends back.
type swSkillVariant struct {
	name    string
	listed  bool // override_names also lists Skill
	leftOut bool // the map leaves Skill out
}

var swVariants = []swSkillVariant{
	{name: "Skill allow as reported"},
	{name: "override_names also lists Skill", listed: true},
	{name: "the map leaves Skill out", leftOut: true},
}

func swNameList(t *testing.T, raw any) []string {
	t.Helper()
	if raw == nil {
		return []string{}
	}
	list, ok := raw.([]any)
	require.True(t, ok, "override_names in the GET answer must be a list: %v", raw)
	out := make([]string, 0, len(list))
	for _, item := range list {
		name, isString := item.(string)
		require.True(t, isString, "override_names holds tool names: %v", item)
		out = append(out, name)
	}
	return out
}

func swWith(names []string, add string) []string {
	for _, name := range names {
		if name == add {
			return names
		}
	}
	return append(append([]string{}, names...), add)
}

func swWithout(names []string, drop string) []string {
	out := make([]string, 0, len(names))
	for _, name := range names {
		if name != drop {
			out = append(out, name)
		}
	}
	return out
}

// swRoundTrip is the spec's "GET -> edit another tool -> PUT" for one agent,
// one request envelope and one way of treating Skill: it must succeed, store
// the edit, store no Skill and leave tools.skills.policies alone, and the next
// GET still reports Skill allow.
func swRoundTrip(t *testing.T, api *restAPI, id, envelope string, v swSkillVariant) {
	t.Helper()
	label := id + ", " + envelope + " envelope, " + v.name
	got := swGetTools(t, api, id)
	reported := swDig(t, got, "config", "builtin", "policies")
	require.Equal(t, "allow", reported["Skill"],
		"%s: GET reports Skill allow in the complete builtin.policies map (C-21 row)", label)
	skillsBefore := agentrecord.Policies(t, api.homePath, id, agentrecord.Skills)

	edit := "deny"
	if reported["read_file"] == "deny" {
		edit = "ask"
	}
	policies := make(map[string]any, len(reported))
	for name, value := range reported {
		policies[name] = value
	}
	policies["read_file"] = edit
	names := swWith(swNameList(t, got["override_names"]), "read_file")
	if v.leftOut {
		delete(policies, "Skill")
		names = swWithout(names, "Skill")
	}
	if v.listed {
		names = swWith(names, "Skill")
	}
	body := map[string]any{"override_names": names}
	if envelope == "builtin" {
		body["builtin"] = map[string]any{"policies": policies}
	} else {
		// The GET answer itself is the round-trip envelope (see
		// t8_policy_roundtrip_test.go): send all of it back, edited.
		for key, value := range got {
			if key != "override_names" {
				body[key] = value
			}
		}
		swDig(t, body, "config", "builtin")["policies"] = policies
	}
	w := swPutTools(t, api, id, body)
	require.Equal(t, http.StatusOK, w.Code, "%s: GET -> edit read_file -> PUT must succeed: %s", label, w.Body.String())
	require.Equal(t, edit, agentrecord.Policies(t, api.homePath, id, agentrecord.Builtin)["read_file"],
		"%s: the edit is stored as edited (instrument: the PUT was applied)", label)
	swRequireNoSkill(t, api.homePath, id, label)
	require.Equal(t, skillsBefore, agentrecord.Policies(t, api.homePath, id, agentrecord.Skills),
		"%s: a tool save leaves tools.skills.policies as it was (C-21: a writer that does not name skills keeps them)", label)
	after := swGetTools(t, api, id)
	require.Equal(t, "allow", swDig(t, after, "config", "builtin", "policies")["Skill"],
		"%s: GET still reports Skill allow after the save", label)
}

// swUpgradedMia starts the pre-release folder of S-133 (Mia holds her own
// Skill ask) for real and returns the REST view of that start.
func swUpgradedMia(t *testing.T) *restAPI {
	t.Helper()
	h := nsSeedUserContent(t)
	h.Write(t, upgradefix.ConfigRel, nsOldConfig(false))
	for id, body := range nsOldRecords {
		h.Write(t, nsRecordDir+"/"+id+".json", body)
	}
	require.Equal(t, "ask", agentrecord.Policies(t, h.Dir, "mia", agentrecord.Builtin)["Skill"],
		"instrument: the pre-release record of Mia holds the old per-agent Skill value before the start")
	st := nsBoot(t, h.Dir)
	_, has := agentrecord.Policies(t, h.Dir, "mia", agentrecord.Builtin)["Skill"]
	require.False(t, has, "instrument: the start converted Mia's record (C-19), so the PUT below runs on an upgraded agent")
	return st.api
}

// swRoundTripRows: GET -> edit another tool -> PUT, both envelopes, three ways
// of treating Skill, on a fresh agent and on an upgraded Mia.
func swRoundTripRows(t *testing.T) {
	t.Run("fresh agent", func(t *testing.T) {
		for _, envelope := range swEnvelopes {
			for _, v := range swVariants {
				t.Run(envelope+" envelope, "+v.name, func(t *testing.T) {
					swRoundTrip(t, swAPI(t), "test-agent", envelope, v)
				})
			}
		}
	})
	t.Run("upgraded Mia after a real start", func(t *testing.T) {
		nsGuardProcess(t)
		for _, envelope := range swEnvelopes {
			for _, v := range swVariants {
				t.Run(envelope+" envelope, "+v.name, func(t *testing.T) {
					swRoundTrip(t, swUpgradedMia(t), "mia", envelope, v)
				})
			}
		}
	})
}

// swPutAgentRows: PUT /agents/{id}. tools_cfg follows the same rule as
// PUT /agents/{id}/tools; tool_policy_changes is not named in the C-21 table,
// so its rows rest on "no writer ever stores a Skill entry" alone (Q-TPC-REST).
func swPutAgentRows(t *testing.T) {
	for _, value := range []string{"ask", "deny"} {
		t.Run("tools_cfg Skill "+value+" is refused with the spec sentence, the record stays byte-identical", func(t *testing.T) {
			api := swAPI(t)
			before := swRecordBytes(t, api.homePath, "test-agent")
			w := swPutAgent(t, api, "test-agent", map[string]any{"tools_cfg": swToolsCfg(swCompleteMap(value))})
			swRequireRefusal(t, w, "PUT /agents/{id} tools_cfg, Skill "+value)
			require.Equal(t, string(before), string(swRecordBytes(t, api.homePath, "test-agent")))
		})
	}
	for _, skill := range []string{"allow", ""} {
		name := "tools_cfg that leaves Skill out is complete and stores no Skill"
		if skill != "" {
			name = "tools_cfg Skill allow is accepted and not stored"
		}
		t.Run(name, func(t *testing.T) {
			api := swAPI(t)
			w := swPutAgent(t, api, "test-agent", map[string]any{"tools_cfg": swToolsCfg(swCompleteMap(skill))})
			require.Equal(t, http.StatusOK, w.Code, "%s: %s", name, w.Body.String())
			require.Equal(t, "deny", agentrecord.Policies(t, api.homePath, "test-agent", agentrecord.Builtin)["read_file"],
				"instrument: the submitted map was applied")
			swRequireNoSkill(t, api.homePath, "test-agent", name)
		})
	}
	t.Run("tool_policy_changes is applied by this writer (control)", func(t *testing.T) {
		api := swAPI(t)
		changes := map[string]any{"set": map[string]any{"read_file": "deny"}}
		w := swPutAgent(t, api, "test-agent", map[string]any{"tool_policy_changes": changes})
		require.Equal(t, http.StatusOK, w.Code, "control: %s", w.Body.String())
		require.Equal(t, "deny", agentrecord.Policies(t, api.homePath, "test-agent", agentrecord.Builtin)["read_file"],
			"control: PUT /agents/{id} applies tool_policy_changes, so a Skill change below could have been stored")
	})
	for _, value := range []string{"ask", "deny", "allow"} {
		t.Run("tool_policy_changes set Skill "+value+" never stores a Skill entry", func(t *testing.T) {
			api := swAPI(t)
			changes := map[string]any{"set": map[string]any{"Skill": value}}
			w := swPutAgent(t, api, "test-agent", map[string]any{"tool_policy_changes": changes})
			t.Logf("observed: PUT /agents/{id} tool_policy_changes Skill %s answered %d: %s", value, w.Code, w.Body.String())
			require.Less(t, w.Code, http.StatusInternalServerError, "a Skill change is never a server error: %s", w.Body.String())
			swRequireNoSkill(t, api.homePath, "test-agent", "PUT /agents/{id} tool_policy_changes Skill "+value)
		})
	}
}

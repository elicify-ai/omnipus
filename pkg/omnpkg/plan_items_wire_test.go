package omnpkg_test

// plan_items_wire_test.go — epic #1094 landing 1, CA ruling A (4 Dec): the
// review's items are ExportPlan.Items and travel in the contract's row form
// (PackageExportPlan.items, PackageItemRow). Oracle: the generated wire type;
// the gateway maps the review by a strict JSON decode (unknown fields refused),
// so every row field must carry the contract's name.

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

func strictPlanWire(t *testing.T, p *omnpkg.ExportPlan) (gen.PackageExportPlan, map[string]any) {
	t.Helper()
	raw, err := json.Marshal(p)
	require.NoError(t, err)
	var wire gen.PackageExportPlan
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	require.NoError(t, dec.Decode(&wire), "strict decode into the wire type: %s", raw)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(raw, &doc))
	return wire, doc
}

// wirePlan is a review that is valid on the wire (a UUID plan ID, the agents
// scope, empty lists), so only Items decides the strict decode.
func wirePlan(items omnpkg.PlanItems) *omnpkg.ExportPlan {
	return &omnpkg.ExportPlan{PlanID: "3f0c1d2e-4b5a-4c6d-8e7f-9a0b1c2d3e4f", Scope: omnpkg.PlanScopeAgents,
		Elements: []omnpkg.ExportPlanElement{}, LeftOut: []omnpkg.LeftOutItem{}, NeedsSecrets: []omnpkg.NeedsSecret{},
		Disclosures: []omnpkg.PlanDisclosure{}, Items: items}
}

func TestExportPlanItems_ContractRowForm(t *testing.T) {
	full := omnpkg.ItemRow{Ref: "skill:notes", Kind: "skill", KindLabel: "Skills", SourceID: "notes", Name: "notes",
		Action: "export", AgentKind: "main", Owner: "agent:a1", ProposedName: "p", FinalName: "f", Renamed: true,
		NewID: "n1", WorkspaceID: "w1", TargetID: "t1", TargetName: "tn",
		TargetChoices: []omnpkg.ItemTargetChoice{{ID: "c1", Name: "C one"}}, Bytes: 42,
		Files: []omnpkg.PlanFileEntry{{Path: "SKILL.md", Size: 42}}, FileCount: 1, Counts: map[string]int{"files": 1},
		Details: []string{"d"}, RequiredBy: []string{"agent:a1"}, Requires: []string{"connector:gh"},
		SecretNames: []string{"TOKEN"}, AddressCheck: true, OpenTarget: "skills", ExcludeEffect: "e"}
	plan := wirePlan(omnpkg.PlanItems{full, {Ref: "agent:a1", Kind: "agent", KindLabel: "Agents",
		SourceID: "a1", Name: "Mia", Action: "export"}})
	wire, _ := strictPlanWire(t, plan)
	require.NotNil(t, wire.Items)
	require.Len(t, *wire.Items, 2)
	got, err := json.Marshal((*wire.Items)[0])
	require.NoError(t, err)
	require.JSONEq(t, `{"ref":"skill:notes","kind":"skill","kind_label":"Skills","source_id":"notes","name":"notes",
		"action":"export","agent_kind":"main","owner":"agent:a1","proposed_name":"p","final_name":"f","renamed":true,
		"new_id":"n1","workspace_id":"w1","target_id":"t1","target_name":"tn",
		"target_choices":[{"id":"c1","name":"C one"}],"bytes":42,"files":[{"path":"SKILL.md","size":42}],
		"file_count":1,"counts":{"files":1},"details":["d"],"required_by":["agent:a1"],"requires":["connector:gh"],
		"secret_names":["TOKEN"],"address_check":true,"open_target":"skills","exclude_effect":"e"}`, string(got),
		"every field under its contract name")
	got, err = json.Marshal((*wire.Items)[1])
	require.NoError(t, err)
	require.JSONEq(t, `{"ref":"agent:a1","kind":"agent","kind_label":"Agents","source_id":"a1","name":"Mia","action":"export"}`,
		string(got), "empty optional fields stay out of the row")
}

func TestExportPlanItems_AbsentWhenNotBuilt(t *testing.T) {
	_, doc := strictPlanWire(t, wirePlan(nil))
	require.NotContains(t, doc, "items", "nil items are left out of the answer")
}

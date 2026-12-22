// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// packages_plan_route_test.go: how POST /api/v1/packages/export/plan turns
// its request into the engine's selection (epic #1094 landing 1, base S5),
// the route's own refusals (members outside the contract's enums), and the
// strict mapping of the review's items onto the wire type. The review the
// engine builds from the selection is the engine's tests' job: here the
// builder is replaced by a recorder.

package gateway

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// errPlanRecorded stops the handler right after the builder saw the selection.
var errPlanRecorded = errors.New("test: selection recorded")

// recordPlanSelections replaces the review builder with one that records the
// selection of each call and answers errPlanRecorded.
func recordPlanSelections(t *testing.T) *[]omnpkg.Selection {
	t.Helper()
	var seen []omnpkg.Selection
	orig := packageBuildExportPlan
	packageBuildExportPlan = func(_ omnpkg.Host, _ omnpkg.ExportSource, sel omnpkg.Selection, _ time.Time) (*omnpkg.ExportPlan, error) {
		seen = append(seen, sel)
		return nil, errPlanRecorded
	}
	t.Cleanup(func() { packageBuildExportPlan = orig })
	return &seen
}

func TestPackagePlanRoute_RequestBecomesSelection(t *testing.T) {
	ref := func(typ, id string) omnpkg.ElementRef { return omnpkg.ElementRef{Type: typ, ID: id} }
	cases := []struct {
		name string
		body string
		want omnpkg.Selection
	}{
		{
			name: "scope agents: agent IDs in order, nothing else",
			body: `{"scope":"agents","agent_ids":["a2","a1"]}`,
			want: omnpkg.Selection{Scope: "agents", AgentIDs: []string{"a2", "a1"}},
		},
		{
			name: "scope pick: agent IDs and roots of other kinds, in request order",
			body: `{"scope":"pick","agent_ids":["a1"],"roots":[{"type":"skill","id":"s1"},{"type":"connector","id":"c1"}]}`,
			want: omnpkg.Selection{Scope: "pick", AgentIDs: []string{"a1"},
				Roots: []omnpkg.ElementRef{ref("skill", "s1"), ref("connector", "c1")}},
		},
		{
			name: "scope workspace: one workspace root and an exclude",
			body: `{"scope":"workspace","agent_ids":[],"roots":[{"type":"workspace","id":"w1"}],"exclude":[{"type":"agent","id":"a9"},{"type":"skill","id":"s2"}]}`,
			want: omnpkg.Selection{Scope: "workspace", AgentIDs: []string{},
				Roots:   []omnpkg.ElementRef{ref("workspace", "w1")},
				Exclude: []omnpkg.ElementRef{ref("agent", "a9"), ref("skill", "s2")}},
		},
		{
			name: "scope everything, types absent: the scope's default (TypesGiven false)",
			body: `{"scope":"everything","agent_ids":[]}`,
			want: omnpkg.Selection{Scope: "everything", AgentIDs: []string{}},
		},
		{
			name: "types given: exactly those, in order",
			body: `{"scope":"everything","agent_ids":[],"types":["files","memory"]}`,
			want: omnpkg.Selection{Scope: "everything", AgentIDs: []string{},
				Types: []string{"files", "memory"}, TypesGiven: true},
		},
		{
			name: "types given empty: none (TypesGiven true, empty list)",
			body: `{"scope":"pick","agent_ids":["a1"],"types":[]}`,
			want: omnpkg.Selection{Scope: "pick", AgentIDs: []string{"a1"}, Types: []string{}, TypesGiven: true},
		},
		{
			name: "members the engine refuses still reach it unchanged (no route copy of the S5 rules)",
			body: `{"scope":"agents","agent_ids":["a1"],"roots":[{"type":"skill","id":"s1"}]}`,
			want: omnpkg.Selection{Scope: "agents", AgentIDs: []string{"a1"},
				Roots: []omnpkg.ElementRef{ref("skill", "s1")}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := packageAPI(t)
			seen := recordPlanSelections(t)
			got := callPackagePlanCreate(t, api, tc.body)
			require.Len(t, *seen, 1, "the builder runs once; status=%d body=%s", got.Code, got.Body)
			require.Equal(t, tc.want, (*seen)[0])
			require.NotEqual(t, http.StatusBadRequest, got.Code, "the route itself refuses nothing here; body=%s", got.Body)
		})
	}
}

func TestPackagePlanRoute_Refusals(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		field string
	}{
		{"scope outside the enum", `{"scope":"nope","agent_ids":["a1"]}`, "scope"},
		{"scope missing", `{"agent_ids":["a1"]}`, "scope"},
		{"a types value outside the enum", `{"scope":"pick","agent_ids":["a1"],"types":["memory","bogus"]}`, "types"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			api := packageAPI(t)
			seen := recordPlanSelections(t)
			got := callPackagePlanCreate(t, api, tc.body)
			er := requirePackageStatus(t, got, http.StatusBadRequest, "")
			require.NotNil(t, er.Field, "the refusal names the member; body=%s", got.Body)
			require.Equal(t, tc.field, *er.Field)
			require.Empty(t, *seen, "a refused request never reaches the builder")
		})
	}

	t.Run("an unknown property is 400 before the builder", func(t *testing.T) {
		api := packageAPI(t)
		seen := recordPlanSelections(t)
		got := callPackagePlanCreate(t, api, `{"scope":"pick","agent_ids":["a1"],"include":["memory"]}`)
		require.Equal(t, http.StatusBadRequest, got.Code, "body=%s", got.Body)
		require.Empty(t, *seen)
	})
}

func TestPackagePlanToWire_Items(t *testing.T) {
	created := time.Date(2026, 12, 4, 20, 0, 0, 0, time.UTC)
	plan := &omnpkg.ExportPlan{
		PlanID:       "6b9a12d3-0000-4000-8000-000000000042",
		CreatedAt:    created,
		ExpiresAt:    created.Add(omnpkg.PlanTTL),
		Scope:        "pick",
		Elements:     []omnpkg.ExportPlanElement{},
		LeftOut:      []omnpkg.LeftOutItem{},
		NeedsSecrets: []omnpkg.NeedsSecret{},
		Disclosures:  []omnpkg.PlanDisclosure{},
		FileName:     "bundle.omnipus",
		Items: omnpkg.PlanItems{
			{Ref: "agent:a1", Kind: "agent", KindLabel: "Agent", SourceID: "a1", Name: "Writer",
				Action: "export", Bytes: 2500, FileCount: 2},
			{Ref: "skill:s1", Kind: "skill", KindLabel: "Skill", SourceID: "s1", Name: "Notes",
				Action: "export", Bytes: 40, RequiredBy: []string{"agent:a1"}},
		},
	}
	wire, err := packagePlanToWire(plan)
	require.NoError(t, err)
	require.NotNil(t, wire.Items, "items reach the wire")
	require.Len(t, *wire.Items, 2)
	first, second := (*wire.Items)[0], (*wire.Items)[1]
	require.Equal(t, "agent:a1", first.Ref)
	require.Equal(t, "Writer", first.Name)
	require.Equal(t, "export", string(first.Action))
	require.NotNil(t, first.Bytes)
	require.Equal(t, int64(2500), *first.Bytes)
	require.NotNil(t, first.FileCount)
	require.Equal(t, 2, *first.FileCount)
	require.Equal(t, "skill:s1", second.Ref)
	require.NotNil(t, second.RequiredBy)
	require.Equal(t, []string{"agent:a1"}, *second.RequiredBy)

	t.Run("no items: the member stays absent", func(t *testing.T) {
		p := *plan
		p.Items = nil
		w, err := packagePlanToWire(&p)
		require.NoError(t, err)
		require.Nil(t, w.Items)
	})
}

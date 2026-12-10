// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func b6IsBuiltin(id string) bool { return id == "jim" || id == "omnipus" }

func b6Capture() ExportState {
	d3 := 3
	return ExportState{
		Workspace: Workspace{
			ID: "src-id", Name: "Acme", Description: "client work", Status: "active",
			Pinned: true, PinOrder: 4, Owner: "CANARY_OWNER", IsDefault: true, SetupPending: true,
			CreatedAt: "CANARY_CREATED", UpdatedAt: "CANARY_UPDATED",
			CoreTeam: []string{"lead", "jim", "writer", "coder"},
			MemberConfigs: map[string]MemberConfig{
				"writer": {Heartbeat: &MemberHeartbeat{Enabled: true, IntervalMinutes: 30, Body: "check drafts"}},
				"coder":  {HiddenFromSidebar: true},
				"jim":    {HiddenFromSidebar: true},
				"ghost":  {HiddenFromSidebar: true},
			},
		},
		Delegation: []DelegationEdge{
			{FromAgent: "lead", ToAgent: "writer", Depth: &d3},
			{FromAgent: "lead", ToAgent: "coder"},
			{FromAgent: "writer", ToAgent: "jim", Modes: []DelegationMode{ModeTask}},
			{FromAgent: "lead", ToAgent: "lead"},
			{FromAgent: "lead", ToAgent: "outsider"},
		},
	}
}

// DB6-2 export half: Coder unticked; its line and settings go, built-ins stay
// named, never-travelling record fields are absent.
func TestB6ProjectForExport_ExcludedMemberAndAllowList(t *testing.T) {
	travels := func(id string) bool { return id != "coder" }
	p := ProjectForExport(b6Capture(), b6IsBuiltin, travels)

	if got := strings.Join(p.Travelling, ","); got != "lead,writer" {
		t.Fatalf("travelling = %q, want lead,writer", got)
	}
	if got := strings.Join(p.Builtins, ","); got != "jim" {
		t.Fatalf("builtins = %q, want jim", got)
	}
	if got := strings.Join(p.Excluded, ","); got != "coder" {
		t.Fatalf("excluded = %q, want coder", got)
	}
	r := p.Record
	if got := strings.Join(r.CoreTeam, ","); got != "lead,writer,jim" {
		t.Fatalf("core_team = %q, want travelling members then built-ins: lead,writer,jim", got)
	}
	if got := strings.Join(r.BuiltinMembers, ","); got != "jim" {
		t.Fatalf("builtin_members = %q, want jim", got)
	}
	if r.Name != "Acme" || r.Description != "client work" || r.Status != "active" {
		t.Fatalf("settings not carried: %+v", r)
	}
	if len(r.MemberConfigs) != 2 {
		t.Fatalf("member_configs keys = %v, want writer and jim only", r.MemberConfigs)
	}
	hb := r.MemberConfigs["writer"].Heartbeat
	if hb == nil || !hb.Enabled || hb.IntervalMinutes != 30 || hb.Body != "check drafts" {
		t.Fatalf("writer heartbeat not carried as stored: %+v", hb)
	}
	if !r.MemberConfigs["jim"].HiddenFromSidebar {
		t.Fatal("built-in member setting lost")
	}
	// Kept: lead→writer, writer→jim, lead→lead. Dropped: lead→coder, lead→outsider.
	kept := make([]string, 0, len(p.Delegation))
	for _, e := range p.Delegation {
		kept = append(kept, e.FromAgent+">"+e.ToAgent)
	}
	if strings.Join(kept, ",") != "lead>writer,writer>jim,lead>lead" {
		t.Fatalf("edges = %v", kept)
	}
	if p.DroppedEdges != 2 {
		t.Fatalf("dropped edges = %d, want 2", p.DroppedEdges)
	}
	if *p.Delegation[0].Depth != 3 || p.Delegation[1].Modes[0] != ModeTask {
		t.Fatalf("edge attributes changed: %+v", p.Delegation)
	}

	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, never := range []string{"CANARY_OWNER", "CANARY_CREATED", "CANARY_UPDATED", "src-id",
		`"pinned"`, `"pin_order"`, `"is_default"`, `"setup_pending"`, `"owner"`, `"id"`, "coder", "ghost"} {
		if strings.Contains(string(raw), never) {
			t.Fatalf("workspace.json carries %s: %s", never, raw)
		}
	}
}

func TestB6ProjectForExport_DoesNotAliasTheCapture(t *testing.T) {
	c := b6Capture()
	p := ProjectForExport(c, b6IsBuiltin, func(string) bool { return true })
	p.Record.MemberConfigs["writer"].Heartbeat.Enabled = false
	*p.Delegation[0].Depth = 9
	if !c.Workspace.MemberConfigs["writer"].Heartbeat.Enabled || *c.Delegation[0].Depth != 3 {
		t.Fatal("projection shares memory with the capture")
	}
}

// D6-2 reflection coverage: every field of Workspace, MemberConfig and
// MemberHeartbeat is in exactly one of the travel / never lists. A new field
// fails here until someone decides whether it travels.
func TestB6ExportRecordFieldCoverage(t *testing.T) {
	for _, typ := range []reflect.Type{
		reflect.TypeOf(Workspace{}), reflect.TypeOf(MemberConfig{}), reflect.TypeOf(MemberHeartbeat{}),
	} {
		travel := map[string]bool{}
		for _, f := range exportRecordTravels[typ.Name()] {
			travel[f] = true
		}
		never := map[string]bool{}
		for _, f := range exportRecordNever[typ.Name()] {
			never[f] = true
		}
		if len(travel)+len(never) == 0 {
			t.Fatalf("%s has no allow-list", typ.Name())
		}
		for i := 0; i < typ.NumField(); i++ {
			name := typ.Field(i).Name
			if travel[name] == never[name] {
				t.Errorf("%s.%s must be in exactly one of the travel/never lists", typ.Name(), name)
			}
		}
	}
	// The lists name the D6-2 decision itself.
	want := "Name,Description,Status,CoreTeam,MemberConfigs"
	if got := strings.Join(exportRecordTravels["Workspace"], ","); got != want {
		t.Fatalf("Workspace travel list = %s, want %s", got, want)
	}
}

func TestB6DecodeExportRecord(t *testing.T) {
	ok := `{"name":"Acme","status":"active","core_team":["a","jim"],"builtin_members":["jim"],
	        "member_configs":{"a":{"heartbeat":{"enabled":true,"interval_minutes":30,"body":"x"}}}}`
	r, err := DecodeExportRecord([]byte(ok))
	if err != nil {
		t.Fatalf("valid document refused: %v", err)
	}
	if r.Name != "Acme" || len(r.CoreTeam) != 2 || r.MemberConfigs["a"].Heartbeat.IntervalMinutes != 30 {
		t.Fatalf("decoded %+v", r)
	}

	for _, tc := range []struct{ doc, field string }{
		{`{"name":"A","status":"active","core_team":[],"pinned":true}`, "pinned"},
		{`{"name":"A","status":"active","core_team":[],"owner":"x"}`, "owner"},
		{`{"name":"A","status":"active","core_team":[],"member_configs":{"a":{"heartbeat":{"session_id":"s"}}}}`, "session_id"},
	} {
		_, err := DecodeExportRecord([]byte(tc.doc))
		var fe *ExportRecordFieldError
		if !errors.As(err, &fe) || fe.Field != tc.field {
			t.Errorf("%s: err = %v, want unknown field %q", tc.doc, err, tc.field)
		}
	}
	for _, bad := range []string{`{"name":"A"} {"name":"B"}`, `not json`, ``, `{"name":5}`} {
		if _, err := DecodeExportRecord([]byte(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestB6DelegationCycleNode(t *testing.T) {
	e := func(f, to string) DelegationEdge { return DelegationEdge{FromAgent: f, ToAgent: to} }
	for _, tc := range []struct {
		name  string
		edges []DelegationEdge
		cycle bool
	}{
		{"empty", nil, false},
		{"self rows are ordinary", []DelegationEdge{e("a", "a"), e("b", "b"), e("a", "b")}, false},
		{"chain", []DelegationEdge{e("a", "b"), e("b", "c"), e("a", "c")}, false},
		{"two-step loop", []DelegationEdge{e("w", "l"), e("l", "w")}, true},
		{"three-step loop behind a tail", []DelegationEdge{e("x", "a"), e("a", "b"), e("b", "c"), e("c", "a")}, true},
	} {
		got := DelegationCycleNode(tc.edges)
		if (got != "") != tc.cycle {
			t.Errorf("%s: DelegationCycleNode = %q, want cycle=%v", tc.name, got, tc.cycle)
		}
	}
	// Deterministic: the same loop always names the same node.
	loop := []DelegationEdge{e("b", "a"), e("a", "b")}
	first := DelegationCycleNode(loop)
	for i := 0; i < 20; i++ {
		if got := DelegationCycleNode(loop); got != first {
			t.Fatalf("cycle node not deterministic: %q then %q", first, got)
		}
	}
}

// D6-2: builtin_members is sorted and unique whatever the stored order.
func TestB6ProjectForExport_BuiltinMembersSortedUnique(t *testing.T) {
	c := ExportState{Workspace: Workspace{CoreTeam: []string{"zed", "lead", "ava", "zed"}}}
	isB := func(id string) bool { return id == "zed" || id == "ava" }
	p := ProjectForExport(c, isB, func(string) bool { return true })
	if got := strings.Join(p.Record.BuiltinMembers, ","); got != "ava,zed" {
		t.Fatalf("builtin_members = %q, want ava,zed", got)
	}
}

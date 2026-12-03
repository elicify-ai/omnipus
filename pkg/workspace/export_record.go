// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

// ExportRecord is the bundle's workspace.json document (#1094 B6, D6-2,
// D6-3). It carries only the allow-listed settings; IDs in CoreTeam,
// BuiltinMembers and MemberConfigs keys are the SOURCE install's agent IDs.
// Field order of CoreTeam: travelling custom members in their stored order,
// then the built-in members in their stored order.
type ExportRecord struct {
	Name           string                  `json:"name"`
	Description    string                  `json:"description,omitempty"`
	Status         string                  `json:"status"`
	CoreTeam       []string                `json:"core_team"`
	BuiltinMembers []string                `json:"builtin_members,omitempty"`
	MemberConfigs  map[string]MemberConfig `json:"member_configs,omitempty"`
}

// exportRecordTravels and exportRecordNever classify every field of the
// stored types (D6-2). TestB6ExportRecordFieldCoverage fails on a field in
// neither list, so a new field cannot start travelling (or silently stay
// behind) without a decision here. MemberConfig and MemberHeartbeat travel
// whole, so their fields are all on the travel list.
var exportRecordTravels = map[string][]string{
	"Workspace":       {"Name", "Description", "Status", "CoreTeam", "MemberConfigs"},
	"MemberConfig":    {"Heartbeat", "HiddenFromSidebar"},
	"MemberHeartbeat": {"Enabled", "IntervalMinutes", "Body"},
}

var exportRecordNever = map[string][]string{
	"Workspace": {"ID", "Pinned", "PinOrder", "Owner", "IsDefault", "SetupPending", "CreatedAt", "UpdatedAt"},
}

// ExportProjection is what of one capture goes into a bundle.
type ExportProjection struct {
	Record       ExportRecord
	Delegation   []DelegationEdge // lines whose two ends both stay (travelling or built-in members)
	Travelling   []string         // custom members that travel (the workspace's agent dependencies)
	Builtins     []string         // built-in members, named but never carried
	Excluded     []string         // custom members the selection left out
	DroppedEdges int              // lines removed because an end does not stay
}

// ProjectForExport applies the D6-2 allow-list to a capture. isBuiltin names
// the built-in agents (the kind passes coreagent.IsCoreAgent); travels says
// whether the selection keeps a custom member (exclusion wins). A member
// setting of an agent that does not stay is dropped, and so is every line
// with an end that does not stay, including ends outside core_team. The
// result shares no memory with c.
func ProjectForExport(c ExportState, isBuiltin, travels func(agentID string) bool) ExportProjection {
	var p ExportProjection
	stays := map[string]bool{}
	for _, id := range c.Workspace.CoreTeam {
		switch {
		case isBuiltin(id):
			p.Builtins = append(p.Builtins, id)
			stays[id] = true
		case travels(id):
			p.Travelling = append(p.Travelling, id)
			stays[id] = true
		default:
			p.Excluded = append(p.Excluded, id)
		}
	}

	r := ExportRecord{
		Name:           c.Workspace.Name,
		Description:    c.Workspace.Description,
		Status:         c.Workspace.Status,
		CoreTeam:       append(append([]string{}, p.Travelling...), p.Builtins...),
		BuiltinMembers: sortedUnique(p.Builtins),
	}
	for id, mc := range c.Workspace.MemberConfigs {
		if !stays[id] {
			continue
		}
		if r.MemberConfigs == nil {
			r.MemberConfigs = map[string]MemberConfig{}
		}
		if mc.Heartbeat != nil {
			hb := *mc.Heartbeat
			mc.Heartbeat = &hb
		}
		r.MemberConfigs[id] = mc
	}
	p.Record = r

	for _, e := range c.Delegation {
		if !stays[e.FromAgent] || !stays[e.ToAgent] {
			p.DroppedEdges++
			continue
		}
		p.Delegation = append(p.Delegation, copyEdge(e))
	}
	return p
}

// sortedUnique returns ids sorted with repeats removed (D6-2: builtin_members
// is sorted and unique); nil for none.
func sortedUnique(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	out := append([]string(nil), ids...)
	sort.Strings(out)
	n := 1
	for i := 1; i < len(out); i++ {
		if out[i] != out[n-1] {
			out[n] = out[i]
			n++
		}
	}
	return out[:n]
}

func copyEdge(e DelegationEdge) DelegationEdge {
	if e.Modes != nil {
		e.Modes = append([]DelegationMode(nil), e.Modes...)
	}
	if e.Depth != nil {
		d := *e.Depth
		e.Depth = &d
	}
	return e
}

// ExportRecordFieldError names an unknown key in a bundle's workspace.json
// (422 invalid_element, details.field).
type ExportRecordFieldError struct{ Field string }

func (e *ExportRecordFieldError) Error() string {
	return fmt.Sprintf("workspace.json: unknown field %q", e.Field)
}

// DecodeExportRecord decodes a bundle's workspace.json strictly: one JSON
// object, no unknown key at any depth (an unknown key is an
// *ExportRecordFieldError), nothing after it. Value rules (name length, team
// membership, schema) are the reader kind's.
func DecodeExportRecord(data []byte) (ExportRecord, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r ExportRecord
	if err := dec.Decode(&r); err != nil {
		const marker = "json: unknown field "
		if msg := err.Error(); strings.HasPrefix(msg, marker) {
			return ExportRecord{}, &ExportRecordFieldError{Field: strings.Trim(strings.TrimPrefix(msg, marker), `"`)}
		}
		return ExportRecord{}, fmt.Errorf("workspace.json: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return ExportRecord{}, errors.New("workspace.json: data after the document")
	}
	return r, nil
}

// DelegationCycleNode returns an agent on a delegation loop, or "" when the
// lines have none. A same-agent row is an ordinary line, never a loop (the
// rule of the gateway's delegation PUT). The answer is deterministic: agents
// and their targets are visited in sorted order. Used at upload, where the
// gateway's own check is not reachable from the bundle reader.
func DelegationCycleNode(edges []DelegationEdge) string {
	adj := map[string][]string{}
	for _, e := range edges {
		if e.FromAgent == e.ToAgent {
			continue
		}
		adj[e.FromAgent] = append(adj[e.FromAgent], e.ToAgent)
	}
	nodes := make([]string, 0, len(adj))
	for n, next := range adj {
		sort.Strings(next)
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)

	const (
		white = iota
		grey
		black
	)
	color := map[string]int{}
	var visit func(string) string
	visit = func(n string) string {
		color[n] = grey
		for _, next := range adj[n] {
			switch color[next] {
			case grey:
				return next
			case white:
				if hit := visit(next); hit != "" {
					return hit
				}
			}
		}
		color[n] = black
		return ""
	}
	for _, n := range nodes {
		if color[n] == white {
			if hit := visit(n); hit != "" {
				return hit
			}
		}
	}
	return ""
}

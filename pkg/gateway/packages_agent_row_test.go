// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
)

// packageAgentRow is the one agent row of the import preview and the import
// result (lead ruling (A), 4 Dec: one builder, BE2's preview calls it). The
// expected rows follow contracts/components/schemas/PackageItemRow.yaml:
// ref "<kind>:<bundle source_id>" on the import side; kind "agent"; kind_label
// the plural group heading; action add (an agent is always added as new);
// agent_kind main, worker or external_worker; proposed_name and bytes are
// preview only; final_name, new_id and workspace_id are result only; renamed
// in both when the name differs from the bundle's name; open_target agent.
func TestPackageAgentRow(t *testing.T) {
	main := config.AgentConfig{Type: config.AgentTypeCustom}
	worker := config.AgentConfig{Type: config.AgentTypeWorker}
	external := config.AgentConfig{Type: config.AgentTypeWorker, Subagents: &config.SubagentsConfig{
		Executor: &config.ExecutorConfig{Kind: config.ExecutorKindExternalCLI, CLI: "codex"}}}
	el := omnpkg.ManifestElement{Type: omnpkg.ElementTypeAgent, SourceID: "b2-src-1", Name: "Writer", Bytes: 4096}
	plan := func(name string, ac config.AgentConfig) *packageAgentPlan {
		return &packageAgentPlan{Name: name, Create: agentCreatePlan{Agent: ac}}
	}
	cases := []struct {
		name   string
		plan   *packageAgentPlan
		newID  string
		wsID   string
		expect string
	}{
		{"preview, main, same name", plan("Writer", main), "", "",
			`{"ref":"agent:b2-src-1","kind":"agent","kind_label":"Agents","source_id":"b2-src-1","name":"Writer",
			"action":"add","agent_kind":"main","proposed_name":"Writer","bytes":4096,"open_target":"agent"}`},
		{"preview, worker, renamed", plan("Writer (imported)", worker), "", "",
			`{"ref":"agent:b2-src-1","kind":"agent","kind_label":"Agents","source_id":"b2-src-1","name":"Writer",
			"action":"add","agent_kind":"worker","proposed_name":"Writer (imported)","renamed":true,"bytes":4096,
			"open_target":"agent"}`},
		{"result, external worker, renamed", plan("Writer (imported 2)", external), "new-7", "ws-9",
			`{"ref":"agent:b2-src-1","kind":"agent","kind_label":"Agents","source_id":"b2-src-1","name":"Writer",
			"action":"add","agent_kind":"external_worker","final_name":"Writer (imported 2)","renamed":true,
			"new_id":"new-7","workspace_id":"ws-9","open_target":"agent"}`},
		{"result, main, same name", plan("Writer", main), "new-8", "ws-1",
			`{"ref":"agent:b2-src-1","kind":"agent","kind_label":"Agents","source_id":"b2-src-1","name":"Writer",
			"action":"add","agent_kind":"main","final_name":"Writer","new_id":"new-8","workspace_id":"ws-1",
			"open_target":"agent"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(packageItemRowWire(packageAgentRow(el, tc.plan, tc.newID, tc.wsID)))
			require.NoError(t, err)
			require.JSONEq(t, tc.expect, string(raw))
		})
	}
}

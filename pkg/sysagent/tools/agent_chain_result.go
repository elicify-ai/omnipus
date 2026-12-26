// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools

// agent_chain_result.go — what update_agent reports about the model chain
// after a save (agent-definition-read spec #1459, FR-006..FR-008): the chain
// computed from the saved record, a pointer to get_agent on every other
// reply, and an explicit envelope when the saved record could not be verified.

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/tools"
)

// effectiveViewPointer ends the message of a successful update_agent reply
// that carries no model_chain (FR-007).
const effectiveViewPointer = "Use get_agent to see the agent's effective model chain and settings."

// chainNotTested is what no check of a model change proves.
const chainNotTested = "a model call with the changed chain"

// readAgentChainBack reads the just-saved agent back for update_agent's reply.
// A variable only so a test can fail or interleave the read-back; production
// never reassigns it.
var readAgentChainBack = func(st *agentstore.Store, id string) (*agentstore.State, error) {
	return st.ReadState(id)
}

// chainConfigCopy is a private copy of the settings a model chain depends on:
// every provider entry, complete, and the default model. The agent's revision
// does not cover them, so a change between the save and the read-back is found
// by comparing two copies. It is encoded because the live entries can be
// changed in place. It holds key references and addresses: compare it, never
// log or return it.
type chainConfigCopy string

func copyChainConfig(cfg *config.Config) (chainConfigCopy, error) {
	if cfg == nil {
		return "", nil
	}
	raw, err := json.Marshal(struct {
		Providers    []*config.ModelConfig `json:"providers"`
		DefaultModel config.DefaultModel   `json:"default_model"`
	}{cfg.Providers, cfg.Agents.Defaults.DefaultModel})
	if err != nil {
		return "", fmt.Errorf("copy the provider settings: %w", err)
	}
	return chainConfigCopy(raw), nil
}

// liveConfig is the config in force, or nil when it is unavailable.
func (d *Deps) liveConfig() *config.Config {
	if d == nil || d.GetCfg == nil {
		return nil
	}
	return d.GetCfg()
}

// chainFieldsTouched reports whether the update sent a field that can change
// the model chain or a stored effort.
func chainFieldsTouched(fields []string) bool {
	return slices.ContainsFunc(effortResultFields, func(f string) bool { return slices.Contains(fields, f) })
}

// chainVerification is one read-back of a saved model change.
type chainVerification struct {
	deps     *Deps
	store    *agentstore.Store
	id       string
	revision string          // the revision this update saved
	before   chainConfigCopy // the settings just before the save
}

// addTo puts the saved agent's effort fields and its model_chain on body, or
// returns the error result when the saved record cannot be verified: the read
// failed, or the agent or the provider settings changed since the save. body
// must already hold the change receipt.
func (v chainVerification) addTo(body map[string]any, verdict changeOutcome) *tools.ToolResult {
	state, err := readAgentChainBack(v.store, v.id)
	if err != nil {
		return v.unverified(body, verdict, "READ_FAILED", fmt.Sprintf(
			"the update was saved at revision %s, but reading the saved agent back failed: %v", v.revision, err))
	}
	if state.Revision != v.revision {
		return v.unverified(body, verdict, "VERIFICATION_INCOMPLETE", fmt.Sprintf(
			"verification incomplete: the update was saved at revision %s, but the agent changed again before its model chain could be checked", v.revision))
	}
	cfg := v.deps.liveConfig()
	chain := agentModelChain(state.Agent, cfg)
	now, err := copyChainConfig(cfg)
	if err != nil {
		return v.unverified(body, verdict, "READ_FAILED", fmt.Sprintf(
			"the update was saved at revision %s, but the provider settings could not be checked: %v", v.revision, err))
	}
	if now != v.before {
		return v.unverified(body, verdict, "VERIFICATION_INCOMPLETE", fmt.Sprintf(
			"verification incomplete: the update was saved at revision %s, but the provider or default model settings changed before its model chain could be checked", v.revision))
	}
	addStoredEffort(state.Agent, body)
	body["model_chain"] = chain
	return nil
}

// unverified is the FR-008 envelope: the change receipt plus what was not
// verified. It never reads as "nothing saved".
func (v chainVerification) unverified(body map[string]any, verdict changeOutcome, code, reason string) *tools.ToolResult {
	body["success"] = false
	body["error"] = map[string]any{
		"code": code, "message": reason, "suggestion": "Read the agent with get_agent before changing it again",
	}
	missing := append([]string{"read-back of the saved model chain"}, verdict.MissingParts...)
	if verdict.Reason != "" {
		reason += "; " + verdict.Reason
	}
	notTested := append([]string{chainNotTested}, verdict.NotTested...)
	return changeErrorWithOutcome(body, partlySaved(reason, "saved agent record and files", missing, notTested...))
}

// withEffectiveViewPointer appends the get_agent pointer to message.
func withEffectiveViewPointer(message string) string {
	message = strings.TrimSpace(message)
	if message == "" {
		return effectiveViewPointer
	}
	if !strings.HasSuffix(message, ".") {
		message += "."
	}
	return message + " " + effectiveViewPointer
}

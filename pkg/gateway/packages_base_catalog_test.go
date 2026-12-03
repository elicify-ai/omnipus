package gateway

// BASE-T14 — the catalog (spec-base.md BASE-14, S15, scenario BASE-S-18,
// S16 route). Oracles: BASE-14 (every planned top-level kind with available
// true only when registered; options memory, knowledge, files available when
// their kind is registered and chat history unavailable with its exact text;
// agents as items, built-ins left out; exportable:false with the B1 refusal
// text where review would refuse; requires from kinds' Dependencies; no
// secret, path or value).
//
// The test kinds are registered in this binary, so "unavailable" here is
// asserted for the kinds no build of this landing registers (skills, MCP
// servers) and for chat history; availability of the workspace test kind is
// not asserted either way — it is a test kind, not a planned kind's verdict.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/stretchr/testify/require"
)

func TestBaseCatalog(t *testing.T) {
	resetBaseGWKinds(t)
	baseGWDep.install("d1", "Dep One", "dep body")
	api := packageAPI(t)
	usePackageSeams(t)

	got := callCatalog(t, api)
	require.Equal(t, http.StatusOK, got.Code, "GET /packages/catalog answers 200; body=%s", got.Body)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(got.Body, &doc))

	t.Run("scopes_list_the_four_scope_values", func(t *testing.T) {
		scopes, ok := doc["scopes"].([]any)
		require.True(t, ok, "the catalog carries scopes")
		values := map[string]bool{}
		for _, row := range scopes {
			values[row.(map[string]any)["scope"].(string)] = true
		}
		for _, want := range []string{"agents", "pick", "workspace", "everything"} {
			require.True(t, values[want], "S12: the scopes list carries %s", want)
		}
	})

	t.Run("kinds_list_agents_available_and_unbuilt_kinds_disabled", func(t *testing.T) {
		// S-18: kinds lists Agents available and Skills, MCP servers
		// unavailable with a reason. No build of this landing registers the
		// skill or connector kinds, so they must be disabled with a reason.
		kinds, ok := doc["kinds"].([]any)
		require.True(t, ok, "the catalog carries kinds")
		byKind := map[string]map[string]any{}
		for _, row := range kinds {
			m := row.(map[string]any)
			byKind[m["kind"].(string)] = m
		}
		require.Equal(t, true, byKind["agent"]["available"], "agents are registered and available")
		require.Equal(t, "Agents", byKind["agent"]["label_many"], "S-18: the label is server-written")
		for _, unbuilt := range []string{"skill", "connector"} {
			m, listed := byKind[unbuilt]
			require.True(t, listed, "S-18: the planned kind %s is listed (founder Q93: shown disabled)", unbuilt)
			require.Equal(t, false, m["available"], "%s is not registered in this build", unbuilt)
			require.NotEmpty(t, m["unavailable_reason"], "%s carries a plain reason", unbuilt)
		}
	})

	t.Run("options_list_the_include_choices_with_chat_history_disabled", func(t *testing.T) {
		// S-18: options lists Memory, Knowledge, Work files (unavailable when
		// their kind is not registered) and Chat history unavailable with the
		// exact text.
		options, ok := doc["options"].([]any)
		require.True(t, ok, "the catalog carries options")
		byType := map[string]map[string]any{}
		for _, row := range options {
			m := row.(map[string]any)
			byType[m["type"].(string)] = m
		}
		for _, want := range []string{"memory", "knowledge", "files"} {
			m, listed := byType[want]
			require.True(t, listed, "the option %s is listed", want)
			require.NotEmpty(t, m["owner_kinds"], "%s names its owner kinds", want)
		}
		require.Equal(t, false, byType["chat_history"]["available"], "chat history is unavailable")
		require.Equal(t, "Chat history comes in a later version.", byType["chat_history"]["unavailable_reason"],
			"S-18: the exact chat-history reason text")
	})

	t.Run("items_list_every_custom_agent_and_no_builtin", func(t *testing.T) {
		items, ok := doc["items"].([]any)
		require.True(t, ok, "the catalog carries items")
		refs := map[string]bool{}
		for _, row := range items {
			m := row.(map[string]any)
			refs[m["ref"].(string)] = true
		}
		require.True(t, refs["agent:"+specSourceID], "the custom agent is listed")
		require.False(t, refs["agent:mia"], "S-18: no built-in agent is listed")
		// the dep kind's item is listed too (a registered kind's catalog)
		require.True(t, refs["dep:d1"], "BASE-14: a registered kind's exportable items are listed")
	})

	t.Run("requires_come_from_the_kinds_dependencies", func(t *testing.T) {
		// BASE-14: requires from kinds' Dependencies — the dep kind pulls
		// dep:d1 for every agent, so the agent item requires it.
		items, _ := doc["items"].([]any)
		var agentRow map[string]any
		for _, row := range items {
			m := row.(map[string]any)
			if m["ref"] == "agent:"+specSourceID {
				agentRow = m
			}
			_, hasRequires := m["requires"]
			require.True(t, hasRequires, "every item row carries requires (Part 2)")
		}
		require.NotNil(t, agentRow)
		raw, err := json.Marshal(agentRow["requires"])
		require.NoError(t, err)
		require.Contains(t, string(raw), "dep:d1", "BASE-14: the agent item requires the dependency the kind declares")
	})

	t.Run("no_secret_path_or_value_in_the_catalog", func(t *testing.T) {
		require.NotContains(t, got.Body, api.homePath, "no host path in the catalog answer")
		require.NotContains(t, strings.ToLower(string(got.Body)), "password", "no secret value in the catalog answer")
	})
}

func TestBaseCatalogExportableFalseWithRefusalReason(t *testing.T) {
	// BASE-14: exportable: false with the B1 refusal text where review would
	// refuse. An agent whose prompt files are missing is refused by review
	// (agent_prompt_missing, landed) — the catalog lists it disabled.
	resetBaseGWKinds(t)
	api := packageAPI(t)
	usePackageSeams(t)

	// Seed an agent whose home folder lost its SOUL.md (review refuses).
	seedAgentWithoutPrompt(t, api, "base-broken", "Broken Agent")

	got := callCatalog(t, api)
	require.Equal(t, http.StatusOK, got.Code, "body=%s", got.Body)
	var doc map[string]any
	require.NoError(t, json.Unmarshal(got.Body, &doc))
	items, _ := doc["items"].([]any)
	var broken map[string]any
	for _, row := range items {
		m := row.(map[string]any)
		if m["ref"] == "agent:base-broken" {
			broken = m
		}
	}
	require.NotNil(t, broken, "the broken agent is listed")
	require.Equal(t, false, broken["exportable"], "BASE-14: review would refuse it")
	require.NotEmpty(t, broken["reason"], "BASE-14: with the refusal text as its reason")
}

// seedAgentWithoutPrompt seeds a real agent record and then removes its
// SOUL.md, the state the landed review refuses (agent_prompt_missing).
func seedAgentWithoutPrompt(t *testing.T, api *restAPI, id, name string) {
	t.Helper()
	seedAgentEntities(t, api.homePath, []config.AgentConfig{
		{ID: id, Name: name, Type: "custom", Model: config.ModelConfig{Primary: "m-1", Provider: "openrouter"}},
	})
	var soul string
	require.NoError(t, filepath.Walk(filepath.Join(api.homePath, "entities", "agents"), func(path string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() && info.Name() == "SOUL.md" && strings.Contains(path, id) {
			soul = path
		}
		return nil
	}))
	if soul != "" {
		require.NoError(t, os.Remove(soul), "the broken agent loses its prompt file")
	}
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/coreagent"
	"github.com/elicify-ai/omnipus/pkg/providers"
	"github.com/elicify-ai/omnipus/pkg/session"
	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
	"github.com/elicify-ai/omnipus/tests/helpers/cfgfile"
)

const shellLimitRefusal = "Command blocked by safety guard (path outside working dir)"

// shellRunner stands in for the model: it runs the command the person wrote
// and answers with what the shell said.
type shellRunner struct{}

func (shellRunner) GetDefaultModel() string { return "test-model" }

func (shellRunner) Chat(
	_ context.Context, messages []providers.Message, _ []providers.ToolDefinition, _ string, _ map[string]any,
) (*providers.LLMResponse, error) {
	if result, ok := pageReaderResult(messages); ok {
		return &providers.LLMResponse{Content: "shell: " + result}, nil
	}
	command := ""
	for _, m := range messages {
		if _, after, found := strings.Cut(m.Content, "RUN "); found && m.Role == "user" {
			command, _, _ = strings.Cut(after, "\n")
		}
	}
	return &providers.LLMResponse{ToolCalls: []providers.ToolCall{{
		ID: "call-shell", Type: "function", Name: "bash", Arguments: map[string]any{"command": command},
	}}}, nil
}

// newShellLimitAPI is a gateway started from a saved configuration that allows
// shell commands, with the agent "helper". sandbox is more of its sandbox part.
func newShellLimitAPI(t *testing.T, sandbox string) *restAPI {
	t.Helper()
	isolateStartupRestartEnvironment(t)
	home := t.TempDir()
	t.Setenv("OMNIPUS_HOME", home)
	t.Setenv("OMNIPUS_BEARER_TOKEN", "")
	path := filepath.Join(home, "config.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"version":1,"agents":{"defaults":{"default_model":{"model":"test-model"}}},`+
		`"providers":[],"sandbox":{"mode":"off","tool_policies":{"bash":"allow"}`+sandbox+`}}`), 0o600))
	cfg := loadStartupRestartConfig(t, path)
	helper := config.AgentConfig{ID: "helper", Name: "Helper", Type: config.AgentTypeCustom, Tools: coreagent.NewCustomAgentToolsCfg()}
	helper.Tools.Builtin.Policies["bash"] = config.ToolPolicyAllow
	cfg.Agents.Defaults.Home = home
	cfg.Agents.List = []config.AgentConfig{helper}
	api := &restAPI{
		homePath: home, appliedConfig: mustDeepCopyConfig(cfg),
		agentLoop: mustAgentLoop(t, cfg, bus.NewMessageBus(), shellRunner{}),
	}
	require.NoError(t, agentstore.New(home).Create(helper.ID, &helper))
	return api
}

func runShell(t *testing.T, api *restAPI, agentID, command string) string {
	t.Helper()
	answer, err := api.agentLoop.ProcessDirectWithChannelAs(
		context.Background(), agentID, "RUN "+command, "agent:"+agentID+":shell-limit", "cli", "shell-limit")
	require.NoError(t, err)
	return answer
}

// writeOutside lets the agent write to a file that is not in its workspace and
// returns the shell's answer and whether the file is there.
func writeOutside(t *testing.T, api *restAPI, agentID string) (string, bool) {
	t.Helper()
	inside := runShell(t, api, agentID, "echo inside-ran")
	require.Contains(t, inside, "inside-ran", "%s: an ordinary command must run", agentID)
	file := filepath.Join(t.TempDir(), "outside.txt")
	answer := runShell(t, api, agentID, fmt.Sprintf("echo changed > %q", filepath.ToSlash(file)))
	_, err := os.Stat(file)
	if errors.Is(err, os.ErrNotExist) {
		return answer, false
	}
	require.NoError(t, err, "checking whether the shell wrote %q", file)
	return answer, true
}

// agentCreatesAgent runs create_agent with the hooks the gateway gives it.
func agentCreatesAgent(t *testing.T, api *restAPI) string {
	t.Helper()
	al := api.agentLoop
	deps := &systools.Deps{
		Home: api.homePath, ConfigPath: api.configPath(), GetCfg: al.GetConfig,
		MutateConfig: al.MutateConfig, MutateConfigContext: al.MutateConfigContext,
		UpdateConfigLocked: cfgfile.UpdateLocked(api.configPath(), al.GetConfig),
		UpsertAgentFastFunc: sysagentFastUpsert(al, api.homePath, func() error {
			t.Error("the new agent must be published without a full reload")
			return nil
		}),
	}
	asOmnipus := tools.WithWorkspaceID(
		tools.WithAgentID(context.Background(), string(coreagent.IDOmnipus)), testHarnessWorkspaceMembershipID)
	result := systools.NewAgentCreateTool(deps).Execute(asOmnipus, map[string]any{
		"name": "Second helper", "description": "Runs commands.", "soul": "Do what is asked.", "model": "test-model",
		"tool_policy_changes": map[string]any{"set": map[string]any{"bash": "allow"}},
	})
	require.False(t, result.IsError, "create_agent: %s", result.ForLLM)
	var made struct {
		ID     string `json:"id"`
		Active string `json:"activation_status"`
	}
	require.NoError(t, json.Unmarshal([]byte(result.ForLLM), &made))
	require.Equal(t, "active", made.Active, "create_agent: %s", result.ForLLM)
	return made.ID
}

// shownShellLimit is the value the settings page gets.
func shownShellLimit(t *testing.T, api *restAPI) bool {
	t.Helper()
	w := httptest.NewRecorder()
	api.HandleSandboxConfig(w, withReAuthAdmin(t, api, httptest.NewRequest(http.MethodGet, "/api/v1/security/sandbox-config", nil)))
	require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())
	var got gen.SandboxConfig
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &got))
	require.NotNil(t, got.WorkspacePathGuard)
	return *got.WorkspacePathGuard
}

// TestShellWorkspaceLimit_AppliesToEveryAgent: the limit that was in force at
// the start applies to an agent that was there and to one made later.
func TestShellWorkspaceLimit_AppliesToEveryAgent(t *testing.T) {
	api := newShellLimitAPI(t, "")
	before, written := writeOutside(t, api, "helper")
	require.Contains(t, before, shellLimitRefusal)
	require.False(t, written)

	second := agentCreatesAgent(t, api)
	for _, tc := range []struct{ name, id string }{
		{"agent that already existed, without a restart", "helper"},
		{"agent made later", second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			answer, written := writeOutside(t, api, tc.id)
			assert.Contains(t, answer, shellLimitRefusal)
			assert.False(t, written, "the file must not be there")
		})
	}
	assert.True(t, shownShellLimit(t, api))
}

// TestShellWorkspaceLimit_StaysOffWhenSwitchedOff: the same steps after a
// person has switched the limit off.
func TestShellWorkspaceLimit_StaysOffWhenSwitchedOff(t *testing.T) {
	api := newShellLimitAPI(t, `,"workspace_path_guard":false`)
	_, written := writeOutside(t, api, "helper")
	require.True(t, written)

	for _, id := range []string{agentCreatesAgent(t, api), "helper"} {
		answer, written := writeOutside(t, api, id)
		assert.True(t, written, "%s: %s", id, answer)
	}
	assert.False(t, shownShellLimit(t, api))
}

// TestSettings_ShowTheShellLimitInForce: the settings page shows the same value
// after the skills list was read and after a chat turn that stored a new skill.
func TestSettings_ShowTheShellLimitInForce(t *testing.T) {
	api := newShellLimitAPI(t, "")
	require.True(t, shownShellLimit(t, api), "at the start")

	project, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	addSkill := func(name string) string {
		folder := filepath.Join(project, ".claude", "skills", name)
		require.NoError(t, os.MkdirAll(folder, 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(folder, "SKILL.md"),
			[]byte("---\nname: "+name+"\ndescription: Project notes\n---\n\nNOTES\n"), 0o600))
		return config.ProjectSkillKey(testHarnessWorkspaceMembershipID, name)
	}
	first := addSkill("first-notes")
	_, _, err = workspace.CreateMount(api.homePath, testHarnessWorkspaceMembershipID, "project", project)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	api.HandleSkills(w, httptest.NewRequest(http.MethodGet, "/api/v1/skills", nil))
	require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())
	require.Contains(t, api.agentLoop.GetConfig().Sandbox.SkillPolicies, first, "the list must have stored the first skill")
	assert.True(t, shownShellLimit(t, api), "after the skills list")

	second := addSkill("second-notes")
	store := api.agentLoop.GetSessionStore()
	chat, err := store.NewScheduledSession("helper")
	require.NoError(t, err)
	inWorkspace := testHarnessWorkspaceMembershipID
	require.NoError(t, store.SetMeta(chat.ID, session.MetaPatch{WorkspaceID: &inWorkspace}))
	_, err = api.agentLoop.ProcessScheduled(context.Background(), "helper", chat.ID, "RUN echo hello", "scheduled", chat.ID)
	require.NoError(t, err)
	require.Contains(t, api.agentLoop.GetConfig().Sandbox.SkillPolicies, second, "the turn must have stored the second skill")
	assert.True(t, shownShellLimit(t, api), "after a chat turn")
}

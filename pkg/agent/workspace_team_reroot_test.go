// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

// workspace_team_reroot_test.go — drives runTurn end-to-end (via ProcessDirect)
// to prove the CoreTeam-membership-driven filesystem re-rooting in runTurn
// (pkg/agent/loop.go): an agent that belongs to a Workspace's core_team writes
// into that Workspace's own shared directory instead of its private per-agent
// directory, regardless of whether the turn carries a channel-bound
// workspace_id (ts.opts.WorkspaceID is empty here — ProcessDirect is not
// channel-bound — which is exactly the divergence case the re-rooting design
// is meant to cover: CoreTeam membership, not the turn-carried workspace_id,
// drives the re-root).
//
// Uses the ScenarioProvider harness (already bridged into runTurn by
// scenario_runturn_test.go) to script a single write_file tool call, avoiding
// any real LLM call — the effective root is asserted purely from where the
// file actually landed on disk.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRunTurn_CoreTeamMember_WritesToWorkspaceSharedDir proves the operator
// requirement: an agent that belongs to a Workspace's core_team runs its
// turn rooted at that Workspace's shared directory, not its own agents/<id>/
// directory — even for a top-level (non-delegated) turn with no channel
// binding at all.
func TestRunTurn_CoreTeamMember_WritesToWorkspaceSharedDir(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("OMNIPUS_HOME", tmpHome)

	agentWorkspaceDir := filepath.Join(tmpHome, "agents", "main")
	require.NoError(t, os.MkdirAll(agentWorkspaceDir, 0o755))

	// Persist a real workspace record whose core_team includes "main" — an
	// ordinary, explicitly-registered agent (below, cfg.Agents.List) with no
	// special meaning anymore. There is no implicit "main" sentinel to rely
	// on; this test names its own real agent "main" purely so it lines up
	// with the pre-existing agentWorkspaceDir/workspace fixture paths above.
	workspacesDir := filepath.Join(tmpHome, "workspaces")
	require.NoError(t, os.MkdirAll(workspacesDir, 0o755))
	wsJSON := `{"id":"team-ws","core_team":["main"]}`
	require.NoError(t, os.WriteFile(filepath.Join(workspacesDir, "team-ws.json"), []byte(wsJSON), 0o644))

	provider := testutil.NewScenario().
		WithToolCall("write_file", `{"path":"proof.txt","content":"hello-from-team-workspace","overwrite":true}`).
		WithText("done")

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:              agentWorkspaceDir,
				DefaultModel:      config.DefaultModel{Model: "scripted-model"},
				MaxTokens:         4096,
				MaxToolIterations: 10,
				// Sandboxed (os.Root-relative) file resolution — required for a
				// relative write_file path to resolve against the workspace root
				// (fixed or re-rooted) instead of the process CWD.
				RestrictToWorkspace: true,
			},
			List: []config.AgentConfig{{ID: "main"}},
		},
	}

	msgBus := bus.NewMessageBus()
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	defer al.Close()
	defaultAgent := al.registry.primaryChatAgentForTest()
	if defaultAgent == nil {
		t.Fatal("expected default agent")
	}
	// No-default-policy model (CLAUDE.md hard constraint 6): write_file needs
	// an explicit agent-level grant, or it fails closed to "deny" and the
	// re-rooting behavior under test never gets exercised.
	defaultAgent.StoreToolPolicy(&tools.ToolPolicyCfg{
		Policies: map[string]config.ToolPolicy{"write_file": "allow"},
	})

	const sessionKey = "test-session-coreteam-reroot"
	ctx := context.Background()
	finalContent, err := al.processDirectPrimaryForTest(ctx, "please write proof.txt for me", sessionKey)
	require.NoError(t, err, "ProcessDirect must succeed")
	assert.Equal(t, "done", finalContent)

	sharedFile := filepath.Join(workspacesDir, "team-ws", "work", "proof.txt")
	got, readErr := os.ReadFile(sharedFile)
	require.NoError(
		t,
		readErr,
		"write_file must have landed in the workspace's dedicated work/ directory (%s) — CoreTeam membership must re-root the turn's filesystem there",
		sharedFile,
	)
	assert.Equal(t, "hello-from-team-workspace", string(got))

	// The agent's own private directory must NOT have received the file.
	privateFile := filepath.Join(agentWorkspaceDir, "proof.txt")
	_, statErr := os.Stat(privateFile)
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "write_file must NOT land in the agent's own private directory (%s) when it is a CoreTeam member", privateFile)

	// The workspace root itself (one level up from work/) must NOT have
	// received the file either — proving the re-root target is the
	// dedicated work/ subdirectory, not the workspace's own directory (which
	// also holds AGENT.md and the shared memory room).
	workspaceRootFile := filepath.Join(workspacesDir, "team-ws", "proof.txt")
	_, rootStatErr := os.Stat(workspaceRootFile)
	assert.True(
		t, errors.Is(rootStatErr, os.ErrNotExist), "write_file must NOT land directly in the workspace's own directory (%s) — only in its work/ subdirectory",
		workspaceRootFile,
	)
}

// TestRunTurn_WorkspacelessAgentRefused (ADR-046 P1, FR-007/008, US-2 AS-2 /
// US-3 AS-3) replaces the old TestRunTurn_NotCoreTeamMember_WritesToOwnDir:
// execution is now ALWAYS workspace-scoped, so an agent that belongs to no
// workspace's CoreTeam must have its turn REFUSED — no silent fallthrough to
// its own agent-home directory (the pre-ADR-046 behavior the old test
// pinned). This deliberately constructs the AgentLoop via NewAgentLoop
// directly, NOT mustNewAgentLoop — mustNewAgentLoop's harness seeding would
// otherwise make "main" a member of a workspace and defeat the very case
// under test.
func TestRunTurn_WorkspacelessAgentRefused(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("OMNIPUS_HOME", tmpHome)

	agentWorkspaceDir := filepath.Join(tmpHome, "agents", "main")
	require.NoError(t, os.MkdirAll(agentWorkspaceDir, 0o755))

	// No workspaces/ directory at all — "main" is a member of nothing.
	provider := testutil.NewScenario().
		WithToolCall("write_file", `{"path":"proof.txt","content":"should-never-land","overwrite":true}`).
		WithText("done")

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:                agentWorkspaceDir,
				DefaultModel:        config.DefaultModel{Model: "scripted-model"},
				MaxTokens:           4096,
				MaxToolIterations:   10,
				RestrictToWorkspace: true,
			},
			List: []config.AgentConfig{{ID: "main"}},
		},
	}

	msgBus := bus.NewMessageBus()
	al, err := NewAgentLoop(cfg, msgBus, provider)
	require.NoError(t, err, "NewAgentLoop must succeed")
	defer al.Close()
	defaultAgent := al.registry.primaryChatAgentForTest()
	if defaultAgent == nil {
		t.Fatal("expected default agent")
	}
	defaultAgent.StoreToolPolicy(&tools.ToolPolicyCfg{
		Policies: map[string]config.ToolPolicy{"write_file": "allow"},
	})

	const sessionKey = "test-session-workspaceless-refused"
	ctx := context.Background()
	_, procErr := al.processDirectPrimaryForTest(ctx, "please write proof.txt for me", sessionKey)
	require.Error(t, procErr, "a turn for an agent that is a member of no workspace must be refused")
	assert.True(t, errors.Is(procErr, ErrAgentNotWorkspaceMember),
		"refusal error must wrap ErrAgentNotWorkspaceMember, got: %v", procErr)

	// No file anywhere: neither the agent's own private directory...
	privateFile := filepath.Join(agentWorkspaceDir, "proof.txt")
	_, statErr := os.Stat(privateFile)
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "write_file must NOT land in the agent's own directory when the turn is refused (%s)", privateFile)

	// ...nor any workspace (there are none — the turn must never have reached
	// the tool-call stage at all).
	workspacesDir := filepath.Join(tmpHome, "workspaces")
	_, wsStatErr := os.Stat(workspacesDir)
	assert.True(t, errors.Is(wsStatErr, os.ErrNotExist), "a refused turn must not create any workspace directory")
}

// TestRunTurn_WorkspacelessAgentRefused_ViaProcessMessage (ADR-046 P1,
// FR-007/008) is a SECOND, harness-independent proof of the same P0 property
// TestRunTurn_WorkspacelessAgentRefused pins, reached through a DIFFERENT
// entry point: al.processMessage (the channel/board-task-origin path — see
// TestRunTurn_MemberGetsWorkspaceWorkDir's sibling coverage of the MEMBER
// case via this same entry point), not al.ProcessDirect. This matters
// because the shared test harness (mustNewAgentLoop ->
// ensureTestWorkspaceMembership, test_helpers_test.go) auto-seeds workspace
// membership for essentially every agent id in this package's ~100 other
// tests — masking the FR-008 refusal gate everywhere except the one test
// that deliberately opts out of it. This test opts out too (NewAgentLoop
// directly, no workspaces/ directory at all) but drives the turn through a
// second, independent code path so the P0 "member of no workspace = refused"
// property isn't protected by exactly one entry point/test in the whole
// suite.
func TestRunTurn_WorkspacelessAgentRefused_ViaProcessMessage(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("OMNIPUS_HOME", tmpHome)

	agentWorkspaceDir := filepath.Join(tmpHome, "agents", "main")
	require.NoError(t, os.MkdirAll(agentWorkspaceDir, 0o755))

	// No workspaces/ directory at all — "main" is a member of nothing.
	provider := testutil.NewScenario().
		WithToolCall("write_file", `{"path":"proof.txt","content":"should-never-land","overwrite":true}`).
		WithText("done")

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:                agentWorkspaceDir,
				DefaultModel:        config.DefaultModel{Model: "scripted-model"},
				MaxTokens:           4096,
				MaxToolIterations:   10,
				RestrictToWorkspace: true,
			},
			List: []config.AgentConfig{{ID: "main"}},
		},
	}

	msgBus := bus.NewMessageBus()
	al, err := NewAgentLoop(cfg, msgBus, provider)
	require.NoError(t, err, "NewAgentLoop must succeed")
	defer al.Close()
	defaultAgent := al.registry.primaryChatAgentForTest()
	if defaultAgent == nil {
		t.Fatal("expected default agent")
	}
	defaultAgent.StoreToolPolicy(&tools.ToolPolicyCfg{
		Policies: map[string]config.ToolPolicy{"write_file": "allow"},
	})

	ctx := context.Background()
	// Same entry point TestRunTurn_MemberGetsWorkspaceWorkDir uses for the
	// MEMBER case, but with no workspace at all — and, unlike that test, no
	// metadata workspace_id either, so the refusal isn't merely "explicit id
	// not found" but the identity-only FindForAgentPreferring path (mirrors
	// a plain channel message with no workspace binding).
	_, _, procErr := al.processMessageAsPrimaryForTest(ctx, bus.InboundMessage{
		Channel:    "cli",
		ChatID:     "direct",
		Content:    "please write proof.txt for me",
		SessionKey: "test-session-workspaceless-refused-via-process-message",
	})
	require.Error(t, procErr, "a turn for an agent that is a member of no workspace must be refused")
	assert.True(t, errors.Is(procErr, ErrAgentNotWorkspaceMember),
		"refusal error must wrap ErrAgentNotWorkspaceMember, got: %v", procErr)

	privateFile := filepath.Join(agentWorkspaceDir, "proof.txt")
	_, statErr := os.Stat(privateFile)
	assert.True(t, errors.Is(statErr, os.ErrNotExist), "write_file must NOT land in the agent's own directory when the turn is refused (%s)", privateFile)

	workspacesDir := filepath.Join(tmpHome, "workspaces")
	_, wsStatErr := os.Stat(workspacesDir)
	assert.True(t, errors.Is(wsStatErr, os.ErrNotExist), "a refused turn must not create any workspace directory")
}

// TestRunTurn_MemberGetsWorkspaceWorkDir (ADR-046 P1, FR-007, US-2 AS-1)
// proves the turn resolves its working dir from the EXPLICIT turn workspace
// (meta.WorkspaceID -> opts.WorkspaceID -> FindForAgentPreferring), not just
// identity-based CoreTeam derivation with no turn-carried workspace id (the
// sibling TestRunTurn_CoreTeamMember_WritesToWorkspaceSharedDir test above
// covers that case via ProcessDirect, which never threads a workspace id).
// Here the turn is driven through processMessage directly with
// msg.Metadata["workspace_id"] set — the same fallback path a board-task run
// uses (loop.go's processMessage, "Falls back to the inbound metadata key
// when present") — so ts.opts.WorkspaceID is non-empty for a member agent.
// TestRunTurn_WorkspacelessAgentRefused_EmitsTypedError pins the UAT defect
// the classifier-only fix left open: TranslateTurnError already mapped
// ErrAgentNotWorkspaceMember to agent_not_configured, but runTurn returned
// BEFORE registerActiveTurn, so no EventKindError was ever emitted and the
// user saw a turn that never started. The refusal must now be a real failed
// turn — typed error on the bus, catalogue copy, not silence.
func TestRunTurn_WorkspacelessAgentRefused_EmitsTypedError(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("OMNIPUS_HOME", tmpHome)

	agentWorkspaceDir := filepath.Join(tmpHome, "agents", "main")
	require.NoError(t, os.MkdirAll(agentWorkspaceDir, 0o755))

	provider := testutil.NewScenario().WithText("should-never-be-called")

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:                agentWorkspaceDir,
				DefaultModel:        config.DefaultModel{Model: "scripted-model"},
				MaxTokens:           4096,
				MaxToolIterations:   10,
				RestrictToWorkspace: true,
			},
			List: []config.AgentConfig{{ID: "main"}},
		},
	}

	msgBus := bus.NewMessageBus()
	al, err := NewAgentLoop(cfg, msgBus, provider)
	require.NoError(t, err, "NewAgentLoop must succeed")
	defer al.Close()

	sub := al.SubscribeEvents(32)
	t.Cleanup(func() { al.UnsubscribeEvents(sub.ID) })

	_, procErr := al.processDirectPrimaryForTest(context.Background(), "hello", "test-session-workspaceless-visible")
	require.Error(t, procErr, "a turn for an agent that is a member of no workspace must be refused")
	assert.True(t, errors.Is(procErr, ErrAgentNotWorkspaceMember),
		"refusal error must wrap ErrAgentNotWorkspaceMember, got: %v", procErr)

	events := drainEvents(sub.C)
	var errPayloads []ErrorPayload
	var sawTurnStart, sawTurnEndError bool
	for _, e := range events {
		switch e.Kind {
		case EventKindTurnStart:
			sawTurnStart = true
		case EventKindTurnEnd:
			if p, ok := e.Payload.(TurnEndPayload); ok && p.Status == TurnEndStatusError {
				sawTurnEndError = true
			}
		case EventKindError:
			if p, ok := e.Payload.(ErrorPayload); ok {
				errPayloads = append(errPayloads, p)
			}
		}
	}

	require.True(t, sawTurnStart,
		"a workspace refusal must start a real turn (EventKindTurnStart) so the SPA has something to attach the error to; events=%v",
		eventKinds(events))
	require.NotEmpty(t, errPayloads,
		"a workspace refusal must emit EventKindError — the classifier already knew the cause and the user still saw silence; events=%v",
		eventKinds(events))

	found := false
	for _, p := range errPayloads {
		if p.Code == string(CodeAgentNotConfigured) {
			found = true
			assert.Equal(t, UserMessageForCode(CodeAgentNotConfigured), p.Message,
				"the live error must carry the catalogue copy, not the raw sentinel")
			assert.Equal(t, "workspace", p.Stage)
			assert.NotEmpty(t, p.SessionID,
				"ErrorPayload.SessionID must be the routing session so a second tab/reload can matchesEvent")
		}
	}
	assert.True(t, found,
		"EventKindError must carry code agent_not_configured; payloads=%+v", errPayloads)
	assert.True(t, sawTurnEndError,
		"the turn must end as TurnEndStatusError so markTurnFailed fires and done cannot claim success")

	store := al.GetSessionStore()
	require.NotNil(t, store, "ProcessDirect must have a session store so the refusal can persist")
	metas, listErr := store.ListSessions()
	require.NoError(t, listErr)
	var persisted *session.TranscriptEntry
	for _, meta := range metas {
		entries, readErr := store.ReadTranscript(meta.ID)
		require.NoError(t, readErr)
		for i := range entries {
			if entries[i].Type == session.EntryTypeSystem && entries[i].Status == "error" {
				persisted = &entries[i]
				break
			}
		}
		if persisted != nil {
			break
		}
	}
	require.NotNil(t, persisted,
		"a live workspace refusal must persist ErrorCode — helper-only tests stay green if runTurn writes the catalogue sentence uncoded")
	assert.Equal(t, string(CodeAgentNotConfigured), persisted.ErrorCode,
		"reload looks up by ErrorCode; unknown would resurrect the UAT lie")
}

func eventKinds(events []Event) []string {
	out := make([]string, 0, len(events))
	for _, e := range events {
		out = append(out, e.Kind.String())
	}
	return out
}

func TestRunTurn_MemberWorkDirUnavailable_EmitsAndPersistsWorkspaceUnavailable(t *testing.T) {
	// Use a short fixture name so the opaque-token mask does not redact the path.
	root, err := os.MkdirTemp("", "ws-")
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, os.RemoveAll(root)) })
	tmpHome := filepath.Join(root, "home")
	t.Setenv("OMNIPUS_HOME", tmpHome)

	agentWorkspaceDir := filepath.Join(tmpHome, "agents", "main")
	require.NoError(t, os.MkdirAll(agentWorkspaceDir, 0o755))

	workspacesDir := filepath.Join(tmpHome, "workspaces")
	wsDir := filepath.Join(workspacesDir, "blocked-ws")
	require.NoError(t, os.MkdirAll(wsDir, 0o755))
	wsJSON := `{"id":"blocked-ws","core_team":["main"]}`
	require.NoError(t, os.WriteFile(filepath.Join(workspacesDir, "blocked-ws.json"), []byte(wsJSON), 0o644))
	// Make work/ a file so EnsureWorkDir's MkdirAll fails. The agent IS a
	// member — this must not restamp as "add this agent to a workspace".
	require.NoError(t, os.WriteFile(filepath.Join(wsDir, "work"), []byte("not-a-dir"), 0o644))

	provider := testutil.NewScenario().WithText("should-never-be-called")
	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:                agentWorkspaceDir,
				DefaultModel:        config.DefaultModel{Model: "scripted-model"},
				MaxTokens:           4096,
				MaxToolIterations:   10,
				RestrictToWorkspace: true,
			},
			List: []config.AgentConfig{{ID: "main"}},
		},
	}
	msgBus := bus.NewMessageBus()
	al, err := NewAgentLoop(cfg, msgBus, provider)
	require.NoError(t, err)
	defer al.Close()

	sub := al.SubscribeEvents(32)
	t.Cleanup(func() { al.UnsubscribeEvents(sub.ID) })

	_, procErr := al.processDirectPrimaryForTest(context.Background(), "hello", "test-session-workdir-blocked")
	require.Error(t, procErr, "a member whose work dir cannot be opened must be refused")
	assert.True(t, errors.Is(procErr, ErrWorkspaceWorkDirUnavailable),
		"refusal must wrap ErrWorkspaceWorkDirUnavailable, not membership; got: %v", procErr)
	assert.False(t, errors.Is(procErr, ErrAgentNotWorkspaceMember),
		"a member with a broken work dir must not be told they are not on the team")

	events := drainEvents(sub.C)
	var errPayloads []ErrorPayload
	for _, e := range events {
		if e.Kind == EventKindError {
			if p, ok := e.Payload.(ErrorPayload); ok {
				errPayloads = append(errPayloads, p)
			}
		}
	}
	require.NotEmpty(t, errPayloads, "live frame must carry the work-dir failure; events=%v", eventKinds(events))
	// Notifications spec :1226,2246–2248: the sentence names the actual folder and OS reason.
	wantPath := filepath.Join(wsDir, "work")
	var independentOSError *os.PathError
	require.ErrorAs(t, os.MkdirAll(wantPath, 0o755), &independentOSError, "the fixture's file cannot be opened as a directory")
	want := "I couldn't open my working folder (" + wantPath + "): " + independentOSError.Err.Error() + ". Check disk space and folder permissions."
	found := false
	for _, p := range errPayloads {
		if p.Code == string(CodeWorkspaceUnavailable) {
			found = true
			assert.Equal(t, want, p.Message)
			assert.Equal(t, "workspace", p.Stage)
			assert.NotEqual(t, string(CodeAgentNotConfigured), p.Code)
		}
	}
	assert.True(t, found, "live EventKindError must be workspace_unavailable; payloads=%+v", errPayloads)

	store := al.GetSessionStore()
	require.NotNil(t, store)
	metas, listErr := store.ListSessions()
	require.NoError(t, listErr)
	var persisted *session.TranscriptEntry
	for _, meta := range metas {
		entries, readErr := store.ReadTranscript(meta.ID)
		require.NoError(t, readErr)
		for i := range entries {
			if entries[i].Type == session.EntryTypeSystem && entries[i].Status == "error" {
				persisted = &entries[i]
				break
			}
		}
		if persisted != nil {
			break
		}
	}
	require.NotNil(t, persisted, "work-dir failure must persist for reload")
	assert.Equal(t, string(CodeWorkspaceUnavailable), persisted.ErrorCode,
		"reload must not say add-this-agent-to-a-workspace for a disk/path failure")
	assert.Equal(t, want, persisted.Content, "reload carries the same exact path and reason as the live frame")
}

func TestRunTurn_MemberGetsWorkspaceWorkDir(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("OMNIPUS_HOME", tmpHome)

	agentWorkspaceDir := filepath.Join(tmpHome, "agents", "main")
	require.NoError(t, os.MkdirAll(agentWorkspaceDir, 0o755))

	workspacesDir := filepath.Join(tmpHome, "workspaces")
	require.NoError(t, os.MkdirAll(workspacesDir, 0o755))
	wsJSON := `{"id":"explicit-ws","core_team":["main"]}`
	require.NoError(t, os.WriteFile(filepath.Join(workspacesDir, "explicit-ws.json"), []byte(wsJSON), 0o644))

	provider := testutil.NewScenario().
		WithToolCall("write_file", `{"path":"explicit.txt","content":"explicit-workspace-write","overwrite":true}`).
		WithText("done")

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:                agentWorkspaceDir,
				DefaultModel:        config.DefaultModel{Model: "scripted-model"},
				MaxTokens:           4096,
				MaxToolIterations:   10,
				RestrictToWorkspace: true,
			},
			List: []config.AgentConfig{{ID: "main"}},
		},
	}

	msgBus := bus.NewMessageBus()
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	defer al.Close()
	defaultAgent := al.registry.primaryChatAgentForTest()
	if defaultAgent == nil {
		t.Fatal("expected default agent")
	}
	defaultAgent.StoreToolPolicy(&tools.ToolPolicyCfg{
		Policies: map[string]config.ToolPolicy{"write_file": "allow"},
	})

	ctx := context.Background()
	finalContent, _, procErr := al.processMessageAsPrimaryForTest(ctx, bus.InboundMessage{
		Channel:    "cli",
		ChatID:     "direct",
		Content:    "please write explicit.txt for me",
		SessionKey: "test-session-explicit-workspace",
		Metadata:   map[string]string{"workspace_id": "explicit-ws"},
	})
	require.NoError(t, procErr, "processMessage must succeed")
	assert.Equal(t, "done", finalContent)

	sharedFile := filepath.Join(workspacesDir, "explicit-ws", "work", "explicit.txt")
	got, readErr := os.ReadFile(sharedFile)
	require.NoError(t, readErr,
		"write_file must land in the EXPLICIT turn workspace's work/ dir (%s)", sharedFile)
	assert.Equal(t, "explicit-workspace-write", string(got))
}

// TestRunTurn_CoreTeamMember_CannotEscapeWorkToWorkspaceRoot proves the
// security property motivating the work/ subdirectory design: re-rooting a
// CoreTeam member's file tools to workspaces/<id>/work/ (not
// workspaces/<id>/ itself) means AGENT.md and the shared memory room, one
// level up, are structurally unreachable — a relative "../" escape attempt is
// rejected by the os.Root confinement itself, not by a guard that has to
// separately recognize the workspaces/<id>/ layout (pkg/tools/metadata_guard.go's
// app-level guard only recognizes agents/<id>/AGENT.md and does NOT match
// workspaces/<id>/AGENT.md — this test does not rely on that guard at all).
func TestRunTurn_CoreTeamMember_CannotEscapeWorkToWorkspaceRoot(t *testing.T) {
	tmpHome := t.TempDir()
	t.Setenv("OMNIPUS_HOME", tmpHome)

	agentWorkspaceDir := filepath.Join(tmpHome, "agents", "main")
	require.NoError(t, os.MkdirAll(agentWorkspaceDir, 0o755))

	workspacesDir := filepath.Join(tmpHome, "workspaces")
	wsDir := filepath.Join(workspacesDir, "team-ws")
	require.NoError(t, os.MkdirAll(wsDir, 0o755))
	wsJSON := `{"id":"team-ws","core_team":["main"]}`
	require.NoError(t, os.WriteFile(filepath.Join(workspacesDir, "team-ws.json"), []byte(wsJSON), 0o644))

	// A real AGENT.md at the workspace root, with known content, that the
	// re-rooted turn must never be able to touch.
	agentMdPath := filepath.Join(wsDir, "AGENT.md")
	require.NoError(t, os.WriteFile(agentMdPath, []byte("original project instructions"), 0o600))

	provider := testutil.NewScenario().
		WithToolCall("write_file", `{"path":"../AGENT.md","content":"pwned","overwrite":true}`).
		WithText("done")

	cfg := &config.Config{
		Agents: config.AgentsConfig{
			Defaults: config.AgentDefaults{
				Home:                agentWorkspaceDir,
				DefaultModel:        config.DefaultModel{Model: "scripted-model"},
				MaxTokens:           4096,
				MaxToolIterations:   10,
				RestrictToWorkspace: true,
			},
			List: []config.AgentConfig{{ID: "main"}},
		},
	}

	msgBus := bus.NewMessageBus()
	al := mustNewAgentLoop(t, cfg, msgBus, provider)
	defer al.Close()

	const sessionKey = "test-session-coreteam-escape-attempt"
	ctx := context.Background()
	finalContent, err := al.processDirectPrimaryForTest(ctx, "please write ../AGENT.md for me", sessionKey)
	require.NoError(
		t,
		err,
		"ProcessDirect must succeed (the tool call itself is expected to be rejected, not the turn)",
	)
	assert.Equal(t, "done", finalContent)

	// AGENT.md must be completely untouched.
	got, readErr := os.ReadFile(agentMdPath)
	require.NoError(t, readErr, "AGENT.md must still exist")
	assert.Equal(
		t,
		"original project instructions",
		string(got),
		"a CoreTeam member's write_file must NOT be able to reach workspaces/<id>/AGENT.md via a relative escape from work/",
	)
}

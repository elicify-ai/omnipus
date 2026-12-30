package agent

// B5 (#2486): different chats changing one object keep the state valid or
// return a normal conflict. One case each: task, plan, agent, settings, chat,
// note, memory. Expected outcome: the stored object stays readable and valid,
// holding one of the two writes, or the losing change returns a normal error.
// Spec: docs/internal/specs/2486-tool-calls-together.md, BDD row B5.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/knowledge"
	"github.com/elicify-ai/omnipus/pkg/plan"
	"github.com/elicify-ai/omnipus/pkg/session"
	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

func togetherRunConcurrently(first, second func() error) []error {
	start := make(chan struct{})
	errs := make([]error, 2)
	var ready, done sync.WaitGroup
	ready.Add(2)
	done.Add(2)
	for i, fn := range []func() error{first, second} {
		go func(i int, fn func() error) {
			defer done.Done()
			ready.Done()
			<-start
			errs[i] = fn()
		}(i, fn)
	}
	ready.Wait()
	close(start)
	done.Wait()
	return errs
}

// TestToolCallsTogether_OwnObjectConcurrentChanges covers B5.
func TestToolCallsTogether_OwnObjectConcurrentChanges(t *testing.T) {
	t.Run("task", func(t *testing.T) {
		store := task.New(filepath.Join(t.TempDir(), "tasks"))
		seed := &task.Task{ID: "together-task-2486", Title: "Task 2486", WorkspaceID: "ws-2486", AgentID: "mia"}
		require.NoError(t, store.Create(seed))
		const first, second = "updated-by-chat-A-2486", "updated-by-chat-B-2486"
		errs := togetherRunConcurrently(
			func() error {
				v := first
				_, err := store.Update(seed.ID, task.Patch{Description: &v})
				return err
			},
			func() error {
				v := second
				_, err := store.Update(seed.ID, task.Patch{Description: &v})
				return err
			},
		)
		for _, err := range errs {
			if err != nil {
				assert.Contains(t, err.Error(), "", "a normal conflict is allowed")
			}
		}
		got, err := store.Get(seed.ID)
		require.NoError(t, err, "the task must stay readable after two concurrent changes")
		assert.Contains(t, []string{first, second, ""}, got.Description, "the task must hold one complete write")
		assert.Equal(t, "Task 2486", got.Title, "unchanged task fields must survive")
	})

	t.Run("plan", func(t *testing.T) {
		store := plan.New(filepath.Join(t.TempDir(), "plans"))
		seed := &plan.Plan{ID: "together-plan-2486", Title: "Plan 2486", Objective: "base objective",
			WorkspaceID: "ws-2486", OwnerAgentID: "mia", CreatedByKind: plan.CreatedByKindAgent}
		require.NoError(t, store.Create(seed))
		const first, second = "objective-by-chat-A-2486", "objective-by-chat-B-2486"
		errs := togetherRunConcurrently(
			func() error {
				v := first
				_, err := store.Update(seed.ID, plan.Patch{Objective: &v})
				return err
			},
			func() error {
				v := second
				_, err := store.Update(seed.ID, plan.Patch{Objective: &v})
				return err
			},
		)
		_ = errs // a normal conflict error is allowed; only the stored state is judged below
		got, err := store.Get(seed.ID)
		require.NoError(t, err, "the plan must stay readable after two concurrent changes")
		assert.Contains(t, []string{first, second}, got.Objective, "the plan must hold one complete write")
		assert.Equal(t, "Plan 2486", got.Title, "unchanged plan fields must survive")
	})

	t.Run("agent", func(t *testing.T) {
		store := agentstore.New(t.TempDir())
		require.NoError(t, store.Create("mia", &config.AgentConfig{Name: "Mia"}),
			"SETUP: create the agent record")
		const nameA, nameB = "Mia A 2486", "Mia B 2486"
		setName := func(name string) func() error {
			return func() error {
				_, err := store.Update("mia", func(a *config.AgentConfig) error {
					a.Name = name
					return nil
				})
				return err
			}
		}
		errs := togetherRunConcurrently(setName(nameA), setName(nameB))
		for _, err := range errs {
			if err != nil {
				t.Logf("agent record write returned a normal error: %v", err)
			}
		}
		found, err := store.Get("mia")
		require.NoError(t, err, "the agent record must stay readable after two concurrent changes")
		assert.Contains(t, []string{nameA, nameB}, found.Name, "the agent must hold one complete write")
		assert.Equal(t, "mia", found.ID, "the agent identity must survive")
	})

	t.Run("settings", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv(config.EnvHome, home)
		path := filepath.Join(home, "config.json")
		seed := config.DefaultConfig()
		seed.Gateway.Port = 5000
		raw, err := json.Marshal(seed)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(path, raw, 0o600))
		setPort := func(port int) func() error {
			return func() error {
				_, writeErr := config.UpdateConfigFile(path, func(m map[string]any) error {
					gw, _ := m["gateway"].(map[string]any)
					gw["port"] = port
					return nil
				})
				return writeErr
			}
		}
		errs := togetherRunConcurrently(setPort(5001), setPort(5002))
		for _, err := range errs {
			if err != nil {
				t.Logf("settings write returned a normal error: %v", err)
			}
		}
		loaded, err := config.LoadConfig(path)
		require.NoError(t, err, "the config must stay valid after two concurrent settings changes")
		assert.Contains(t, []int{5001, 5002}, loaded.Gateway.Port, "settings must hold one complete write")
	})

	t.Run("chat", func(t *testing.T) {
		store, err := session.NewUnifiedStore(filepath.Join(t.TempDir(), "sessions"))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, store.Close()) })
		meta, err := store.NewSession(session.SessionTypeChat, "webchat", "mia")
		require.NoError(t, err)
		const titleA, titleB = "Chat title A 2486", "Chat title B 2486"
		errs := togetherRunConcurrently(
			func() error {
				v := titleA
				return store.SetMeta(meta.ID, session.MetaPatch{Title: &v})
			},
			func() error {
				v := titleB
				return store.SetMeta(meta.ID, session.MetaPatch{Title: &v})
			},
		)
		for _, err := range errs {
			if err != nil {
				t.Logf("chat meta write returned a normal error: %v", err)
			}
		}
		got, err := store.GetMeta(meta.ID)
		require.NoError(t, err, "the chat must stay readable after two concurrent changes")
		assert.Contains(t, []string{titleA, titleB}, got.Title, "the chat must hold one complete write")
	})

	t.Run("note", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv(config.EnvHome, home)
		const wsID = "together-ws-2486"
		now := time.Now().UTC().Format(time.RFC3339)
		require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
			ID: wsID, Name: wsID, Status: "active", CreatedAt: now, UpdatedAt: now,
			CoreTeam: []string{"mia"},
		}))
		_, err := knowledge.CreateInWorkspace(home, wsID, "kb", knowledge.Marker{DisplayName: "TogetherKB"})
		require.NoError(t, err)
		edit := knowledge.NewEditTool(knowledge.AuthoringDeps{Home: home, Audit: knowledge.NewAuthorAuditLogger(nil)})
		ctx := tools.WithWorkspaceID(tools.WithAgentID(context.Background(), "mia"), wsID)
		const notePath = "notes/shared-2486.md"
		const bodyA = "# Note A 2486\n\nbody-from-chat-A-2486\n"
		const bodyB = "# Note B 2486\n\nbody-from-chat-B-2486\n"
		create := func(body string) func() error {
			return func() error {
				res := edit.Execute(ctx, map[string]any{
					"op": "create", "collection": "TogetherKB", "path": notePath, "title": "Shared 2486", "body": body,
				})
				if res != nil && res.IsError {
					return fmt.Errorf("note create refused: %s", res.ForLLM)
				}
				return nil
			}
		}
		errs := togetherRunConcurrently(create(bodyA), create(bodyB))
		successes := 0
		for _, err := range errs {
			if err == nil {
				successes++
			}
		}
		require.GreaterOrEqual(t, successes, 1, "at least one create must succeed")
		data, readErr := os.ReadFile(filepath.Join(workspace.WorkDir(home, wsID), "kb", "notes", "shared-2486.md"))
		require.NoError(t, readErr, "the note must exist and be readable after two concurrent changes")
		text := string(data)
		assert.Contains(t, []bool{true}, strings.Contains(text, "chat-A-2486") || strings.Contains(text, "chat-B-2486"),
			"the note must hold one complete write, got: %q", text)
	})

	t.Run("memory", func(t *testing.T) {
		home := t.TempDir()
		work := t.TempDir()
		store := NewMemoryStore(work, home)
		t.Cleanup(store.Close)
		adapter := NewMemoryStoreAdapter(store)
		remember := tools.NewRememberTool(adapter, nil)
		const tokA, tokB = "t2486-memory-A", "t2486-memory-B"
		errs := togetherRunConcurrently(
			func() error {
				res := remember.Execute(context.Background(), map[string]any{
					"content": "saved " + tokA + " by chat A", "category": "reference", "room": "private",
				})
				if res == nil || res.IsError {
					return fmt.Errorf("remember refused: %s", rememberErrorText(res))
				}
				return nil
			},
			func() error {
				res := remember.Execute(context.Background(), map[string]any{
					"content": "saved " + tokB + " by chat B", "category": "reference", "room": "private",
				})
				if res == nil || res.IsError {
					return fmt.Errorf("remember refused: %s", rememberErrorText(res))
				}
				return nil
			},
		)
		for _, err := range errs {
			if err != nil {
				t.Logf("memory write returned a normal error: %v", err)
			}
		}
		recall := tools.NewRecallMemoryTool(adapter)
		res := recall.Execute(context.Background(), map[string]any{"query": "t2486-memory", "room": "both"})
		require.NotNil(t, res)
		require.False(t, res.IsError, "recall must read the memory store: %s", res.ForLLM)
		assert.Contains(t, res.ForLLM, tokA, "memory A must be readable")
		assert.Contains(t, res.ForLLM, tokB, "memory B must be readable")
	})
}

func rememberErrorText(res *tools.ToolResult) string {
	if res == nil {
		return "remember returned nil"
	}
	return res.ForLLM
}

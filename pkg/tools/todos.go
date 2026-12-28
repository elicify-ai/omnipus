package tools

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/task"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// SetTodosTool is the agent-facing scratchpad tool: a task-ID-opaque checklist
// for the goal the agent is currently working on. It uses full-replace semantics
// (no item IDs) and creates a board-visible tracking card on first use per goal.
//
// The agent never sees a task_id — this is a facade. The internal card is found
// or created by (agentID, goal-title) matching. Only tasks with Scratchpad==true
// are managed by this facade; real create_task cards are never touched.
type SetTodosTool struct {
	BaseTool
	store *task.Store
	home  string
}

// NewSetTodosTool constructs a SetTodosTool. store may be nil for metadata-only
// catalog instances (GeneralBuiltinMetadata). home is needed for workspace
// resolution; SetHome must be called before Execute when home is empty.
func NewSetTodosTool(store *task.Store) *SetTodosTool {
	return &SetTodosTool{store: store}
}

// SetHome configures the OMNIPUS_HOME path so that set_todos can resolve the
// default workspace ID when no workspace is bound to the turn context.
func (t *SetTodosTool) SetHome(home string) {
	t.home = home
}

func (t *SetTodosTool) Name() string           { return "set_todos" }
func (t *SetTodosTool) Scope() ToolScope       { return ScopeCore }
func (t *SetTodosTool) Category() ToolCategory { return CategoryTasks }

func (t *SetTodosTool) Description() string {
	return "Use set_todos only when the request needs several steps or tool actions. Create the checklist " +
		"before you start that work: give every item its required `active_form` (a present-participle phrase), " +
		"mark the current item `in_progress` and the later items `pending`, and update the list as items " +
		"finish, marking a finished item `completed`. A direct answer (a greeting, a question, a one-step " +
		"reply) needs no checklist: answer it directly. Never call set_todos just to close a list right " +
		"before your final reply; an item left `in_progress` at the end of the turn is fine. Pass `outcome` " +
		"and the FULL `todos` list on every call; each call replaces the list, with no item IDs. Reuse the " +
		"exact same `outcome` for the same unit of work. You have one active checklist in this session: " +
		"changing `outcome` closes the previous checklist card as done and starts a new one. Your checklist " +
		"is shown on the board and re-shown to you each turn. An `active_form` is required for every item: " +
		"a short present-participle phrase such as \"Drafting the Q4 summary\", at most 500 characters, shown " +
		"as the chat's working-on line while that item is `in_progress`. Use create_task with dependencies " +
		"for a durable multi-wave plan, while tracking your own current work here."
}

func (t *SetTodosTool) Parameters() map[string]any {
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"outcome": map[string]any{
				"type":        "string",
				"description": "The title of the unit of work these todos serve",
			},
			"todos": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"text": map[string]any{
							"type":        "string",
							"description": "Checklist item text (1-500 chars)",
						},
						"active_form": map[string]any{
							"type":      "string",
							"maxLength": 500,
						},
						"status": map[string]any{
							"type":        "string",
							"enum":        []string{"pending", "in_progress", "completed"},
							"description": "Status of this item",
						},
					},
					"required": []string{"text", "active_form"},
				},
				"description": "Full todo list (replace-semantics). Empty array clears the list.",
			},
		},
		"required": []string{"outcome", "todos"},
	}
}

func (t *SetTodosTool) Execute(ctx context.Context, args map[string]any) *ToolResult {
	if t.store == nil {
		return ErrorResult("set_todos: no task store configured")
	}

	sessionID := ToolTranscriptSessionID(ctx)
	if sessionID != "" {
		unlock := lockScratchpadWrites(t.store, sessionID)
		defer unlock()
		// Check after taking the same lock as the close. A graceful Stop
		// claims the turn before sweeping, without canceling this context yet.
		// If Stop races a writer already past this check, its sweep sees the write.
		canceled, _ := ctx.Value(scratchpadTurnCanceledKey{}).(func() bool)
		if ctx.Err() != nil || (canceled != nil && canceled()) {
			return ErrorResult("The checklist update was interrupted.")
		}
	}

	goal, ok := args["outcome"].(string)
	if !ok || goal == "" {
		return ErrorResult("outcome is required")
	}

	agentID := ToolAgentID(ctx)
	if agentID == "" {
		return ErrorResult("could not resolve acting agent")
	}

	// Parse the todos array from the raw args (arrives as []any of map[string]any).
	rawTodos, _ := args["todos"].([]any)
	todos, parseErr := parseTodosArg(rawTodos)
	if parseErr != nil {
		return ErrorResult(parseErr.Error())
	}

	// Resolve workspace ID for creating a new tracking card if needed.
	wsID, wsErr := t.resolveWorkspaceID(ctx)
	if wsErr != nil {
		return ErrorResult(fmt.Sprintf("could not resolve workspace: %v", wsErr))
	}

	// Find this agent's current active SCRATCHPAD task whose Title == goal.
	existing, findErr := t.findActiveGoalTask(agentID, goal, sessionID)
	if findErr != nil {
		return ErrorResult(fmt.Sprintf("set_todos: list tasks: %v", findErr))
	}

	var updated *task.Task
	if existing != nil {
		// Replace the checklist on the existing scratchpad card.
		var err error
		updated, err = t.store.SetTodos(existing.ID, todos)
		if err != nil {
			return ErrorResult(fmt.Sprintf("set_todos: update todos: %v", err))
		}
	} else {
		// No matching scratchpad card: archive any OTHER active scratchpad cards
		// for this agent (different goal) so only one active scratchpad card exists
		// per agent at a time (board-pollution guard). Real create_task cards
		// (Scratchpad==false) are never touched. Session-scoped calls archive
		// only their own session's cards — a concurrent session's open
		// checklist is not "prior work" to close.
		if archErr := archiveScratchpadCards(t.store, agentID, goal, sessionID); archErr != nil {
			slog.Warn("set_todos: could not close all prior checklist cards; continuing with the new checklist",
				"agent_id", agentID, "session_id", sessionID)
			// Non-fatal: proceed to create the new card even if archival partially fails.
		}

		// Atomic create: build the card with Scratchpad==true AND Todos set inline
		// in one store.Create call. This eliminates the partial-failure orphan window
		// that would occur with a separate SetTodos second write.
		card := &task.Task{
			Title:           goal,
			Prompt:          goal,
			Action:          task.ActionLLM,
			AgentID:         agentID,
			CreatedBy:       agentID,
			WorkspaceID:     wsID,
			Status:          task.StatusInProgress,
			Priority:        3,
			Scratchpad:      true,
			OriginSessionID: sessionID,
			Todos:           todos,
		}
		// CreateByAgent, not Create: a scratchpad card is created BY this agent
		// FOR this agent, so it carries FR-037 provenance
		// (Task.CreatedByAgentID) in the agent-id namespace — CreatedBy above
		// is the mixed-namespace display field and cannot serve as an
		// ownership predicate. agentID is guaranteed non-empty by the
		// "could not resolve acting agent" guard at the top of Execute.
		if err := t.store.CreateByAgent(card, agentID); err != nil {
			return ErrorResult(fmt.Sprintf("set_todos: create goal task: %v", err))
		}
		updated = card
	}

	return NewToolResult(renderChecklist(updated.Title, updated.Todos))
}

// findActiveGoalTask returns the most-recent active SCRATCHPAD task for agentID
// whose Title matches goal, or nil when no such task exists. Real create_task
// cards (Scratchpad==false) are intentionally excluded — this prevents the hijack
// bug where set_todos could overwrite a user task's checklist if the titles match.
//
// sessionID scopes the match to cards created by set_todos calls from that same
// transcript session (Task.OriginSessionID): with it set, another session's card
// for the identical goal title is NOT found — the caller creates its own card.
// An empty sessionID keeps the pre-scoping agent-wide match (legacy cards carry
// an empty OriginSessionID and only match an unscoped caller).
func (t *SetTodosTool) findActiveGoalTask(agentID, goal, sessionID string) (*task.Task, error) {
	tasks, err := t.store.List(task.Filter{AgentID: agentID})
	if err != nil {
		return nil, err
	}
	var found *task.Task
	for i := range tasks {
		tk := &tasks[i]
		if !tk.Scratchpad {
			continue
		}
		if tk.Title != goal {
			continue
		}
		if task.IsTerminal(tk.Status) {
			continue
		}
		if sessionID != "" && tk.OriginSessionID != sessionID {
			continue
		}
		// List is sorted priority ASC then created_at ASC; last match is
		// most-recently-created among equal-priority active scratchpad cards.
		found = tk
	}
	return found, nil
}

type scratchpadTurnCanceledKey struct{}

// WithScratchpadTurnCanceled carries the calling turn's live cancellation
// check to set_todos. A graceful Stop can claim a turn before ctx is canceled.
func WithScratchpadTurnCanceled(ctx context.Context, canceled func() bool) context.Context {
	return context.WithValue(ctx, scratchpadTurnCanceledKey{}, canceled)
}

// scratchpadWrites serializes a chat's checklist updates and close. Each
// entry lives only while an operation holds or waits for the chat lock.
var scratchpadWrites = struct {
	sync.Mutex
	byChat map[scratchpadChat]*scratchpadWriteGroup
}{byChat: make(map[scratchpadChat]*scratchpadWriteGroup)}

type scratchpadChat struct{ dir, sessionID string }

type scratchpadWriteGroup struct {
	mu   sync.Mutex
	refs int // guarded by scratchpadWrites, not mu
}

func lockScratchpadWrites(store *task.Store, sessionID string) func() {
	key := scratchpadChat{dir: store.Dir(), sessionID: sessionID}
	scratchpadWrites.Lock()
	group := scratchpadWrites.byChat[key]
	if group == nil {
		group = &scratchpadWriteGroup{}
		scratchpadWrites.byChat[key] = group
	}
	group.refs++
	scratchpadWrites.Unlock()
	group.mu.Lock()
	return func() {
		group.mu.Unlock()
		scratchpadWrites.Lock()
		defer scratchpadWrites.Unlock()
		group.refs--
		if group.refs == 0 {
			delete(scratchpadWrites.byChat, key)
		}
	}
}

// CloseSessionScratchpads closes every agent's open checklist for this chat.
// A blank session ID must never match legacy, unscoped cards.
func CloseSessionScratchpads(store *task.Store, sessionID string) error {
	if store == nil || sessionID == "" {
		return nil
	}
	unlock := lockScratchpadWrites(store, sessionID)
	defer unlock()
	return archiveScratchpadCards(store, "", "", sessionID)
}

// archiveScratchpadCards is the single writer for a finished scratchpad. Goal
// switches preserve the new title and affect only the acting agent. A chat
// close instead matches its exact session across all agents and workspaces.
func archiveScratchpadCards(store *task.Store, agentID, keepTitle, sessionID string) error {
	tasks, err := store.List(task.Filter{AgentID: agentID})
	if err != nil {
		return fmt.Errorf("list tasks: %w", err)
	}
	done := task.StatusDone
	var errs []error
	for i := range tasks {
		tk := &tasks[i]
		if !tk.Scratchpad || task.IsTerminal(tk.Status) {
			continue
		}
		if (keepTitle != "" && tk.Title == keepTitle) || (sessionID != "" && tk.OriginSessionID != sessionID) {
			continue
		}
		if _, err := store.Update(tk.ID, task.Patch{Status: &done}); err != nil {
			errs = append(errs, fmt.Errorf("archive task %q: %w", tk.ID, err))
		}
	}
	return errors.Join(errs...)
}

// resolveWorkspaceID returns the workspace ID from the turn context or the
// disk default, mirroring TaskCreateTool.resolveWorkspaceID.
func (t *SetTodosTool) resolveWorkspaceID(ctx context.Context) (string, error) {
	if ws := ToolWorkspaceID(ctx); ws != "" {
		if t.home == "" || workspace.Exists(t.home, ws) {
			return ws, nil
		}
	}
	if t.home != "" {
		id, err := workspace.ResolveDefaultID(t.home)
		if err != nil {
			return "", fmt.Errorf("could not resolve default workspace: %w", err)
		}
		return id, nil
	}
	return "", fmt.Errorf("no active workspace bound and no default workspace resolver configured")
}

// parseTodosArg converts the raw []any slice from LLM args into []task.Todo.
// Each element must be a map with "text" (string, non-empty) and optional
// "status" (one of pending/in_progress/completed; default "pending"), and
// "active_form" (required on every item — founder decision 2026-10-24,
// #1406; non-empty after the Q10=A normalization, up to 500 characters).
// A missing or unusable active_form is rejected here, before any store
// write, as an ordinary recoverable tool error the model can retry
// (issue #1444).
func parseTodosArg(raw []any) ([]task.Todo, error) {
	todos := make([]task.Todo, 0, len(raw))
	for i, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("todos[%d]: expected an object, got %T", i, item)
		}
		text, _ := m["text"].(string)
		if text == "" {
			return nil, fmt.Errorf("todos[%d]: text must not be empty", i)
		}
		activeForm := ""
		if value, exists := m["active_form"]; exists {
			activeFormRaw, ok := value.(string)
			if !ok {
				return nil, fmt.Errorf("todos[%d]: active_form must be a string", i)
			}
			activeForm = task.NormalizeTodoActiveForm(activeFormRaw)
		}
		if activeForm == "" {
			return nil, fmt.Errorf(
				"todos[%d]: active_form is required — give a present-participle phrase such as \"Drafting the Q4 summary\"",
				i,
			)
		}
		if len([]rune(activeForm)) > 500 {
			return nil, fmt.Errorf("todos[%d]: active_form must be 500 characters or fewer", i)
		}
		statusRaw, _ := m["status"].(string)
		if statusRaw == "" {
			statusRaw = string(task.TodoPending)
		}
		st := task.TodoStatus(statusRaw)
		if !task.IsValidTodoStatus(st) {
			return nil, fmt.Errorf(
				"todos[%d]: invalid status %q (must be pending, in_progress, or completed)",
				i,
				statusRaw,
			)
		}
		todos = append(todos, task.Todo{Text: text, Status: st, ActiveForm: activeForm})
	}
	return todos, nil
}

// renderChecklist formats the updated checklist for the agent's read-on-write
// response. The task_id is intentionally omitted (facade).
func renderChecklist(goal string, todos []task.Todo) string {
	var sb strings.Builder
	sb.WriteString("Outcome: ")
	sb.WriteString(goal)
	sb.WriteByte('\n')
	for _, td := range todos {
		sb.WriteString("- [")
		sb.WriteString(string(td.Status))
		sb.WriteString("] ")
		sb.WriteString(td.ScratchpadText())
		sb.WriteByte('\n')
	}
	if len(todos) == 0 {
		sb.WriteString("(checklist cleared)\n")
	}
	return sb.String()
}

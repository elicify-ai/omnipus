// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"sync"
)

// A task chat (and a scheduled run's chat) is a task-origin steered session.
// Reviving it with a person's instruction (/stop-redirect, or a resume that
// carries a message) records the instruction in the chat
// (steering.go::appendSteeredInstruction) and dispatches the session again.
// Unlike every other steered session, a task-origin session is not rebuilt
// from its newest transcript entry (steer_launcher.go::reconstructSteeredTurn):
// dispatch hands it to the task run (task_executor.go::dispatchLaunchedTask),
// whose first turn used to send the whole task text again
// (task_run_loop.go::executeTaskRun, buildPrompt). The instruction then never
// reached the model as the person's latest message, and the agent carried on
// with the task (#2043 HO-3).
//
// The revive therefore hands the instruction to that dispatch here, keyed by
// the session and the generation it dispatches, and the task run's first turn
// sends it instead of the task text. The model history of the task's turns
// already holds the task text from the run the person stopped. The hand-over
// is held in memory only: after a restart the revived run starts with the
// task text, as before.

type revivedTaskInstructionKey struct {
	te         *TaskExecutor
	sessionID  string
	generation int
}

var revivedTaskInstructions sync.Map // revivedTaskInstructionKey -> string

// holdRevivedInstruction records instruction for the dispatch of sessionID at
// generation. A later hold for the same dispatch replaces it.
func (te *TaskExecutor) holdRevivedInstruction(sessionID string, generation int, instruction string) {
	if te == nil || sessionID == "" || instruction == "" {
		return
	}
	revivedTaskInstructions.Store(revivedTaskInstructionKey{te: te, sessionID: sessionID, generation: generation}, instruction)
}

// dropRevivedInstruction forgets a hold whose dispatch did not happen.
func (te *TaskExecutor) dropRevivedInstruction(sessionID string, generation int) {
	if te == nil {
		return
	}
	revivedTaskInstructions.Delete(revivedTaskInstructionKey{te: te, sessionID: sessionID, generation: generation})
}

// takeRevivedInstruction returns and forgets the instruction held for the
// dispatch of sessionID at generation; "" when none is held.
func (te *TaskExecutor) takeRevivedInstruction(sessionID string, generation int) string {
	if te == nil {
		return ""
	}
	v, ok := revivedTaskInstructions.LoadAndDelete(revivedTaskInstructionKey{te: te, sessionID: sessionID, generation: generation})
	if !ok {
		return ""
	}
	instruction, _ := v.(string)
	return instruction
}

type revivedTaskInstructionContextKey struct{}

// withRevivedTaskInstruction carries the instruction into the task run's
// goroutine context; an empty instruction leaves ctx unchanged.
func withRevivedTaskInstruction(ctx context.Context, instruction string) context.Context {
	if instruction == "" {
		return ctx
	}
	return context.WithValue(ctx, revivedTaskInstructionContextKey{}, instruction)
}

// revivedTaskInstructionFrom is the instruction the run's first turn must
// send instead of the task text; "" for an ordinary run.
func revivedTaskInstructionFrom(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	instruction, _ := ctx.Value(revivedTaskInstructionContextKey{}).(string)
	return instruction
}

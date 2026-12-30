// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/elicify-ai/omnipus/pkg/secretrequest"
	"github.com/elicify-ai/omnipus/pkg/session"
)

type secretStopIntentContextKey struct{}
type secretStopIntentObserver func(string) error

// withSecretStopIntent adds a request-scoped side effect to the existing Stop
// traversal, including already-landed and late-child visits. The old lifecycle
// note cannot establish the cause of THIS request. A genuine restart interruption
// (or its finisher) therefore omits the observer explicitly instead of inferring
// intent from the target record. No registry lock is taken under a record lock.
//
// firstStop marks a first Stop of one chat (not Stop all, not the continuation
// of an accepted control): it leaves the secret cards of another task's run
// alone, see stopSecretCards. The mark travels with ctx to every cancel of
// this Stop.
func (al *AgentLoop) withSecretStopIntent(ctx context.Context, cause session.StopCause, firstStop bool) context.Context {
	ctx = context.WithValue(ctx, firstStopContextKey{}, firstStop)
	if cause == session.StopCauseRestart {
		return context.WithValue(ctx, secretStopIntentContextKey{}, secretStopIntentObserver(nil))
	}
	return context.WithValue(ctx, secretStopIntentContextKey{}, secretStopIntentObserver(func(sessionID string) error {
		return al.persistSecretStopIntent(sessionID, firstStop)
	}))
}

type firstStopContextKey struct{}

// isFirstStop reports whether ctx belongs to a first Stop. A cancel that does
// not come from a Stop of a chat has no mark and counts as not a first Stop.
func isFirstStop(ctx context.Context) bool {
	first, _ := ctx.Value(firstStopContextKey{}).(bool)
	return first
}

func (al *AgentLoop) persistSecretStopIntent(sessionID string, firstStop bool) error {
	al.secretRequests.mu.Lock()
	registry := al.secretRequests.registry
	al.secretRequests.mu.Unlock()
	if registry == nil {
		return nil
	}
	return al.stopSecretCards(registry, sessionID, firstStop)
}

// stopSecretCards ends the secret cards of a stopped session: its own, and those
// that stand in it as their chat. In a first Stop the cards of another task's
// run are left alone, as its sign-in card is (stopSignInCards): the person can
// still answer. Stop all ends them, and so does a Stop of the task's own run.
//
// When the stopped session is itself a task's run, the cards of the helpers
// inside that run end with it. They stand in another chat, so the registry
// does not find them by their root.
func (al *AgentLoop) stopSecretCards(registry *secretrequest.Registry, sessionID string, firstStop bool) error {
	var leave []string
	if firstStop {
		for _, owner := range registry.OwnersInChat(sessionID) {
			if al.inOtherTaskRun(owner, sessionID) {
				leave = append(leave, owner)
			}
		}
	}
	err := registry.StopLeaving(sessionID, leave)
	for _, helper := range al.helpersOfRun(registry.CardOwners(), sessionID) {
		err = errors.Join(err, registry.Stop(helper))
	}
	return err
}

// helpersOfRun returns those of sessions that are helpers inside the task run
// whose own chat is runChat. A session whose chain of parents cannot be read
// is left out: the answer to its card is then decided by the stop marks.
func (al *AgentLoop) helpersOfRun(sessions []string, runChat string) []string {
	var helpers []string
	for _, id := range sessions {
		if id == runChat {
			continue
		}
		if _, chat, err := al.taskRunChatOfSession(id); err == nil && chat == runChat {
			helpers = append(helpers, id)
		}
	}
	return helpers
}

func observeSecretStopIntent(ctx context.Context, sessionID string) error {
	observer, _ := ctx.Value(secretStopIntentContextKey{}).(secretStopIntentObserver)
	if observer == nil {
		return nil
	}
	if err := observer(sessionID); err != nil {
		return fmt.Errorf("secret continuation Stop veto could not be saved: %w", err)
	}
	return nil
}

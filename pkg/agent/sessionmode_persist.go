// sessionmode_persist.go: #1604 Q2 (CA ruling 241, founder decision
// 10 Dec 2026) — a chat's per-chat Auto-approve OFF survives a restart.
//
// Only OFF is kept, as session.SessionMeta.AutoApproveOff in the chat's own
// meta.json, so it goes with the chat folder on delete. A per-chat ON stays
// session-only (SessionModeStore); setting ON or clearing removes a stored
// OFF. At loop construction every stored OFF is put back into the
// SessionModeStore, so after a restart the chat is OFF with no other call.
// Delegate inheritance (SessionModeStore.InheritFrom, "off wins") is unchanged.
package agent

import (
	"errors"
	"fmt"
	"os"
	"sync"

	"github.com/elicify-ai/omnipus/pkg/logger"
	"github.com/elicify-ai/omnipus/pkg/session"
)

// sessionAutoApproveMu makes each per-chat Auto-approve change one step: a
// set (disk write, then memory) and the session-end cleanup (read the stored
// OFF, then keep or clear memory) never interleave, so an idle close cannot
// clear an OFF saved between its read and its clear (#1604 Q2, S-1; also two
// overlapping toggles, S-2). Taken before any session-store lock, never while
// holding one.
var sessionAutoApproveMu sync.Mutex

// listStoredAutoApproveOff lists the chats whose meta.json keeps an OFF. A
// package variable only so a test can make the boot restore fail (B16);
// production always uses the store's own listing.
var listStoredAutoApproveOff = func(store *session.UnifiedStore) ([]*session.UnifiedMeta, error) {
	return store.ListSessionsFiltered(func(m *session.UnifiedMeta) bool {
		return m.AutoApproveOff
	})
}

// SetSessionAutoApprove sets sessionID's per-chat Auto-approve modifier and
// keeps the stored OFF in step with it: nil clears the modifier, &true sets
// ON (session-only) and removes any stored OFF, &false sets OFF and writes it
// to the chat's meta.json.
//
// The disk write happens first; on any failure the in-memory store is left
// unchanged and the error is returned, so the store never claims an OFF that
// was not kept, and never drops an OFF that is still on disk.
func (al *AgentLoop) SetSessionAutoApprove(sessionID string, autoApprove *bool) error {
	if al == nil {
		return errors.New("set per-chat auto-approve: no agent loop")
	}
	if sessionID == "" {
		return errors.New("set per-chat auto-approve: empty session id")
	}
	sessionAutoApproveMu.Lock()
	defer sessionAutoApproveMu.Unlock()
	store := al.sharedSessionStore
	if autoApprove != nil && !*autoApprove {
		if store == nil {
			return fmt.Errorf("set per-chat auto-approve OFF for %s: no session store to keep it in", sessionID)
		}
		off := true
		if err := store.SetMeta(sessionID, session.MetaPatch{AutoApproveOff: &off}); err != nil {
			return fmt.Errorf("set per-chat auto-approve OFF for %s: %w", sessionID, err)
		}
		al.sessionModes.Set(sessionID, false)
		return nil
	}
	if err := al.removeStoredAutoApproveOff(sessionID); err != nil {
		return err
	}
	if autoApprove == nil {
		al.sessionModes.ClearSession(sessionID)
	} else {
		al.sessionModes.Set(sessionID, true)
	}
	return nil
}

// removeStoredAutoApproveOff deletes a stored OFF from sessionID's meta.json.
// It writes only when an OFF is actually stored, so ON or clear on a chat
// that never was OFF does not touch its file. A chat with no meta.json has
// nothing stored and is not an error.
func (al *AgentLoop) removeStoredAutoApproveOff(sessionID string) error {
	store := al.sharedSessionStore
	if store == nil {
		return nil
	}
	meta, err := store.GetMeta(sessionID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("set per-chat auto-approve for %s: read stored OFF: %w", sessionID, err)
	}
	if !meta.AutoApproveOff {
		return nil
	}
	keep := false
	if err := store.SetMeta(sessionID, session.MetaPatch{AutoApproveOff: &keep}); err != nil {
		return fmt.Errorf("set per-chat auto-approve for %s: remove stored OFF: %w", sessionID, err)
	}
	return nil
}

// restorePersistedAutoApproveOff puts every chat's stored OFF back into the
// SessionModeStore. Called once at loop construction, after the shared
// session store and the SessionModeStore exist.
func (al *AgentLoop) restorePersistedAutoApproveOff() error {
	if al.sharedSessionStore == nil {
		return nil
	}
	offs, err := listStoredAutoApproveOff(al.sharedSessionStore)
	if err != nil {
		return fmt.Errorf("restore per-chat auto-approve OFF: %w", err)
	}
	for _, m := range offs {
		al.sessionModes.Set(m.ID, false)
	}
	return nil
}

// endSessionAutoApprove is CloseSession's per-chat Auto-approve cleanup (an
// idle close, a delegate ending, the boot recap). A session-only value (ON,
// or an OFF that is not stored) ends with the session as before; a stored OFF
// stays in force, so a chat closed for being idle is not quietly loosened to
// the global default while its meta.json still says OFF. When the stored
// value cannot be read the in-memory value is left as it was (never
// loosened) and the failure is logged, since CloseSession has no caller to
// return an error to.
func (al *AgentLoop) endSessionAutoApprove(sessionID string) {
	sessionAutoApproveMu.Lock()
	defer sessionAutoApproveMu.Unlock()
	if al.sharedSessionStore != nil && sessionID != "" {
		meta, err := al.sharedSessionStore.GetMeta(sessionID)
		switch {
		case err == nil && meta.AutoApproveOff:
			al.sessionModes.Set(sessionID, false)
			return
		case err != nil && !errors.Is(err, os.ErrNotExist):
			logger.ErrorCF("agent", "per-chat auto-approve: stored OFF unreadable at session end; in-memory value kept",
				map[string]any{"session_id": sessionID, "error": err.Error()})
			return
		}
	}
	al.sessionModes.ClearSession(sessionID)
}

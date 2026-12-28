// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package credentials

import (
	"sort"
	"strconv"
	"strings"
)

// KindWebsiteLogin is the recipient kind of a website login: a password one
// agent may type on one website in one workspace. The recipient's
// WorkspaceID and AgentID say whose login it is, Site and Label which one.
const KindWebsiteLogin = "website_login"

// currentWebsiteLogin reports whether ref is the newest version ever stored
// of its login. The highest version ever issued counts, not the highest one
// still stored, so deleting the newest version never brings back an older one.
func currentWebsiteLogin(sf *storeFile, ref string, secret CardSecret) bool {
	base := strings.TrimSuffix(ref, ".v"+strconv.Itoa(secret.Version))
	return sf.CardHighWater[base] == secret.Version
}

// CurrentWebsiteLogins lists the website logins agentID may use in
// workspaceID, sorted by reference: only the current version of each, never a
// replaced one. It never decrypts a password.
func (s *Store) CurrentWebsiteLogins(workspaceID, agentID string) ([]CardInventoryEntry, error) {
	inventory, err := s.CardInventory()
	if err != nil {
		return nil, err
	}
	var logins []CardInventoryEntry
	for _, entry := range inventory {
		to := entry.Secret.Recipient
		if to.Kind == KindWebsiteLogin && entry.Selected && to.WorkspaceID == workspaceID && to.AgentID == agentID {
			logins = append(logins, entry)
		}
	}
	return logins, nil
}

// RemoveWebsiteLogins deletes every stored version of the website logins of an
// agent, of a workspace, or of both, in one write. An empty argument stands
// for "any"; both empty deletes nothing. It returns the deleted references.
func (s *Store) RemoveWebsiteLogins(workspaceID, agentID string) ([]string, error) {
	if workspaceID == "" && agentID == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key == nil {
		return nil, ErrStoreLocked
	}
	var removed []string
	err := s.transact(func(sf *storeFile) error {
		removed = nil
		for ref, secret := range sf.CardSecrets {
			to := secret.Recipient
			if to.Kind != KindWebsiteLogin ||
				(workspaceID != "" && to.WorkspaceID != workspaceID) || (agentID != "" && to.AgentID != agentID) {
				continue
			}
			delete(sf.Credentials, ref)
			delete(sf.CardSecrets, ref)
			removed = append(removed, ref)
		}
		if len(removed) == 0 {
			return nil
		}
		return s.saveFileNoLock(sf)
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(removed)
	return removed, nil
}

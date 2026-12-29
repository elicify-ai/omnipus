// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agentstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/entity"
)

// RemoveMCPServers is the one way MCP servers leave an install: the agents'
// assignments and own permission entries for names go together with the
// save that takes the servers out of the config.json at configPath. When
// the save fails, every agent record is put back and its error is returned:
// nothing was removed. A save that did take the servers out of config.json
// but still reports an error (a failed refresh of the running config, for
// example) keeps the removal and returns that error.
//
// save writes config.json and drops the global permission entries itself
// (config.StripMCPServerPolicyKeys). Names that are not stored are left to
// save, which answers for them. The agent records are written before save
// runs, so no record lock is ever taken inside the config.json lock. The
// returned ids are the agents whose record was changed, also with an error
// from a committed save; the caller reloads them.
func RemoveMCPServers(home, configPath string, names []string, save func() error) ([]string, error) {
	stored, err := config.StoredMCPServerNames(configPath)
	if err != nil {
		return nil, err
	}
	var removing, staying []string
	for _, name := range stored {
		if slices.Contains(names, name) {
			removing = append(removing, name)
		} else {
			staying = append(staying, name)
		}
	}
	var committedErr error
	commit := func() error {
		saveErr := save()
		if saveErr == nil || len(removing) == 0 {
			return saveErr
		}
		left, readErr := config.StoredMCPServerNames(configPath)
		if readErr != nil {
			return errors.Join(saveErr, readErr)
		}
		if slices.ContainsFunc(removing, func(name string) bool { return slices.Contains(left, name) }) {
			return saveErr
		}
		committedErr = saveErr
		return nil
	}
	store := New(home)
	var agents []string
	for _, name := range removing {
		next := commit
		commit = func() error {
			changed, removeErr := store.RemoveConnector(name, staying, next)
			agents = append(agents, changed...)
			return removeErr
		}
	}
	if err := commit(); err != nil {
		return nil, err
	}
	slices.Sort(agents)
	return slices.Compact(agents), committedErr
}

// UnreadableRecordsError refuses a removal: the agent records IDs cannot be
// read and may hold an assignment of Server. Nothing was removed.
type UnreadableRecordsError struct {
	Server string
	IDs    []string
}

func (e *UnreadableRecordsError) Error() string {
	return fmt.Sprintf("agentstore: remove connector %q: nothing was removed, because these agent records cannot be read: %s",
		e.Server, strings.Join(e.IDs, ", "))
}

// strippedConnector is what RemoveConnector took out of one agent record.
type strippedConnector struct {
	id            string
	before, after []byte
	bindings      []config.AgentMCPServerBinding
	policies      map[string]config.ToolPolicy
	// handedOver are the entries other servers got instead of policies.
	handedOver map[string]config.ToolPolicy
}

// RemoveConnector takes the assignment of server and the permission entries
// that name only server out of every agent record, then runs commit. others
// are the servers that stay configured. When a record cannot be read or
// written, or commit fails, the records already written are put back and
// the error is returned. changed lists the agents whose record was written.
func (s *Store) RemoveConnector(server string, others []string, commit func() error) (changed []string, err error) {
	agents, unreadable, err := s.List()
	if err != nil {
		return nil, err
	}
	if len(unreadable) > 0 {
		return nil, &UnreadableRecordsError{Server: server, IDs: unreadable}
	}
	var stripped []strippedConnector
	for i := range agents {
		cut := strippedConnector{id: agents[i].ID}
		written, stripErr := s.UpdateRaw(cut.id, func(stored []byte) ([]byte, error) {
			return cut.strip(stored, server, others)
		})
		if written {
			stripped = append(stripped, cut)
			changed = append(changed, cut.id)
		}
		if stripErr != nil && !errors.Is(stripErr, entity.ErrNotFound) {
			return nil, s.restoreConnector(stripped, stripErr)
		}
	}
	if err := commit(); err != nil {
		return nil, s.restoreConnector(stripped, err)
	}
	return changed, nil
}

// strip returns the record without server, or nil when it holds nothing of
// it, and remembers what it took out.
func (c *strippedConnector) strip(stored []byte, server string, others []string) ([]byte, error) {
	rec, err := decodeRecord(c.id, stored)
	if err != nil {
		return nil, err
	}
	if rec.Tools == nil {
		return nil, nil
	}
	var kept []config.AgentMCPServerBinding
	for _, binding := range rec.Tools.MCP.Servers {
		if binding.ID == server {
			c.bindings = append(c.bindings, binding)
		} else {
			kept = append(kept, binding)
		}
	}
	own := maps.Clone(rec.Tools.Builtin.Policies)
	c.policies = config.DropMCPServerPolicies(rec.Tools.Builtin.Policies, server, others)
	c.handedOver = maps.Clone(rec.Tools.Builtin.Policies)
	maps.DeleteFunc(c.handedOver, func(key string, _ config.ToolPolicy) bool { _, had := own[key]; return had })
	if len(c.bindings) == 0 && len(c.policies) == 0 {
		return nil, nil
	}
	rec.Tools.MCP.Servers = kept
	stampUpdatedAt(rec)
	c.before = bytes.Clone(stored)
	c.after, err = json.MarshalIndent(rec, "", "  ")
	return c.after, err
}

// restore returns the record as it was before strip. A record someone
// changed since keeps that change, gets back what strip took out and loses
// what strip handed over.
func (c *strippedConnector) restore(stored []byte) ([]byte, error) {
	if bytes.Equal(stored, c.after) {
		return c.before, nil
	}
	rec, err := decodeRecord(c.id, stored)
	if err != nil {
		return nil, err
	}
	if rec.Tools == nil {
		rec.Tools = &config.AgentToolsCfg{}
	}
	for _, binding := range c.bindings {
		if !slices.ContainsFunc(rec.Tools.MCP.Servers, func(b config.AgentMCPServerBinding) bool { return b.ID == binding.ID }) {
			rec.Tools.MCP.Servers = append(rec.Tools.MCP.Servers, binding)
		}
	}
	for key, policy := range c.handedOver {
		if rec.Tools.Builtin.Policies[key] == policy {
			delete(rec.Tools.Builtin.Policies, key)
		}
	}
	for key, policy := range c.policies {
		if _, set := rec.Tools.Builtin.Policies[key]; set {
			continue
		}
		if rec.Tools.Builtin.Policies == nil {
			rec.Tools.Builtin.Policies = map[string]config.ToolPolicy{}
		}
		rec.Tools.Builtin.Policies[key] = policy
	}
	stampUpdatedAt(rec)
	return json.MarshalIndent(rec, "", "  ")
}

// restoreConnector puts every stripped record back after cause and returns
// cause, joined with the records that could not be put back. A record that
// is gone by now needs nothing.
func (s *Store) restoreConnector(stripped []strippedConnector, cause error) error {
	errs := []error{cause}
	for _, cut := range stripped {
		if _, err := s.UpdateRaw(cut.id, cut.restore); err != nil && !errors.Is(err, entity.ErrNotFound) {
			errs = append(errs, fmt.Errorf("agentstore: the assignment taken out of %q could not be put back: %w", cut.id, err))
		}
	}
	if len(errs) == 1 {
		return cause
	}
	return errors.Join(errs...)
}

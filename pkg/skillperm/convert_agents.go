// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// Package skillperm holds the Skills & Tools pieces that need both the
// config and the skill shelves: the C-19 conversion of agent records (step
// A), the skill inventory, and the C-2 skill-map self-heal (step C). The
// config.json conversion (step B) is config.ConvertConfigJSON, run by
// config.UpdateConfigFile. Nothing records the upgrade (founder rule
// 2026-11-28): each file converts itself, decided only by the old-shape
// values it holds.
package skillperm

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/elicify-ai/omnipus/pkg/agentstore"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/logger"
)

func init() {
	agentstore.RegisterRecordConverter(convertStoredRecord)
}

// ConvertAgentRecords is C-19 step A: every agent record that holds a
// per-agent Skill value is converted in one write of that record, through
// store.UpdateRaw (which applies the conversion inside the record's lock).
// It runs before the first config load and before any turn. A record that
// cannot be written is logged at Error naming the file and retried at the
// next start; a malformed one is left untouched with a Warn; the others
// carry on. converted names the records written.
func ConvertAgentRecords(home string, store *agentstore.Store) (converted []string, err error) {
	ids, err := agentRecordIDs(home)
	if err != nil {
		return nil, err
	}
	var errs []error
	for _, id := range ids {
		written, uerr := store.UpdateRaw(id, func(c []byte) ([]byte, error) { return c, nil })
		if uerr != nil {
			logger.ErrorCF(logComponent, "skill permissions: agent record "+recordFile(id)+" could not be written; its old values still apply and the next start tries again",
				map[string]any{"agent": id, "error": uerr.Error()})
			errs = append(errs, uerr)
			continue
		}
		if written {
			converted = append(converted, id)
		}
	}
	return converted, errors.Join(errs...)
}

func recordFile(id string) string {
	return filepath.Join("entities", "agents", id+".json")
}

// convertStoredRecord is the converter every agent-record writer applies
// (agentstore.RegisterRecordConverter). It returns raw unchanged when the
// record holds no per-agent Skill value, when its mounts' skill list is
// incomplete (Error naming the file and the cause), or when it is malformed
// (Warn naming the file).
func convertStoredRecord(home, id string, raw []byte) []byte {
	if !bytes.Contains(raw, []byte(`"Skill"`)) {
		return raw
	}
	var projects []string
	complete, cause := true, ""
	if config.AgentRecordNeedsSkillList(raw) {
		projects, complete, cause = agentProjectSkills(home, id)
	}
	out, changed, err := config.ConvertAgentRecordJSON(raw, projects, complete)
	var malformed *config.AgentRecordMalformedError
	switch {
	case errors.Is(err, config.ErrAgentRecordDeferred):
		logger.ErrorCF(logComponent, "Skill permissions in "+recordFile(id)+" keep their old form because "+cause+
			"; they apply as before until every skill can be listed.", map[string]any{"agent": id})
		return raw
	case errors.As(err, &malformed):
		logger.WarnCF(logComponent, "skill permissions: agent record "+recordFile(id)+" is left as it is: "+malformed.Cause,
			map[string]any{"agent": id})
		return raw
	case err != nil:
		logger.ErrorCF(logComponent, fmt.Sprintf("skill permissions: agent record %s could not be converted", recordFile(id)),
			map[string]any{"agent": id, "error": err.Error()})
		return raw
	}
	if !changed {
		return raw
	}
	return out
}

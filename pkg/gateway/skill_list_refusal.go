// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package gateway

import (
	"errors"
	"net/http"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/config"
)

// skillsNotListableCode is the ErrorResponse code of a save refused because
// the skill list is incomplete (Skills & Tools C-19, founder answer Q-UPG1 A).
const skillsNotListableCode = "skills_not_listable"

// writeSkillListRefusal answers a save refused with
// *config.SkillListIncompleteError as 409 skills_not_listable with
// details.reason and details.workspace_id, and reports whether it did. It
// is checked before the generic error mapping, so this refusal is never a
// 500.
func writeSkillListRefusal(w http.ResponseWriter, err error) bool {
	var incomplete *config.SkillListIncompleteError
	if !errors.As(err, &incomplete) {
		return false
	}
	code := skillsNotListableCode
	details := map[string]any{"reason": incomplete.Reason}
	if incomplete.WorkspaceID != "" {
		details["workspace_id"] = incomplete.WorkspaceID
	}
	writeJSON(w, http.StatusConflict, gen.ErrorResponse{Error: incomplete.Error(), Code: &code, Details: &details})
	return true
}

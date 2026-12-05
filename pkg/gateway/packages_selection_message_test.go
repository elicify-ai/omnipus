// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// packages_selection_message_test.go: the text of an export_selection_invalid
// refusal (epic #1094 landing 1). The selection is no longer "1 to 50
// agents": it may hold up to 500 agents and items of other kinds, so the
// message says only that the selection cannot be exported and what to do,
// followed by the engine's own reason. A no_roots refusal is not reachable
// through a route yet (the review is the agents-only interface stub), so the
// test uses the refusal that is: an empty agents selection on the review route.

package gateway

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPackageSelectionInvalidMessage(t *testing.T) {
	api := packageAPI(t)
	got := callPackagePlanCreate(t, api, `{"scope":"agents","agent_ids":[]}`)
	er := requirePackageStatus(t, got, http.StatusBadRequest, "export_selection_invalid")
	const prefix = "this selection cannot be exported; change what is chosen and try again. Reason: "
	require.True(t, strings.HasPrefix(er.Error, prefix), "message %q must start with %q", er.Error, prefix)
	require.Greater(t, len(er.Error), len(prefix), "the engine's reason follows the message")
	require.NotContains(t, er.Error, "1 to 50", "the selection is not limited to 1 to 50 agents")
}

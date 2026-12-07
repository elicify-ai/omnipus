// Omnipus — System Agent Tool Tests
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package systools_test

// #2051 CodeQL clean-up, spec row CP-1 (create-path condition of the Chief
// Architect ruling 2026-12-04 06:31Z, "validateEntityID refuses control
// characters; every create path for a chosen id refuses the same characters"):
// the add_mcp_server agent tool is the one create path that still accepts a
// control-bearing server name (validateID in deps.go lets it through), so
// mcpAddToolExecute.validateInput must refuse it with an INVALID_INPUT error
// result whose message starts "invalid server name:", and nothing may be
// written to config.json. Expected values come from spec section 1 row CP-1,
// not from running the code.

import (
	"context"
	"os"
	"strings"
	"testing"

	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
	"github.com/stretchr/testify/require"
)

func TestCodeQL2051_McpAddToolRefusesControlCharacterName(t *testing.T) {
	for name, server := range map[string]string{
		"line_break": "srv\nx",
		"tab":        "srv\tx",
		"del":        "srv\x7fx",
		"c1_nel_85":  "srv\u0085x",
	} {
		t.Run(name, func(t *testing.T) {
			deps, _ := newTestDepsWithCredStore(t)
			configPath := deps.ConfigPath
			before, err := os.ReadFile(configPath)
			require.NoError(t, err, "fixture: read the fixture config.json")

			add := systools.NewMCPAddTool(deps)
			res := add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{
				"name":    server,
				"command": "npx",
			}))

			require.True(t, res.IsError,
				"CA 2026-12-04 06:31Z (#2051): a control-bearing server name must be refused, got a success result")
			payload := parseToolJSON(t, res.ForLLM)
			errObj, ok := payload["error"].(map[string]any)
			require.True(t, ok, "the refusal must carry the standard error object: %s", res.ForLLM)
			require.Equal(t, "INVALID_INPUT", errObj["code"],
				"the refusal must be INVALID_INPUT, got %v", errObj["code"])
			message, _ := errObj["message"].(string)
			require.True(t, strings.HasPrefix(message, "invalid server name:"),
				"the refusal message must start \"invalid server name:\", got %q", message)

			after, err := os.ReadFile(configPath)
			require.NoError(t, err, "fixture: read the fixture config.json back")
			require.Equal(t, before, after,
				"nothing may be written to config.json for a refused server name")
		})
	}
}

// TestCodeQL2051_McpAddToolOrdinaryNameStillAdmitted is the pass row of the
// same create-path condition: an ordinary name with dots, underscores and
// digits keeps working, so the refusal cannot regress into a blanket refusal.
func TestCodeQL2051_McpAddToolOrdinaryNameStillAdmitted(t *testing.T) {
	deps, _ := newTestDepsWithCredStore(t)
	add := systools.NewMCPAddTool(deps)
	res := add.Execute(context.Background(), systools.WithCurrentRevisionForTest(add, map[string]any{
		"name":    "my-server_1.v2",
		"command": "npx",
	}))
	require.False(t, res.IsError, "an ordinary server name must still be admitted: %s", res.ForLLM)
}

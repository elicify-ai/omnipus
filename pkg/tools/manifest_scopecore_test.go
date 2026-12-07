// Omnipus — manifest classification + builder tests (ScopeCore tools)
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools_test

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/tools"

	systools "github.com/elicify-ai/omnipus/pkg/sysagent/tools"
)

// TestVisibility_ScopeCoreGetWorkspaceIsUpfront covers a tool the general
// catalog test cannot reach: get_workspace is a ScopeCore sysagent tool,
// registered through the sysagent layer and absent from
// GeneralBuiltinMetadata(). It lives in the external `tools_test` package
// because pkg/sysagent/tools already imports pkg/tools, so an internal
// `package tools` test importing it back would be an import cycle.
//
// Under Dataset D7 row 18 get_workspace is one of the 36 tools that start at
// the full level, so its definition is sent every turn and its description
// must stay callable.
func TestVisibility_ScopeCoreGetWorkspaceIsUpfront(t *testing.T) {
	const name = "get_workspace"
	// Dataset D7 row 18: get_workspace is one of the 36 tools that start Full.
	if got := (tools.ToolSurface{}).TierOf(name); got != tools.ManifestFull {
		t.Fatalf("TierOf(%q) on a fresh-install surface = %v, want ManifestFull under ADR-090", name, got)
	}

	wsTool := systools.NewWorkspaceGetTool(&systools.Deps{})
	if wsTool.Name() != name {
		t.Fatalf("systools.NewWorkspaceGetTool().Name() = %q, want %q", wsTool.Name(), name)
	}

	if wsTool.Description() == "" {
		t.Fatal("upfront get_workspace must retain a callable description")
	}
}

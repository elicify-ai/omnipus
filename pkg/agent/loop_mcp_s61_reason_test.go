// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package agent

import (
	"context"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/bus"
	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/credentials"
)

// TestReconcileMCP_MissingCredentialReferenceReportsExactS61Reason derives its
// oracle from skills-tools-redesign-spec.md Scenario S-61 and the task's fixed
// sentence: "server <name>: missing secret reference <KEY>". It drives real
// reconciliation/status, not credentialRefConnectErr in isolation, so a revert
// of either the env or header call site is observable. Only the credential-store
// boundary is replaced. No provider turn or successful network connection runs.
func TestReconcileMCP_MissingCredentialReferenceReportsExactS61Reason(t *testing.T) {
	cases := []struct {
		name       string
		server     string
		ref        string
		headerRefs map[string]string
		envRefs    map[string]string
		wantReason string
	}{
		{
			name:       "S-61 missing header reference",
			server:     "context7",
			ref:        "CONTEXT7_KEY",
			headerRefs: map[string]string{"Authorization": "CONTEXT7_KEY"},
			wantReason: "server context7: missing secret reference CONTEXT7_KEY",
		},
		{
			name:       "missing environment reference",
			server:     "context7",
			ref:        "CONTEXT7_KEY",
			envRefs:    map[string]string{"TOKEN": "CONTEXT7_KEY"},
			wantReason: "server context7: missing secret reference CONTEXT7_KEY",
		},
		{
			name:       "reason names the actual service and reference",
			server:     "research-service",
			ref:        "RESEARCH_API_KEY",
			headerRefs: map[string]string{"Authorization": "RESEARCH_API_KEY"},
			wantReason: "server research-service: missing secret reference RESEARCH_API_KEY",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := minimalTestConfig(t)
			cfg.Tools.MCP.Enabled = true
			cfg.Tools.MCP.Servers = map[string]config.MCPServerConfig{
				tc.server: {
					Enabled:    true,
					Type:       "http",
					URL:        "http://127.0.0.1:1/mcp",
					HeaderRefs: tc.headerRefs,
					EnvRefs:    tc.envRefs,
				},
			}
			msgBus := bus.NewMessageBus()
			t.Cleanup(func() { msgBus.Close() })
			al := mustNewAgentLoop(t, cfg, msgBus, &mockProvider{})
			t.Cleanup(func() { al.Close() })

			resolved := false
			al.mcp.setCredentialResolver(func(ref string) (string, error) {
				resolved = true
				if ref != tc.ref {
					t.Errorf("credential lookup = %q, want the configured reference %q", ref, tc.ref)
				}
				return "", &credentials.NotFoundError{Name: ref}
			})

			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			if err := al.ReconcileMCP(ctx); err != nil {
				t.Fatalf("a missing per-service reference must be recorded, not returned as a systemic reconcile error: %v", err)
			}
			if !resolved {
				t.Fatal("the configured credential reference was never looked up; the missing-reference prerequisite was not exercised")
			}

			status, toolCount, reason := al.MCPServerStatus(tc.server)
			if status != "error" {
				t.Errorf("service status = %q, want error for the missing credential reference", status)
			}
			if toolCount != 0 {
				t.Errorf("service tool count = %d, want 0 because the credential prerequisite failed", toolCount)
			}
			if reason != tc.wantReason {
				t.Errorf("S-61 status reason = %q, want exactly %q", reason, tc.wantReason)
			}
		})
	}
}

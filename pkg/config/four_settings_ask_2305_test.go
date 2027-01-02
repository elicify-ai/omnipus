package config

import "testing"

// #2305 part one §7: a fresh installation has Ask for create_agent,
// update_agent, update_workspace and set_config; an installation with a
// saved Allow keeps it (existing installations keep what they have saved).
func TestP12305FourSettingsShipAskAndSavedAllowStays(t *testing.T) {
	four := []string{"create_agent", "update_agent", "update_workspace", "set_config"}
	known := make(map[string]struct{}, len(four))
	for _, name := range four {
		known[name] = struct{}{}
	}

	fresh := DefaultConfig()
	for _, name := range four {
		t.Run("fresh_"+name, func(t *testing.T) {
			got, ok := fresh.Sandbox.ToolPolicies[name]
			if !ok {
				t.Fatalf("fresh ceiling has no %s entry", name)
			}
			if got != "ask" {
				t.Fatalf("fresh %s ceiling = %q, want ask (#2305 §7)", name, got)
			}
		})
	}

	// An installation saved before the change has no entry yet: Reconcile
	// adds the shipped default, Ask.
	old := DefaultConfig()
	for _, name := range four {
		delete(old.Sandbox.ToolPolicies, name)
	}
	ReconcileToolPolicyCeiling(old, known)
	for _, name := range four {
		t.Run("reconciled_"+name, func(t *testing.T) {
			if got := old.Sandbox.ToolPolicies[name]; got != "ask" {
				t.Fatalf("reconciled missing %s = %q, want ask (#2305 §7)", name, got)
			}
		})
	}

	// An installation with a saved Allow keeps it: nothing changes automatically.
	saved := DefaultConfig()
	for _, name := range four {
		saved.Sandbox.ToolPolicies[name] = "allow"
	}
	ReconcileToolPolicyCeiling(saved, known)
	for _, name := range four {
		t.Run("saved_allow_"+name, func(t *testing.T) {
			if got := saved.Sandbox.ToolPolicies[name]; got != "allow" {
				t.Fatalf("saved allow for %s rewritten to %q; operator values must survive (#2305 §7)", name, got)
			}
		})
	}
}

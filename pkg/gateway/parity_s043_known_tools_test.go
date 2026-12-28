// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

// Browser parity spec #2306, FR-043 / S-043.2:
// the S-043.2 reconcile test passes its own knownTools fixture, so it cannot
// notice a gap in the program's REAL coverage universe. This test checks that
// real list: pkg/gateway/gateway_sandbox.go::buildKnownBuiltinToolNames — the
// exact set the boot-time ReconcileToolPolicyCeiling runs over — must carry
// the two new names, or an existing installation would never self-heal the
// "ask"/"allow" entries for them onto its saved ceiling.
package gateway

import (
	"testing"
)

func TestParity_S043_2_KnownBuiltinToolNamesCarryTheTwoNewNames(t *testing.T) {
	known := buildKnownBuiltinToolNames()
	if len(known) == 0 {
		t.Fatal("buildKnownBuiltinToolNames() returned an empty set — the coverage universe is broken, so this check would pass vacuously")
	}
	for _, name := range []string{"browser_login", "browser_steps"} {
		if _, ok := known[name]; !ok {
			t.Errorf("buildKnownBuiltinToolNames() lacks %q; the boot-time reconcile can never add its S-043.2 entry (login \"ask\", steps \"allow\") to an existing installation's saved ceiling", name)
		}
	}
}

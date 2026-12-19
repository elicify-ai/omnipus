// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// zz_canary_laneC_fspolicy_test.go — the lane C RED canary for pkg/fspolicy
// (order 24's RED job). Armed only with OMNIPUS_LANE_C_CANARY=1; unarmed it
// skips so the committed file stays inert in CI. REMOVE at GREEN together
// with its gateway and vitest siblings.
package fspolicy_test

import (
	"os"
	"testing"
)

func TestZZCanaryLaneCFspolicy(t *testing.T) {
	if os.Getenv("OMNIPUS_LANE_C_CANARY") != "1" {
		t.Skip("lane C RED canary: armed only with OMNIPUS_LANE_C_CANARY=1")
	}
	t.Fatal("CANARY: intentional failure — proves this RED job executed the new lane C tests")
}

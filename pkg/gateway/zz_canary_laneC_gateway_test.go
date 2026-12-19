// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// zz_canary_laneC_gateway_test.go — the lane C RED canary for pkg/gateway
// (brief order: every RED job runs with a package-unique canary that must go
// red in the same job, proving the job actually executed the new tests and
// that a green run would have been observable as green).
//
// Armed only with OMNIPUS_LANE_C_CANARY=1. Unarmed it skips, so the
// committed file stays inert in CI and in the implementer's GREEN runs.
// REMOVE this file at GREEN together with its fspolicy and vitest siblings.
package gateway

import (
	"os"
	"testing"
)

func TestZZCanaryLaneCGateway(t *testing.T) {
	if os.Getenv("OMNIPUS_LANE_C_CANARY") != "1" {
		t.Skip("lane C RED canary: armed only with OMNIPUS_LANE_C_CANARY=1")
	}
	t.Fatal("CANARY: intentional failure — proves this RED job executed the new lane C tests")
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// testmain_2229_test.go — TestMain for the pkg/app/internal/gateway test
// binary, added with issue #2229's guard row so StartTestGateway can boot the
// full gateway stack: RegisterGatewayRunner installs pkg/gateway.RunContext
// into pkg/agent/testutil (the indirection avoids an import cycle — testutil
// must not import pkg/gateway). Same minimal pattern as
// pkg/app/internal/run/realgateway_integration_test.go; this package had no
// TestMain before, so exactly one is allowed.
package gateway

import (
	"os"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/agent/testutil"
	"github.com/elicify-ai/omnipus/pkg/gateway"
)

func TestMain(m *testing.M) {
	testutil.RegisterGatewayRunner(gateway.RunContext)
	os.Exit(m.Run())
}

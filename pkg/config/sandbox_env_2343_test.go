package config

// Environment-variable row the #2338/#2343 proof needs: OMNIPUS_SANDBOX_MODE
// decides the sandbox mode on load, as today (precedence row; must survive
// both changes unchanged). The var is bound to Sandbox.Mode by the env tag
// (pkg/config/sandbox.go) and applied by caarlos0/env in freshInstallConfig
// (pkg/config/config.go) — the true fresh-install path per that function's
// doc comment. GREEN today in both directions; if #2338 ever changes how the
// Docker default is derived, this row pins that the operator's env var still
// decides.

import (
	"testing"
)

func TestSandboxEnvDecidesMode_FreshInstall(t *testing.T) {
	t.Setenv("OMNIPUS_SANDBOX_MODE", "permissive")
	cfg, err := freshInstallConfig()
	if err != nil {
		t.Fatalf("freshInstallConfig with OMNIPUS_SANDBOX_MODE=permissive returned an error: %v", err)
	}
	if cfg.Sandbox.Mode != "permissive" {
		t.Fatalf("OMNIPUS_SANDBOX_MODE=permissive must decide the mode on a fresh install; got %q", cfg.Sandbox.Mode)
	}

	t.Setenv("OMNIPUS_SANDBOX_MODE", "enforce")
	cfg, err = freshInstallConfig()
	if err != nil {
		t.Fatalf("freshInstallConfig with OMNIPUS_SANDBOX_MODE=enforce returned an error: %v", err)
	}
	if cfg.Sandbox.Mode != "enforce" {
		t.Fatalf("OMNIPUS_SANDBOX_MODE=enforce must decide the mode on a fresh install; got %q", cfg.Sandbox.Mode)
	}
}

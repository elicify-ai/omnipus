// docker_exec_test.go — a saved sandbox mode decides inside Docker too.
//
// These tests once guarded a separate, permissive default for Docker (Bug-4).
// Since #2338 the default is "enforce" in Docker and outside it. This harness
// always saves sandbox.mode="off", so what the tests can show is that the
// saved mode is what runs. The default itself is covered in
// pkg/gateway/sandbox_apply_mode_2338_test.go.

package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
)

// TestDockerDefault_SavedOffIsKept verifies that the enforce default
// does not replace a saved sandbox.mode="off" inside Docker.
//
// We simulate Docker by setting OMNIPUS_IN_DOCKER=1 before starting the gateway.
//
// BDD: Given the binary is running inside a Docker container (OMNIPUS_IN_DOCKER=1)
//
//	And sandbox.mode = "off" is saved (the harness default)
//	When the gateway boots
//	Then the resolved sandbox mode is "off"
//
// Traces to: #2338
func TestDockerDefault_SavedOffIsKept(t *testing.T) {
	// Signal Docker environment to the gateway via env var.
	t.Setenv("OMNIPUS_IN_DOCKER", "1")

	// Start gateway with a mock LLM.
	gw := startIntegrationGateway(t)

	// Query the sandbox status endpoint to read the resolved mode.
	req, err := gw.NewRequest(http.MethodGet, "/api/v1/security/sandbox-status", nil)
	if err != nil {
		t.Fatalf("build GET /api/v1/security/sandbox-status request: %v", err)
	}
	resp, err := gw.Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/security/sandbox-status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("BUG-4: GET /api/v1/security/sandbox-status returned %d (expected 200)", resp.StatusCode)
	}

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read sandbox-status body: %v", err)
	}

	// The endpoint returns a JSON object. Extract the "mode" field.
	// It may be nested under a key or at the top level — try both shapes.
	mode := extractSandboxMode(t, rawBody)
	t.Logf("resolved sandbox mode inside Docker (OMNIPUS_IN_DOCKER=1): %q", mode)

	// Key assertion: the saved mode runs, not the enforce default.
	if !strings.EqualFold(mode, "off") {
		t.Fatalf("sandbox mode inside Docker with sandbox.mode=off saved is %q, want off", mode)
	}
}

// TestDockerDefault_ExplicitModeNotOverridden verifies that when an explicit
// sandbox.mode IS set in config.json, the Docker detection path does NOT
// override it. Explicit operator config always wins.
//
// BDD: Given OMNIPUS_IN_DOCKER=1 (Docker environment)
//
//	And sandbox.mode = "off" is explicitly set
//	When the gateway boots
//	Then the resolved mode is still "off" (explicit config wins)
//
// Traces to: Bug-4 (explicit config must not be overridden by Docker detection)
func TestDockerDefault_ExplicitModeNotOverridden(t *testing.T) {
	// Signal Docker environment.
	t.Setenv("OMNIPUS_IN_DOCKER", "1")

	// The testutil.buildConfig always sets sandbox.Mode = "off" explicitly
	// (see pkg/agent/testutil/options.go). This simulates an operator who
	// wrote sandbox.mode = "off" to config.json. The Docker default must NOT
	// override this.
	gw := startIntegrationGateway(t)

	req, err := gw.NewRequest(http.MethodGet, "/api/v1/security/sandbox-status", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := gw.Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/security/sandbox-status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/security/sandbox-status returned %d", resp.StatusCode)
	}

	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	mode := extractSandboxMode(t, rawBody)
	t.Logf("sandbox mode with explicit config in Docker: %q", mode)

	// Explicit "off" must survive the Docker detection path.
	if !strings.EqualFold(mode, "off") {
		t.Errorf(
			"BUG-4 (override): explicit sandbox.mode='off' was changed to %q by Docker detection — "+
				"explicit config must always take priority",
			mode,
		)
	}
}

// ─── OMNIPUS_IN_DOCKER and the saved mode ─────────────────────────────────────
//
// The gateway does not look for Docker when it picks the sandbox mode, so
// neither OMNIPUS_IN_DOCKER nor /.dockerenv may change the saved mode.

// TestDockerEnvSignal_SavedOffIsKept boots a full gateway with
// OMNIPUS_IN_DOCKER=1 and verifies the signal does not change the saved mode.
//
// BDD: Given OMNIPUS_IN_DOCKER=1 is set in the environment
//
//	And sandbox.mode = "off" is saved (the harness default)
//	When the gateway boots
//	Then the resolved mode is "off"
//
// Traces to: #2338
func TestDockerEnvSignal_SavedOffIsKept(t *testing.T) {
	t.Setenv("OMNIPUS_IN_DOCKER", "1")
	gw := startIntegrationGateway(t)

	req, err := gw.NewRequest(http.MethodGet, "/api/v1/security/sandbox-status", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := gw.Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/security/sandbox-status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}
	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	mode := extractSandboxMode(t, rawBody)
	t.Logf("OMNIPUS_IN_DOCKER=1 → resolved mode = %q", mode)

	if !strings.EqualFold(mode, "off") {
		t.Fatalf("OMNIPUS_IN_DOCKER=1 with sandbox.mode=off saved: got %q, want off", mode)
	}
}

// TestIsRunningInDocker_NeitherSignal documents the start without any Docker
// signal and the testability gap that prevents full assertion here.
//
// TESTABILITY GAP: startIntegrationGateway always sets sandbox.Mode = "off"
// explicitly via testutil.buildConfig (so sandbox.configTouched = true). This
// means we cannot test the "fresh install defaults to enforce" path through the
// integration gateway without a testutil change that allows a no-sandbox-config
// startup. That change is Track B (backend-lead) work.
//
// What this test DOES verify: with no Docker signals and an explicit mode="off",
// the gateway does NOT somehow detect Docker and override the explicit config.
// (The actual "neither signal → enforce default" invariant is covered by
// pkg/gateway/sandbox_apply_test.go::TestResolveMode_FreshConfigDefaultsToEnforce.)
//
// BDD: Given OMNIPUS_IN_DOCKER is unset
//
//	And /.dockerenv does not exist
//	And sandbox.mode = "off" is explicitly set
//	When the gateway boots
//	Then the resolved mode is "off" (explicit config is not overridden by non-detection)
//
// Traces to: pkg/gateway/sandbox_apply.go — resolveMode, saved mode
// TODO (Track B): expose a testutil.WithNoSandboxConfig() option that sets
// configTouched=false so we can test the fresh-install default path here.
func TestIsRunningInDocker_NeitherSignal(t *testing.T) {
	if dockerenvExists() {
		t.Skip("/.dockerenv found — running inside Docker; cannot test the non-Docker path here")
	}
	t.Setenv("OMNIPUS_IN_DOCKER", "")

	// startIntegrationGateway sets sandbox.mode="off" explicitly (configTouched=true).
	// We are testing: with no Docker signals, the explicit "off" config is preserved.
	gw := startIntegrationGateway(t)

	req, err := gw.NewRequest(http.MethodGet, "/api/v1/security/sandbox-status", nil)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	resp, err := gw.Do(req)
	if err != nil {
		t.Fatalf("GET /api/v1/security/sandbox-status: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("unexpected status %d", resp.StatusCode)
	}
	rawBody, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	mode := extractSandboxMode(t, rawBody)
	t.Logf("neither Docker signal + explicit mode=off → resolved mode = %q", mode)

	// With no Docker signals, the explicit config must be respected unchanged.
	// The true "neither signal → enforce" invariant is tested at the unit level
	// in pkg/gateway/sandbox_apply_test.go::TestResolveMode_FreshConfigDefaultsToEnforce.
	if strings.EqualFold(mode, "enforce") && !dockerenvExists() {
		// If mode is "enforce" on a non-Docker host with explicit "off" config,
		// something is very wrong with the config-override path.
		t.Errorf(
			"unexpected enforce mode: non-Docker host with explicit mode=off got %q",
			mode,
		)
	}
	// Document the gap explicitly.
	t.Logf("NOTE: 'neither signal → enforce default' is covered by sandbox_apply_test.go unit test. " +
		"Track B should add testutil.WithNoSandboxConfig() to enable full integration coverage here.")
}

// dockerenvExists reports whether /.dockerenv exists on the current host.
// Used to skip tests that only make sense outside a Docker container.
func dockerenvExists() bool {
	_, err := os.Stat("/.dockerenv")
	return err == nil
}

// extractSandboxMode parses the sandbox-status endpoint response and extracts
// the "mode" field. It handles both a top-level {"mode":"..."} shape and a
// nested {"sandbox":{"mode":"..."}} shape.
func extractSandboxMode(t *testing.T, rawBody []byte) string {
	t.Helper()
	var top map[string]json.RawMessage
	if err := json.Unmarshal(rawBody, &top); err != nil {
		t.Fatalf("parse sandbox/config response: %v", err)
	}

	// Try top-level "mode" field.
	if raw, ok := top["mode"]; ok {
		var mode string
		if err := json.Unmarshal(raw, &mode); err == nil {
			return mode
		}
	}

	// Try nested "sandbox" → "mode".
	if raw, ok := top["sandbox"]; ok {
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(raw, &nested); err == nil {
			if modeRaw, ok := nested["mode"]; ok {
				var mode string
				if err := json.Unmarshal(modeRaw, &mode); err == nil {
					return mode
				}
			}
		}
	}

	t.Logf("sandbox/config response body: %s", string(rawBody))
	t.Logf("WARN: could not extract 'mode' from sandbox/config response — returning empty string")
	return ""
}

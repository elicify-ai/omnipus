package gateway

// Unit-test rows that #2338 (Docker image runs with the sandbox enforced by
// default) and #2343 (saving an allowed folder silently flips the sandbox
// mode in Docker) need. "Today" and "RED today" below mean the code before
// that change.
//
// Oracle: the spec, not the code —
//   #2338: starting the image with no saved mode in Docker must end in
//          sandbox enforce (the published image started exactly as
//          docs/docker.md says, no extra flags).
//   #2343: saving an allowed folder must never change the sandbox mode; in
//          Docker with no saved mode the next start stays in the Docker
//          default.
//   Precedence rows state TODAY's contract (CLI > config/env > default),
//   which must survive both changes unchanged.
//
// OMNIPUS_IN_DOCKER=1 through the GetEnv hook (sandbox_apply.go) stands for a
// start in Docker: the code before #2338 read it, the code since then does
// not. So the tests need no real /.dockerenv.

import (
	"testing"

	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

func envWith(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

const dockerEnv = "OMNIPUS_IN_DOCKER"

// #2338. RED today: resolveMode returns (permissive, "docker_autodetect")
// on a fresh install in Docker (pkg/gateway/sandbox_apply.go::resolveMode,
// docker_autodetect branch), and ParseMode maps an empty saved mode to
// enforce only outside Docker. Expected after #2338 lands: enforce.
func TestSandboxMode2338_DockerDefaultIsEnforce(t *testing.T) {
	mode, source, err := resolveMode("", "", false, envWith(map[string]string{dockerEnv: "1"}))
	if err != nil {
		t.Fatalf("resolveMode returned an error on a fresh in-Docker config: %v", err)
	}
	if mode != sandbox.ModeEnforce {
		t.Fatalf("a fresh install in Docker must default to sandbox enforce (#2338); got mode=%q source=%q", mode, source)
	}
}

// Stays green across #2338: outside Docker the fresh-install default is
// enforce today (no docker_autodetect branch taken) and must stay enforce.
func TestSandboxMode_OutsideDockerDefaultStaysEnforce(t *testing.T) {
	mode, _, err := resolveMode("", "", false, envWith(map[string]string{}))
	if err != nil {
		t.Fatalf("resolveMode returned an error on a fresh config: %v", err)
	}
	if mode != sandbox.ModeEnforce {
		t.Fatalf("a fresh install outside Docker must default to enforce; got mode=%q", mode)
	}
}

// #2343. RED today: with an allowed folder saved and no mode chosen,
// configTouched becomes true, the docker_autodetect branch is skipped and
// the empty mode reaches ParseMode, which maps "" to enforce — the mode
// flips from the Docker default to enforce. The spec row: the folder must
// not change the mode, so the mode WITH the folder must equal the mode
// WITHOUT it (whatever the Docker default of the day is).
func TestSandboxMode2343_AllowedFolderKeepsDockerDefault(t *testing.T) {
	withoutFolder, _, err := resolveMode("", "", false, envWith(map[string]string{dockerEnv: "1"}))
	if err != nil {
		t.Fatalf("resolveMode (no folder) returned an error: %v", err)
	}
	withFolder, source, err := resolveMode("", "", true, envWith(map[string]string{dockerEnv: "1"}))
	if err != nil {
		t.Fatalf("resolveMode (allowed folder saved, no mode chosen) returned an error: %v", err)
	}
	if withFolder != withoutFolder {
		t.Fatalf("saving an allowed folder must not change the sandbox mode (#2343); "+
			"without folder mode=%q, with folder mode=%q (source=%q)", withoutFolder, withFolder, source)
	}
}

// Precedence, today's contract, must survive #2338: a saved mode decides
// over any default, in Docker and outside it.
func TestSandboxMode_SavedModeDecides(t *testing.T) {
	mode, source, err := resolveMode("", "permissive", true, envWith(map[string]string{dockerEnv: "1"}))
	if err != nil {
		t.Fatalf("resolveMode returned an error for a saved mode: %v", err)
	}
	if mode != sandbox.ModePermissive || source != "config" {
		t.Fatalf("a saved mode must decide and be sourced as config; got mode=%q source=%q", mode, source)
	}
	mode, _, err = resolveMode("", "enforce", true, envWith(map[string]string{}))
	if err != nil {
		t.Fatalf("resolveMode returned an error for a saved mode: %v", err)
	}
	if mode != sandbox.ModeEnforce {
		t.Fatalf("a saved enforce mode must decide outside Docker; got mode=%q", mode)
	}
}

// Precedence, today's contract, must survive #2338: the CLI flag beats the
// saved config, even in Docker.
func TestSandboxMode_CLIFlagDecides(t *testing.T) {
	mode, source, err := resolveMode("off", "permissive", true, envWith(map[string]string{dockerEnv: "1"}))
	if err != nil {
		t.Fatalf("resolveMode returned an error for a CLI flag: %v", err)
	}
	if mode != sandbox.ModeOff || source != "cli_flag" {
		t.Fatalf("the CLI flag must decide and be sourced as cli_flag; got mode=%q source=%q", mode, source)
	}
}

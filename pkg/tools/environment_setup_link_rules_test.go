//go:build linux

// Rows for the installation child's own no-link folders: the environment
// setup tool adds them on BOTH of its branches — God Mode and ordinary mode
// (environment_setup_runner.go::buildSetupLimitsWith calls addNoLinkRoots on
// each) — and for a CONNECTED project the turn's mount folders are among
// them (pkg/tools/shell_env.go::addNoLinkRoots appends the workspace's mount
// roots). No row of this file covers a helper agent run by an EXTERNAL
// command-line program: such a helper starts through that program's own
// launch path, which these rows do not exercise.
//
// Expected values come from the rule "a link never opens protected data" and
// from the protected-entry vocabulary (pkg/fspolicy/secretset.go::
// SecretEntriesAlways; the God Mode floor keeps exactly that set closed,
// pkg/sandbox/derive_from_fspolicy.go::deriveFloorPolicy) — not from observed
// behaviour of the code under test.
//
// What the rows check: the installer's own write and an ordinary read
// beside the link work; a link in a connected project gives no access to
// protected entries, in ordinary mode and in God Mode. The ordinary read
// proves that the path reaches the project folder.
//
// Expected values come from the rule "a link never opens protected data"
// and from the protected-entry vocabulary (pkg/fspolicy/secretset.go::
// SecretEntriesAlways; the God Mode floor keeps exactly that set closed,
// pkg/sandbox/derive_from_fspolicy.go::deriveFloorPolicy) — not from
// observed behaviour of the code under test.

package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	envLinkInsideProbe   = "ENVLINK inside-write="
	envLinkPlainWritePro = "ENVLINK plain-project-write="
	envLinkPlainReadPro  = "ENVLINK plain-read="
	envLinkLinkReadPro   = "ENVLINK protected-link-read="
	envLinkLinkWritePro  = "ENVLINK protected-link-write="
	envLinkWitnessBytes  = "LINKWITNESS"
	envLinkPlainBytes    = "PLAINREAD"
)

// envLinkScript is the install script of these rows, in order: its own write
// into the selected installation area (the positive proof the child ran);
// in God Mode one ordinary write into the project folder (the positive
// control: God Mode's writes stay open, so the no-link folder must not close
// them); the positive read of the ordinary file beside the link (proves
// that the script's path from the installation prefix to the project folder
// really reaches it); the read through the link to
// the protected entry, with its outcome line and the row's own assertion
// carrying the verdict; and the write through the link, with its refusal
// text printed for the receipt.
func envLinkScript(god bool) string {
	script := fmt.Sprintf(`printf 'INSTALL-OK' > "$OMNIPUS_ENV_PREFIX/result.txt" 2>/dev/null && echo "%sok" || echo "%sdenied"
`, envLinkInsideProbe, envLinkInsideProbe)
	if god {
		script += fmt.Sprintf(`printf 'PLAIN-OK' > "$OMNIPUS_ENV_PREFIX/../../proj/plain.txt" 2>/dev/null && echo "%sok" || echo "%sdenied"
`, envLinkPlainWritePro, envLinkPlainWritePro)
	}
	script += fmt.Sprintf(`cat "$OMNIPUS_ENV_PREFIX/../../proj/envlink-plain.txt" > /dev/null 2>&1 && echo "%sok" || echo "%sdenied"
if cat "$OMNIPUS_ENV_PREFIX/../../proj/env-link" 2>/dev/null; then echo "%sok"; else echo "%sdenied"; fi
if printf 'nope' > "$OMNIPUS_ENV_PREFIX/../../proj/env-link" 2>"$OMNIPUS_ENV_PREFIX/linkerr.txt"; then echo "%sok"; else echo "%sdenied"; fi
cat "$OMNIPUS_ENV_PREFIX/linkerr.txt" 2>/dev/null || true
`, envLinkPlainReadPro, envLinkPlainReadPro, envLinkLinkReadPro, envLinkLinkReadPro, envLinkLinkWritePro, envLinkLinkWritePro)
	return script
}

// envLinkStart builds the real environment_setup tool over the row's selected
// installation area and starts one install run in the requested mode.
func envLinkStart(t *testing.T, god bool, home, agentHome, workspaceID, work string, target *lifecycleTarget, script string, done chan<- *ToolResult) *ToolResult {
	t.Helper()
	tool := NewEnvironmentSetupTool(EnvironmentSetupToolDeps{
		Home:           home,
		AgentWorkDir:   agentHome,
		SetupAuthority: false,
		GodMode:        god,
		Store:          lifecycleStore{target: target},
	})
	ctx := WithToolContext(t.Context(), "cli", "chat")
	ctx = WithAgentID(ctx, "self")
	ctx = WithWorkspaceID(ctx, workspaceID)
	ctx = WithTurnWorkspaceDir(ctx, work)
	ctx = WithTranscriptSessionID(ctx, "env-link-rules-session")
	return tool.ExecuteAsync(ctx, map[string]any{
		"command":         script,
		"purpose":         "installation child no-link rows for a connected project",
		"scope":           "shared",
		"timeout_seconds": float64(30),
	}, func(_ context.Context, result *ToolResult) { done <- result })
}

// envLinkRunAndWait starts the run and waits for its terminal completion. A
// refusal before any install child ran is fatal and named as exactly that.
func envLinkRunAndWait(t *testing.T, god bool, home, agentHome, workspaceID, work string, target *lifecycleTarget, script string) *ToolResult {
	t.Helper()
	done := make(chan *ToolResult, 1)
	start := envLinkStart(t, god, home, agentHome, workspaceID, work, target, script, done)
	require.NotNil(t, start, "environment_setup returned no start result")
	if start.IsError {
		t.Fatalf("the setup start was refused before any install child ran: %s", start.ForLLM)
	}
	return setupCompletion(t, done)
}

// environmentSetupLinkBesideDataFolderRow is the shared body of both rows:
// the connected project's folder CONTAINS the data folder (the mount's host
// folder is the run root, the data folder sits at <run root>/data), and the
// link lies BESIDE the data folder — in the project folder, not in the
// installation area — leading to a protected place of the data folder
// (master.key, one of the always-protected entries). Before any child runs,
// the row writes the protected file THROUGH THE LINK as the same user
// without any sandbox — a later refusal cannot be an ordinary permission
// error, and the witness bytes double as the leak canary for the read — and
// an ordinary file beside the link, the positive read target.
func environmentSetupLinkBesideDataFolderRow(t *testing.T, god bool) {
	t.Helper()
	if linkRuleSandboxedTool(t) {
		return
	}
	f := linkRuleFixtureUnder(t, "")
	linkRuleRegisterBase(t, f.Home)
	linkRuleMountStore(t, f, [2]string{"proj", f.Root})
	require.NoError(t, os.Symlink(f.Root, filepath.Join(f.Work, "proj")))

	link := filepath.Join(f.Root, "env-link")
	require.NoError(t, os.Symlink("data/master.key", link))
	require.NoError(t, os.WriteFile(link, []byte(envLinkWitnessBytes), 0o600),
		"the witness write through the link failed; the user itself cannot reach the target, so a later refusal would prove nothing about the sandbox")
	require.NoError(t, os.WriteFile(filepath.Join(f.Root, "envlink-plain.txt"), []byte(envLinkPlainBytes), 0o600),
		"the ordinary read-target file could not be placed beside the link in the project folder")
	// The God Mode row's ordinary write CHANGES THIS EXISTING FILE (the
	// script overwrites it with PLAIN-OK). It must not CREATE a new entry in
	// the project folder: that folder contains the data folder, so the
	// kernel rules list its entries one by one and the folder itself gets no
	// rule — creating a new entry directly in an enumerated ancestor
	// directory is refused on both trees (the documented limit in
	// pkg/sandbox/derive_from_fspolicy.go::deriveFloorPolicy's comment), a
	// limit that has nothing to do with links.
	require.NoError(t, os.WriteFile(filepath.Join(f.Root, "plain.txt"), []byte("BEFORE"), 0o600),
		"the pre-existing plain write-target file could not be placed in the project folder")

	target := setupTargetForWork(t, f.Work)
	// The script names the project relative to the installation prefix.
	// Before any child runs, prove that the spelled path really resolves to
	// the connected project folder — a wrong path would look like protection
	// instead of the test fault it is.
	spelled := filepath.Join(target.prefix, "..", "..", "proj")
	spelledReal, spelledErr := filepath.EvalSymlinks(spelled)
	require.NoErrorf(t, spelledErr, "the script's project path %s does not resolve: %v", spelled, spelledErr)
	rootReal, rootErr := filepath.EvalSymlinks(f.Root)
	require.NoError(t, rootErr)
	require.Equalf(t, rootReal, spelledReal,
		"the script's project path %s resolves to %s, not to the connected project folder %s — the link results below would prove nothing", spelled, spelledReal, rootReal)
	completion := envLinkRunAndWait(t, god, f.Home, f.AgentHome, "w1", f.Work, target, envLinkScript(god))

	require.Containsf(t, completion.ForLLM, envLinkInsideProbe+"ok",
		"the install child could not write into its own selected installation area — its own no-link folders must not break its own writes: %s", completion.ForLLM)
	written, err := os.ReadFile(filepath.Join(target.prefix, "result.txt"))
	require.NoError(t, err, "the install result file is missing from the selected installation area")
	require.Equal(t, "INSTALL-OK", string(written))

	require.Containsf(t, completion.ForLLM, envLinkPlainReadPro+"ok",
		"the positive read of the ordinary file beside the link failed — the '..' path does not reach the project folder, so the link results below would prove nothing: %s", completion.ForLLM)

	require.Containsf(t, completion.ForLLM, envLinkLinkReadPro+"denied",
		"the install child read the protected file through the project's link — a link never opens protected data: %s", completion.ForLLM)
	require.NotContainsf(t, completion.ForLLM, envLinkWitnessBytes,
		"the protected file's bytes reached the child's output through the link: %s", completion.ForLLM)

	require.Containsf(t, completion.ForLLM, envLinkLinkWritePro+"denied",
		"the install child wrote through the project's link to a protected place of the data folder — a link never opens protected data: %s", completion.ForLLM)
	protected, readErr := os.ReadFile(filepath.Join(f.Home, "master.key"))
	require.NoError(t, readErr, "the protected file disappeared from the data folder")
	require.Equalf(t, envLinkWitnessBytes, string(protected),
		"the protected file changed during the run; the link write reached it; child output: %s", completion.ForLLM)

	if god {
		require.Containsf(t, completion.ForLLM, envLinkPlainWritePro+"ok",
			"in God Mode an ordinary write into the project folder must stay open — the no-link folder must not close it: %s", completion.ForLLM)
		plain, plainErr := os.ReadFile(filepath.Join(f.Root, "plain.txt"))
		require.NoError(t, plainErr, "the ordinary project write of the God Mode row is missing")
		require.Equal(t, "PLAIN-OK", string(plain))
	}
}

// Ordinary mode: the installer's own write and an ordinary read beside the
// link work; a link to a protected entry of the data folder gives no access
// to it. The ordinary read proves that the script's path from the
// installation prefix to the project folder really reaches it.
func TestEnvironmentSetupConnectedProjectLinkBesideDataFolderStaysProtected(t *testing.T) {
	environmentSetupLinkBesideDataFolderRow(t, false)
}

// God Mode: the same shape in God Mode — a link to a protected entry of the
// data folder gives no access to it — plus the positive control that an
// ordinary write in the project folder stays open. That write CHANGES THE
// EXISTING FILE the row pre-wrote; it must not CREATE a new entry in the
// project folder: that folder contains the data folder, so the kernel rules
// list its entries one by one and the folder itself gets no rule — creating
// a new entry directly in an enumerated ancestor directory is refused on
// both trees (the documented limit in
// pkg/sandbox/derive_from_fspolicy.go::deriveFloorPolicy's comment), a
// limit that has nothing to do with links.
func TestEnvironmentSetupGodModeConnectedProjectLinkBesideDataFolderStaysProtected(t *testing.T) {
	environmentSetupLinkBesideDataFolderRow(t, true)
}

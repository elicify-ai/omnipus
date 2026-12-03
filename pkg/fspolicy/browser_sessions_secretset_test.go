// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package fspolicy

// Signed-in browsers (#1096, #1519 lane C) — order 24:
// TestSecretSet_BrowserSessionsFile. The browser sign-in store's file
// `$OMNIPUS_HOME/browser_sessions.json` joins the always-secret set, so no
// agent file or shell tool can read it, write it, or list its way to a copy.
//
// RED author: qa-lead. Oracle: FR-100 — "The file joins
// `pkg/fspolicy/secretset.go::SecretEntriesAlways`, like `config.json` and
// `credentials.json`", and the BDD scenario "An agent tool cannot reach the
// sign-in file" (read, write and listing refused like `credentials.json`).
// Every assertion is parity-shaped: whatever treatment `credentials.json`
// gets from a consumer of the secret set, `browser_sessions.json` must get
// too. The store itself is never the reader through these paths — the
// gateway process is unsandboxed and does not consult fspolicy for its own
// file (FR-100: "The session store is its only reader and writer").

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestSecretSet_BrowserSessionsFile drives every consumer of the secret set
// that credentials.json reaches — the always-secret list, the app-layer
// carve-out (read and write), the kernel deny list, the per-entry listing
// check, and the backup-copy prefixes — and requires the sign-in file to be
// covered like credentials.json at each one.
func TestSecretSet_BrowserSessionsFile(t *testing.T) {
	const signIns = "browser_sessions.json"
	const reference = "credentials.json" // FR-100's named "like" file

	home := filepath.FromSlash("/omnh")
	signInsPath := filepath.Join(home, signIns)
	referencePath := filepath.Join(home, reference)

	t.Run("in the always-secret set", func(t *testing.T) {
		require.Contains(t, SecretEntriesAlways, signIns,
			"FR-100 names SecretEntriesAlways as the list browser_sessions.json joins")
	})

	t.Run("the app layer refuses read and write like credentials.json", func(t *testing.T) {
		carveOuts := buildCarveOuts(home)
		require.Contains(t, carveOuts, signInsPath,
			"the app-layer carve-out roots must include the sign-in file")
		require.Contains(t, carveOuts, referencePath,
			"instrument: credentials.json is a carve-out root in this build")

		// Both turn scopes, and the strictest real turn shape: an agent
		// rooted in its own agent home (the shape whose own tree would
		// otherwise re-admit paths). An unrestricted agent must be refused
		// exactly like a confined one.
		ownHome := filepath.Join(home, "agents", "self")
		for _, scope := range []FSScope{FSScopeConfined, FSScopeUnrestricted} {
			policy := FSPolicy{
				WorkDir:   ownHome,
				Scope:     scope,
				CarveOuts: carveOuts,
			}
			require.True(t, IsCarveOut(signInsPath, policy),
				"scope %v: the sign-in file is a carve-out (read and write refused)", scope)
			require.True(t, IsCarveOut(referencePath, policy),
				"instrument: scope %v refuses credentials.json the same way", scope)
		}
	})

	t.Run("the kernel deny list covers it like credentials.json", func(t *testing.T) {
		// The context-free boot list — no turn, no work dir.
		always := SecretPathsAlways(home)
		require.Contains(t, always, signInsPath,
			"SecretPathsAlways must deny the sign-in file path")
		require.Contains(t, always, referencePath,
			"instrument: credentials.json is in the same list")

		// The per-turn kernel list: a turn rooted in a workspace may not
		// reach the sign-in file, on or under.
		workDir := filepath.Join(home, "workspaces", "alpha", "work")
		denied, err := KernelDeniedPathsFor(home, workDir)
		require.NoError(t, err)
		require.True(t, kernelDenies(t, denied, signInsPath),
			"the kernel deny list must cover the sign-in file")
		require.True(t, kernelDenies(t, denied, referencePath),
			"instrument: the kernel deny list covers credentials.json too")

		// The app-layer twin of the same computation.
		deniedForTurn := DeniedPathsFor(home, workDir)
		require.Contains(t, deniedForTurn, signInsPath,
			"DeniedPathsFor must include the sign-in file for a workspace-rooted turn")
	})

	t.Run("the per-entry listing check treats it as a secret", func(t *testing.T) {
		// The Linux sibling-granting walk decides per directory entry, by
		// name; a listing of $OMNIPUS_HOME must never grant the sign-in file.
		require.True(t, IsSecretName(signIns),
			"a directory entry named browser_sessions.json is a secret (listing refused)")
		require.True(t, IsSecretName("Browser_Sessions.JSON"),
			"the name check folds case: a case-variant entry is the same secret")
		require.True(t, IsSecretName(reference),
			"instrument: credentials.json is treated as a secret by name")
	})

	t.Run("backup copies are covered like credentials.json", func(t *testing.T) {
		// credentials.json's protection extends to its backup copies
		// (credentials.json.bak-<ts>) through the basename-prefix list, so a
		// copy made beside the original is unreachable. A copy of the
		// sign-in file carries every session hash — the same secret — so the
		// same prefix must cover it (FR-100: refused "like credentials.json").
		require.True(t, hasSecretBackupPrefix("browser_sessions.json.bak-20261203T0000Z"),
			"a backup copy of the sign-in file is covered by the backup prefix")
		require.True(t, IsSecretName("browser_sessions.json.bak-20261203T0000Z"),
			"the listing check refuses the backup copy too")
		require.True(t, hasSecretBackupPrefix(reference+".bak-20261203T0000Z"),
			"instrument: credentials.json's backup copies are covered")
	})
}

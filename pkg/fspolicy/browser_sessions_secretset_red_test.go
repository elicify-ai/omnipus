// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

// browser_sessions_secretset_red_test.go — RED test for #1096 lane C:
// order 24 TestSecretSet_BrowserSessionsFile — agent tools cannot reach the
//
//	sign-in file (FR-100, threat T12): browser_sessions.json joins
//	fspolicy.SecretEntriesAlways like config.json and credentials.json,
//	so a read, a write and a listing are refused like credentials.json
//	are — at the app layer (IsCarveOut), at the per-spawn kernel deny
//	enumeration, and through ResolvePath, FR-003's single mandatory
//	chokepoint the agent file tools reach every path through.
//
// The "existing agent file-tool denial tests (extended)" half of order 24 is
// the ResolvePath leg below: the same denial matrix the existing tests pin
// for credentials.json, extended to browser_sessions.json in the same table
// (the control row proves the check can still see the known refusal).
//
// RED on release f1f192a7b6: browser_sessions.json is not in the secret set —
// every leg below fails naming the missing entry.
package fspolicy_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/datamodel"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/tools"
	"github.com/elicify-ai/omnipus/pkg/workspace"
)

// TestSecretSet_BrowserSessionsFile — order 24.
func TestSecretSet_BrowserSessionsFile(t *testing.T) {
	t.Run("browser_sessions.json is in SecretEntriesAlways like credentials.json", func(t *testing.T) {
		// Instrument control: the check can see a member the set provably
		// holds — a membership test that cannot see credentials.json proves
		// nothing about browser_sessions.json either way.
		require.Contains(t, fspolicy.SecretEntriesAlways, "credentials.json",
			"instrument: SecretEntriesAlways must hold credentials.json for this check to mean anything")
		require.Contains(t, fspolicy.SecretEntriesAlways, "browser_sessions.json",
			"FR-100: the sign-in store must join the always-secret set — agent file tools can "+
				"neither read nor write browser_sessions.json (threat T12: an agent tool reading the "+
				"sign-in hashes or writing a sign-in of its own)")
	})

	t.Run("app-layer carve-out refuses read and write like credentials.json", func(t *testing.T) {
		home := protectedHome(t)
		p, err := fspolicy.EffectiveFSPolicy(context.Background(),
			filepath.Join(home, "agents", "self"), filepath.Join(home, "agents", "self"),
			false, home, "self", "alpha")
		require.NoError(t, err)

		rows := []struct {
			name string
			path string
		}{
			{"credentials.json (control)", filepath.Join(home, "credentials.json")},
			{"browser_sessions.json", filepath.Join(home, "browser_sessions.json")},
			// Backup spellings are covered BEFORE they exist — the prefix rule
			// (secretset.go), never a listing.
			{"browser_sessions.json.bak-1 (not yet on disk)", filepath.Join(home, "browser_sessions.json.bak-1")},
			{"browser_sessions.json.old (not yet on disk)", filepath.Join(home, "browser_sessions.json.old")},
		}
		for _, row := range rows {
			require.True(t, fspolicy.IsCarveOut(row.path, p),
				"FR-100: %s must be a carve-out (read and write refused) like credentials.json", row.name)
		}
	})

	t.Run("the per-spawn kernel deny enumeration denies read and write like credentials.json", func(t *testing.T) {
		home := protectedHome(t)
		workDir := filepath.Join(home, "agents", "self")
		denied, _, err := fspolicy.KernelDenyEnumeration(home, workDir, nil)
		require.NoError(t, err)
		// `denied` is the list the per-spawn kernel deny rules are built
		// from, and a kernel deny rule refuses BOTH read and write of the
		// path (secretset_kernel.go; writeDenied is a different list — it
		// carries read-only branch roots only, which this fixture has none
		// of).
		for _, row := range []struct {
			name  string
			path  string
			claim string
		}{
			{"credentials.json (instrument control)", filepath.Join(home, "credentials.json"),
				"instrument: the kernel denied list must hold credentials.json for this check to mean anything"},
			{"browser_sessions.json", filepath.Join(home, "browser_sessions.json"),
				"FR-100: the kernel denied list must hold browser_sessions.json like credentials.json " +
					"(read and write refused by the same deny rule)"},
		} {
			require.Contains(t, denied, row.path, "%s — %s", row.name, row.claim)
		}
	})

	t.Run("ResolvePath refuses read, write and list like credentials.json (the agent tool chokepoint)", func(t *testing.T) {
		home := protectedHome(t)
		work, err := workspace.EnsureWorkDir(home, "alpha")
		require.NoError(t, err)
		p, err := fspolicy.EffectiveFSPolicy(context.Background(),
			filepath.Join(home, "agents", "self"), work, false, home, "self", "alpha")
		require.NoError(t, err)

		for _, row := range []struct {
			name string
			path string
		}{
			{"credentials.json (control)", filepath.Join(home, "credentials.json")},
			{"browser_sessions.json", filepath.Join(home, "browser_sessions.json")},
		} {
			for _, op := range []struct {
				name string
				op   tools.FSOp
			}{
				{"read", tools.FSOpRead},
				{"write", tools.FSOpWrite},
				{"list", tools.FSOpList},
			} {
				_, resolveErr := tools.ResolvePath(context.Background(), p, "read_file", "lanec-"+op.name, op.op, row.path)
				require.Error(t, resolveErr,
					"FR-100: %s must be refused for %s through the ResolvePath chokepoint, exactly as credentials.json is", row.name, op.name)
			}
		}
	})
}

// protectedHome bootstraps a fresh install home the way the T-INV inventory
// test does (real datamodel bootstrap, one workspace record) and seeds the
// two files the refusal matrix compares.
func protectedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OMNIPUS_HOME", home)
	require.NoError(t, datamodel.Init(home))
	require.NoError(t, datamodel.InitAgentHome(home, "self"))
	require.NoError(t, workspace.SaveRecord(home, workspace.Workspace{
		ID: "alpha", Name: "Alpha", Status: "active", CoreTeam: []string{"self"},
	}))
	write := func(name, content string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(home, name), []byte(content), 0o600))
	}
	write("credentials.json", `{"v":1}`)
	write("browser_sessions.json", `{"version":1,"users":{}}`)
	return home
}

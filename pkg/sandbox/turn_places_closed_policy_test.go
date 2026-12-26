// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package sandbox

// The per-turn policy hop the closed-folder rows exercise, shared by the
// real-child rows and by the profile-text rows: the authored policy and the
// turn's allowances composed exactly as the bash tool composes them. It
// lives outside the platform gates so the rendered-profile rows on Linux can
// call the same helper the macOS child rows call — the proof never rests on
// a second copy of the composition.

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
)

// placesTurnPolicy is the production hop under test: the bash turn's
// per-turn policy for a work folder, composed in the app's two steps.
//
// Step one, before the derivation: the turn's own places — the installed
// programs read-and-run only, their cache and temp folders and the document
// cache writable — ride in the authored home guard, the way the app carries
// them. OwnPlaces only opens the closed base folder for exactly these
// folders; it grants no right of its own.
//
// Step two, after the derivation: the own programs gain their
// read-and-execute rule, the env's cache and temp their read-and-write
// rules, and one no-link root goes above the programs, so a link inside them
// opens nothing outside.
//
// The allowances (the installed programs readable and runnable, the document
// runtime's shared prefix passed through read-only, the document cache
// writable) ride into the derivation as extra allow roots. Nothing else is
// added: a rule the app's two steps do not write would judge a different
// policy than the app runs.
func placesTurnPolicy(t *testing.T, home, work, env, docCache string, withOwnPlaces bool) Limits {
	t.Helper()
	authored := fspolicy.FSPolicy{
		WorkDir:   work,
		Scope:     fspolicy.FSScopeConfined,
		CarveOuts: fspolicy.SecretPaths(home),
	}
	var extra []fspolicy.AllowRoot
	if withOwnPlaces {
		places, err := environmentsetup.WorkdirPlaces(home, work)
		require.NoError(t, err, "the work folder's own places must resolve")
		authored.HomeGuard.OwnPlaces = []fspolicy.AllowRoot{
			{Path: places.Env, Writable: false},
			{Path: places.Cache, Writable: true},
			{Path: places.Tmp, Writable: true},
			{Path: places.DocumentCache, Writable: true},
		}
		extra = []fspolicy.AllowRoot{
			{Path: filepath.Clean(env), Writable: false},
			{Path: filepath.Clean(filepath.Join(home, "toolchains", "documents")), Writable: false},
			{Path: filepath.Clean(docCache), Writable: true},
		}
	}
	kp, err := KernelPolicyForTurn(authored, extra...)
	require.NoError(t, err)
	require.NotNil(t, kp, "a registered turn-policy base must yield a per-turn policy; "+
		"a nil here means the spawn would silently fall back to the WIDER boot profile")
	policy := *kp
	if withOwnPlaces {
		places, err := environmentsetup.WorkdirPlaces(home, work)
		require.NoError(t, err, "the work folder's own places must resolve")
		policy.FilesystemRules = append(policy.FilesystemRules,
			PathRule{Path: filepath.Clean(places.Env), Access: AccessRead | AccessExecute},
			PathRule{Path: filepath.Clean(places.Cache), Access: AccessRead | AccessWrite},
			PathRule{Path: filepath.Clean(places.Tmp), Access: AccessRead | AccessWrite},
		)
		policy.NoLinkRoots = append(policy.NoLinkRoots, filepath.Dir(filepath.Clean(places.Env)))
	}
	return Limits{WorkspaceDir: work, KernelPolicy: &policy}
}

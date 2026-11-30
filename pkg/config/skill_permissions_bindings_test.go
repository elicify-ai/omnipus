//go:build goolm && stdjson

package config

// Native bindings of the Skills & Tools seams (#1963) under the fix-round-3
// guard (tests/helpers/nativebinding): only direct named production
// functions whose signature matches the seam are bound here. Every other
// seam stays unbound (loud BLOCKED) until the test author reconciles it
// with the real function named in the backend handoff.
//
// The trust-migration seam is gone: MigrateLegacySkillTrust was deleted, and
// the start-up upgrade path with it (founder decision Q39 A, 2026-11-30), so no
// conversion seam is left to bind here.

func init() {
	reconcileSkillMapsOf = ReconcileSkillPolicyMaps
}

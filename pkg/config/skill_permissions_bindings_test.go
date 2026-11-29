//go:build goolm && stdjson

package config

// Native bindings of the Skills & Tools seams (#1963) under the fix-round-3
// guard (tests/helpers/nativebinding): only direct named production
// functions whose signature matches the seam are bound here. Every other
// seam stays unbound (loud BLOCKED) until the test author reconciles it
// with the real function named in the backend handoff.
//
// The trust-migration seam is gone: MigrateLegacySkillTrust was deleted by
// the upgrade round (C-3, C-19 step B), and TestSkillTrustMigration_* now
// drive config.ConvertConfigJSON and config.LoadConfig directly.

func init() {
	reconcileSkillMapsOf = ReconcileSkillPolicyMaps
}

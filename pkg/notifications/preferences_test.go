// preferences_test.go — notifications spec T-09 / §9 preference store: one
// per-user file u_<sha256>.prefs.json (§15.2's twin of the entries name —
// same digest, .prefs.json suffix), holding revision, load_state, catalogue
// and the global + per-workspace switches. Resolution is workspace → global →
// catalogue default (§9.1); load_state is ok / defaults / unreadable; a
// corrupt file means unreadable — defaults in effect, nothing silently
// overwritten (§9.2: saving needs the explicit replace confirmation). No
// preferences store exists at red-l1 0de100d6f.

package notifications

import "testing"

func TestPreferencesStore(t *testing.T) {
	t.Fatal("BLOCKED: preferences store not implemented — required by §9 (per-user preferences file, resolution, load states). " +
		"Will assert: the file is exactly u_<sha256(username)>.prefs.json next to the entries file (§15.2); " +
		"a fresh user reads load_state defaults with every catalogue kind at its §6 defaults; " +
		"resolution is workspace override → global override → catalogue default; " +
		"a corrupt file reads load_state unreadable with defaults in effect and is never silently rewritten " +
		"(save requires the replace flag, §9.2); the System-wide kinds accept global switches only (§9.2).")
}

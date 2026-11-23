package omnpkg_test

import "testing"

// These compile on the unchanged release. A missing entry point is an
// implementation dependency, never a skip and never behavioural RED evidence.
// The same test author binds the calls once the production API exists.
func TestB2CanonicalKeyAndClashSet(t *testing.T) {
	for _, tc := range []struct {
		name, a, b string
		clash      bool
	}{
		{"NFC_NFD", "café", "café", true},
		{"full_fold", "Straße", "STRASSE", true},
		{"Kelvin", "\u004B", "\u212A", true},
		{"accent_control", "café", "cafe", false},
		{"different_control", "a", "b", false},
		{"combining_control", "\u004B", "k\u0301", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Fatalf("BLOCKED: omnpkg.CanonicalKey / omnpkg.NewClashSet not implemented — required by B2-S-034 D2 row 16: (%q,%q) clash=%v", tc.a, tc.b, tc.clash)
		})
	}
}

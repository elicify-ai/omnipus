package omnpkg_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// D2 row 16 (spec revision 7, B2-S-034): the canonical key is Unicode NFC
// followed by full case folding, and the clash set reports a clash for each
// pair below. Every non-ASCII character of a pair is written as an escape,
// because an editor or a formatter that normalises source text would silently
// turn the NFC/NFD pair into two copies of the same string (spec: "written as
// escapes in the test source"). The three controls must not clash.
var b2ClashCases = []struct {
	name, a, b string
	clash      bool
}{
	{"NFC_NFD", "caf\u00e9", "cafe\u0301", true},
	{"full_fold", "Stra\u00dfe", "STRASSE", true},
	{"Kelvin", "\u004b", "\u212a", true},
	{"accent_control", "caf\u00e9", "cafe", false},
	{"different_control", "a", "b", false},
	{"combining_control", "\u004b", "k\u0301", false},
}

// b2ReferenceKey is the spec's definition of the canonical key, written out
// with the two libraries the spec names. It is the test's oracle and the fixture
// check below; it is never a stand-in for the production function.
func b2ReferenceKey(s string) string {
	return cases.Fold().String(norm.NFC.String(s))
}

// Fixture controls for TestB2CanonicalKeyAndClashSet. They pass on the base
// because they exercise the fixtures against the spec's own definition, not
// production code. Without them a pair of identical strings, or a "clash" the
// spec's rule does not produce, would make the production rows meaningless.
func TestB2CanonicalKeyFixtures(t *testing.T) {
	for _, tc := range b2ClashCases {
		t.Run(tc.name, func(t *testing.T) {
			require.NotEqual(t, []byte(tc.a), []byte(tc.b), "the pair must be two different byte sequences")
			keyA, keyB := b2ReferenceKey(tc.a), b2ReferenceKey(tc.b)
			if tc.clash {
				require.Equal(t, keyA, keyB, "the spec's NFC + Fold rule must clash this pair")
			} else {
				require.NotEqual(t, keyA, keyB, "the spec's NFC + Fold rule must not clash this control")
			}
		})
	}

	// The two forms of the word "cafe" (precomposed e-acute versus e followed by
	// U+0301) must really be the two normalisation forms.
	nfc, nfd := "caf\u00e9", "cafe\u0301"
	require.True(t, norm.NFC.IsNormalString(nfc) && !norm.NFD.IsNormalString(nfc), "the first form is NFC")
	require.True(t, norm.NFD.IsNormalString(nfd) && !norm.NFC.IsNormalString(nfd), "the second form is NFD")
	// A plain case-insensitive comparison must NOT see these two pairs as equal,
	// otherwise a naive implementation would pass them.
	require.NotEqual(t, strings.ToLower(nfc), strings.ToLower(nfd), "NFC/NFD pair defeats a lowercase-only comparison")
	require.NotEqual(t, strings.ToLower("Stra\u00dfe"), strings.ToLower("STRASSE"), "sharp-s pair defeats a lowercase-only comparison")
	// The Kelvin sign (U+212A) has a canonical singleton decomposition to the
	// capital letter K (U+004B), so NFC alone already maps it there. The combining
	// control keeps its accent through both steps: NFC composes it into one letter
	// (U+1E31) that folding leaves alone, so it never meets a plain k.
	require.Equal(t, "\u004b", norm.NFC.String("\u212a"))
	require.Equal(t, "\u1e31", b2ReferenceKey("k\u0301"))
}

// The two ports below are this pack's view of the two exported entry points the
// spec names (omnpkg.CanonicalKey and omnpkg.NewClashSet). Go cannot call a
// package function that does not exist yet without breaking the build of every
// other test in the package, so the calls go through these variables. On the
// unchanged release both are nil and every row below fails loudly with
// "BLOCKED". Once the production functions exist, test-side reconciliation
// (the same author) assigns them in an init() of a bind file, adapting whatever
// signatures the implementer chose (test-disputes.md D31). The rows below are
// complete; nothing else changes at that point.
//
//	b2CanonicalKey(name) is the canonical key of one entry name.
//	b2ClashRun(names) feeds the names, in order, as regular-file entries into a
//	fresh clash set and returns, per name, the reason the set refused it, or ""
//	when it accepted it (spec: reason "case_or_unicode_clash").
var (
	b2CanonicalKey func(name string) string
	b2ClashRun     func(names []string) []string
)

// These compile on the unchanged release. A missing entry point is an
// implementation dependency, never a skip and never behavioural RED evidence.
func TestB2CanonicalKeyAndClashSet(t *testing.T) {
	for _, tc := range b2ClashCases {
		t.Run(tc.name, func(t *testing.T) {
			if b2CanonicalKey == nil || b2ClashRun == nil {
				t.Fatalf("BLOCKED: omnpkg.CanonicalKey / omnpkg.NewClashSet not implemented (or their ports b2CanonicalKey / b2ClashRun are not bound) — required by B2-S-034 D2 row 16: (%q,%q) clash=%v", tc.a, tc.b, tc.clash)
			}
			keyA, keyB := b2CanonicalKey(tc.a), b2CanonicalKey(tc.b)
			require.Equal(t, b2ReferenceKey(tc.a), keyA, "CanonicalKey is NFC then full case folding (spec D2 rule 2)")
			require.Equal(t, b2ReferenceKey(tc.b), keyB, "CanonicalKey is NFC then full case folding (spec D2 rule 2)")
			if tc.clash {
				require.Equal(t, keyA, keyB, "the pair has one canonical key")
			} else {
				require.NotEqual(t, keyA, keyB, "the control has two canonical keys")
			}

			want := []string{"", ""}
			if tc.clash {
				want = []string{"", "case_or_unicode_clash"}
			}
			require.Equal(t, want, b2ClashRun([]string{tc.a, tc.b}), "the second entry is the one refused, and only for a clash")
			require.Equal(t, want, b2ClashRun([]string{tc.b, tc.a}), "the clash does not depend on which form arrives first")
		})
	}
}

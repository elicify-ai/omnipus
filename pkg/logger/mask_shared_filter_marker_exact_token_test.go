package logger

import "testing"

// U1L-28, gap M2a (#1604 notifications): the CHECK audit's mutant M2a — a
// case-insensitive replace of the shared credential filter's marker
// ((?i)\[filtered\] -> [redacted]) — stayed GREEN because no test fed a
// lower-case "[filtered]" to the masker. This test closes that gap: it feeds
// one plain sentence that carries the exact token and two other spellings,
// and compares the whole output exactly (never Contains).
//
// Oracle: CA ruling 448b450 (exact-token) + spec line 1456.
//   - Ruling 448b450, decisions/2026-12-02-ca-1604-landing2-spec-check.md,
//     addendum 04:35Z 5 Dec: the fix is in the masker, "[FILTERED] becomes
//     [redacted]", and "the mapping is an exact-token replace".
//   - docs/internal/specs/notifications-spec.md line 1456: the notification
//     masker "maps the shared credential filter's [FILTERED] token to
//     [redacted], as an exact-token replace after M1–M6".
//
// An exact-token replace replaces the byte sequence "[FILTERED]" and nothing
// else: "[filtered]" and "[Filtered]" are different spellings, not that
// token, so they must stay byte-identical. The expected values below are
// literals derived from those two sources before any run of the masker. The
// sentence carries no other secret-shaped text (no quotes or backslashes, no
// authentication carriers, no key shapes, no 24+ character opaque runs), and
// the test installs no registered values, so the marker rules are the only
// §15.1 rules that can fire and the exact compare is deterministic.
func TestMaskSecretTextOrFailure_SharedFilterMarkerExactTokenOnly(t *testing.T) {
	const input = "Rotate the key [FILTERED] now; the words [filtered] and [Filtered] in brackets stay."
	const want = "Rotate the key [redacted] now; the words [filtered] and [Filtered] in brackets stay."

	got, failure := MaskSecretTextOrFailure(input)
	if failure != nil {
		t.Fatalf("MaskSecretTextOrFailure(%q) failed: %+v; want nil failure — the input is ordinary text carrying shared filter markers, masking must not fail", input, failure)
	}
	if got != want {
		t.Fatalf("MaskSecretTextOrFailure(%q) =\n\t%q,\nwant the whole output under an exact-token replace (only [FILTERED] becomes [redacted]; every other spelling stays byte-identical):\n\t%q", input, got, want)
	}

	// Same path through the public wrapper: its doc comment says ok is false
	// only when masking itself failed (a panic in a rule).
	wrapped, ok := MaskSecretText(input)
	if !ok {
		t.Fatalf("MaskSecretText(%q) reported ok=false; want true — ok is false only when masking itself failed, and this input must not fail", input)
	}
	if wrapped != want {
		t.Fatalf("MaskSecretText(%q) =\n\t%q,\nwant the whole output under an exact-token replace (only [FILTERED] becomes [redacted]; every other spelling stays byte-identical):\n\t%q", input, wrapped, want)
	}
}

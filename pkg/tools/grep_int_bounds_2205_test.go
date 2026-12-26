// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

import "testing"

// #2205 round 9. The three grep arguments arrive as int64 and are narrowed
// to int for the engine. Ruling (chief architect + security-lead): each is
// clamped silently while still int64, behaviour unchanged on 64-bit, and a
// large or negative value is not a new error.
//
// Expected numbers below are the ruling's own bounds written as literals
// (context 0..5, total hits 0..1000, per-file hits 0..50). They are not
// taken from the helpers and not from filegrep's constants, so a helper
// that started returning the constant's current value could not move the
// oracle with it.
//
// -1 is the engine's default, not the maximum and not an error. For
// context lines the default is no extra lines (0), the same clamp the
// matcher applies to a negative request. For the two hit caps, 0 is the
// value the engine reads as "use the default" (a negative request must
// still mean that, not the maximum).
//
// The over-maximum rows assert the helper's own return, before the
// engine clamps a second time. On a 64-bit machine that second clamp
// would hide a missing upper bound, including for a value above 2^31.
//
// In-range values are kept as given (R7-N1): 0 and 1 for every argument,
// plus one ordinary middle value (3 context lines, 200 total hits, 10
// hits per file). Those wants are literals too.

func TestGrepContextLinesArg_Edges(t *testing.T) {
	const (
		engineDefault = 0
		maximum       = 5
	)
	tests := []struct {
		name string
		in   int64
		want int
	}{
		{name: "negative uses the engine default", in: -1, want: engineDefault},
		{name: "zero is kept", in: 0, want: 0},
		{name: "one is kept", in: 1, want: 1},
		{name: "an ordinary middle value is kept", in: 3, want: 3},
		{name: "the maximum is kept", in: maximum, want: maximum},
		{name: "one past the maximum is held at the maximum", in: maximum + 1, want: maximum},
		{name: "above 2^31 is the maximum, not a wrapped small number", in: int64(1)<<33 + 3, want: maximum},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := grepContextLinesArg(tc.in); got != tc.want {
				t.Fatalf("grepContextLinesArg(%d) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func TestGrepMaxMatchesArg_Edges(t *testing.T) {
	const (
		engineDefault = 0
		maximum       = 1000
	)
	tests := []struct {
		name string
		in   int64
		want int
	}{
		{name: "negative uses the engine default", in: -1, want: engineDefault},
		{name: "zero is kept", in: 0, want: 0},
		{name: "one is kept", in: 1, want: 1},
		{name: "an ordinary middle value is kept", in: 200, want: 200},
		{name: "the maximum is kept", in: maximum, want: maximum},
		{name: "one past the maximum is held at the maximum", in: maximum + 1, want: maximum},
		{name: "above 2^31 is the maximum, not a wrapped small number", in: int64(1)<<33 + 3, want: maximum},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := grepMaxMatchesArg(tc.in); got != tc.want {
				t.Fatalf("grepMaxMatchesArg(%d) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func TestGrepMaxMatchesPerFileArg_Edges(t *testing.T) {
	const (
		engineDefault = 0
		maximum       = 50
	)
	tests := []struct {
		name string
		in   int64
		want int
	}{
		{name: "negative uses the engine default", in: -1, want: engineDefault},
		{name: "zero is kept", in: 0, want: 0},
		{name: "one is kept", in: 1, want: 1},
		{name: "an ordinary middle value is kept", in: 10, want: 10},
		{name: "the maximum is kept", in: maximum, want: maximum},
		{name: "one past the maximum is held at the maximum", in: maximum + 1, want: maximum},
		{name: "above 2^31 is the maximum, not a wrapped small number", in: int64(1)<<33 + 3, want: maximum},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := grepMaxMatchesPerFileArg(tc.in); got != tc.want {
				t.Fatalf("grepMaxMatchesPerFileArg(%d) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

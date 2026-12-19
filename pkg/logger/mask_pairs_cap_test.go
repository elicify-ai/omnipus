package logger

import (
	"math"
	"testing"
)

// TestMaskPairsCap_NeverOverflows pins the capacity SetSensitiveMaskValues
// asks for its value/replacement pairs (CodeQL go/allocation-size-overflow on
// the old 2*len(kept)). Two entries per value; a count whose double does not
// fit in an int gets no preallocation (0) instead of a wrapped, negative or
// too-small size — append then grows the slice as needed.
func TestMaskPairsCap_NeverOverflows(t *testing.T) {
	cases := []struct {
		name string
		n    int
		want int
	}{
		{"none", 0, 0},
		{"one value", 1, 2},
		{"three values", 3, 6},
		{"largest count whose double fits", math.MaxInt / 2, math.MaxInt - 1},
		{"first count whose double overflows", math.MaxInt/2 + 1, 0},
		{"max int", math.MaxInt, 0},
		{"negative", -1, 0},
	}
	for _, tc := range cases {
		if got := maskPairsCap(tc.n); got != tc.want {
			t.Errorf("%s: maskPairsCap(%d) = %d, want %d", tc.name, tc.n, got, tc.want)
		}
	}
}

// TestSetSensitiveMaskValues_StillMasksAfterCapChange checks the capacity
// change did not change masking: every kept value is replaced.
func TestSetSensitiveMaskValues_StillMasksAfterCapChange(t *testing.T) {
	restore := SetSensitiveMaskValues([]string{"alpha-secret-1", "beta-secret-22", "abc"})
	defer restore()
	got, ok := MaskSecretText("x alpha-secret-1 y beta-secret-22 z abc")
	if !ok {
		t.Fatal("MaskSecretText reported a masking failure")
	}
	want := "x " + MaskReplacement + " y " + MaskReplacement + " z abc"
	if got != want {
		t.Fatalf("MaskSecretText = %q, want %q", got, want)
	}
}

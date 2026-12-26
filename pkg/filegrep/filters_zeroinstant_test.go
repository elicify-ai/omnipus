package filegrep

// T-U-21 (library-search-2205-spec.md 16.2, BS-52; D-19): a date bound's
// PRESENCE is tracked separately from its value — the zero instant
// (0001-01-01T00:00:00Z, Go's zero time.Time) is a REAL bound. As an end it
// excludes every file; as a start it admits everything.
//
// RED NOTE: references the modified-bound surface with its presence flags of
// 15.2. The compile failure naming them is this file's saved RED. The
// gateway/tool mapping halves of BS-52 live in the integration tests
// (T-I-01, T-I-08); this file pins the engine rule.

import (
	"testing"
	"time"
)

var tu21ZeroInstant = time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC) // 0001-01-01T00:00:00Z

func TestFilter_DateBoundPresenceAtZeroTime(t *testing.T) {
	// Six files (DS-2), all modified long after 0001-01-01.
	dir := tu02Tree(t)

	// Zero-instant END bound: excludes every file.
	resEnd, err := Search(t.Context(), tu01Roots(t, dir), Options{
		Query: "m-", Case: CaseSensitive,
		ModifiedBefore:    tu21ZeroInstant,
		HasModifiedBefore: true,
	})
	if err != nil {
		t.Fatalf("search (zero end): %v", err)
	}
	if len(resEnd.Hits) != 0 {
		t.Fatalf("BS-52: zero instant as an end bound excludes every file, got %v", hitNames2205(resEnd.Hits))
	}
	if resEnd.Stats.FilesFilteredMetadata != 6 {
		t.Fatalf("BS-52: all six files counted outside the date filter, got %d", resEnd.Stats.FilesFilteredMetadata)
	}

	// Zero-instant START bound: admits everything (all six files are on or
	// after 0001-01-01T00:00:00Z).
	resStart, err := Search(t.Context(), tu01Roots(t, dir), Options{
		Query: "m-", Case: CaseSensitive,
		ModifiedAfter:    tu21ZeroInstant,
		HasModifiedAfter: true,
	})
	if err != nil {
		t.Fatalf("search (zero start): %v", err)
	}
	if len(resStart.Hits) != 6 {
		t.Fatalf("BS-52: zero instant as a start bound admits all six files, got %d hits %v",
			len(resStart.Hits), hitNames2205(resStart.Hits))
	}
}

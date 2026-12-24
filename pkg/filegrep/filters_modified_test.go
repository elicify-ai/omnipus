package filegrep

// T-U-02 (library-search-2205-spec.md 16.2, BS-7/BS-8): modified-date bounds
// against DS-2. The engine receives explicit instants; the PRESET instants
// below are derived from D-1 (after = on-or-after, before = strictly before)
// and D-4 (calendar days in local time) with "now" fixed at 2026-12-23 15:00
// local — exactly the instants the screen resolves for each preset.
//
// RED NOTE: references the modified-bound surface of 15.2 (Options fields
// with their own presence flags, D-19). Not implemented yet: the compile
// failure naming these fields is this file's saved RED. Expected sets come
// from DS-2's table, never from the code.

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// tu02Now is DS-2's fixed "now" (2026-12-23 15:00 local).
var tu02Now = time.Date(2026, 12, 23, 15, 0, 0, 0, time.Local)

// tu02Tree is DS-2: six files with the exact modification instants of the
// table in 16.3 (column "Modified").
func tu02Tree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	mtimes := map[string]time.Time{
		"m-midnight.txt": time.Date(2026, 12, 23, 0, 0, 0, 0, time.Local),
		"m-1h.txt":       time.Date(2026, 12, 23, 14, 0, 0, 0, time.Local),
		"m-3d.txt":       time.Date(2026, 12, 20, 15, 0, 0, 0, time.Local),
		"m-edge7.txt":    time.Date(2026, 12, 16, 23, 59, 59, 0, time.Local),
		"m-20d.txt":      time.Date(2026, 12, 3, 15, 0, 0, 0, time.Local),
		"m-400d.txt":     time.Date(2025, 11, 18, 15, 0, 0, 0, time.Local),
	}
	for name, mt := range mtimes {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatalf("chtimes %s: %v", name, err)
		}
	}
	return dir
}

func TestFilter_ModifiedHalfOpen(t *testing.T) {
	dir := tu02Tree(t)

	midnightToday := time.Date(2026, 12, 23, 0, 0, 0, 0, time.Local) // D-4 "Today"
	d7 := time.Date(2026, 12, 17, 0, 0, 0, 0, time.Local)            // "Last 7 days": day 6 before today, 00:00
	d30 := time.Date(2026, 11, 24, 0, 0, 0, 0, time.Local)           // "Last 30 days"
	y12 := time.Date(2025, 12, 23, 0, 0, 0, 0, time.Local)           // "Last 12 months"
	customEnd := time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local)     // BS-8: To = 2026-12-13 -> day after To, 00:00

	// Expected sets are DS-2's, ORDERED BY PATH: 8.2 pins "Hits are sorted by
	// path" (byte order: m-1h < m-20d < m-3d < m-400d < m-edge7 < m-midnight).
	cases := []struct {
		name  string
		after *time.Time
		arr   []string
	}{
		{"Today", &midnightToday, []string{"m-1h.txt", "m-midnight.txt"}},
		{"Last 7 days", &d7, []string{"m-1h.txt", "m-3d.txt", "m-midnight.txt"}},
		{"Last 30 days", &d30, []string{"m-1h.txt", "m-20d.txt", "m-3d.txt", "m-edge7.txt", "m-midnight.txt"}},
		{"Last 12 months", &y12, []string{"m-1h.txt", "m-20d.txt", "m-3d.txt", "m-edge7.txt", "m-midnight.txt"}},
		{"Custom To only", nil, []string{"m-20d.txt", "m-400d.txt"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{Query: "m-", Case: CaseSensitive}
			switch tc.name {
			case "Custom To only":
				// BS-8: only an end; end is exclusive, day after To at 00:00.
				opts.ModifiedBefore = customEnd
				opts.HasModifiedBefore = true
			default:
				opts.ModifiedAfter = *tc.after
				opts.HasModifiedAfter = true
			}
			res, err := Search(t.Context(), tu01Roots(t, dir), opts)
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			if !res.Truncated && len(res.Hits) != len(tc.arr) {
				t.Fatalf("%s: got %v, want exactly %v (DS-2)", tc.name, hitNames2205(res.Hits), tc.arr)
			}
			got := hitNames2205(res.Hits)
			for i := range tc.arr {
				if i >= len(got) || got[i] != tc.arr[i] {
					t.Fatalf("%s: got %v, want exactly %v (DS-2)", tc.name, got, tc.arr)
				}
			}
		})
	}

	// US-2 AS-4 / DS-2 row 1: a file modified exactly at 00:00 local today
	// matches Today — the start bound is on-or-after (D-1).
	// Covered above by m-midnight.txt in the Today row.

	// E-7: a file modified exactly AT an end bound is excluded (strictly
	// before). m-1h is modified 14:00; an end of exactly 14:00 must drop it
	// while keeping the earlier files.
	opts := Options{Query: "m-", Case: CaseSensitive,
		ModifiedBefore: time.Date(2026, 12, 23, 14, 0, 0, 0, time.Local), HasModifiedBefore: true}
	res, err := Search(t.Context(), tu01Roots(t, dir), opts)
	if err != nil {
		t.Fatalf("search (E-7 end boundary): %v", err)
	}
	got := hitNames2205(res.Hits)
	if contains2205(got, "m-1h.txt") {
		t.Fatalf("E-7: a file modified exactly at the end bound must be excluded, got %v", got)
	}
	want := []string{"m-20d.txt", "m-3d.txt", "m-400d.txt", "m-edge7.txt", "m-midnight.txt"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Fatalf("E-7: got %v, want exactly %v", got, want)
		}
	}
}

func hitNames2205(hits []Hit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, filepath.Base(h.Path))
	}
	return out
}

func contains2205(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

package filegrep

// T-U-01 (library-search-2205-spec.md 16.2, BS-16): size presets against
// DS-3's exact byte sizes. Bounds are inclusive on both ends (D-2); the
// preset edges come from D-3 with binary units (1 KB = 1,024 bytes) and E-8
// (a boundary size sits in the higher preset).
//
// RED NOTE: this file references the filter surface of 15.2 (Options size
// bounds with their own presence flags, D-19). The engine does not expose it
// yet, so the file does not compile on the pre-change code; that compile
// failure — naming these exact fields — is this file's saved RED. Expected
// values derive from DS-3 and D-2/D-3 only.

import (
	"os"
	"path/filepath"
	"testing"
)

// tu01Sizes is DS-3: one file per exact byte size (spec 16.3 DS-3). The
// 100 MB file is sparse (truncate, never written byte-by-byte).
func tu01Sizes(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	sizes := map[string]int64{
		"sz-0.txt":         0,
		"sz-102399.txt":    102_399,
		"sz-102400.txt":    102_400,
		"sz-1048575.txt":   1_048_575,
		"sz-1048576.txt":   1_048_576,
		"sz-10485760.txt":  10_485_760,
		"sz-104857600.txt": 104_857_600,
	}
	for name, size := range sizes {
		p := filepath.Join(dir, name)
		f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		if err := f.Close(); err != nil {
			t.Fatalf("close %s: %v", name, err)
		}
		if err := os.Truncate(p, size); err != nil {
			t.Fatalf("truncate %s to %d: %v", name, size, err)
		}
	}
	return dir
}

func TestFilter_SizeBoundsInclusive(t *testing.T) {
	dir := tu01Sizes(t)

	// D-3 preset edges, binary units: "under 100 KB" ends at 102,400-1
	// (E-8: 102,400 itself is in the higher preset); each band is inclusive
	// on both ends (D-2); "100 MB and up" has no upper bound.
	cases := []struct {
		name string
		min  int64
		max  int64 // -1 = no upper bound
		want []string
	}{
		{"under 100 KB", -1, 102_399, []string{"sz-0.txt", "sz-102399.txt"}},
		{"100 KB - 1 MB", 102_400, 1_048_575, []string{"sz-102400.txt", "sz-1048575.txt"}},
		{"1 - 10 MB", 1_048_576, 10_485_759, []string{"sz-1048576.txt"}},
		{"10 - 100 MB", 10_485_760, 104_857_599, []string{"sz-10485760.txt"}},
		{"100 MB and up", 104_857_600, -1, []string{"sz-104857600.txt"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{Case: CaseSmart}
			if tc.min >= 0 {
				opts.MinSizeBytes = tc.min
				opts.HasMinSizeBytes = true
			}
			if tc.max >= 0 {
				opts.MaxSizeBytes = tc.max
				opts.HasMaxSizeBytes = true
			}
			res, err := Search(t.Context(), tu01Roots(t, dir), opts)
			if err != nil {
				t.Fatalf("search: %v", err)
			}
			got := make([]string, 0, len(res.Hits))
			for _, h := range res.Hits {
				got = append(got, filepath.Base(h.Path))
			}
			if len(got) != len(tc.want) {
				t.Fatalf("preset %q: got %v, want exactly %v (DS-3)", tc.name, got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("preset %q: got %v, want exactly %v (DS-3)", tc.name, got, tc.want)
				}
			}
		})
	}
}

// D-2 boundary: min == max is a legal single-point range (1,000 bytes);
// min > max is refused by the gateway, and the engine sees only valid ranges.
func TestFilter_SizeMinMaxEqualAdmitsExactlyOne(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "exact-1000.txt"), make([]byte, 1000), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other-999.txt"), make([]byte, 999), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Search(t.Context(), tu01Roots(t, dir), Options{
		MinSizeBytes: 1000, HasMinSizeBytes: true,
		MaxSizeBytes: 1000, HasMaxSizeBytes: true,
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(res.Hits) != 1 || filepath.Base(res.Hits[0].Path) != "exact-1000.txt" {
		t.Fatalf("min == max = 1000 must admit exactly the 1000-byte file (D-2), got %v", res.Hits)
	}
}

// tu01Roots builds one work-tree root over a real temp directory.
func tu01Roots(t *testing.T, dir string) []Root {
	t.Helper()
	return []Root{{Name: "", FS: os.DirFS(dir)}}
}

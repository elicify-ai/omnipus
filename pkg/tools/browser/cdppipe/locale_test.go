package cdppipe

import (
	"slices"
	"testing"
)

// The C library reads LC_ALL, LC_CTYPE and LANG in this order for the
// characters of file names. The browser gets UTF-8 names in every case, and
// nothing else changes: not the language, and nothing at all where UTF-8 is set.
func TestUTF8FileNames_OnlyWhereTheEnvironmentHasNone(t *testing.T) {
	for name, c := range map[string]struct{ env, want []string }{
		"nothing set":              {[]string{"PATH=/bin"}, []string{"LC_CTYPE=C.UTF-8"}},
		"everything empty":         {[]string{"LC_ALL=", "LC_CTYPE=", "LANG="}, []string{"LC_CTYPE=C.UTF-8"}},
		"a language without UTF-8": {[]string{"LANG=de_DE"}, []string{"LC_CTYPE=C.UTF-8"}},
		"LC_CTYPE wins over LANG":  {[]string{"LANG=de_DE.UTF-8", "LC_CTYPE=C"}, []string{"LC_CTYPE=C.UTF-8"}},
		"LC_ALL=C": {
			[]string{"LC_ALL=C", "LC_CTYPE=C.UTF-8", "LANG=C.UTF-8"},
			[]string{"LC_ALL=", "LC_MESSAGES=C", "LC_CTYPE=C.UTF-8"},
		},
		"LC_ALL with a language": {
			[]string{"LC_ALL=de_DE@euro", "LC_MESSAGES=fr_FR"},
			[]string{"LC_ALL=", "LC_MESSAGES=de_DE@euro", "LC_CTYPE=C.UTF-8"},
		},
		"UTF-8 in LANG":                  {[]string{"LANG=de_DE.UTF-8"}, nil},
		"UTF-8 without a language":       {[]string{"LANG=C.UTF-8"}, nil},
		"UTF-8 in LC_CTYPE":              {[]string{"LANG=C", "LC_CTYPE=en_US.utf8"}, nil},
		"UTF-8 in LC_ALL":                {[]string{"LC_ALL=C.UTF-8", "LC_CTYPE=C", "LANG=C"}, nil},
		"the last of two entries counts": {[]string{"LANG=C", "LANG=C.UTF-8"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := utf8FileNames(c.env); !slices.Equal(got, c.want) {
				t.Fatalf("utf8FileNames(%q) = %q, want %q", c.env, got, c.want)
			}
		})
	}
}

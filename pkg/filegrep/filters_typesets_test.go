package filegrep

// T-U-11 (library-search-2205-spec.md 16.2, BS-2/BS-3): every type set of
// 15.6, unions including Other, and letter case ignored (D-11: the extension
// is the text after the last dot, case-insensitively; no extension or a
// leading-only dot means Other).
//
// All expected sets come from the BS-2 table and 15.6, prefixed with the
// DS-1 "k-" and ordered by byte order (16.3: "k-B.PDF sorts before k-a.pdf").
//
// RED NOTE: references Options.FileTypes of 15.2. The compile failure naming
// it is this file's saved RED.

import (
	"sort"
	"testing"
	"testing/fstest"
)

// tu11Tree is DS-1 verbatim (16.3), every name prefixed "k-".
func tu11Tree() fstest.MapFS {
	return fstest.MapFS{
		"k-a.pdf":              {Data: []byte("%PDF")},
		"k-B.PDF":              {Data: []byte("%PDF")},
		"k-photo.JPG":          {Data: []byte("jpg")},
		"k-shot.png":           {Data: []byte("png")},
		"k-report-q3.xlsx":     {Data: []byte("xlsx")},
		"k-report.csv":         {Data: []byte("csv")},
		"k-deck.Pptx":          {Data: []byte("pptx")},
		"k-report.md":          {Data: []byte("md")},
		"k-letter.docx":        {Data: []byte("docx")},
		"k-main.go":            {Data: []byte("go")},
		"k-conf.YAML":          {Data: []byte("yaml")},
		"k-clip.mp4":           {Data: []byte("mp4")},
		"k-archive.tar.gz":     {Data: []byte("tar.gz")},
		"k-README":             {Data: []byte("no extension")},
		"k-pdfs.pdf/inner.txt": {Data: []byte("txt inside a pdf-named folder")},
	}
}

func tu11Search(t *testing.T, types []string) []string {
	t.Helper()
	res, err := Search(t.Context(), oneRootFS2205(tu11Tree()), Options{
		Query: "", Case: CaseSmart, FileTypes: types,
	})
	if err != nil {
		t.Fatalf("search %v: %v", types, err)
	}
	out := make([]string, 0, len(res.Hits))
	for _, h := range res.Hits {
		if h.IsDir {
			t.Fatalf("D-5: directory %q listed under a filter", h.Path)
		}
		out = append(out, h.Path)
	}
	return out
}

func tu11Want(names ...string) []string {
	sort.Strings(names) // byte order = Go string order for these names
	return names
}

func assertPaths2205(t *testing.T, label string, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: got %v, want exactly %v", label, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("%s: got %v, want exactly %v", label, got, want)
		}
	}
}

func TestFileTypes_SetsUnionOtherCase(t *testing.T) {
	// BS-2 rows (each type alone, any letter case) and BS-27's path order.
	assertPaths2205(t, "PDFs", tu11Search(t, []string{"pdfs"}),
		tu11Want("k-B.PDF", "k-a.pdf"))
	assertPaths2205(t, "Images", tu11Search(t, []string{"images"}),
		tu11Want("k-photo.JPG", "k-shot.png"))
	assertPaths2205(t, "Spreadsheets", tu11Search(t, []string{"spreadsheets"}),
		tu11Want("k-report-q3.xlsx", "k-report.csv"))
	assertPaths2205(t, "Slides", tu11Search(t, []string{"slides"}),
		tu11Want("k-deck.Pptx"))
	assertPaths2205(t, "Documents", tu11Search(t, []string{"documents"}),
		tu11Want("k-letter.docx", "k-pdfs.pdf/inner.txt", "k-report.md"))
	assertPaths2205(t, "Code", tu11Search(t, []string{"code"}),
		tu11Want("k-conf.YAML", "k-main.go"))

	// BS-2 union row: PDFs + Images.
	assertPaths2205(t, "PDFs+Images", tu11Search(t, []string{"pdfs", "images"}),
		tu11Want("k-B.PDF", "k-a.pdf", "k-photo.JPG", "k-shot.png"))

	// BS-3: Other alone (no extension, multi-dot archive, unlisted video
	// extension) and Other combined with a named set.
	assertPaths2205(t, "Other", tu11Search(t, []string{"other"}),
		tu11Want("k-README", "k-archive.tar.gz", "k-clip.mp4"))
	assertPaths2205(t, "Other+Spreadsheets", tu11Search(t, []string{"other", "spreadsheets"}),
		tu11Want("k-README", "k-archive.tar.gz", "k-clip.mp4", "k-report-q3.xlsx", "k-report.csv"))

	// D-11's other side: a name whose only dot is the first character has no
	// extension -> Other; E-2's notes.md.bak -> Other (last part only).
	eTree := fstest.MapFS{
		".env":         {Data: []byte("K=V")},
		"notes.md.bak": {Data: []byte("backup")},
		"real.md":      {Data: []byte("doc")},
	}
	// Default options: 15.2's order per file is "hidden -> ignore -> globs ->
	// candidate -> type", and E-3's own words: "hidden files stay excluded as
	// today". .env is pruned BEFORE the type check, so only notes.md.bak is
	// listed.
	res, err := Search(t.Context(), oneRootFS2205(eTree), Options{Query: "", FileTypes: []string{"other"}})
	if err != nil {
		t.Fatalf("E-2/E-3 search (hidden excluded): %v", err)
	}
	assertPaths2205(t, "E-2/E-3 Other (hidden excluded)", hitPaths2205(res.Hits), tu11Want("notes.md.bak"))

	// With IncludeHidden the hidden gate is off, so the leading-only-dot name
	// reaches the type check and classifies Other (D-11: "no extension or a
	// leading-only dot means Other").
	resHidden, err := Search(t.Context(), oneRootFS2205(eTree), Options{Query: "", FileTypes: []string{"other"}, IncludeHidden: true})
	if err != nil {
		t.Fatalf("E-2/E-3 search (IncludeHidden): %v", err)
	}
	assertPaths2205(t, "E-2/E-3 Other (IncludeHidden)", hitPaths2205(resHidden.Hits), tu11Want(".env", "notes.md.bak"))
}

func hitPaths2205(hits []Hit) []string {
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.Path)
	}
	return out
}

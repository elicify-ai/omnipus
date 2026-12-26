package filegrep

// T-U-06 (library-search-2205-spec.md 16.2, BS-21/BS-30): while ANY filter is
// set — or there are no words — only FILES are hits; folders are still
// searched through but never listed (D-5). Descendants of an unlisted folder
// are still found (DS-1: k-pdfs.pdf/inner.txt is a Documents hit).
//
// RED NOTE: references the Options.FileTypes surface of 15.2. The compile
// failure naming it is this file's saved RED.

import (
	"testing"
	"testing/fstest"
)

// tu06Tree is the DS-1 slice relevant to folder suppression: a FOLDER named
// like a PDF (k-pdfs.pdf/), a folder named like the word "budget", real PDF
// files, and a document inside the pdf-named folder.
func tu06Tree() fstest.MapFS {
	return fstest.MapFS{
		"k-a.pdf":                {Data: []byte("%PDF fake")},
		"k-B.PDF":                {Data: []byte("%PDF fake")},
		"k-pdfs.pdf/inner.txt":   {Data: []byte("plain text inside the folder")},
		"budget-archive/note.md": {Data: []byte("a budget note")},
	}
}

func TestFilter_DirectoriesSuppressedUnderFilters(t *testing.T) {
	// BS-30: PDFs chosen, no words -> exactly the two PDF files; the folder
	// k-pdfs.pdf is NEVER listed (D-5). Path order is byte order (k-B.PDF
	// before k-a.pdf).
	res, err := Search(t.Context(), oneRootFS2205(tu06Tree()), Options{
		Query: "", Case: CaseSmart,
		FileTypes: []string{"pdfs"},
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(res.Hits) != 2 {
		t.Fatalf("BS-30: want exactly the two PDF files, got %v", hitNames2205(res.Hits))
	}
	if hitNames2205(res.Hits)[0] != "k-B.PDF" || hitNames2205(res.Hits)[1] != "k-a.pdf" {
		t.Fatalf("BS-30: want [k-B.PDF k-a.pdf] in byte order, got %v", hitNames2205(res.Hits))
	}
	for _, h := range res.Hits {
		if h.IsDir {
			t.Fatalf("D-5: a filter is set, so no directory may be listed, got %q", h.Path)
		}
	}

	// T-U-06's traversal half: the pdf-named FOLDER is searched through —
	// its inner.txt is a Documents hit.
	resDocs, err := Search(t.Context(), oneRootFS2205(tu06Tree()), Options{
		Query: "", Case: CaseSmart,
		FileTypes: []string{"documents"},
	})
	if err != nil {
		t.Fatalf("documents search: %v", err)
	}
	found := false
	for _, h := range resDocs.Hits {
		if h.Path == "k-pdfs.pdf/inner.txt" && !h.IsDir {
			found = true
		}
		if h.IsDir {
			t.Fatalf("D-5: directory %q must never be listed under a filter", h.Path)
		}
	}
	if !found {
		t.Fatalf("the folder k-pdfs.pdf must still be traversed: inner.txt missing from %v", hitNames2205(resDocs.Hits))
	}

	// BS-21: folder named like the words ("budget") with a size filter set —
	// the folder is not listed even though its NAME matches the words.
	resBudget, err := Search(t.Context(), oneRootFS2205(tu06Tree()), Options{
		Query: "budget", Case: CaseInsensitive,
		MaxSizeBytes: 1_048_575, HasMaxSizeBytes: true,
	})
	if err != nil {
		t.Fatalf("budget search: %v", err)
	}
	for _, h := range resBudget.Hits {
		if h.IsDir {
			t.Fatalf("BS-21/D-5: folder %q must not be listed while a filter is set", h.Path)
		}
	}
}

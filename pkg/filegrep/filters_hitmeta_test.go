package filegrep

// T-U-09 (library-search-2205-spec.md 16.2, BS-17/BS-24/BS-50): every FILE
// hit carries its size and modification time (name hits and content hits
// alike, D-6/FR-012); directory hits carry neither; the creation time is
// present only while a created bound is set.
//
// RED NOTE: references Hit.Size/ModTime/Created of 15.2. The compile failure
// naming them is this file's saved RED.

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestFilter_HitCarriesSizeAndModTime(t *testing.T) {
	dir := t.TempDir()
	body := "the invoice total is here\nsecond line\n"
	if err := os.WriteFile(filepath.Join(dir, "inv.txt"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	before, after := time.Now().Add(-time.Minute), time.Now().Add(time.Minute)
	mod := before.Add(30 * time.Second) // strictly inside the (before..after) window
	// os.Chtimes(name, atime, mtime): the SECOND time is the modification.
	if err := os.Chtimes(filepath.Join(dir, "inv.txt"), before, mod); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "inv-folder"), 0o700); err != nil {
		t.Fatal(err)
	}

	// Name hit: the query "inv" matches the file's name AND the folder's
	// name (BS-24: "a directory hit (no filter, words match a folder)").
	resName, err := Search(t.Context(), tu01Roots(t, dir), Options{Query: "inv", Case: CaseSmart})
	if err != nil {
		t.Fatalf("name search: %v", err)
	}
	var nameHit, dirHit *Hit
	for i := range resName.Hits {
		h := resName.Hits[i]
		if h.IsDir {
			dirHit = &resName.Hits[i]
		} else {
			nameHit = &resName.Hits[i]
		}
	}
	if nameHit == nil || dirHit == nil {
		t.Fatalf("want one file hit and one directory hit for query %q, got %v", "inv", hitNames2205(resName.Hits))
	}
	if nameHit.Size != int64(len(body)) {
		t.Fatalf("BS-17: name hit size = %d, want %d (the file's exact byte count)", nameHit.Size, len(body))
	}
	if nameHit.ModTime.IsZero() {
		t.Fatal("BS-24: a file hit's modification time must be present (D-6), got the zero time")
	}
	if !nameHit.ModTime.Before(after) || !nameHit.ModTime.After(before) {
		t.Fatalf("BS-24: modification time %v outside the write window (%v..%v)", nameHit.ModTime, before, after)
	}
	if dirHit.Size != 0 || !dirHit.ModTime.IsZero() {
		t.Fatalf("FR-012: a directory hit carries neither size nor modified time, got size=%d mod=%v",
			dirHit.Size, dirHit.ModTime)
	}
	if !nameHit.Created.IsZero() {
		t.Fatal("D-6/FR-012: with NO created bound the creation time must be absent (zero), got a value")
	}

	// Content hit: the word appears only in the text. Same metadata rules.
	resContent, err := Search(t.Context(), tu01Roots(t, dir), Options{Query: "invoice", Case: CaseInsensitive})
	if err != nil {
		t.Fatalf("content search: %v", err)
	}
	var contentHit *Hit
	for i := range resContent.Hits {
		if resContent.Hits[i].Kind == KindContent && !resContent.Hits[i].IsDir {
			contentHit = &resContent.Hits[i]
		}
	}
	if contentHit == nil {
		t.Fatalf("BS-50: want a content hit for %q, got %v", "invoice", hitNames2205(resContent.Hits))
	}
	if contentHit.Path != "inv.txt" || contentHit.Size != int64(len(body)) || contentHit.ModTime.IsZero() {
		t.Fatalf("BS-50/E-23: content hit must carry the same metadata as a name hit, got %+v", *contentHit)
	}
}

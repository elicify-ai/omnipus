package omnpkg

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ExtractOptions control one streaming pass over a package (DLJ-6, DLJ-7).
type ExtractOptions struct {
	// PayloadDir is the staging payload/ folder the listed entries are
	// written into. Empty means verify mode: every check runs and every
	// listed entry is hashed, but nothing is written anywhere.
	PayloadDir string
	// Write reports whether a listed entry belongs to a type this install
	// imports. Entries it rejects are hashed and checked, never written. nil
	// writes every listed entry.
	Write func(name string) bool
	// ImportedOnly writes only entries listed by an element of a type this
	// install imports (importedType: the agent path or a registered kind);
	// the others are hashed, counted and checked, never written (DLJ-6, CA
	// ruling 49). Verify and the upload set it (extractAndCheck).
	ImportedOnly bool
	// Reservation, when set, grows by the manifest's file total (checked
	// arithmetic) before anything is unpacked (LJ-13, DLJ-20): the upload
	// reserved its Content-Length before copying the body. A refusal is
	// insufficient_disk and nothing is unpacked. Every byte unpacked is a
	// counted write on it.
	Reservation *Reservation
}

// ExtractReport is the result of a successful pass.
type ExtractReport struct {
	Manifest *Manifest
	Written  []string // bundle-relative names written under PayloadDir, sorted
	Entries  int      // tar entries read, manifest included
}

// ExtractPackage reads a package in one pass (DLJ-6, DLJ-7): the manifest
// (at most CapManifestBytes), the path-to-element map (a path listed by two
// elements is refused before any entry), the manifest structure rules, the
// checked manifest total, then (when writing) the disk-ledger reservation of
// that total, then every entry with the immediate checks in the landed order
// (LJ-14): entry type -> sparse -> name rules -> canonical-key clash against
// every name seen so far -> declared size against the cap of the listing
// element's kind (CapForElement; an unlisted entry has only the decoded
// cap). The decoded stream, the entry count and the manifest are bounded by
// caps.go. A listed entry is written through one os.Root on PayloadDir
// (files O_CREATE|O_EXCL 0600, folders 0700) and its SHA-256 and size are
// checked against the manifest when it ends; an unlisted entry is hashed and
// dropped. Deferred to the end of the stream: the first unlisted entry, a
// listed entry missing from the stream and the agent layout rules.
//
// The caller owns PayloadDir: on a refusal the files written so far stay and
// the staging Release removes the whole staging folder (LJ-18). A cancelled
// ctx stops the pass at the next entry with ctx.Err().
//
// Content checks that need the written files (record identity, each kind's
// Check over a DiskPayloadSource) run after the pass: VerifyFile and the
// upload call them.
func ExtractPackage(ctx context.Context, r io.Reader, o ExtractOptions) (*ExtractReport, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s, err := openBounded(r, CapDecodedBytes)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	tr := tar.NewReader(s)
	m, err := readManifestEntry(s, tr)
	if err != nil {
		return nil, err
	}
	owners, err := fileOwners(m)
	if err != nil {
		return nil, err
	}
	if err = checkManifestStructure(m); err != nil {
		return nil, err
	}
	total, err := manifestTotal(m)
	if err != nil {
		return nil, err
	}
	x := &extraction{s: s, tr: tr, m: m, owners: owners, write: o.Write, importedOnly: o.ImportedOnly, clash: NewClashSet(), entries: 1}
	if o.PayloadDir != "" {
		if o.Reservation != nil {
			if err = o.Reservation.Grow(total); err != nil {
				return nil, err
			}
		}
		x.res = o.Reservation
		if x.root, err = openPayloadRoot(o.PayloadDir); err != nil {
			return nil, err
		}
		defer x.root.Close()
	}
	if err = x.run(ctx); err != nil {
		return nil, err
	}
	sort.Strings(x.written)
	return &ExtractReport{Manifest: m, Written: x.written, Entries: x.entries}, nil
}

// manifestTotal sums the manifest's file sizes with checked arithmetic. The
// manifest is untrusted: a negative size is not a package, and a total over
// the decoded cap (which no stream could deliver) is refused before any sum
// can overflow (grill LJ-R07). Both modes apply it, so Verify and the upload
// refuse alike.
func manifestTotal(m *Manifest) (int64, error) {
	var total int64
	for _, name := range sortedFileNames(m.Files) {
		size := m.Files[name].Size
		if size < 0 {
			return 0, newErr(CodeNotAPackage, "file", name, "reason", "the manifest lists a negative file size")
		}
		if size > CapDecodedBytes-total {
			return 0, tooLarge(LimitDecoded)
		}
		total += size
	}
	return total, nil
}

// openPayloadRoot creates the payload folder (0700) and opens it as the only
// root writes may use.
func openPayloadRoot(dir string) (*os.Root, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("omnpkg: create payload folder: %w", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: open payload folder: %w", err)
	}
	return root, nil
}

// extraction is the state of one pass.
type extraction struct {
	s             *boundedStream
	tr            *tar.Reader
	m             *Manifest
	owners        map[string]string // listed path -> type of the listing element
	root          *os.Root          // nil in verify mode
	res           *Reservation      // counts the bytes written; may be nil
	write         func(string) bool
	importedOnly  bool
	clash         *ClashSet
	entries       int
	seen          map[string]bool
	written       []string
	firstUnlisted string
}

func (x *extraction) run(ctx context.Context) error {
	x.seen = make(map[string]bool, len(x.m.Files))
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := x.tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return x.s.classify(err)
		}
		x.entries++
		if x.entries > CapEntries {
			return tooLarge(LimitEntries)
		}
		if err = x.entry(hdr); err != nil {
			return err
		}
	}
	// The whole decoded stream counts, padding after the tar end included.
	if _, err := io.Copy(io.Discard, x.s); err != nil {
		return x.s.classify(err)
	}
	if x.firstUnlisted != "" {
		return newErr(CodeManifestMismatch, "file", x.firstUnlisted, "reason", "entry not listed in the manifest")
	}
	for _, name := range sortedFileNames(x.m.Files) {
		if !x.seen[name] {
			return newErr(CodeManifestMismatch, "file", name, "reason", "listed entry missing from the package")
		}
	}
	return checkAgentLayouts(x.m)
}

// capFor is the per-file cap of name: the cap of the kind of the element
// that lists it (DLJ-8), or the decoded cap for an unlisted name and for an
// end-of-chat summary, which the import leaves out by name when it is too long.
func (x *extraction) capFor(name string) EntryCap {
	if typ, ok := x.owners[name]; ok && (typ != ElementTypeAgentMemory || !memoryIsSummary(name)) {
		return CapForElement(typ)
	}
	return decodedCap
}

// tooLargeEntry is the refusal of the entry name over entryCap. A memory
// file is named, so the answer can say which note it is.
func tooLargeEntry(entryCap EntryCap, name string) *PackageError {
	if entryCap.Limit == limitFile && entryCap.Type == ElementTypeAgentMemory {
		return memoryTooLarge(name, entryCap.MaxBytes)
	}
	return entryCap.refusal()
}

// entry applies the immediate checks to one entry and consumes its body.
func (x *extraction) entry(hdr *tar.Header) error {
	isDir := hdr.Typeflag == tar.TypeDir
	if !SafeEntryType(hdr.Typeflag) {
		return newErr(CodeUnsafeEntryType, "file", hdr.Name)
	}
	if isSparse(hdr) {
		return newErr(CodeUnsafeEntryType, "file", hdr.Name, "reason", "sparse entry")
	}
	if ok, reason := checkEntryName(hdr.Name, isDir); !ok {
		return unsafePath(hdr.Name, reason)
	}
	if err := x.clash.Add(hdr.Name, isDir); err != nil {
		return err
	}
	entryCap := x.capFor(hdr.Name)
	if hdr.Size > entryCap.MaxBytes {
		return tooLargeEntry(entryCap, hdr.Name)
	}
	if isDir {
		return nil
	}
	fi, listed := x.m.Files[hdr.Name]
	if !listed {
		if x.firstUnlisted == "" {
			x.firstUnlisted = hdr.Name
		}
		_, _, err := x.copyBody(io.Discard, entryCap)
		return err
	}
	x.seen[hdr.Name] = true
	if hdr.Size != fi.Size {
		return newErr(CodeChecksumMismatch, "file", hdr.Name, "reason", "size differs from the manifest")
	}
	return x.listed(hdr.Name, fi, entryCap, hdr.ModTime)
}

// listed writes (or, in verify mode or for a type not imported, only
// hashes) one listed entry and checks it against the manifest.
func (x *extraction) listed(name string, fi FileInfo, entryCap EntryCap, entryTime time.Time) error {
	dst := io.Discard
	var f *os.File
	if x.root != nil && (x.write == nil || x.write(name)) && (!x.importedOnly || importedType(x.owners[name])) {
		var err error
		if f, err = createExclusive(x.root, name); err != nil {
			return err
		}
		dst = countedWriter{w: f, r: x.res}
	}
	n, sum, err := x.copyBody(dst, entryCap)
	if f != nil {
		if cerr := f.Close(); err == nil && cerr != nil {
			err = fmt.Errorf("omnpkg: unpack %s: %w", name, cerr)
		}
	}
	if err != nil {
		return err
	}
	if n != fi.Size || hex.EncodeToString(sum.Sum(nil)) != fi.SHA256 {
		return newErr(CodeChecksumMismatch, "file", name, "reason", "sha256 differs from the manifest")
	}
	if f != nil {
		x.written = append(x.written, name)
		if x.owners[name] == ElementTypeAgentMemory {
			// The staged file carries the entry's time to the import, which
			// gives it to the memory file (payloadEntryTime). A time that
			// can't be right is kept as "none".
			if !entryTimePossible(entryTime, time.Now()) {
				entryTime = time.Unix(0, 0)
			}
			if terr := x.root.Chtimes(filepath.FromSlash(name), entryTime, entryTime); terr != nil {
				return fmt.Errorf("omnpkg: unpack %s: keep its time: %w", name, terr)
			}
		}
	}
	return nil
}

// entryTimeFloor is the earliest time of an archive entry taken as a file's
// own time; anything before it is no time at all.
var entryTimeFloor = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// entryTimePossible reports a time a memory file may have had: not before
// 1980 and not after now.
func entryTimePossible(t, now time.Time) bool {
	return !t.Before(entryTimeFloor) && !t.After(now)
}

// copyBody copies the current entry into dst, hashing and counting the
// bytes, bounded to the entry's cap. Read failures are classified like the
// landed reader's; write failures are returned as they are.
func (x *extraction) copyBody(dst io.Writer, entryCap EntryCap) (int64, hash.Hash, error) {
	h := sha256.New()
	src := &countingReader{r: io.LimitReader(x.tr, entryCap.MaxBytes+1)}
	n, err := io.Copy(io.MultiWriter(dst, h), src)
	if err != nil {
		var se *sourceReadError
		if errors.As(err, &se) {
			return n, h, x.s.classify(se.err)
		}
		return n, h, fmt.Errorf("omnpkg: unpack entry: %w", err)
	}
	if n > entryCap.MaxBytes {
		return n, h, entryCap.refusal()
	}
	return n, h, nil
}

// createExclusive creates name (a checked bundle path) inside root with its
// folders: never following a link out of root, never replacing a file.
func createExclusive(root *os.Root, name string) (*os.File, error) {
	osName := filepath.FromSlash(name)
	if dir := path.Dir(name); dir != "." {
		if err := root.MkdirAll(filepath.FromSlash(dir), 0o700); err != nil {
			return nil, fmt.Errorf("omnpkg: unpack %s: %w", name, err)
		}
	}
	f, err := root.OpenFile(osName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: unpack %s: %w", name, err)
	}
	return f, nil
}

// checkEntryName applies the name rules of LJ-15 to one tar entry name: a
// regular file must not end in "/", a folder's one trailing "/" is dropped,
// then the path goes through the one safe-file-name seam.
func checkEntryName(name string, isDir bool) (ok bool, reason string) {
	if !isDir && strings.HasSuffix(name, "/") {
		return false, "trailing_slash"
	}
	if isDir {
		name = strings.TrimSuffix(name, "/")
	}
	return safePackagePath(name)
}

// safePackagePath is the ONE seam to the safe-file-name function (CA F6,
// ruling 32): BE1's SafePackagePath in paths.go. No second name function
// exists (LJT-31).
var safePackagePath = SafePackagePath

// safeFileName is the one-segment name check (the private store's names):
// BE1's SafeFileName in paths.go (CA F6, ruling 32).
var safeFileName = SafeFileName

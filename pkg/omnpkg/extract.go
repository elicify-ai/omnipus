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
	// Reservation, when set, grows by the manifest's file total (checked
	// arithmetic) before anything is unpacked (LJ-13, DLJ-20): the upload
	// reserved its Content-Length before copying the body. A refusal is
	// insufficient_disk and nothing is unpacked.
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
	x := &extraction{s: s, tr: tr, m: m, owners: owners, write: o.Write, clash: NewClashSet(), entries: 1}
	if o.PayloadDir != "" {
		if o.Reservation != nil {
			if err = o.Reservation.Grow(total); err != nil {
				return nil, err
			}
		}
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
	write         func(string) bool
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
// that lists it (DLJ-8), or the decoded cap for an unlisted name.
func (x *extraction) capFor(name string) EntryCap {
	if typ, ok := x.owners[name]; ok {
		return CapForElement(typ)
	}
	return decodedCap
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
		return entryCap.refusal()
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
	return x.listed(hdr.Name, fi, entryCap)
}

// listed writes (or, in verify mode or for a type not imported, only
// hashes) one listed entry and checks it against the manifest.
func (x *extraction) listed(name string, fi FileInfo, entryCap EntryCap) error {
	dst := io.Discard
	var f *os.File
	if x.root != nil && (x.write == nil || x.write(name)) {
		var err error
		if f, err = createExclusive(x.root, name); err != nil {
			return err
		}
		dst = f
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
	}
	return nil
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

// safePackagePath is the ONE seam to the safe-file-name function. CA F6:
// the function lives in the base (BE1, omnpkg.SafePackagePath in paths.go).
// Until the INTERFACE commit has it, this points at localSafePackagePath;
// at the rebase the seam is set to SafePackagePath and the local copy is
// deleted (no second name function survives the landing, LJT-31).
var safePackagePath = localSafePackagePath

// safeFileName is the one-segment name check (the private store's names); it
// points at BE1's SafeFileName once paths.go has it (CA F6).
var safeFileName = localSafeFileName

// localSafePackagePath is the temporary stand-in for BE1's SafePackagePath:
// the LJ-15 refused-name list with its reasons.
func localSafePackagePath(p string) (bool, string) {
	switch {
	case p == "":
		return false, "empty"
	case strings.HasPrefix(p, "/"):
		return false, "absolute"
	case hasDriveLetter(p):
		return false, "drive_letter"
	}
	for _, seg := range strings.Split(p, "/") {
		if ok, reason := localSafeFileName(seg); !ok {
			return false, reason
		}
	}
	return true, ""
}

// localSafeFileName checks one path segment (see localSafePackagePath).
func localSafeFileName(seg string) (bool, string) {
	if seg == "" {
		return false, "empty_segment" // CA ruling 3 Dec 17:25Z
	}
	if seg == "." || seg == ".." {
		return false, "dot_segment"
	}
	for _, r := range seg {
		switch {
		case r < 0x20 || r == 0x7f:
			return false, "control_char"
		case r == '\\':
			return false, "backslash"
		case r == ':':
			return false, "colon"
		}
	}
	stem := strings.ToUpper(seg)
	if i := strings.IndexByte(stem, '.'); i >= 0 {
		stem = stem[:i]
	}
	switch stem {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return false, "reserved_name"
	}
	if last := seg[len(seg)-1]; last == '.' || last == ' ' {
		return false, "trailing_dot_or_space"
	}
	return true, ""
}

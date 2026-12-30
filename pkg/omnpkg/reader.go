package omnpkg

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// errDecodedLimit is the sentinel the counting reader returns once the decoded
// stream passes its bound.
var errDecodedLimit = errors.New("omnpkg: decoded stream over the limit")

// boundedStream is the decoded side of a package: zstd with the FR-008 decoder
// limits, wrapped in a counter over every decoded byte (tar headers and
// padding included). It remembers the first underlying error so a failure is
// classified by its cause, whatever archive/tar turns it into.
type boundedStream struct {
	dec      *zstd.Decoder
	max      int64
	n        int64
	exceeded bool
	cause    error
}

func openBounded(r io.Reader, maxDecoded int64) (*boundedStream, error) {
	// Hide any Bytes()/Len() method of r: the decoder would otherwise decode
	// a small in-memory buffer whole (up to MaxDecoderMemory) before the
	// counter could stop it.
	dec, err := zstd.NewReader(struct{ io.Reader }{r},
		zstd.WithDecoderMaxWindow(MaxDecoderWindow),
		zstd.WithDecoderMaxMemory(MaxDecoderMemory),
		zstd.WithDecoderConcurrency(1),
	)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: open zstd decoder: %w", err)
	}
	return &boundedStream{dec: dec, max: maxDecoded}, nil
}

func (s *boundedStream) Read(p []byte) (int, error) {
	if s.exceeded {
		return 0, errDecodedLimit
	}
	n, err := s.dec.Read(p)
	s.n += int64(n)
	if s.n > s.max {
		s.exceeded = true
		return 0, errDecodedLimit
	}
	if err != nil && !errors.Is(err, io.EOF) && s.cause == nil {
		s.cause = err
	}
	return n, err
}

func (s *boundedStream) Close() { s.dec.Close() }

// classify maps a read failure to its wire refusal: a decoder limit is
// package_too_large (naming the limit), anything else not_a_package.
func (s *boundedStream) classify(err error) error {
	if s.exceeded || errors.Is(err, errDecodedLimit) {
		return tooLarge(LimitDecoded)
	}
	for _, e := range []error{s.cause, err} {
		switch {
		case e == nil:
		case errors.Is(e, zstd.ErrWindowSizeExceeded):
			return tooLarge(LimitWindow)
		case errors.Is(e, zstd.ErrDecoderSizeExceeded):
			return tooLarge(LimitDecoded)
		}
	}
	return newErr(CodeNotAPackage, "reason", "not a zstd-compressed tar package")
}

// readManifestEntry reads the first tar entry, which must be a regular
// manifest.json of at most CapManifestBytes, and parses and validates it.
func readManifestEntry(s *boundedStream, tr *tar.Reader) (*Manifest, error) {
	hdr, err := tr.Next()
	if err != nil {
		return nil, s.classify(err)
	}
	if hdr.Name != ManifestEntry || (hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA) { //nolint:staticcheck // TypeRegA: old regular-file flag
		return nil, newErr(CodeNotAPackage, "reason", "the first entry is not manifest.json")
	}
	if isSparse(hdr) {
		return nil, newErr(CodeUnsafeEntryType, "file", hdr.Name, "reason", "sparse entry")
	}
	if hdr.Size > CapManifestBytes {
		return nil, tooLarge(LimitManifest)
	}
	raw, err := io.ReadAll(io.LimitReader(tr, CapManifestBytes+1))
	if err != nil {
		return nil, s.classify(err)
	}
	if int64(len(raw)) > CapManifestBytes {
		return nil, tooLarge(LimitManifest)
	}
	return parseManifest(raw)
}

// parseManifest applies the manifest-only rules: JSON object, format,
// format_version (FR-004) and agent element schema (FR-005). Unknown fields
// are ignored.
func parseManifest(raw []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, newErr(CodeNotAPackage, "reason", "manifest.json is not a valid manifest")
	}
	if m.Format != FormatName {
		return nil, newErr(CodeNotAPackage, "reason", "manifest format is not omnpkg")
	}
	if m.FormatVersion < 1 {
		return nil, newErr(CodeNotAPackage, "reason", "manifest format_version is missing or below 1")
	}
	// Readers accept formats 1 to 4 and refuse 5 and above (base BASE-01,
	// I20: this switch and the writer's are one commit).
	if m.FormatVersion > FormatVersionBuiltInMemory {
		return nil, newErr(CodePackageTooNew, "format_version", fmt.Sprint(m.FormatVersion))
	}
	if err := checkManifestRefs(&m); err != nil {
		return nil, err
	}
	// Format 1 wrote scope custom for its one agent: it is read as agents
	// (B2A-09), so every reader sees one scope for agent bundles.
	if m.FormatVersion == 1 && m.Scope == ScopeCustom {
		m.Scope = ScopeAgents
	}
	for i := range m.Elements {
		el := &m.Elements[i]
		if el.Type != ElementTypeAgent {
			continue
		}
		// CA ruling 151 Q1: an agent element written without a ref (formats 1
		// and 2) gets "<type>:<source_id>", the rule checkManifestRefs applies
		// to format 3 (elementRef), so every reader (CheckDecisions, the plan
		// digest, the kinds) sees one value. The package file is not changed.
		if el.Ref == "" {
			el.Ref = elementRef(*el)
		}
		if el.Schema > AgentSchemaVersion {
			return nil, newErr(CodeElementSchemaTooNew, "element", el.SourceID, "schema", fmt.Sprint(el.Schema))
		}
		if el.Schema < 1 {
			return nil, newErr(CodeInvalidElement, "element", el.SourceID, "reason", "schema below 1")
		}
	}
	return &m, nil
}

// ReadManifest reads and validates ONLY the manifest: first entry, bounded
// manifest size, format, format_version and element schema rules (FR-001,
// FR-004, FR-005); unknown fields ignored. The payload is never read.
func ReadManifest(r io.Reader) (*Manifest, error) {
	s, err := openBounded(r, CapDecodedBytes)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	return readManifestEntry(s, tar.NewReader(s))
}

// Inspect reads only the bounded manifest and makes no integrity claim
// (FR-052); it writes nothing and needs no gateway.
func Inspect(r io.Reader) (*Manifest, error) { return ReadManifest(r) }

// VerifyReport lists the payload files whose checksums verified.
type VerifyReport struct {
	FilesVerified []string
}

// Verify performs every format check (FR-001–FR-009, FR-052) and names the
// failing file.
func Verify(r io.Reader) (*VerifyReport, error) {
	m, payload, err := ReadPackage(r)
	if err != nil {
		return nil, err
	}
	files := make([]string, 0, len(payload))
	for name := range m.Files {
		files = append(files, name)
	}
	sort.Strings(files)
	return &VerifyReport{FilesVerified: files}, nil
}

// ReadPackage performs every format check and returns the manifest and the
// decoded payload files keyed by entry path (the upload-side reader, FR-020).
// Element content rules (record JSON, types) are ValidateElements'.
func ReadPackage(r io.Reader) (*Manifest, map[string][]byte, error) {
	s, err := openBounded(r, MaxDecodedBytes)
	if err != nil {
		return nil, nil, err
	}
	defer s.Close()
	tr := tar.NewReader(s)
	m, err := readManifestEntry(s, tr)
	if err != nil {
		return nil, nil, err
	}
	if _, err = fileOwners(m); err != nil {
		return nil, nil, err
	}
	if err = checkManifestStructure(m); err != nil {
		return nil, nil, err
	}
	payload, err := readPayload(s, tr, m)
	if err != nil {
		return nil, nil, err
	}
	if err = checkMemoryFileSizes(m, payload); err != nil {
		return nil, nil, err
	}
	if err = checkAgentLayouts(m); err != nil {
		return nil, nil, err
	}
	if err = checkRecordIdentity(m, payload); err != nil {
		return nil, nil, err
	}
	return m, payload, nil
}

// readPayload reads every entry after the manifest with the entry-count,
// entry-type, path, size and checksum checks, then reconciles the listing
// (FR-003, FR-007, FR-008). Unlisted entries are counted but never kept.
func readPayload(s *boundedStream, tr *tar.Reader, m *Manifest) (map[string][]byte, error) {
	payload := make(map[string][]byte, len(m.Files))
	seen := map[string]bool{ManifestEntry: true}
	entries := 1
	firstUnlisted := ""
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, s.classify(err)
		}
		entries++
		if entries > CapEntries {
			return nil, tooLarge(LimitEntries)
		}
		if err = checkEntryHeader(hdr, seen); err != nil {
			return nil, err
		}
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		fi, listed := m.Files[hdr.Name]
		if !listed {
			if firstUnlisted == "" {
				firstUnlisted = hdr.Name
			}
			if err = discardEntry(s, tr); err != nil {
				return nil, err
			}
			continue
		}
		body, err := readListedEntry(s, tr, hdr, fi)
		if err != nil {
			return nil, err
		}
		payload[hdr.Name] = body
	}
	// FR-008 counts the whole decoded stream, not just the tar: read what
	// follows the end-of-archive marker through the counter too.
	if _, err := io.Copy(io.Discard, s); err != nil {
		return nil, s.classify(err)
	}
	if firstUnlisted != "" {
		return nil, newErr(CodeManifestMismatch, "file", firstUnlisted, "reason", "entry not listed in the manifest")
	}
	for _, name := range sortedFileNames(m.Files) {
		if _, ok := payload[name]; !ok {
			return nil, newErr(CodeManifestMismatch, "file", name, "reason", "listed entry missing from the package")
		}
	}
	return payload, nil
}

// checkEntryHeader applies the universal checks to one entry header: safe
// type, not sparse, safe path, no duplicate path, and the declared size
// against the entry's FR-008 cap, all before any byte of the entry is read.
func checkEntryHeader(hdr *tar.Header, seen map[string]bool) error {
	if !SafeEntryType(hdr.Typeflag) {
		return newErr(CodeUnsafeEntryType, "file", hdr.Name)
	}
	if isSparse(hdr) {
		return newErr(CodeUnsafeEntryType, "file", hdr.Name, "reason", "sparse entry")
	}
	if UnsafeEntryPath(hdr.Name) {
		return newErr(CodeUnsafePath, "file", hdr.Name)
	}
	if seen[hdr.Name] {
		return newErr(CodeUnsafeEntryType, "file", hdr.Name, "reason", "duplicate path")
	}
	seen[hdr.Name] = true
	if hdr.Size > entryCap(hdr.Name) {
		return tooLarge(entryLimit(hdr.Name))
	}
	return nil
}

// isSparse reports a sparse entry: the old GNU 'S' typeflag, or a PAX header
// carrying GNU.sparse.* records (formats 0.0, 0.1 and 1.0). archive/tar
// expands a sparse entry's holes into zero bytes that never pass through the
// decoded stream, so the decoded-stream counter cannot bound them; FR-003
// allows only regular files and directories, and a sparse file is neither.
func isSparse(hdr *tar.Header) bool {
	if hdr.Typeflag == tar.TypeGNUSparse {
		return true
	}
	for k := range hdr.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") {
			return true
		}
	}
	return false
}

// entryCap is the largest size an entry at name may declare or yield
// (FR-008): 1 MiB for an agent-owned file, otherwise the 256 MiB decoded
// stream, which no single entry can exceed.
func entryCap(name string) int64 {
	if strings.HasPrefix(name, AgentsPrefix) && len(name) > len(AgentsPrefix) {
		return MaxAgentFileBytes
	}
	return MaxDecodedBytes
}

// entryLimit names the FR-008 limit entryCap applies to name.
func entryLimit(name string) string {
	if entryCap(name) == MaxAgentFileBytes {
		return LimitAgentFile
	}
	return LimitDecoded
}

// readEntryBounded reads the current entry through a reader capped at its
// FR-008 cap plus one byte, so an entry that yields more than its cap is
// refused without buffering the excess.
func readEntryBounded(s *boundedStream, tr *tar.Reader, name string) ([]byte, error) {
	limit := entryCap(name)
	body, err := io.ReadAll(io.LimitReader(tr, limit+1))
	if err != nil {
		return nil, s.classify(err)
	}
	if int64(len(body)) > limit {
		return nil, tooLarge(entryLimit(name))
	}
	return body, nil
}

// discardEntry reads an unlisted entry to its end under the same bound as a
// listed one; its bytes are counted, never kept.
func discardEntry(s *boundedStream, tr *tar.Reader) error {
	n, err := io.Copy(io.Discard, io.LimitReader(tr, MaxDecodedBytes+1))
	if err != nil {
		return s.classify(err)
	}
	if n > MaxDecodedBytes {
		return tooLarge(LimitDecoded)
	}
	return nil
}

// readListedEntry reads a listed entry and checks its size and SHA-256
// against the manifest, naming the file on a mismatch.
func readListedEntry(s *boundedStream, tr *tar.Reader, hdr *tar.Header, fi FileInfo) ([]byte, error) {
	if hdr.Size != fi.Size {
		return nil, newErr(CodeChecksumMismatch, "file", hdr.Name, "reason", "size differs from the manifest")
	}
	body, err := readEntryBounded(s, tr, hdr.Name)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	if hex.EncodeToString(sum[:]) != fi.SHA256 {
		return nil, newErr(CodeChecksumMismatch, "file", hdr.Name, "reason", "sha256 differs from the manifest")
	}
	return body, nil
}

func sortedFileNames(files map[string]FileInfo) []string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// fileOwners maps every path the elements list to the type of the element
// that lists it (DLJ-8). A path listed twice, by two elements or twice by
// one, is refused manifest_mismatch reason "listed twice" before any entry
// is read (base S6 "Listed twice", LJ R4).
func fileOwners(m *Manifest) (map[string]string, error) {
	owners := make(map[string]string, len(m.Files))
	for _, el := range m.Elements {
		for _, f := range el.Files {
			if _, dup := owners[f]; dup {
				return nil, newErr(CodeManifestMismatch, "file", f, "reason", "listed twice")
			}
			owners[f] = el.Type
		}
	}
	return owners, nil
}

// VerifyFile is the streaming Verify (DLJ-7, LJ-19): the extraction checker
// unpacks the package at path into workDir/payload (a folder it creates and
// that must not exist yet), the deferred content checks run over the
// unpacked files, and the payload folder is removed on success and on every
// failure. It takes no staging slot and writes nothing else. The CLI passes
// a 0700 temp folder; the gateway a run folder under backups/.exports/.
//
// Each registered kind's Check runs over a DiskPayloadSource on the
// unpacked files.
func VerifyFile(ctx context.Context, path, workDir string) (rep *VerifyReport, err error) {
	payloadDir := filepath.Join(workDir, "payload")
	if err = os.Mkdir(payloadDir, 0o700); err != nil {
		return nil, fmt.Errorf("omnpkg: verify work folder: %w", err)
	}
	defer func() {
		if rerr := os.RemoveAll(payloadDir); rerr != nil {
			rep = nil
			err = errors.Join(err, fmt.Errorf("omnpkg: remove verify work folder: %w", rerr))
		}
	}()
	x, err := extractAndCheck(ctx, path, payloadDir, nil)
	if err != nil {
		return nil, err
	}
	return &VerifyReport{FilesVerified: sortedFileNames(x.Manifest.Files)}, nil
}

// checkKindsOnDisk runs each registered kind's Check over a DiskPayloadSource
// on the unpacked files (DLJ-7); an integrity error any Check met while
// reading fails the verify even if the kind returned nil (DLJ-18 (4)).
func checkKindsOnDisk(m *Manifest, payloadDir string) error {
	src, err := OpenDiskPayload(payloadDir, m)
	if err != nil {
		return err
	}
	defer src.Close()
	for _, el := range m.Elements {
		k, ok := KindOf(el.Type)
		if !ok {
			continue
		}
		if err = k.Check(el, m, src); err != nil {
			return err
		}
		if err = src.IntegrityErr(); err != nil {
			return err
		}
	}
	return nil
}

// checkRecordIdentityOnDisk runs the landed record identity rule over the
// agent records unpacked under payloadDir (each at most the agent file cap,
// checked by the extraction).
func checkRecordIdentityOnDisk(m *Manifest, payloadDir string) error {
	root, err := os.OpenRoot(payloadDir)
	if err != nil {
		return fmt.Errorf("omnpkg: open verify payload: %w", err)
	}
	defer root.Close()
	records := map[string][]byte{}
	for _, el := range m.Elements {
		if el.Type != ElementTypeAgent {
			continue
		}
		name := agentRecordPath(el.SourceID)
		if _, listed := m.Files[name]; !listed {
			continue
		}
		raw, err := root.ReadFile(filepath.FromSlash(name))
		if err != nil {
			return fmt.Errorf("omnpkg: read unpacked record %s: %w", name, err)
		}
		records[name] = raw
	}
	return checkRecordIdentity(m, records)
}

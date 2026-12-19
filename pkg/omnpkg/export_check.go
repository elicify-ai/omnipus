package omnpkg

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sort"
	"strconv"
)

// checkExport reads the packed bundle at path with the importer's rules
// before any audit entry or byte leaves the server (DLJ-19, LJ-06): the
// bundle file size, then one hash-and-discard pass of the extraction checker
// (decoded bytes with headers and padding, manifest bytes, entry count,
// per-file caps by the listing element's kind, the safe-path rules,
// archive-wide canonical clashes, entry types), then the landed agent record
// identity rule and each registered kind's Check over a PayloadSource whose
// Open is the captures' own BundleFile.Open (memory or private spill; no
// second copy and no payload tree; base S6, LJ3-01).
//
// A size refusal is export_too_large with the reader's details (limit,
// type); any other refusal keeps the reader's or the kind's own code.
func checkExport(ctx context.Context, path string, elements []BundleElement) error {
	st, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("%w: omnpkg: stat the packed bundle: %w", newErr(codeExportWriteFailed), err)
	}
	if st.Size() > CapBundleBytes {
		return newErr(CodeExportTooLarge, "limit", "size", "count", strconv.FormatInt(st.Size(), 10),
			"limit_bytes", strconv.FormatInt(CapBundleBytes, 10))
	}
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("%w: omnpkg: open the packed bundle: %w", newErr(codeExportWriteFailed), err)
	}
	defer f.Close()
	rep, err := ExtractPackage(ctx, f, ExtractOptions{})
	if err != nil {
		return asExportRefusal(err)
	}
	src, err := newCapturePayload(rep.Manifest, elements)
	if err != nil {
		return err
	}
	if err = checkCapturedRecordIdentity(rep.Manifest, src); err != nil {
		return err
	}
	for _, el := range rep.Manifest.Elements {
		k, ok := KindOf(el.Type)
		if !ok {
			continue
		}
		if err = k.Check(el, rep.Manifest, src); err != nil {
			return err
		}
	}
	return nil
}

// asExportRefusal turns the reader's package_too_large into export_too_large
// with the same details; every other error passes unchanged.
func asExportRefusal(err error) error {
	var pe *PackageError
	if !errors.As(err, &pe) || pe.Code != CodePackageTooLarge {
		return err
	}
	kv := make([]string, 0, 2*len(pe.Detail))
	keys := make([]string, 0, len(pe.Detail))
	for k := range pe.Detail {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		kv = append(kv, k, pe.Detail[k])
	}
	return newErr(CodeExportTooLarge, kv...)
}

// capturePayload is the PayloadSource of an export check: the listed files
// of the packed manifest, each opened through the capture that wrote it.
type capturePayload struct {
	m     *Manifest
	files map[string]BundleFile
	paths []string
}

// newCapturePayload maps every file the packed manifest lists to the capture
// that wrote it. A listed file with no capture, or a capture whose size or
// hash differs from its manifest row, is an internal write failure: the
// writer and the manifest disagree.
func newCapturePayload(m *Manifest, elements []BundleElement) (*capturePayload, error) {
	files := make(map[string]BundleFile)
	for _, be := range elements {
		for _, f := range be.Files {
			files[f.Path] = f
		}
	}
	paths := sortedFileNames(m.Files)
	for _, p := range paths {
		f, ok := files[p]
		if !ok || f.Size != m.Files[p].Size || f.SHA256 != m.Files[p].SHA256 {
			return nil, fmt.Errorf("%w: omnpkg: %s in the packed bundle has no matching capture", newErr(codeExportWriteFailed), p)
		}
	}
	return &capturePayload{m: m, files: files, paths: paths}, nil
}

func (c *capturePayload) Paths() []string { return append([]string(nil), c.paths...) }

func (c *capturePayload) Size(path string) (int64, bool) {
	fi, ok := c.m.Files[path]
	return fi.Size, ok
}

func (c *capturePayload) Open(path string) (io.ReadCloser, error) {
	if _, ok := c.m.Files[path]; !ok {
		return nil, fmt.Errorf("omnpkg: %s is not in the bundle: %w", path, fs.ErrNotExist)
	}
	return c.files[path].Open()
}

// checkCapturedRecordIdentity runs the landed record identity rule over the
// captured agent records (each at most the agent file cap, already checked
// by the extraction pass).
func checkCapturedRecordIdentity(m *Manifest, src *capturePayload) error {
	records := map[string][]byte{}
	for _, el := range m.Elements {
		if el.Type != ElementTypeAgent {
			continue
		}
		p := agentRecordPath(el.SourceID)
		if _, ok := m.Files[p]; !ok {
			continue
		}
		r, err := src.Open(p)
		if err != nil {
			return fmt.Errorf("%w: omnpkg: read the captured record %s: %w", newErr(codeExportWriteFailed), p, err)
		}
		b, err := io.ReadAll(io.LimitReader(r, MaxAgentFileBytes+1))
		if cerr := r.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fmt.Errorf("%w: omnpkg: read the captured record %s: %w", newErr(codeExportWriteFailed), p, err)
		}
		records[p] = b
	}
	return checkRecordIdentity(m, records)
}

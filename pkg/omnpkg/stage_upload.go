package omnpkg

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
)

// Names inside an upload's staging folder (DLJ-6): the copied body and the
// unpacked payload tree.
const (
	StagedPackageName = "package.omnpkg"
	StagedPayloadDir  = "payload"
)

// limitBundle is details.limit of an upload body over CapBundleBytes
// (amendment A3, requested of the base contract; BE1's exported constant
// replaces it when the contract has it).
const limitBundle = "bundle"

// uploadBodyCap is the upload body cap. It is CapBundleBytes in production;
// only an internal test lowers it, so the over-cap path is proven without
// writing 8 GiB to disk.
var uploadBodyCap = CapBundleBytes

// SetUploadBodyCapForTest lowers the upload body cap for a test that must
// drive a body over the cap without writing CapBundleBytes to disk (a body
// with no declared length; large files LJ-13). It returns the restore
// function; production never calls it.
func SetUploadBodyCapForTest(n int64) (restore func()) {
	prev := uploadBodyCap
	uploadBodyCap = n
	return func() { uploadBodyCap = prev }
}

// UploadBodyCap is the upload body cap in force (CapBundleBytes unless a
// test lowered it).
func UploadBodyCap() int64 { return uploadBodyCap }

// StageOptions are one upload's inputs besides its body.
type StageOptions struct {
	// ContentLength is the request's declared body length, or -1 when the
	// request declares none.
	ContentLength int64
	// Ledger is the data folder's disk ledger (DLJ-20).
	Ledger *DiskLedger
}

// StagedUpload is a checked upload in its staging folder.
type StagedUpload struct {
	Manifest    *Manifest
	PackagePath string // dir/package.omnpkg
	PayloadDir  string // dir/payload
	Written     []string
}

// StageUpload copies an upload into the staging folder dir and checks it
// (large files LJ-13, DLJ-6, DLJ-20, LJ-12):
//  1. a declared length over the bundle cap is refused before the first
//     byte (413 package_too_large, limit "bundle", limit_bytes);
//  2. the ledger reserves the declared length (the bundle cap when none is
//     declared) before the first byte is copied (507 insufficient_disk,
//     nothing copied);
//  3. the body is copied to dir/package.omnpkg (0600, exclusive create),
//     at most the bundle cap (more is the same 413);
//  4. the package-operation slot is taken (it waits, never refuses, LJ-12);
//  5. the extraction checker unpacks into dir/payload, growing the
//     reservation by the manifest's file total first, then the deferred
//     content checks run over the unpacked files: the same checks, codes
//     and order as Verify (LJ-19, checkUnpacked).
//
// The reservation is released when StageUpload returns: what was written is
// then on disk and counted by the free space itself. A cancelled ctx stops
// the copy or the extraction with ctx.Err(). On any refusal the caller
// releases the staging folder (the landed Release, LJ-18); StageUpload
// writes nothing outside dir.
func StageUpload(ctx context.Context, body io.Reader, dir string, o StageOptions) (*StagedUpload, error) {
	if o.Ledger == nil {
		return nil, errors.New("omnpkg: stage upload: no disk ledger")
	}
	if o.ContentLength > uploadBodyCap {
		return nil, bundleTooLarge()
	}
	want := o.ContentLength
	if want < 0 {
		want = uploadBodyCap
	}
	res, err := o.Ledger.Reserve(want)
	if err != nil {
		return nil, err
	}
	defer func() {
		// Nothing to remove: the staging folder is the registry's (LJ-18).
		_ = res.Release(nil)
	}()
	up := &StagedUpload{
		PackagePath: filepath.Join(dir, StagedPackageName),
		PayloadDir:  filepath.Join(dir, StagedPayloadDir),
	}
	if err = copyUploadBody(ctx, body, up.PackagePath, res); err != nil {
		return nil, err
	}
	release, err := AcquirePackageOp(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	if err = os.Mkdir(up.PayloadDir, 0o700); err != nil {
		return nil, fmt.Errorf("omnpkg: stage upload: payload folder: %w", err)
	}
	x, err := extractAndCheck(ctx, up.PackagePath, up.PayloadDir, res)
	if err != nil {
		return nil, err
	}
	up.Manifest, up.Written = x.Manifest, x.Written
	return up, nil
}

// bundleTooLarge is the refusal of an upload body over the bundle cap.
func bundleTooLarge() *PackageError {
	return newErr(CodePackageTooLarge, "limit", limitBundle,
		"limit_bytes", strconv.FormatInt(uploadBodyCap, 10))
}

// copyUploadBody writes body to path (exclusive create, 0600), at most the
// bundle cap, checking ctx between reads. Every byte written is a counted
// write on res (DLJ-20).
func copyUploadBody(ctx context.Context, body io.Reader, path string, res *Reservation) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("omnpkg: stage upload: create package file: %w", err)
	}
	n, copyErr := io.Copy(countedWriter{w: f, r: res}, io.LimitReader(ctxReader{ctx: ctx, r: body}, uploadBodyCap+1))
	closeErr := f.Close()
	switch {
	case copyErr != nil:
		// A ctx end surfaces here as ctx.Err() (ctxReader), kept for errors.Is.
		return fmt.Errorf("omnpkg: stage upload: read body: %w", copyErr)
	case n > uploadBodyCap:
		return bundleTooLarge()
	case closeErr != nil:
		return fmt.Errorf("omnpkg: stage upload: close package file: %w", closeErr)
	}
	return nil
}

// ctxReader stops a copy at the first read after ctx ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// extractAndCheck is the one checker of Verify and the upload (LJ-19): the
// extraction of the package at path into payloadDir (an existing, empty
// folder; only entries of imported types are written, CA ruling 49), growing res by the manifest's file total when res is set, then
// the deferred content checks over the unpacked files in this order: the
// landed record identity rule, then each registered kind's Check.
func extractAndCheck(ctx context.Context, path, payloadDir string, res *Reservation) (*ExtractReport, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("omnpkg: open package: %w", err)
	}
	defer f.Close()
	x, err := ExtractPackage(ctx, f, ExtractOptions{PayloadDir: payloadDir, ImportedOnly: true, Reservation: res})
	if err != nil {
		return nil, err
	}
	if err = checkRecordIdentityOnDisk(x.Manifest, payloadDir); err != nil {
		return nil, err
	}
	if err = checkKindsOnDisk(x.Manifest, payloadDir); err != nil {
		return nil, err
	}
	return x, nil
}

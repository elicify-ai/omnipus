package omnpkg

// capture.go — immutable captures of the files a kind exports (epic #1094
// landing 1, base S6, r3 I8). A kind's Collect turns every file it exports
// into a BundleFile through these two functions, so the writer never reads
// live state.
//
// Interface commit (BE1): the signatures, answering not_built. From INTERFACE
// DONE this file belongs to BE2 (large files; Chief Architect base spec check
// point 1): the copy through ReadStable, small files in memory, larger ones in
// the run's capture folder, Size and SHA256 set.

// CaptureFile copies the source file srcPath once into an immutable capture
// and returns it as the bundle file pkgPath with mode (0644, or 0755 for an
// executable file).
func CaptureFile(h Host, pkgPath, srcPath string, mode int64) (BundleFile, error) {
	return BundleFile{}, newErr(CodeNotBuilt)
}

// CaptureBytes captures bytes the kind built (records, cleaned JSON) as the
// bundle file pkgPath with mode.
func CaptureBytes(h Host, pkgPath string, data []byte, mode int64) BundleFile {
	return BundleFile{Path: pkgPath, Mode: mode}
}

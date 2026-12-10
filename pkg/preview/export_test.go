package preview

// SetOfficeChromeForTest sets the per-format rollback switch
// (officeChromeFormats) for ext and returns a func that restores the
// previous value. Test-only (CA ruling G1, 6 Dec 2026): tests in package
// preview_test that check the LibreOffice-path safety rules use it to run on
// the rollback path that still ships until stage 3. The switch is a shared
// package map: callers must not run in parallel with other tests.
func SetOfficeChromeForTest(ext string, useChrome bool) (restore func()) {
	previous, had := officeChromeFormats[ext]
	officeChromeFormats[ext] = useChrome
	return func() {
		if had {
			officeChromeFormats[ext] = previous
		} else {
			delete(officeChromeFormats, ext)
		}
	}
}

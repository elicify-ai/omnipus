//go:build goolm && stdjson

package gateway

// The write seam, shared by the upgrade tests of this package (Skills & Tools
// #1963, final spec rev 13b, C-19 "A file that cannot be written" and Dataset
// D13 rows 9 and 10).
//
// The spec defines "cannot be written" as: the atomic write fails, injected
// with fileutil.SetWriteFaultForTest returning an error for that path (a file
// mode of 0444 alone does not stop a rename, a folder of 0555 fails every
// record in it). This helper is that injection for one file name, with the
// attempts counted, so a test can tell "the code tried to write and the write
// failed" from "the code never tried".

import (
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/elicify-ai/omnipus/tests/helpers/upgradefix"
)

// watchFileWrites arms the write seam for every atomic write whose file name is
// base: each attempt is counted, and when fail is set each one fails with
// waitingWriteFault before any temporary file exists. Writes of any other file
// go through and are not counted. disarm restores the seam; it may be called
// more than once and runs at the end of the test, so a failed assertion can
// never leave the fault armed for the next test of the package.
func watchFileWrites(t *testing.T, base string, fail bool) (attempts *atomic.Int32, disarm func()) {
	t.Helper()
	attempts = &atomic.Int32{}
	restore := upgradefix.SetWriteFault(t)(func(path string, _ []byte) error {
		if filepath.Base(path) != base {
			return nil
		}
		attempts.Add(1)
		if fail {
			return errors.New(waitingWriteFault)
		}
		return nil
	})
	var once sync.Once
	disarm = func() { once.Do(restore) }
	t.Cleanup(disarm)
	return attempts, disarm
}

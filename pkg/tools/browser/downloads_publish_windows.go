package browser

import (
	"errors"
	"os"
)

// linkInto is not available on Windows: a download is copied into the open folder.
func linkInto(string, *os.Root, string) error { return errors.ErrUnsupported }

// renameNew is not available on Windows.
func renameNew(*os.Root, string, string) error { return errors.ErrUnsupported }

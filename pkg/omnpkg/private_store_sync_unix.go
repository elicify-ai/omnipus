//go:build linux || darwin

package omnpkg

import (
	"errors"
	"os"
)

// syncFolder makes the folder entries of root durable (fsync of the folder).
func syncFolder(root *os.Root) error {
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	syncErr := d.Sync()
	return errors.Join(syncErr, d.Close())
}

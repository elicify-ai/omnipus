//go:build unix

package sourcewalk

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestWalkRejectsUnreadableDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read directories without read permission")
	}
	walkers(t, func(t *testing.T, walk func(string, func(string, bool) error) error) {
		root := t.TempDir()
		blocked := filepath.Join(root, "unreadable")
		if err := os.Mkdir(blocked, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := os.Chmod(blocked, 0o700); err != nil {
				t.Errorf("restore fixture permissions: %v", err)
			}
		})
		if err := os.Chmod(blocked, 0o300); err != nil {
			t.Fatal(err)
		}
		err := walk(root, func(string, bool) error { return nil })
		wantPathError(t, err, blocked, fs.ErrPermission)
	})
}

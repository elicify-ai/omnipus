//go:build unix

package fspolicy

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

func TestDirectoryOrder(t *testing.T) {
	root := t.TempDir()
	for i := 31; i >= 0; i-- {
		require.NoError(t, os.Mkdir(filepath.Join(root, fmt.Sprintf("leaf%02d", i)), 0o700))
	}
	entries, err := ReadConfinedDir(root, ".", nil)
	require.NoError(t, err)
	require.Len(t, entries, 32)
	for i, entry := range entries {
		require.Equal(t, fmt.Sprintf("leaf%02d", i), entry.Name())
	}
}

func TestMountHome(t *testing.T) {
	root := resolvedMountDir(t)
	path := filepath.Join(root, "note")
	require.NoError(t, os.WriteFile(path, []byte("blue"), 0o600))
	require.NoError(t, os.Symlink("note", filepath.Join(root, "link")))
	for _, home := range []string{"", filepath.Join(root, "missing")} {
		t.Run(filepath.Base(home), func(t *testing.T) {
			refused := path
			if home != "" {
				data, err := ReadConfinedFile(root, "note", 12, &home)
				require.NoError(t, err)
				require.Equal(t, "blue", string(data))
				refused = filepath.Join(root, "link")
			}
			logPath := filepath.Join(t.TempDir(), "log")
			require.NoError(t, logger.EnableFileLogging(logPath))
			data, err := ReadConfinedFile(root, filepath.Base(refused), 12, &home)
			logger.DisableFileLogging()
			require.ErrorIs(t, err, ErrRefused)
			require.NotErrorIs(t, err, os.ErrNotExist)
			require.Nil(t, data)
			log, readErr := os.ReadFile(logPath)
			require.NoError(t, readErr)
			require.Equal(t, 1, strings.Count(string(log), refused))
			if home == "" {
				require.Contains(t, string(log), "home")
			}
			require.Contains(t, string(log), err.Error())
		})
	}
	t.Run("missing mount", func(t *testing.T) {
		home := ""
		logPath := filepath.Join(t.TempDir(), "log")
		require.NoError(t, logger.EnableFileLogging(logPath))
		_, err := ReadConfinedDir(filepath.Join(root, "missing"), ".", &home)
		logger.DisableFileLogging()
		require.ErrorIs(t, err, os.ErrNotExist)
		require.NotErrorIs(t, err, ErrRefused)
		log, readErr := os.ReadFile(logPath)
		require.NoError(t, readErr)
		require.Empty(t, log)
	})
}

func TestMissingHome(t *testing.T) {
	base := resolvedMountDir(t)
	root := filepath.Join(base, "mount")
	require.NoError(t, os.Mkdir(root, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "note"), []byte("blue"), 0o600))
	require.NoError(t, os.Symlink("note", filepath.Join(root, "alias")))
	require.NoError(t, os.Symlink(root, filepath.Join(base, "link")))
	require.NoError(t, os.Symlink("nowhere", filepath.Join(base, "dangling")))
	require.NoError(t, os.Symlink("loop", filepath.Join(base, "loop")))

	read := func(t *testing.T, home, name string) {
		t.Helper()
		data, err := ReadConfinedFile(root, name, 12, &home)
		require.NoError(t, err)
		require.Equal(t, "blue", string(data))
	}
	refuse := func(t *testing.T, home, name string) {
		t.Helper()
		data, err := ReadConfinedFile(root, name, 12, &home)
		require.ErrorIs(t, err, ErrRefused)
		require.NotErrorIs(t, err, os.ErrNotExist)
		require.Nil(t, data)
	}
	t.Run("outside", func(t *testing.T) {
		home := filepath.Join(base, "nothome", ".omnipus")
		read(t, home, "note")
		read(t, home, "alias")
	})
	t.Run("inside", func(t *testing.T) {
		home := filepath.Join(root, "missing", ".omnipus")
		read(t, home, "note")
		refuse(t, home, "alias")
		refuse(t, home, "missing/.omnipus/note")
	})
	t.Run("linked parent", func(t *testing.T) {
		home := filepath.Join(base, "link", "missing")
		read(t, home, "note")
		refuse(t, home, "alias")
		refuse(t, home, "missing/note")
	})
	for _, path := range []string{"dangling", "dangling/x", "loop", "mount/note/x", "missing/../home"} {
		t.Run(path, func(t *testing.T) {
			home := base + "/" + path
			refuse(t, home, "note")
			refuse(t, home, "alias")
		})
	}
	t.Run("denied", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root bypasses directory permissions")
		}
		parent := filepath.Join(base, "denied")
		require.NoError(t, os.Mkdir(parent, 0o700))
		require.NoError(t, os.Chmod(parent, 0))
		t.Cleanup(func() { require.NoError(t, os.Chmod(parent, 0o700)) })
		home := filepath.Join(parent, "missing")
		refuse(t, home, "note")
		refuse(t, home, "alias")
	})
	t.Run("created between reads", func(t *testing.T) {
		home := filepath.Join(base, "later")
		read(t, home, "alias")
		sub := filepath.Join(root, "sub")
		require.NoError(t, os.Mkdir(sub, 0o700))
		require.NoError(t, os.Symlink(sub, home))
		refuse(t, home, "alias")
		read(t, home, "note")
	})
}

func TestReadConfinedFile(t *testing.T) {
	root := resolvedMountDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(root, "note"), []byte("blue meadow"), 0o600))

	t.Run("limit", func(t *testing.T) {
		data, err := ReadConfinedFile(root, "note", 4, nil)
		require.ErrorIs(t, err, ErrRefused)
		require.NotErrorIs(t, err, os.ErrNotExist)
		require.ErrorIs(t, err, ErrConfinedTooLarge)
		require.Nil(t, data)
	})

	t.Run("invalid limit", func(t *testing.T) {
		for _, limit := range []int64{-1, math.MaxInt64} {
			data, err := ReadConfinedFile(root, "note", limit, nil)
			require.Error(t, err)
			require.Nil(t, data)
		}
	})

	t.Run("missing", func(t *testing.T) {
		home := filepath.Join(root, "home")
		require.NoError(t, os.Mkdir(home, 0o700))
		data, err := ReadConfinedFile(root, "missing", 4, &home)
		require.ErrorIs(t, err, os.ErrNotExist)
		require.Nil(t, data)
	})

	t.Run("empty home", func(t *testing.T) {
		home := ""
		data, err := ReadConfinedFile(root, "note", 4, &home)
		require.ErrorIs(t, err, ErrRefused)
		require.NotErrorIs(t, err, os.ErrNotExist)
		require.Nil(t, data)
	})
}

func TestConfinedObjects(t *testing.T) {
	root := resolvedMountDir(t)
	home := filepath.Join(root, "home")
	require.NoError(t, os.Mkdir(home, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, "note"), []byte("blue"), 0o600))
	require.NoError(t, os.Symlink(filepath.Join(home, "note"), filepath.Join(root, "link")))
	require.NoError(t, unix.Mkfifo(filepath.Join(root, "pipe"), 0o600))
	for _, name := range []string{"link", "pipe", "home/note"} {
		t.Run(name, func(t *testing.T) {
			done := make(chan error, 1)
			go func() {
				_, err := ReadConfinedFile(root, name, 12, &home)
				done <- err
			}()
			select {
			case err := <-done:
				require.ErrorIs(t, err, ErrRefused)
				require.NotErrorIs(t, err, os.ErrNotExist)
			case <-time.After(time.Second):
				t.Fatal("read blocked")
			}
		})
	}
	data, err := ReadConfinedFile(home, "note", 12, nil)
	require.NoError(t, err)
	require.Equal(t, "blue", string(data))
}

func TestConfinedSwap(t *testing.T) {
	for _, folder := range []string{"mount", "garden"} {
		t.Run(folder, func(t *testing.T) {
			root := filepath.Join(resolvedMountDir(t), "mount")
			home := filepath.Join(root, "home")
			private := filepath.Join(home, "private")
			require.NoError(t, os.MkdirAll(private, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(private, "note"), []byte("blue"), 0o600))
			dir := filepath.Join(root, "garden")
			name := "garden/note"
			target := private
			if folder == "mount" {
				dir = root
				name = "note"
				target = filepath.Join(root+".old", "home", "private")
			}
			require.NoError(t, os.MkdirAll(dir, 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("green"), 0o600))
			defer func() { BeforeOpenComponent = nil }()
			BeforeOpenComponent = func(component string) {
				if component == folder {
					require.NoError(t, os.Rename(dir, dir+".old"))
					require.NoError(t, os.Symlink(target, dir))
					BeforeOpenComponent = nil
				}
			}
			data, err := ReadConfinedFile(root, name, 12, &home)
			require.Nil(t, BeforeOpenComponent)
			require.Nil(t, data)
			require.ErrorIs(t, err, ErrRefused)
			require.NotErrorIs(t, err, os.ErrNotExist)
			_, err = os.Stat(filepath.Join(root, name))
			require.NoError(t, err)
		})
	}
}

func TestConfinedLink(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "garden")
	require.NoError(t, os.Mkdir(root, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(parent, "note"), []byte("blue"), 0o600))
	require.NoError(t, os.Symlink("../note", filepath.Join(root, "note")))
	data, err := ReadConfinedFile(root, "note", 12, nil)
	require.Nil(t, data)
	require.ErrorIs(t, err, ErrRefused)
	require.NotErrorIs(t, err, os.ErrNotExist)
}

func readPipeRoot(t *testing.T, root string, home *string) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		_, err := ReadConfinedFile(root, "note", 12, home)
		done <- err
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		fd, err := unix.Open(root, unix.O_WRONLY|unix.O_NONBLOCK, 0)
		if err == nil {
			unix.Close(fd)
			<-done
		}
		t.Fatal("read blocked on FIFO root")
		return nil
	}
}

func TestProductPipeRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "pipe")
	require.NoError(t, unix.Mkfifo(root, 0o600))
	err := readPipeRoot(t, root, nil)
	require.Error(t, err)
	require.NotErrorIs(t, err, os.ErrNotExist)
}

func TestSavedMount(t *testing.T) {
	for _, mode := range []string{"link", "swap", "parent", "gap", "fifo", "missing", "inside-link", "inside-gap", "home-swap", "containing", "search", "file", "inside", "unclean", "relative"} {
		t.Run(mode, func(t *testing.T) {
			base, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			parent := filepath.Join(base, "parent")
			root := filepath.Join(parent, "mount")
			home := filepath.Join(base, "home")
			target := filepath.Join(home, "private")
			if mode == "inside-link" || mode == "inside-gap" {
				root = filepath.Join(home, "mount")
			}
			if mode == "home-swap" {
				require.NoError(t, os.MkdirAll(filepath.Join(home, "mount"), 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(home, "mount", "note"), []byte("private"), 0o600))
			}
			dir := root
			if mode == "parent" {
				dir = parent
				require.NoError(t, os.MkdirAll(filepath.Join(target, "mount"), 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(target, "mount", "note"), []byte("private"), 0o600))
			}
			if mode == "containing" {
				target = base
			}
			for path, body := range map[string]string{root: "public", target: "private"} {
				require.NoError(t, os.MkdirAll(path, 0o700))
				require.NoError(t, os.WriteFile(filepath.Join(path, "note"), []byte(body), 0o600))
			}
			if mode == "containing" {
				require.NoError(t, os.Mkdir(home, 0o700))
			}
			swap := func() {
				require.NoError(t, os.Rename(dir, dir+".old"))
				switch mode {
				case "fifo":
					require.NoError(t, unix.Mkfifo(dir, 0o600))
				case "missing":
				default:
					require.NoError(t, os.Symlink(target, dir))
				}
			}
			switch mode {
			case "link", "parent", "containing", "inside-link":
				swap()
			case "swap", "gap", "fifo", "missing", "inside-gap", "home-swap":
				defer func() { BeforeOpenComponent = nil }()
				BeforeOpenComponent = func(part string) {
					if mode == "home-swap" && part == "parent" {
						require.NoError(t, os.Rename(parent, parent+".old"))
						require.NoError(t, os.Rename(home, parent))
						BeforeOpenComponent = nil
					} else if mode == "swap" && part == "mount" || mode != "swap" && part == "." {
						swap()
						BeforeOpenComponent = nil
					}
				}
			case "search":
				if os.Geteuid() == 0 {
					t.Skip("root bypasses directory permissions")
				}
				require.NoError(t, os.Chmod(parent, 0o111))
				t.Cleanup(func() { require.NoError(t, os.Chmod(parent, 0o700)) })
			case "file":
				root = filepath.Join(root, "note", "child")
			case "inside":
				root = target
			case "unclean":
				root += "/."
			case "relative":
				root = "mount"
			}
			if mode == "fifo" || mode == "missing" {
				logPath := filepath.Join(t.TempDir(), "log")
				require.NoError(t, logger.EnableFileLogging(logPath))
				err = readPipeRoot(t, root, &home)
				logger.DisableFileLogging()
				require.ErrorIs(t, err, ErrUnsafePath)
				require.ErrorIs(t, err, ErrRefused)
				require.Nil(t, BeforeOpenComponent)
				log, readErr := os.ReadFile(logPath)
				require.NoError(t, readErr)
				require.Equal(t, 1, strings.Count(string(log), filepath.Join(root, "note")))
				return
			}
			data, err := ReadConfinedFile(root, "note", 12, &home)
			if mode == "inside" {
				require.NoError(t, err)
				require.Equal(t, "private", string(data))
				return
			}
			if mode == "search" {
				require.NoError(t, err)
				require.Equal(t, "public", string(data))
				return
			}
			require.Nil(t, data)
			require.ErrorIs(t, err, ErrRefused)
			require.NotErrorIs(t, err, os.ErrNotExist)
			require.Nil(t, BeforeOpenComponent)
		})
	}
}

func TestMountNonDirectory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(root, "home")
	require.NoError(t, os.Mkdir(home, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "file"), nil, 0o600))
	_, err = ReadConfinedDir(root, "file/child", &home)
	require.ErrorIs(t, err, syscall.ENOTDIR)
	require.NotErrorIs(t, err, ErrRefused)
}

func TestPortableMount(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	home := filepath.Join(base, "home")
	require.NoError(t, os.Mkdir(home, 0o700))
	info, err := os.Stat(home)
	require.NoError(t, err)
	root := filepath.Join(base, "mount")
	require.NoError(t, os.Mkdir(root, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, "note"), nil, 0o600))
	open := func(path string) error {
		f, err := openPortableMount(path, "note", home, info)
		if err == nil {
			require.NoError(t, f.Close())
		}
		return err
	}
	require.NoError(t, open(root))
	missingHomeFile, missingHomeErr := openPortableMount(root, "note", filepath.Join(base, "missing", "home"), nil)
	require.NoError(t, missingHomeErr)
	require.NoError(t, missingHomeFile.Close())
	_, missingHomeErr = openPortableMount(root, "note", filepath.Join(root, "missing"), nil)
	require.ErrorIs(t, missingHomeErr, ErrRefused)
	require.NotErrorIs(t, missingHomeErr, os.ErrNotExist)
	inside := filepath.Join(home, "mount")
	require.NoError(t, os.Mkdir(inside, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(inside, "note"), nil, 0o600))
	require.NoError(t, open(inside))
	require.ErrorIs(t, open(base), ErrRefused)
	require.ErrorIs(t, open(home), ErrRefused)
	require.NoError(t, os.Symlink(root, root+".link"))
	require.ErrorIs(t, open(root+".link"), ErrRefused)
}

func resolvedMountDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	return root
}

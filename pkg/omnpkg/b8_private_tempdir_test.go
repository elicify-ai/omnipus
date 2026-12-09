package omnpkg_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// CA154 option C. Real filesystem scratch is required even in a recording
// store: the actual pipeline publishes with rename, not a byte-store mock.
func TestB8Private_TempDirRealFilesystem(t *testing.T) {
	for _, which := range []string{"recording_double", "actual_dir_store"} {
		t.Run(which, func(t *testing.T) {
			var store any
			var root string
			if which == "recording_double" {
				fake := newFakePrivate(t)
				store, root = fake, fake.scratchRoot
			} else {
				root = filepath.Join(t.TempDir(), "private")
				disk, err := omnpkg.OpenDirStore(root)
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, disk.Close()) })
				store = disk
			}
			method := reflect.ValueOf(store).MethodByName("TempDir")
			if !method.IsValid() {
				t.Fatal("BLOCKED: PrivateStore.TempDir(prefix string) (string, error) not implemented - required by CA154 option C; real in-private scratch, never backups/.staging fallback")
			}
			require.Equal(t, reflect.TypeOf(func(string) (string, error) { return "", nil }), method.Type(), "CA154 exact method signature")
			create := func(prefix string) string {
				result := method.Call([]reflect.Value{reflect.ValueOf(prefix)})
				if !result[1].IsNil() {
					err, ok := result[1].Interface().(error)
					require.True(t, ok)
					require.NoError(t, err)
				}
				path, ok := result[0].Interface().(string)
				require.True(t, ok)
				require.Equal(t, root, filepath.Dir(path), "scratch is inside this run's private root")
				info, err := os.Stat(path)
				require.NoError(t, err)
				require.True(t, info.IsDir())
				require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
				return path
			}
			first, second := create("skill-import-"), create("skill-before-")
			require.NotEqual(t, first, second, "each caller gets its own real folder")
			source, destination := filepath.Join(first, "renamable.md"), filepath.Join(second, "published.md")
			require.NoError(t, os.WriteFile(source, []byte("synthetic scratch rename\n"), 0o600))
			require.NoError(t, os.Rename(source, destination), "instrument: the pipeline's filesystem rename can consume this scratch")
			got, err := os.ReadFile(destination)
			require.NoError(t, err)
			require.Equal(t, "synthetic scratch rename\n", string(got))
		})
	}
}

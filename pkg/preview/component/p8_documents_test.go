package component

// P8 design rev 3 §3.2, §7, §8.3: literal kind avoids a missing-symbol compile
// failure on the pre-change tree. Its value is fixed by the design, not code.
import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestP8DocumentsComponent(t *testing.T) {
	documents := Kind("documents")
	t.Run("T-RT-1_slot_and_display_are_documents_not_pdfium", func(t *testing.T) {
		require.Equal(t, "documents", slotName(documents), "T-RT-1: unknown-kind PDF fallthrough must not select the documents slot")
		require.NotEqual(t, "PDF renderer", DisplayName(documents))
		require.NotEmpty(t, DisplayName(documents))
	})
	for _, platform := range []string{"darwin", "linux"} {
		t.Run("T-RT-1_both_"+platform+"_packaged_slots", func(t *testing.T) {
			base := t.TempDir()
			r := &Resolver{Home: filepath.Join(base, "home"), Executable: filepath.Join(base, "install", "bin", "omnipus"), GOOS: platform}
			want := []string{filepath.Join(base, "install", "documents"), filepath.Join(base, "install", "share", "omnipus", "documents")}
			if platform == "darwin" {
				want[1] = filepath.Join(filepath.Dir(base), "documents")
			}
			require.Equal(t, want, r.PackagedCandidates(documents), "§7 install slots must match resolver slots")
		})
		t.Run("T-RT-2_"+platform+"_startup_includes_existing_documents_slots", func(t *testing.T) {
			base := t.TempDir()
			r := &Resolver{Home: filepath.Join(base, "home"), Executable: filepath.Join(base, "app", "install", "bin", "omnipus"), GOOS: platform}
			docs := []string{filepath.Join(base, "app", "install", "documents"), filepath.Join(base, "app", "install", "share", "omnipus", "documents")}
			if platform == "darwin" {
				docs[1] = filepath.Join(base, "documents")
			}
			for _, path := range append(docs, filepath.Dir(r.Executable)) {
				require.NoError(t, os.MkdirAll(path, 0700))
			}
			require.NoError(t, os.WriteFile(r.Executable, []byte("fixture-not-executed"), 0700))
			grants, _ := ConfinementStartupGrants(r)
			program, err := filepath.EvalSymlinks(r.Executable)
			require.NoError(t, err)
			require.Contains(t, grants, program, "instrument: the known executable startup grant was read")
			for _, dir := range docs {
				realDir, err := filepath.EvalSymlinks(dir)
				require.NoError(t, err)
				require.Contains(t, grants, realDir, "T-RT-2: keeping the two-kind loop drops document startup authority")
			}
		})
	}
	t.Run("T-RT-2_protected_inventory_includes_registered_and_empty_packaged_slots", func(t *testing.T) {
		home := t.TempDir()
		registered := filepath.Join(t.TempDir(), "registered-documents")
		manifestDir := RegisteredDir(home, documents)
		require.NoError(t, os.MkdirAll(manifestDir, 0700))
		raw, err := json.Marshal(map[string]string{"root": registered})
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(manifestDir, "manifest.json"), raw, 0600))
		folders := ProtectedFolders(home)
		paths := make([]string, 0, len(folders))
		for _, folder := range folders {
			paths = append(paths, folder.Path)
		}
		r, err := NewResolver(home)
		require.NoError(t, err)
		require.Contains(t, paths, r.PackagedCandidates(KindPDFRenderer)[0], "instrument: protected-folder inventory search sees the existing pdf-renderer kind")
		require.Contains(t, paths, registered, "registered documents root must be protected")
		exeDir := filepath.Dir(r.Executable)
		require.Contains(t, paths, filepath.Join(exeDir, "..", "documents"), "even an empty packaged documents slot must be protected")
	})
}

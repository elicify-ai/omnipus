package documentruntime

// P8 design rev 3 §7.1 fixes identity as plain string fields on Layout.Packaged.
// Original-base BLOCKED receipts precede the stub merge; now use its typed seam.
import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func p8SetPackaged(t *testing.T, layout *Layout, root, fingerprint string) {
	t.Helper()
	layout.Packaged = PackagedRuntime{Root: root, Bin: filepath.Join(root, "bin"), Python: filepath.Join(root, "bin", "python3"), Fingerprint: fingerprint}
}

func p8ManifestMap(t *testing.T, path string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var m map[string]any
	require.NoError(t, json.Unmarshal(data, &m))
	return m
}

func TestP8PackagedProvision(t *testing.T) {
	t.Run("T-RT-3_records_the_verified_packaged_identity", func(t *testing.T) {
		layout, err := ResolveLayout(t.TempDir(), ManifestRevision, "mia")
		require.NoError(t, err)
		root, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		fingerprint := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		p8SetPackaged(t, &layout, root, fingerprint)
		_, err = ProvisionFirstParty(layout)
		require.NoError(t, err)
		m := p8ManifestMap(t, layout.Manifest)
		require.Equal(t, "packaged", m["python_trust"])
		require.Equal(t, root, m["python_root"])
		require.Equal(t, filepath.Join(root, "bin", "python3"), m["python"])
		require.Equal(t, fingerprint, m["packaged_fingerprint"])
		require.Equal(t, "", m["node"], "Q1=A: no Node shipped")
	})
	t.Run("T-RT-4_missing_keeps_the_unpacked_layout_and_manifest_control", func(t *testing.T) {
		home := t.TempDir()
		layout, err := ResolveLayout(home, ManifestRevision, "mia")
		require.NoError(t, err)
		prefix := filepath.Join(home, "toolchains", "documents", ManifestRevision)
		require.Equal(t, prefix, layout.Prefix)
		require.Equal(t, filepath.Join(prefix, "bin"), layout.Bin)
		require.Equal(t, filepath.Join(prefix, "lib"), layout.Lib)
		require.Equal(t, filepath.Join(prefix, "manifest.json"), layout.Manifest)
		require.Equal(t, filepath.Join(home, "cache", "documents", "mia"), layout.Cache)
		require.Equal(t, PackagedRuntime{}, layout.Packaged, "ResolveLayout must not resolve a host interpreter")
		manifest, err := ProvisionFirstParty(layout)
		require.NoError(t, err)
		require.Equal(t, filepath.Join(layout.Bin, "python"), manifest.Python)
		require.Equal(t, filepath.Join(layout.Bin, "node"), manifest.Node)
		require.Equal(t, []Requirement{{Import: "docx", Distribution: "python-docx", Version: "1.2.0"}, {Import: "openpyxl", Version: "3.1.5"}, {Import: "pptx", Distribution: "python-pptx", Version: "1.0.2"}, {Import: "reportlab", Version: "5.0.1"}, {Import: "pypdf", Version: "6.19.0"}}, manifest.PythonRequirements)
		m := p8ManifestMap(t, layout.Manifest)
		for _, key := range []string{"python_trust", "python_root", "packaged_fingerprint"} {
			_, exists := m[key]
			require.False(t, exists, "missing runtime must preserve omitted trust fields: %s", key)
		}
	})
	t.Run("T-RT-6_verified_old_probe_is_replaced_from_embedded_assets", func(t *testing.T) {
		layout, err := ResolveLayout(t.TempDir(), ManifestRevision, "mia")
		require.NoError(t, err)
		manifest, err := ProvisionFirstParty(layout)
		require.NoError(t, err)
		probe := filepath.Join(layout.Lib, "python", "omnipus_document_probe", "__main__.py")
		old := []byte("# valid older probe fixture, not a corrupt unrecorded file\n")
		require.NoError(t, os.WriteFile(probe, old, 0644))
		sum := sha256.Sum256(old)
		for i := range manifest.Assets {
			if manifest.Assets[i].Path == "lib/python/omnipus_document_probe/__main__.py" {
				manifest.Assets[i].SHA256 = hex.EncodeToString(sum[:])
			}
		}
		raw, err := json.Marshal(manifest)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(layout.Manifest, raw, 0644))
		require.NoError(t, VerifyAssets(layout.Prefix, manifest.Assets), "instrument: the older probe is valid against its recorded asset, not a corruption error")
		_, err = ProvisionFirstParty(layout)
		require.NoError(t, err)
		actual, err := os.ReadFile(probe)
		require.NoError(t, err)
		want, err := probeFiles.ReadFile("probe/omnipus_document_probe/__main__.py")
		require.NoError(t, err)
		require.Equal(t, string(want), string(actual), "T-RT-6: matching revision is insufficient when the embedded probe changed")
	})
	t.Run("T-RT-6_changed_component_identity_forces_reprovision", func(t *testing.T) {
		layout, err := ResolveLayout(t.TempDir(), ManifestRevision, "mia")
		require.NoError(t, err)
		root, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		first := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		second := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		p8SetPackaged(t, &layout, root, first)
		_, err = ProvisionFirstParty(layout)
		require.NoError(t, err)
		p8SetPackaged(t, &layout, root, second)
		_, err = ProvisionFirstParty(layout)
		require.NoError(t, err)
		require.Equal(t, second, p8ManifestMap(t, layout.Manifest)["packaged_fingerprint"])
	})
	t.Run("T-RT-9_child_environment_prefers_packaged_python", func(t *testing.T) {
		layout, err := ResolveLayout(t.TempDir(), ManifestRevision, "mia")
		require.NoError(t, err)
		root := t.TempDir()
		p8SetPackaged(t, &layout, root, "fixture-fingerprint")
		env := ChildEnvironment([]string{"PATH=/host/bin"}, layout)
		var path string
		for _, kv := range env {
			if len(kv) >= 5 && kv[:5] == "PATH=" {
				path = kv[5:]
			}
		}
		parts := filepath.SplitList(path)
		require.GreaterOrEqual(t, len(parts), 2)
		require.Equal(t, filepath.Join(root, "bin"), parts[0], "packaged Python must precede both managed and host Python")
	})
}

package preview

// P8 rev 3 §7.1(c): real selector/overlap logic; only resolver errors use
// the documented resolver boundary. Expected identities come from the fixture.
import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/preview/component"
	"github.com/stretchr/testify/require"
)

type p8DocumentResolver struct {
	value   *component.Component
	problem *component.ComponentError
	kinds   []component.Kind
}

func (r *p8DocumentResolver) Resolve(kind component.Kind) (*component.Component, *component.ComponentError) {
	r.kinds = append(r.kinds, kind)
	return r.value, r.problem
}

func p8SelectedFixture(t *testing.T) (documentruntime.PackagedRuntime, *p8DocumentResolver) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(root, "bin"), 0755))
	python := filepath.Join(root, "bin", "python3")
	require.NoError(t, os.WriteFile(python, []byte("fixture-interpreter-not-executed"), 0755))
	identity := documentruntime.PackagedRuntime{Root: root, Bin: filepath.Join(root, "bin"), Python: python, Fingerprint: strings.Repeat("a", 64)}
	return identity, &p8DocumentResolver{value: &component.Component{Kind: component.KindDocuments, Root: root, Executable: python, Manifest: &component.Manifest{FileListSHA256: identity.Fingerprint}}}
}

func TestP8DocumentRuntimeSelection(t *testing.T) {
	t.Run("T-RT-3_verified_identity_is_returned_without_host_lookup", func(t *testing.T) {
		want, resolver := p8SelectedFixture(t)
		got, problem := SelectDocumentRuntime(resolver, nil)
		require.Nil(t, problem)
		require.Equal(t, want, got)
		require.Equal(t, []component.Kind{component.KindDocuments}, resolver.kinds)
	})
	t.Run("T-RT-4_missing_is_zero_and_explicit_missing", func(t *testing.T) {
		resolver := &p8DocumentResolver{problem: &component.ComponentError{Status: component.StatusMissing, Reason: "not installed"}}
		got, problem := SelectDocumentRuntime(resolver, nil)
		require.Equal(t, documentruntime.PackagedRuntime{}, got)
		require.NotNil(t, problem)
		require.Equal(t, component.StatusMissing, problem.Status)
	})
	for _, status := range []component.Status{component.StatusDamaged, component.StatusUnsafe, component.StatusOutsideOwn, component.StatusAfterStart} {
		t.Run("T-RT-5_refused_"+string(rune('0'+int(status))), func(t *testing.T) {
			want := &component.ComponentError{Status: status, Reason: "rejected fixture authority"}
			resolver := &p8DocumentResolver{problem: want}
			got, problem := SelectDocumentRuntime(resolver, nil)
			require.Equal(t, documentruntime.PackagedRuntime{}, got, "no rejected or host identity may leak")
			require.Equal(t, want, problem)
			text := strings.ToLower(DocumentRuntimeRefusalText(problem))
			require.Contains(t, text, "document")
			require.Contains(t, text, "rejected fixture authority")
		})
	}
	t.Run("T-RT-5_real_resolver_hash_mismatch_is_visible_not_fallback", func(t *testing.T) {
		base, err := filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
		resolver := &component.Resolver{Home: filepath.Join(base, "home"), Executable: filepath.Join(base, "app", "bin", "omnipus"), GOOS: "linux"}
		root := filepath.Join(base, "app", "documents") // §7, not derived from slotName.
		require.NoError(t, os.MkdirAll(filepath.Join(root, "bin"), 0755))
		payload := []byte("verified-python-fixture")
		sum := sha256.Sum256(payload)
		digest := hex.EncodeToString(sum[:])
		list := sha256.Sum256([]byte("bin/python3 " + digest + "\n"))
		manifest := component.Manifest{Schema: 1, Component: component.KindDocuments, Version: "test", Platform: "linux-amd64", Executable: "bin/python3", Files: map[string]string{"bin/python3": digest}, FileListSHA256: hex.EncodeToString(list[:]), Trust: "packaged"}
		raw, err := json.Marshal(manifest)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(root, "manifest.json"), raw, 0600))
		require.NoError(t, os.WriteFile(filepath.Join(root, "bin", "python3"), payload, 0755))
		// A valid manifest control prevents a malformed fixture from explaining RED.
		_, err = component.ParseManifest(raw, component.KindDocuments)
		require.NoError(t, err)
		got, problem := SelectDocumentRuntime(resolver, nil)
		require.Nil(t, problem)
		require.Equal(t, filepath.Join(root, "bin", "python3"), got.Python, "positive control must select the untampered installed interpreter")
		require.NoError(t, os.WriteFile(filepath.Join(root, "bin", "python3"), []byte("tampered-python"), 0755))
		got, problem = SelectDocumentRuntime(resolver, nil)
		require.Equal(t, documentruntime.PackagedRuntime{}, got)
		require.NotNil(t, problem)
		require.Equal(t, component.StatusDamaged, problem.Status)
		require.Contains(t, problem.Reason, "fingerprint mismatch")
		require.Contains(t, strings.ToLower(DocumentRuntimeRefusalText(problem)), "document")
	})
}

func TestP8DocumentRuntimeWriterExclusion(t *testing.T) {
	for _, kind := range []string{"workspace mount", "operator allowance", "live path grant", "symlink alias", "unknown writer"} {
		t.Run("T-RT-7_"+kind, func(t *testing.T) {
			want, resolver := p8SelectedFixture(t)
			path := want.Root
			if kind == "symlink alias" {
				path = filepath.Join(t.TempDir(), "alias")
				require.NoError(t, os.Symlink(want.Root, path))
			}
			roots := []component.WriteRoot{{Path: path, Grant: kind, All: kind == "unknown writer"}}
			// Instrument: the independent existing component overlap API sees it.
			require.NotNil(t, component.FirstOverlap(want.Root, roots))
			got, problem := SelectDocumentRuntime(resolver, roots)
			require.Equal(t, documentruntime.PackagedRuntime{}, got)
			require.NotNil(t, problem)
			require.Equal(t, component.StatusUnsafe, problem.Status)
			require.Contains(t, problem.Reason, kind)
			require.Contains(t, DocumentRuntimeRefusalText(problem), kind)
			problem = DocumentRuntimeUsable(want, roots)
			require.NotNil(t, problem, "selection and every later use must enforce the same exclusion")
			require.Equal(t, component.StatusUnsafe, problem.Status)
			require.Contains(t, problem.Reason, kind)
		})
	}
	t.Run("T-RT-7_live_writer_added_after_initial_selection_is_refused", func(t *testing.T) {
		want, resolver := p8SelectedFixture(t)
		got, problem := SelectDocumentRuntime(resolver, nil)
		require.Nil(t, problem)
		require.Equal(t, want, got)
		require.Nil(t, DocumentRuntimeUsable(got, nil))
		problem = DocumentRuntimeUsable(got, []component.WriteRoot{{Path: got.Root, Grant: "new live path grant"}})
		require.NotNil(t, problem)
		require.Equal(t, component.StatusUnsafe, problem.Status)
		require.Contains(t, problem.Reason, "new live path grant")
	})
	t.Run("T-RT-7_sibling_and_zero_identity_are_safe_controls", func(t *testing.T) {
		want, _ := p8SelectedFixture(t)
		require.Nil(t, DocumentRuntimeUsable(want, []component.WriteRoot{{Path: want.Root + "-other", Grant: "sibling"}}))
		require.Nil(t, DocumentRuntimeUsable(documentruntime.PackagedRuntime{}, []component.WriteRoot{{All: true, Grant: "unknown"}}))
	})
}

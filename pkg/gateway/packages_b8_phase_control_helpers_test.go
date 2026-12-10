package gateway

import (
	"path/filepath"
	"testing"

	gen "github.com/elicify-ai/omnipus/pkg/api/generated"
	"github.com/elicify-ai/omnipus/pkg/omnpkg"
	"github.com/stretchr/testify/require"
)

// b8PostDigestControl inserts an extension item, not a replacement for a real
// kind. Write runs only after Apply's digest check. Ordering it immediately
// before the target kind makes the interleaving deterministic (DB8-4).
func b8PostDigestControl(t *testing.T, phase, order int, at func()) (*gwLoopKind, b8BundleElement) {
	t.Helper()
	control := newGWLoopKind(phase)
	control.info.Order = order
	control.at = func(it *omnpkg.JournalItem) {
		require.Equal(t, loopItemRef, it.Ref)
		require.Equal(t, phase, it.Phase)
		require.Equal(t, omnpkg.ItemStateApplying, it.State)
		at()
	}
	packageT5.Kinds = append(append([]omnpkg.ItemKind{}, omnpkg.Kinds()...), control)
	return control, b8BundleElement{
		Element: omnpkg.ManifestElement{Type: loopKindType, SourceID: "writing", Name: "Post-digest control"},
		Files:   map[string][]byte{"widgets/writing/WIDGET.md": []byte("deterministic phase control\n")},
	}
}

func b8SkillPlannedRoot(t *testing.T, f *b8GatewayFixture, row gen.PackageItemRow) string {
	t.Helper()
	require.Equal(t, "skill:B8-Notes", row.Ref)
	id := row.ProposedName
	if row.Action == gen.PackageItemRowActionReplace {
		id = row.TargetId
	}
	require.NotNil(t, id, "the real skill preview names the planned destination")
	require.NotEmpty(t, *id)
	return filepath.Join(f.api.homePath, "skills", *id)
}

package omnpkg

// base_supported_element_internal_test.go — base spec I36 / DBASE-3 (epic
// #1094 landing 1): a bundle with zero agents and items of a registered kind
// passes the structure check; a bundle of only unknown types stays
// no_supported_element (D12-2). Internal because the registry has no
// unregister and the swap must be undone.

import (
	"testing"

	"github.com/stretchr/testify/require"
)

type supportedTestKind struct {
	ItemKind // unused methods; only Info is called
	typ      string
}

func (k supportedTestKind) Info() KindInfo { return KindInfo{Type: k.typ} }

func withOnlyKinds(t *testing.T, kinds ...ItemKind) {
	t.Helper()
	kindRegistry.mu.Lock()
	saved := kindRegistry.byType
	kindRegistry.byType = map[string]ItemKind{}
	for _, k := range kinds {
		kindRegistry.byType[k.Info().Type] = k
	}
	kindRegistry.mu.Unlock()
	t.Cleanup(func() {
		kindRegistry.mu.Lock()
		kindRegistry.byType = saved
		kindRegistry.mu.Unlock()
	})
}

func TestBaseSupportedElementZeroAgents(t *testing.T) {
	skillsOnly := func(typ string) *Manifest {
		return &Manifest{
			Format: FormatName, FormatVersion: FormatVersionItems,
			Counts: map[string]int{typ: 1},
			Elements: []ManifestElement{{
				Type: typ, Schema: 1, SourceID: "notes", Name: "Notes", Files: []string{}, Ref: typ + ":notes",
			}},
			Files: map[string]FileInfo{},
		}
	}

	t.Run("registered_kind_only_passes", func(t *testing.T) {
		withOnlyKinds(t, supportedTestKind{typ: "skill"})
		require.NoError(t, checkManifestStructure(skillsOnly("skill")))
	})
	t.Run("unknown_type_only_refused", func(t *testing.T) {
		withOnlyKinds(t)
		err := checkManifestStructure(skillsOnly("skill"))
		require.Error(t, err)
		var pe *PackageError
		require.ErrorAs(t, err, &pe)
		require.Equal(t, CodeNoSupportedElement, pe.Code)
	})
}

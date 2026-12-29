package providers

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/providers/catalog"
	"github.com/elicify-ai/omnipus/pkg/providers/images"
)

var documentedMiniMaxGroups = [][2]string{
	{"minimax-coding-plan", "MiniMax Token Plan (minimax.io)"},
	{"minimax", "MiniMax (minimax.io)"},
}

func documentedMiniMaxList(t *testing.T, rows [][2]string) [][2]string {
	t.Helper()
	store := laneB1FactsStore(t)
	cfg := &config.Config{}
	for _, row := range rows {
		ref := "TEST_IMAGE_KEY_" + row[0]
		laneB1StoreValue(t, store, ref, laneB1FakeKey)
		cfg.Providers = append(cfg.Providers, laneB1FactRow(row[0], ref, ""))
	}
	catalogue := NewImageModels(func(context.Context, string) ([]images.Model, error) {
		t.Fatal("an absent OpenRouter connection must not load a list")
		return nil, nil
	})
	groups := catalogue.List(context.Background(), cfg, store, "").Groups
	got := make([][2]string, 0, len(groups))
	for _, group := range groups {
		got = append(got, [2]string{group.Provider, group.Name})
		require.False(t, group.ListFailed, group.Provider)
		require.Len(t, group.Models, 1, group.Provider)
		require.Equal(t, "MiniMax-H3-Image", group.Models[0].Id, group.Provider)
	}
	return got
}

// The choice list disambiguates the two connections even when only one is usable.
func TestDocumentedMiniMaxImageListNamesAreLongAndDistinct(t *testing.T) {
	require.Equal(t, documentedMiniMaxGroups, documentedMiniMaxList(t, documentedMiniMaxGroups))
	for i, row := range documentedMiniMaxGroups {
		t.Run(row[0]+" alone", func(t *testing.T) {
			only := documentedMiniMaxGroups[i : i+1]
			require.Equal(t, only, documentedMiniMaxList(t, only))
		})
	}
}

// Do not source the chooser's expected literal names from the image offers:
// both image groups must separately stay in step with the shipped catalog.
func TestDocumentedMiniMaxImageListNamesMatchProviderCatalog(t *testing.T) {
	shipped, err := catalog.NewCatalog(catalog.EmbeddedSnapshot)
	require.NoError(t, err)
	groups := documentedMiniMaxList(t, documentedMiniMaxGroups)
	require.Len(t, groups, 2)
	for _, group := range groups {
		t.Run(group[0], func(t *testing.T) {
			provider, ok := shipped.Provider(group[0])
			require.True(t, ok, "the group must refer to a real catalog provider")
			require.Equal(t, provider.Name, group[1])
		})
	}
}

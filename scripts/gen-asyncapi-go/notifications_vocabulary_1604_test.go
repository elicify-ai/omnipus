package main

// Notifications spec §13.2: catalogue templates use one closed slot vocabulary
// that includes {host} and {cli}; a template naming a slot outside it fails
// generation. The fix sentences are fixed text, so {fix} is not a slot. Every
// slot the released catalogue uses is in the list. Test plan T-14, the
// generation half.
//
// The fixtures are small synthetic catalogues, built with the helpers of
// neutral_1857_test.go; the released slots are read from the shipped contract.
// Only the Go generator is covered: scripts/_gen-asyncapi-types.mjs runs as a
// script with no callable entry.

import (
	"maps"
	"os"
	"regexp"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// notificationSlots is the vocabulary §13.2 names. {cli} is the external tool's
// display name as Settings shows it, never a path or arguments.
var notificationSlots = []string{
	"{provider}", "{model}", "{provider_says}", "{reason}", "{status}", "{n}", "{seconds}", "{minutes}",
	"{tool}", "{agent}", "{path}", "{model_requested}", "{model_used}", "{limit_name}", "{value}", "{task}",
	"{attempt}", "{max}", "{countdown}", "{answered_model}", "{unavailable_model}", "{host}", "{cli}",
}

// variantFixture builds a catalogue whose one variant sentence names slot.
func variantFixture(slot string) map[string]any {
	return neutralFixtureDoc(map[string]map[string]any{
		"network": neutralEntry("The provider could not be reached.", map[string]any{
			"variants": map[string]any{"final": "The fact is " + slot + "."},
		}),
	})
}

func TestUserMessageSlots_NotificationsVocabulary(t *testing.T) {
	for _, slot := range notificationSlots {
		t.Run(slot, func(t *testing.T) {
			_, err := extractUserMessageCatalogue(variantFixture(slot), "LLMError")
			assert.NoError(t, err, "a variant sentence may name %s", slot)
		})
	}

	t.Run("a slot outside the vocabulary fails generation", func(t *testing.T) {
		_, err := extractUserMessageCatalogue(variantFixture("{oops}"), "LLMError")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "{oops}")
	})

	t.Run("{fix} is outside the vocabulary and fails generation", func(t *testing.T) {
		_, err := extractUserMessageCatalogue(variantFixture("{fix}"), "LLMError")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "{fix}")
	})
}

// releasedCatalogueSlots lists, sorted, every {slot} a sentence of the shipped
// catalogue names, in any field and voice.
func releasedCatalogueSlots(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("../../contracts/asyncapi.yaml")
	require.NoError(t, err)
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Messages map[string]any `yaml:"x-user-messages"`
			} `yaml:"schemas"`
		} `yaml:"components"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &doc))

	slot := regexp.MustCompile(`\{[a-z_]+\}`)
	seen := map[string]bool{}
	var walk func(key string, value any)
	walk = func(key string, value any) {
		switch typed := value.(type) {
		case string:
			if key != "attribution" {
				for _, name := range slot.FindAllString(typed, -1) {
					seen[name] = true
				}
			}
		case map[string]any:
			for k, v := range typed {
				walk(k, v)
			}
		}
	}
	walk("", doc.Components.Schemas["LLMError"].Messages)
	return slices.Sorted(maps.Keys(seen))
}

func TestUserMessageSlots_ReleasedCatalogueIsCovered(t *testing.T) {
	used := releasedCatalogueSlots(t)
	// Instrument: the reader sees the slots the released catalogue uses today.
	for _, slot := range []string{"{cli}", "{minutes}", "{model}", "{n}", "{provider}"} {
		require.Contains(t, used, slot, "the released catalogue was not read")
	}

	for _, slot := range used {
		t.Run(slot, func(t *testing.T) {
			assert.Contains(t, notificationSlots, slot, "%s is used but is not in the closed list", slot)
			_, err := extractUserMessageCatalogue(variantFixture(slot), "LLMError")
			assert.NoError(t, err, "a catalogue sentence may name %s", slot)
		})
	}
}

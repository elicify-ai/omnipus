package main

// Notifications spec §13.2: catalogue templates use a closed slot vocabulary
// that now includes {host}; a template naming a slot outside it fails
// generation. The fix sentences are fixed text, so {fix} is not a slot. Test
// plan T-14, the generation half.
//
// The fixtures are small synthetic catalogues, built with the helpers of
// neutral_1857_test.go. Only the Go generator is covered:
// scripts/_gen-asyncapi-types.mjs runs as a script with no callable entry.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// notificationSlots is the vocabulary §13.2 names.
var notificationSlots = []string{
	"{provider}", "{model}", "{provider_says}", "{reason}", "{status}", "{n}", "{seconds}", "{minutes}",
	"{tool}", "{agent}", "{path}", "{model_requested}", "{model_used}", "{limit_name}", "{value}", "{task}",
	"{attempt}", "{max}", "{countdown}", "{answered_model}", "{unavailable_model}", "{host}",
}

func TestUserMessageSlots_NotificationsVocabulary(t *testing.T) {
	variantWith := func(slot string) map[string]any {
		return neutralFixtureDoc(map[string]map[string]any{
			"network": neutralEntry("The provider could not be reached.", map[string]any{
				"variants": map[string]any{"final": "The fact is " + slot + "."},
			}),
		})
	}

	for _, slot := range notificationSlots {
		t.Run(slot, func(t *testing.T) {
			_, err := extractUserMessageCatalogue(variantWith(slot), "LLMError")
			assert.NoError(t, err, "a variant sentence may name %s", slot)
		})
	}

	t.Run("a slot outside the vocabulary fails generation", func(t *testing.T) {
		_, err := extractUserMessageCatalogue(variantWith("{oops}"), "LLMError")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "{oops}")
	})

	t.Run("{fix} is outside the vocabulary and fails generation", func(t *testing.T) {
		_, err := extractUserMessageCatalogue(variantWith("{fix}"), "LLMError")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "{fix}")
	})
}

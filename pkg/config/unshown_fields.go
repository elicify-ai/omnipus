// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package config

import "strings"

// UnshownFieldsError refuses a set_config save that cannot carry over
// stored settings of Key (Skills & Tools C-19 "What still needs a refusal"):
// a changed list whose stored elements hold members the decoder does not
// recognise, or whose stored and decoded lengths differ, or a rebuilt
// subtree that would decode differently from the requested change. Nothing
// is written and nothing is stored for this rule.
type UnshownFieldsError struct {
	// Key is the set_config key as the caller gave it.
	Key string
}

// Error is the tool text (omnipus-voice).
func (e *UnshownFieldsError) Error() string {
	first := "Not saved: some saved settings in " + e.Key +
		" can't be carried over by this change, so saving it would delete or change them. "
	if isProvidersKey(e.Key) {
		return first + "Use configure_provider to change one provider, or edit config.json while Omnipus is stopped."
	}
	return first + "Change " + e.Key + " in config.json while Omnipus is stopped."
}

func isProvidersKey(key string) bool {
	head, _, _ := strings.Cut(key, ".")
	head, _, _ = strings.Cut(head, "[")
	return strings.EqualFold(head, "providers") || strings.EqualFold(head, "model_list")
}

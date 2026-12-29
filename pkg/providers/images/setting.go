package images

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/elicify-ai/omnipus/pkg/config"
)

const maxModelIDLen = 256 // characters, as for the default chat model

// ProviderFacts is what the caller knows about a provider from stored data.
type ProviderFacts struct {
	Configured bool // the user set it up; the untouched rows of a new config do not count
	Connected  bool // a key or sign-in for it is stored
	OwnAddress bool // it uses another address than the original one
}

// SettingError is a refusal of CheckSetting.
type SettingError struct {
	Field   string // "provider" or "model"
	Message string
}

func (e *SettingError) Error() string { return e.Message }

// CheckSetting decides whether next may replace old as the image model. Every
// writer uses it (FR-05). It returns nil or a *SettingError. facts is called
// only for a changed, complete pair, so an unrelated save never opens the key
// store. old must be a copy if next was written in place.
func CheckSetting(old, next *config.ImageCreationModel, facts func(provider string) ProviderFacts) error {
	if next == nil || (old != nil && *old == *next) {
		return nil
	}
	switch {
	case strings.TrimSpace(next.Provider) == "":
		return &SettingError{Field: "provider", Message: "provider is required"}
	case strings.TrimSpace(next.Model) == "":
		return &SettingError{Field: "model", Message: "model is required"}
	case utf8.RuneCountInString(next.Model) > maxModelIDLen:
		return &SettingError{Field: "model", Message: fmt.Sprintf("model must be at most %d characters", maxModelIDLen)}
	}
	f := facts(next.Provider)
	_, offered := OfferFor(next.Provider)
	switch {
	case !f.Configured:
		return &SettingError{Field: "provider", Message: "provider not configured"}
	case !offered:
		return &SettingError{Field: "provider", Message: "provider cannot make pictures"}
	case !f.Connected:
		return &SettingError{Field: "provider", Message: "provider not connected"}
	case f.OwnAddress:
		return &SettingError{Field: "provider", Message: "provider uses its own address"}
	}
	return nil
}

// SettingState returns "ready" and "", or "unavailable" and the reason. The
// order is that of CheckSetting.
func SettingState(provider string, facts ProviderFacts) (state, reason string) {
	_, offered := OfferFor(provider)
	switch {
	case !facts.Configured || !offered:
		return "unavailable", "provider_missing"
	case !facts.Connected:
		return "unavailable", "not_connected"
	case facts.OwnAddress:
		return "unavailable", "address_changed"
	}
	return "ready", ""
}

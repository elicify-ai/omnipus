// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/elicify-ai/omnipus/pkg/logger"
)

// This file provides:
//   - SensitiveDataCache: runtime lookup for filtering credential values out of
//     LLM responses and logs (used throughout the agent loop)
//   - SecureString: typed wrapper for credential values that is redacted on
//     JSON serialization
//   - RegisterSensitiveValues and EnsureSensitiveValues: the registered
//     credential set and its publication as the process-wide replacer
//     (pkg/logger)
//
// Credential values are held by the encrypted credentials.json store
// (pkg/credentials: AES-256-GCM, Argon2id) and referenced from config by name
// (for example APIKeyRef); pkg/credentials/inject.go::InjectFromConfig
// resolves those names.

// SensitiveDataCache holds the compiled strings.Replacer for filtering
// sensitive data out of LLM responses and logs.
//
// Instances are built fully populated and then stored atomically under
// Config.sensitiveMu; readers that obtain a non-nil cache pointer may call
// replacer without holding any lock.
type SensitiveDataCache struct {
	replacer *strings.Replacer
}

// SensitiveDataReplacer returns the strings.Replacer for filtering sensitive data.
// The replacer is built lazily on first call and rebuilt whenever
// RegisterSensitiveValues invalidates the cache.
//
// Thread-safe: safe to call concurrently with RegisterSensitiveValues.
func (sec *Config) SensitiveDataReplacer() *strings.Replacer {
	sec.sensitiveMu.RLock()
	cache := sec.sensitiveCache
	sec.sensitiveMu.RUnlock()
	if cache != nil {
		return cache.replacer
	}
	// Cache is nil — build it under the write lock.
	sec.sensitiveMu.Lock()
	defer sec.sensitiveMu.Unlock()
	if sec.sensitiveCache != nil {
		// Another goroutine already built it while we waited for the write lock.
		return sec.sensitiveCache.replacer
	}
	sec.buildAndPopulateSensitiveCache()
	return sec.sensitiveCache.replacer
}

// sensitiveRegistrationMu is held by every call that publishes the
// process-wide credential replacer, so two publications never interleave.
var sensitiveRegistrationMu sync.Mutex

// RegisterSensitiveValues replaces the registered sensitive-data list with
// values plus every value the stored source returns (SetStoredSensitiveSource),
// and resets the compiled replacer cache so the next call to
// SensitiveDataReplacer rebuilds with the new set. Semantics are "replace not
// append" so that rotated or removed secrets are evicted on every reload;
// callers must pass the COMPLETE current set of plaintexts each time (ADR-004
// boot step 6 and each re-registration after it). When the stored source
// cannot be read, the previously registered values are kept as well, so an
// error never removes a value from the set.
//
// Thread-safe: safe to call concurrently with SensitiveDataReplacer.
//
// It also publishes the process-wide credential replacer
// (logger.SetSensitiveValueReplacer), which scrubs the gateway log and the
// Verbose-chat error detail, the operator-only surfaces allowed to keep a raw
// provider error. The published set is the registered values plus the
// environment values of external workers (agentEnvSensitiveValues: the last
// read of the stored worker env values and the env overrides in this config's
// agent list). The reflection-walked SecureString values stay on this
// config's own lazily built replacer only. Publications hold
// sensitiveRegistrationMu, so the most recent call is the set in force.
func (sec *Config) RegisterSensitiveValues(values []string) {
	sensitiveRegistrationMu.Lock()
	defer sensitiveRegistrationMu.Unlock()
	sec.sensitiveMu.Lock()
	defer sec.sensitiveMu.Unlock()
	if sec.storedSensitiveSource != nil {
		stored, err := sec.storedSensitiveSource()
		if err != nil {
			slog.Error("credential masking: some stored values could not be read; keeping the previous masking set as well")
			values = append(append([]string{}, values...), sec.registeredSensitive...)
		}
		values = append(append([]string{}, values...), stored...)
	}
	// Replace (not append) so stale secrets from a prior config are evicted.
	sec.registeredSensitive = append(sec.registeredSensitive[:0:0], values...)
	sec.registeredSensitive = unique(sec.registeredSensitive)
	// Invalidate the cache so the next SensitiveDataReplacer() call rebuilds.
	sec.sensitiveCache = nil
	publishSensitiveValues(sec.publishedSensitiveValues())
}

// EnsureSensitiveValues adds any of values not yet in the registered masking
// set and republishes the process-wide replacer, keeping everything already
// registered. It is for a value about to be handed to a child process before
// the next full registration has run: a private variable injected into a
// command must already be masked in its output.
// The next RegisterSensitiveValues replaces the set as usual; the stored
// source it reads includes these values, so nothing is lost.
func (sec *Config) EnsureSensitiveValues(values []string) {
	sensitiveRegistrationMu.Lock()
	defer sensitiveRegistrationMu.Unlock()
	sec.sensitiveMu.Lock()
	defer sec.sensitiveMu.Unlock()
	known := make(map[string]struct{}, len(sec.registeredSensitive))
	for _, v := range sec.registeredSensitive {
		known[v] = struct{}{}
	}
	added := false
	for _, v := range values {
		if _, ok := known[v]; ok || v == "" {
			continue
		}
		sec.registeredSensitive = append(sec.registeredSensitive, v)
		known[v] = struct{}{}
		added = true
	}
	if !added {
		return
	}
	sec.sensitiveCache = nil
	publishSensitiveValues(sec.publishedSensitiveValues())
}

// sensitiveReplacementPairs builds the old/new pairs of a credential replacer,
// the one rule for both this config's own replacer and the published
// process-wide one: every value longer than 3 bytes is replaced by
// "[FILTERED]", and a value that latin1EscapedSpelling changes is replaced in
// that spelling as well. A value longer than 3 bytes adds one pair, or two
// when latin1EscapedSpelling changes it; how that changes the cost of
// replacing a logged field has not been measured.
func sensitiveReplacementPairs(values []string) []string {
	var pairs []string
	for _, v := range values {
		if len(v) <= 3 {
			continue
		}
		pairs = append(pairs, v, "[FILTERED]")
		if spelled, ok := latin1EscapedSpelling(v); ok {
			pairs = append(pairs, spelled, "[FILTERED]")
		}
	}
	return pairs
}

// latin1EscapedSpelling returns v with every character in U+00A0..U+00FF
// written as a backslash, x and the two lowercase hex digits of its code
// point; other characters are kept. ok is false when v has no such character.
func latin1EscapedSpelling(v string) (string, bool) {
	var b strings.Builder
	changed := false
	for _, r := range v {
		if r >= 0xa0 && r <= 0xff {
			fmt.Fprintf(&b, `\x%02x`, r)
			changed = true
			continue
		}
		b.WriteRune(r)
	}
	return b.String(), changed
}

// newSensitiveReplacer returns the credential replacer for values, or nil when
// no value qualifies.
// publishSensitiveValues installs values as the process-wide credential set at
// both of its consumers: the log replacer (logger.SetSensitiveValueReplacer)
// and the notification-text masker's M1/M2 set (logger.SetSensitiveMaskValues,
// notifications spec §15.1). One call site keeps the two sets identical.
func publishSensitiveValues(values []string) {
	logger.SetSensitiveValueReplacer(newSensitiveReplacer(values))
	logger.SetSensitiveMaskValues(values)
}

func newSensitiveReplacer(values []string) *strings.Replacer {
	pairs := sensitiveReplacementPairs(values)
	if len(pairs) == 0 {
		return nil
	}
	return strings.NewReplacer(pairs...)
}

// buildAndPopulateSensitiveCache constructs the replacer and stores it on
// sec.sensitiveCache. Must be called with sensitiveMu write-locked.
func (sec *Config) buildAndPopulateSensitiveCache() {
	cache := &SensitiveDataCache{}

	// (a) Reflection-walked SecureString fields.
	values := sec.collectSensitiveValues()
	// (b) Runtime-registered plaintexts — read under the already-held write lock.
	values = unique(append(values, sec.registeredSensitive...))
	// (c) The external workers' env values: the last read of the stored
	// records plus the env overrides in this config's agent list
	// (agentEnvSensitiveValues).
	values = unique(append(values, sec.agentEnvSensitiveValues()...))

	if len(values) == 0 {
		cache.replacer = strings.NewReplacer()
		sec.sensitiveCache = cache
		return
	}

	// The same pairs the published process-wide replacer uses.
	pairs := sensitiveReplacementPairs(values)
	if len(pairs) == 0 {
		cache.replacer = strings.NewReplacer()
	} else {
		cache.replacer = strings.NewReplacer(pairs...)
	}
	sec.sensitiveCache = cache
}

// collectSensitiveValues collects all sensitive strings from Config using reflection.
func (sec *Config) collectSensitiveValues() []string {
	var values []string
	collectSensitive(reflect.ValueOf(sec), &values)
	return values
}

// collectSensitive recursively traverses the value and collects SecureString values.
func collectSensitive(v reflect.Value, values *[]string) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}

	t := v.Type()

	// SecureString: collect via String() method (defined on *SecureString)
	if t == reflect.TypeOf(SecureString{}) {
		var addr reflect.Value
		if v.CanAddr() {
			addr = v.Addr()
		} else {
			tmp := reflect.New(t)
			tmp.Elem().Set(v)
			addr = tmp
		}
		ss, ok := addr.Interface().(*SecureString)
		if ok && ss != nil {
			s := ss.String()
			if s != "" {
				*values = append(*values, s)
			}
		}
		return
	}

	switch v.Kind() {
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			field := t.Field(i)
			if !field.IsExported() {
				continue
			}
			collectSensitive(v.Field(i), values)
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			collectSensitive(v.Index(i), values)
		}
	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			collectSensitive(iter.Value(), values)
		}
	}
}

const (
	notHere = `"[NOT_HERE]"`
	// notHereValue is the unquoted redaction marker for non-JSON marshalers
	// (e.g. MarshalYAML). notHere above is a raw JSON literal (already
	// quoted) returned verbatim as MarshalJSON's []byte output; YAML
	// marshalers return `any` and let the yaml encoder quote as needed, so
	// the literal quote characters in notHere must not be embedded here.
	notHereValue = "[NOT_HERE]"
)

// unique returns a new slice with duplicate elements removed.
func unique[T comparable](input []T) []T {
	m := make(map[T]struct{})
	var result []T
	for _, v := range input {
		if _, ok := m[v]; !ok {
			m[v] = struct{}{}
			result = append(result, v)
		}
	}
	return result
}

// SecureString wraps a credential value. It is redacted on JSON output
// (MarshalJSON returns "[NOT_HERE]") so secrets never leak into API responses
// or logged config. On UnmarshalJSON it reads the plaintext value verbatim.
//
// The receiver split below is deliberate and load-bearing: the Marshal pair
// are VALUE receivers so redaction applies to non-addressable values too (map
// values, bare values — with pointer receivers both encoders silently fall
// back to struct encoding and emit `{}`), while the Unmarshal trio must be
// pointer receivers per the encoding contracts (they mutate in place).
// pkg/config/security_test.go's NonAddressable cases guard exactly this.
//
// Callers that need to store credentials separately should use the encrypted
// credentials.json store via ModelConfig.APIKeyRef instead of putting secrets
// directly in config.json.
type SecureString struct {
	resolved string
}

// IsZero reports whether this SecureString has no value. Used by JSON
// `omitzero` to skip empty fields in serialized output.
func (s SecureString) IsZero() bool {
	return s.resolved == ""
}

// NewSecureString constructs a SecureString from a plaintext value.
func NewSecureString(value string) *SecureString {
	return &SecureString{resolved: value}
}

// String returns the plaintext value.
func (s *SecureString) String() string {
	if s == nil {
		return ""
	}
	return s.resolved
}

// Set replaces the stored value with a new plaintext.
func (s *SecureString) Set(value string) *SecureString {
	s.resolved = value
	return s
}

// MarshalJSON redacts the value in JSON output. The credential should NEVER
// be serialized to JSON — use credentials.json + APIKeyRef for persistence.
func (s SecureString) MarshalJSON() ([]byte, error) {
	return []byte(notHere), nil
}

func (s *SecureString) UnmarshalJSON(value []byte) error {
	if string(value) == notHere {
		return nil
	}
	var v string
	if err := json.Unmarshal(value, &v); err != nil {
		return err
	}
	s.resolved = v
	return nil
}

// MarshalYAML redacts the value in YAML output, mirroring MarshalJSON. The
// credential should NEVER be serialized to YAML in plaintext — use
// credentials.json + APIKeyRef for persistence.
func (s SecureString) MarshalYAML() (any, error) {
	return notHereValue, nil
}

func (s *SecureString) UnmarshalYAML(value *yaml.Node) error {
	s.resolved = value.Value
	return nil
}

func (s *SecureString) UnmarshalText(text []byte) error {
	s.resolved = string(text)
	return nil
}

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package modelresolve_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/modelresolve"
	"github.com/elicify-ai/omnipus/pkg/providers/common"
)

const (
	savedProvider = "my-gateway"
	savedModel    = "m1"
	savedKeyRef   = "MODELRESOLVE_TEST_KEY"
)

// Spellings of this machine's own address that are neither the usual dotted
// number nor the plain word "localhost".
var unusualLocalAddresses = []struct {
	name, base, host string
}{
	{"short number", "http://127.1:1234/v1", "127.1"},
	{"whole number", "http://2130706433:1234/v1", "2130706433"},
	{"hexadecimal number", "http://0x7f000001:1234/v1", "0x7f000001"},
	{"localhost with a final dot", "http://localhost.:1234/v1", "localhost."},
}

// savedRow is a self-added connection, complete apart from whatever the edition
// says about its address.
func savedRow(base string) *config.ModelConfig {
	return &config.ModelConfig{
		Provider: savedProvider, Model: savedModel, Custom: true,
		Protocol: "openai-compatible", APIBase: base, APIKeyRef: savedKeyRef,
	}
}

func setEditionAndAllowList(t *testing.T, edition string, allow ...string) {
	t.Helper()
	t.Setenv(savedKeyRef, "sk-test")
	restore := config.SetEdition(edition)
	common.SetEndpointAllowlist(allow)
	t.Cleanup(func() {
		common.SetEndpointAllowlist(nil)
		restore()
	})
}

func choose(rows ...*config.ModelConfig) (*config.ModelConfig, bool) {
	return modelresolve.Connection(&config.Config{Providers: rows}, savedProvider, savedModel)
}

func assertUsable(t *testing.T, base string) {
	t.Helper()
	row := savedRow(base)
	got, ok := choose(row)
	require.True(t, ok, "%s must be usable", base)
	assert.Same(t, row, got)
}

func TestConnection_HostedRefusesUnusualLocalAddressSpellings(t *testing.T) {
	for _, tc := range unusualLocalAddresses {
		t.Run(tc.name, func(t *testing.T) {
			setEditionAndAllowList(t, config.EditionHosted)
			got, ok := choose(savedRow(tc.base))
			assert.False(t, ok, "%s must not be usable", tc.base)
			assert.Nil(t, got)
		})
	}
}

// A host that is a name is not looked up by this check, so it passes here.
func TestConnection_HostedKeepsNamedAddresses(t *testing.T) {
	for _, base := range []string{"http://host1.example:1234/v1", "http://example.com/v1"} {
		t.Run(base, func(t *testing.T) {
			setEditionAndAllowList(t, config.EditionHosted)
			assertUsable(t, base)
		})
	}
}

func TestConnection_HostedKeepsAllowListedAddresses(t *testing.T) {
	for _, tc := range unusualLocalAddresses {
		t.Run(tc.name, func(t *testing.T) {
			setEditionAndAllowList(t, config.EditionHosted, tc.host)
			assertUsable(t, tc.base)
		})
	}
}

func TestConnection_OtherEditionsKeepEveryAddress(t *testing.T) {
	bases := make([]string, 0, 2+len(unusualLocalAddresses))
	bases = append(bases, "http://host1.example:1234/v1", "http://example.com/v1")
	for _, tc := range unusualLocalAddresses {
		bases = append(bases, tc.base)
	}
	for _, edition := range []string{config.EditionCore, config.EditionDesktop} {
		for _, base := range bases {
			t.Run(edition+" "+base, func(t *testing.T) {
				setEditionAndAllowList(t, edition)
				assertUsable(t, base)
			})
		}
	}
}

// A provider saved twice: the refused address comes first in the saved order and
// must not hide the usable one behind it.
func TestConnection_HostedChoosesTheAllowedSecondConnection(t *testing.T) {
	for _, tc := range unusualLocalAddresses {
		t.Run(tc.name, func(t *testing.T) {
			setEditionAndAllowList(t, config.EditionHosted)
			first := savedRow(tc.base)
			second := savedRow("http://host1.example:1234/v1")
			got, ok := choose(first, second)
			require.True(t, ok)
			assert.Same(t, second, got, "got address %s", got.APIBase)
		})
	}
}

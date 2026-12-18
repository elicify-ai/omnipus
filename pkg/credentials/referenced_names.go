// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package credentials

import (
	"strings"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// ReferencedNames lists every credential NAME cfg references: the walk
// ResolveAll resolves (configuredRefNames — providers, channel *_ref fields,
// mailboxes, nonChannelRefsFor) plus every MCP server EnvRefs and HeaderRefs
// value (the names pkg/mcp ResolveServerEnvRefs / ResolveServerHeaderRefs
// look up). Names are trimmed, empty ones dropped and duplicates removed;
// the order is not part of the contract.
//
// It never touches the store and never resolves a value. Plain-text MCP Env
// and Headers values are literals the product merges as values, not names,
// so they are not listed (CA ruling 106 point 2).
//
// The error is always nil today; a caller must treat a non-nil error as
// "unknown" and keep the credential (spec-b4 R4).
func ReferencedNames(cfg *config.Config) ([]string, error) {
	seen := make(map[string]bool)
	var out []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		out = append(out, name)
	}

	for _, name := range configuredRefNames(cfg) {
		add(name)
	}
	for _, srv := range cfg.Tools.MCP.Servers {
		for _, name := range srv.EnvRefs {
			add(name)
		}
		for _, name := range srv.HeaderRefs {
			add(name)
		}
	}
	return out, nil
}

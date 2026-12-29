// mcp_policy_removal.go: which permission keys name only one MCP server, so
// removing the server takes exactly those keys with it.

package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// ToolNameComponent normalizes a server or tool name to the form it has
// inside an MCP tool name (mcp_<server>_<tool>). It:
//   - lowercases the string
//   - replaces any character not in [a-z0-9_-] with '_'
//   - collapses multiple consecutive '_' into a single '_'
//   - trims leading/trailing '_'
//   - falls back to "unnamed" if the result is empty
//   - truncates overly long components to a reasonable length
func ToolNameComponent(s string) string {
	const maxLen = 64

	s = strings.ToLower(s)
	var b strings.Builder
	b.Grow(len(s))

	prevUnderscore := false
	for _, r := range s {
		isAllowed := (r >= 'a' && r <= 'z') ||
			(r >= '0' && r <= '9') ||
			r == '_' || r == '-'

		if !isAllowed {
			// Normalize any disallowed character to '_'
			if !prevUnderscore {
				b.WriteRune('_')
				prevUnderscore = true
			}
			continue
		}

		if r == '_' {
			if prevUnderscore {
				continue
			}
			prevUnderscore = true
		} else {
			prevUnderscore = false
		}

		b.WriteRune(r)
	}

	result := strings.Trim(b.String(), "_")
	if result == "" {
		result = "unnamed"
	}

	if len(result) > maxLen {
		result = result[:maxLen]
	}

	return result
}

// mcpServerKeyMatch is how specifically key names server: the length of the
// mcp_<server>_ it starts with, 0 when key does not name server. A server is
// written in a key either by its configured name or by the form it has in
// its tools' names ("My Mail" is mcp_my_mail_<tool>). The bare mcp_<server>
// names no tool of server: every tool name has a part after it.
func mcpServerKeyMatch(key, server string) int {
	if server == "" {
		return 0
	}
	best := 0
	for _, name := range []string{server, ToolNameComponent(server)} {
		if prefix := MCPToolPolicyKeyPrefix + name + "_"; strings.HasPrefix(key, prefix) {
			best = max(best, len(prefix))
		}
	}
	return best
}

// maxMCPServerKeyName is the longest server name form for which every tool
// name starts with mcp_<server>_. Tool names are at most 64 characters, so
// with a longer server name the server part itself is cut.
const maxMCPServerKeyName = 51

// wildcardCoversMCPServer reports whether the permission resolver applies the
// wildcard to every tool of server.
func wildcardCoversMCPServer(prefix string, delim byte, server string) bool {
	return PolicyWildcardMatches(MCPServerProbe(ToolNameComponent(server)), prefix, delim)
}

// MCPServerOwnedPolicyKeys returns the entries of keys that name only
// server: its wildcard key mcp_<server>_* and the single-tool and narrower
// wildcard keys inside it. others are the servers that stay configured. As
// in the permission resolver the most specific server wins, so with mail and
// mail_archive configured mcp_mail_archive_list belongs to mail_archive; a
// key two servers name equally belongs to neither alone and is not returned.
func MCPServerOwnedPolicyKeys(keys []string, server string, others []string) []string {
	var owned []string
	for _, key := range keys {
		match := mcpServerKeyMatch(key, server)
		if match == 0 {
			continue
		}
		if !slices.ContainsFunc(others, func(other string) bool {
			return other != server && mcpServerKeyMatch(key, other) >= match
		}) {
			owned = append(owned, key)
		}
	}
	return owned
}

// DropMCPServerPolicies removes from policies, one layer of permissions, the
// entries of server (MCPServerOwnedPolicyKeys) and returns them. Nothing
// changes for the servers in others:
//   - A removed wildcard that decided for all tools of another server is
//     handed over: that server gets its own mcp_<other>_* with the same value.
//   - A deny or ask inside another server's names (mcp_google_drive_* while
//     google stays) concerns only some of its tools and stays. It goes with
//     that server. An allow goes at once.
//   - A wildcard that covers a server whose tool names are cut
//     (maxMCPServerKeyName) stays, because no key of its own would match them.
func DropMCPServerPolicies[V any](policies map[string]V, server string, others []string) map[string]V {
	others = slices.DeleteFunc(slices.Clone(others), func(other string) bool { return other == server })
	keys, values := make([]string, 0, len(policies)), make(map[string]string, len(policies))
	for key, value := range policies {
		keys = append(keys, key)
		values[key] = fmt.Sprint(value)
	}
	dropped := map[string]V{}
	for _, key := range MCPServerOwnedPolicyKeys(keys, server, others) {
		prefix, _, delim, isWildcard := ParsePolicyWildcard(key)
		if !slices.ContainsFunc(others, func(other string) bool {
			return (values[key] != string(ToolPolicyAllow) && mcpServerKeyMatch(key, other) > 0) ||
				(isWildcard && len(ToolNameComponent(other)) > maxMCPServerKeyName && wildcardCoversMCPServer(prefix, delim, other))
		}) {
			dropped[key] = policies[key]
		}
	}
	wildcards := BuildPolicyWildcardIndex(values)
	for key := range dropped {
		delete(policies, key)
	}
	for _, other := range others {
		// The first match is the one the resolver uses.
		i := slices.IndexFunc(wildcards, func(w PolicyWildcard) bool { return wildcardCoversMCPServer(w.Prefix, w.Delimiter, other) })
		if i < 0 {
			continue
		}
		if value, gone := dropped[wildcards[i].Prefix+string(wildcards[i].Delimiter)+"*"]; gone {
			policies[MCPServerWildcardKey(ToolNameComponent(other))] = value
		}
	}
	return dropped
}

// StripMCPServerPolicyKeys applies DropMCPServerPolicies to doc's
// sandbox.tool_policies. doc is a config.json document the server was
// already taken out of; the servers still in it keep their keys.
func StripMCPServerPolicyKeys(doc map[string]any, server string) error {
	sandbox, _ := doc["sandbox"].(map[string]any)
	stored, _ := sandbox["tool_policies"].(map[string]any)
	if len(stored) == 0 {
		return nil
	}
	others, err := MCPServerNames(doc)
	if err != nil {
		return err
	}
	DropMCPServerPolicies(stored, server, others)
	return nil
}

// MCPServerNames lists the MCP servers of a config.json document, sorted.
func MCPServerNames(doc map[string]any) ([]string, error) {
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("config: list tool servers: %w", err)
	}
	return mcpServerNames(raw)
}

// StoredMCPServerNames lists the MCP servers stored in the config.json at
// path, sorted. A missing file has none.
func StoredMCPServerNames(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("config: list stored tool servers: %w", err)
	}
	return mcpServerNames(raw)
}

func mcpServerNames(raw []byte) ([]string, error) {
	var view struct {
		Tools struct {
			MCP struct {
				Servers map[string]json.RawMessage `json:"servers"`
			} `json:"mcp"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return nil, fmt.Errorf("config: list tool servers: %w", err)
	}
	names := make([]string, 0, len(view.Tools.MCP.Servers))
	for name := range view.Tools.MCP.Servers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

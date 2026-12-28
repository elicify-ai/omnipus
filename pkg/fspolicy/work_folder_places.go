// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package fspolicy

// The folders in the data folder that hold, one folder per work folder, what
// belongs to a work folder but lies beside it: its installed programs and its
// document cache. Relative to the data folder, slash-separated.
const (
	InstalledProgramsRoot = "toolchains/environment/local"
	DocumentCacheRoot     = "cache/documents"
)

// ServerCacheRoot holds one cache folder per connected (MCP) server, for what
// npx and uvx download. It belongs to no work folder, so no tool of an agent
// may write below it. Relative to the data folder, slash-separated.
const ServerCacheRoot = "cache/mcp"

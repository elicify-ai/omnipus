// Omnipus - Ultra-lightweight personal AI agent
// Inspired by and based on nanobot: https://github.com/HKUDS/nanobot
// License: MIT
//
// Copyright (c) 2026 Omnipus contributors

package agent

func boolPtr(b bool) *bool { return &b }

// TestServerIsDeferred is retired (Skills & Tools C-6, Dataset D7 rows 7 and 8).
//
// Its subject — MCPServerConfig.Deferred and the serverIsDeferred(discovery,
// server) decision that combined it with the global discovery flag — is deleted:
// the stored level of a server (hidden, name_only, name_and_description, full)
// is the only control over how its tools are advertised. What the old rule
// meant survives as the one-time conversion of an old config, which
// pkg/config's conversion tests ask row by row (discovery on and deferred unset
// or true: hidden; deferred false: not hidden; discovery off: not hidden).

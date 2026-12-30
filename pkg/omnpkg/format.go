package omnpkg

import (
	"encoding/json"
	"time"
)

// Spec-fixed format identity and limits (FR-002, FR-008).
const (
	FormatName = "omnpkg"
	// FormatVersion is the slice-B2 format (B2A-06, B2A-09), kept only until
	// BE2's reader/writer switch to FormatVersionItems, then retired; new
	// code never uses it.
	FormatVersion       = 2
	AgentSchemaVersion  = 1
	MaxDecodedBytes     = 256 << 20 // 256 MiB decoded stream (headers and padding included)
	MaxEntries          = 10000
	MaxManifestBytes    = 1 << 20 // 1 MiB
	MaxAgentFileBytes   = 1 << 20 // 1 MiB per agent-owned file
	MaxDecoderWindow    = 8 << 20 // 8 MiB zstd decoder max window (also the writer's window)
	MaxDecoderMemory    = 256 << 20
	MaxStagedImports    = 5
	StagingReadyTTL     = 30 * time.Minute
	MaxAgentNameLen     = 100
	ManifestEntry       = "manifest.json"
	AgentsPrefix        = "omnipus/agents/"
	AgentRecordName     = "agent.json"
	AgentSoulName       = "SOUL.md"
	AgentInstructionsNm = "AGENT.md"
	// MaxBundleAgents is the most agents one bundle carries: the export
	// selection and the reader share it (B2A-03, B2A-10). Founder Q125 (3 Dec
	// 2026, I28): 500; too_many_agents fires at 501.
	MaxBundleAgents = 500
	// MaxExportBundleBytes is the largest bundle the synchronous export sends
	// (B2A-07): the upload body cap, so every exported file can be imported.
	MaxExportBundleBytes = 64 << 20
)

// Element types and scopes. Format 1 wrote scope custom, which readers read as
// agents; format 2 writes agents (B2A-06, B2A-09).
const (
	ElementTypeAgent = "agent"
	ScopeCustom      = "custom"
	ScopeAgents      = "agents"
)

// FormatVersionItems is the format number every bundle of landing 1 writes
// (base S1: refs, owners, requires, executable, the new kinds). The reader
// and the writer (reader.go, export.go; BE2, Chief Architect base spec check
// point 1) switch to it together with the format 3 reader rules, so no build
// writes a format 3 bundle the reader rules do not check. New code uses this
// constant, never FormatVersion.
const FormatVersionItems = 3

// FormatVersionBuiltInMemory is the format of a full backup that carries the
// memory of a built-in agent, whose owner is not in the file
// (builtin_memory.go). Every other bundle stays at FormatVersionItems, so an
// older install refuses only the files it can't read. It is also the newest
// format this build reads.
const FormatVersionBuiltInMemory = 4

// Manifest mirrors contracts/components/schemas/PackageManifest.yaml as written
// into the package's first entry (unknown manifest fields are ignored, FR-004).
//
// The package file is not a gateway/SPA boundary type; the
// preview carries the manifest through the generated PackageManifest type.
type Manifest struct {
	Format           string              `json:"format"`
	FormatVersion    int                 `json:"format_version"`
	Scope            string              `json:"scope"`
	Elements         []ManifestElement   `json:"elements"`
	Counts           map[string]int      `json:"counts"`
	Files            map[string]FileInfo `json:"files"`
	SourceBuild      string              `json:"source_build"`
	CreatedAt        time.Time           `json:"created_at"`
	IncludesSessions bool                `json:"includes_sessions"`
	NeedsSecrets     []NeedsSecret       `json:"needs_secrets"`
	// LeftOut and Selection are written by format 2 (B2A-06): what the bundle
	// does not carry (names only) and what was selected. Readers ignore them.
	LeftOut   []LeftOutItem      `json:"left_out,omitempty"`
	Selection *ManifestSelection `json:"selection,omitempty"`
}

// ManifestSelection is the format 2 record of what was selected for export:
// the scope and the source IDs in element order.
type ManifestSelection struct {
	Scope    string   `json:"scope"`
	AgentIDs []string `json:"agent_ids"`
	// Format 3 (landing 1 base): the request's roots and exclude as refs and
	// its include options.
	Roots   []string `json:"roots,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
	Types   []string `json:"types,omitempty"`
}

// ManifestElement is one elements[] row.
type ManifestElement struct {
	Type     string   `json:"type"`
	Schema   int      `json:"schema"`
	SourceID string   `json:"source_id"`
	Name     string   `json:"name"`
	Files    []string `json:"files"`
	// Bytes is the sum of the element's file sizes (format 2, B2A-06).
	Bytes int64 `json:"bytes,omitempty"`
	// Format 3 (landing 1 base S2): Ref is "<type>:<source_id>"; Owner the
	// ref of the owning element (owned kinds); Requires the refs of the
	// bundle elements it uses; Executable the paths written with mode 0755.
	Ref        string   `json:"ref,omitempty"`
	Owner      string   `json:"owner,omitempty"`
	Requires   []string `json:"requires,omitempty"`
	Executable []string `json:"executable,omitempty"`
}

// MarshalJSON writes requires on every format 3 element (one with a Ref),
// as [] when it has none (base S-01), and leaves it out of format 1 and 2
// elements, which never had it.
func (e ManifestElement) MarshalJSON() ([]byte, error) {
	type plain ManifestElement
	if e.Ref == "" {
		return json.Marshal(plain(e))
	}
	req := e.Requires
	if req == nil {
		req = []string{}
	}
	return json.Marshal(struct {
		plain
		Requires []string `json:"requires"`
	}{plain(e), req})
}

// FileInfo is the per-file SHA-256 and size (FR-003).
type FileInfo struct {
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// NeedsSecret is one needs_secrets[] row (name, used_by, kind).
type NeedsSecret struct {
	Name   string `json:"name"`
	UsedBy string `json:"used_by"`
	Kind   string `json:"kind"`
	// UsedByRef is the ref of the element that uses the secret (format 3).
	UsedByRef string `json:"used_by_ref,omitempty"`
}

// agentRecordPath / agentSoulPath / agentInstructionsPath are the agent
// layout entries for one source ID (ADR D2).
func agentRecordPath(id string) string { return AgentsPrefix + id + "/" + AgentRecordName }
func agentSoulPath(id string) string   { return AgentsPrefix + id + "/" + AgentSoulName }
func agentInstructionsPath(id string) string {
	return AgentsPrefix + id + "/" + AgentInstructionsNm
}

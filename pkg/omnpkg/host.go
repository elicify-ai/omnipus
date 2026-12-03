package omnpkg

// host.go — the services a kind may use (epic #1094 landing 1, base S4; Chief
// Architect ruling F2). Kinds touch the install only through Host and their
// own store packages. The gateway implements Host once
// (pkg/gateway/rest_packages_host.go), for requests and at boot for
// start-up recovery. Host offers services, never kinds: no method names a
// kind of item.

import (
	"context"

	"github.com/elicify-ai/omnipus/pkg/config"
)

// Host is the install as a kind sees it.
type Host interface {
	// Home is $OMNIPUS_HOME.
	Home() string
	// Actor is the audit actor of the request ("" at boot).
	Actor() string
	// RunningConfig is the running config; it never opens config.json (ADR
	// D-E4 layer 1).
	RunningConfig() *config.Config
	// UpdateConfig changes the config through the gateway's one config
	// writer (safeUpdateConfigJSON under configMu).
	UpdateConfig(fn func(*config.Config) error) error
	// ReconcileMCP applies the MCP server config to the running servers.
	ReconcileMCP() error
	// CredentialNames lists the stored credential names (never values).
	CredentialNames() ([]string, error)
	// DeleteCredentials removes the named credentials.
	DeleteCredentials(names []string) error
	// AgentRecord returns the stored record JSON of agent id (as
	// ExportSource.AgentRecord).
	AgentRecord(id string) ([]byte, error)
	// AgentHomeDir returns the home folder of the stored agent id.
	AgentHomeDir(id string) (string, error)
	// IsBuiltinSkill reports a skill shipped with Omnipus.
	IsBuiltinSkill(slug string) bool
	// RemoveSkillGrants removes slug from every agent's skill grants (the
	// existing delete grant editor).
	RemoveSkillGrants(slug string) error
	// Workspaces holds the workspace services only the gateway can run.
	Workspaces() WorkspaceAccess
}

// WorkspaceAccess is the gateway's workspace services a kind calls (B6
// requests R3 and R8). The workspace kinds read and write workspace records,
// instructions, delegation lines and folders through pkg/workspace directly;
// only the two steps that need the gateway are here. A new method is a BE1
// base amendment.
type WorkspaceAccess interface {
	// DeleteWorkspace removes workspace id with everything made in it, as
	// the REST workspace delete does, when its revision still equals
	// expectedRevision. It returns the removed counts per part. Used by the
	// workspace kind's Undo after the record was written.
	DeleteWorkspace(ctx context.Context, id, expectedRevision, actor string) (removed map[string]int, err error)
	// WorkspaceCreated runs the gateway's best-effort steps after a
	// workspace is created (knowledge attach, team main chats), as at
	// create. Called after the import's commit point.
	WorkspaceCreated(ctx context.Context, id, actor string) error
}
